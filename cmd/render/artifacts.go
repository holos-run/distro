package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
	"oras.land/oras-go/v2/registry/remote/credentials"
	"oras.land/oras-go/v2/registry/remote/retry"

	"go.holos.run/distro/internal/contract"
)

// artifactOptions are the flags of a render of one cluster into its two
// artifacts.
type artifactOptions struct {
	cluster        string
	siteDir        string
	registry       string // the host to push to, in place of the cluster's Quay
	registryConfig string // a Docker config file of credentials, in place of Docker's
}

// pushTarget is where a render pushes an artifact, by its repository,
// <host>/<organization>/<name>.
type pushTarget func(repository string) (target, error)

// registryTarget is a repository in a registry over HTTPS, with credentials
// from configFile, a Docker config file, or, with none, from Docker's own,
// $DOCKER_CONFIG/config.json or ~/.docker/config.json, and its credential
// helpers. The registry's certificate is checked against the system's roots,
// which SSL_CERT_FILE or SSL_CERT_DIR replace.
func registryTarget(configFile string) (pushTarget, error) {
	var (
		store credentials.Store
		err   error
	)
	if configFile != "" {
		store, err = credentials.NewStore(configFile, credentials.StoreOptions{})
	} else {
		store, err = credentials.NewStoreFromDocker(credentials.StoreOptions{})
	}
	if err != nil {
		return nil, fmt.Errorf("the registry credentials: %w", err)
	}
	client := &auth.Client{
		Client:     retry.DefaultClient,
		Cache:      auth.NewCache(),
		Credential: credentials.Credential(store),
	}
	client.SetUserAgent("holos-distro-render")
	return func(repository string) (target, error) {
		repo, err := remote.NewRepository(repository)
		if err != nil {
			return nil, err
		}
		repo.Client = client
		return repo, nil
	}, nil
}

// clusterInfo is what a render of a cluster's artifacts reads from the CUE.
type clusterInfo struct {
	Enabled    bool   `json:"enabled"`
	Source     string `json:"source"`
	Host       string `json:"host"`
	Candidates string `json:"candidates"`
	Trusted    string `json:"trusted"`
	Components string `json:"components"`
	Apps       string `json:"apps"`
	Project    string `json:"project"`
}

// result is what a render of a cluster's artifacts writes to stdout, as JSON,
// for the attestation.
type result struct {
	Cluster    string         `json:"cluster"`
	Revision   string         `json:"revision"`
	Source     string         `json:"source"`
	Site       *siteRevision  `json:"site,omitempty"`
	Tag        string         `json:"tag"`
	Manifest   manifestDigest `json:"manifest"`
	Components artifactResult `json:"components"`
	Apps       artifactResult `json:"apps"`
}

type siteRevision struct {
	Revision string `json:"revision"`
}

// manifestDigest names the second pass's holos.manifest.json, the list of
// every file of the cluster's render: the sha256 of its bytes, which its
// sidecar holds, and its tree digest.
type manifestDigest struct {
	SHA256 string `json:"sha256"`
	Tree   string `json:"tree"`
}

type artifactResult struct {
	Repository string `json:"repository"`
	Digest     string `json:"digest"`
	Size       int64  `json:"size"`
	Reference  string `json:"reference"`
}

// commit is a git commit's hash, committer time, and the number of commits
// in its history.
type commit struct {
	revision string
	time     time.Time
	count    int
}

// headCommit is the commit checked out in the git checkout top. It is
// refused when the checkout has a change git has not committed, tracked or
// untracked and not ignored, anywhere in it, or an ignored file under any of
// read, the directories the render reads, relative to top: the artifacts
// would not be that commit's render. A shallow clone is refused too, since
// its count is not the commit's.
func (r *renderer) headCommit(ctx context.Context, top string, read ...string) (commit, error) {
	git := func(args ...string) (string, error) {
		var out bytes.Buffer
		c := r.command(ctx, top, nil, "git", args...)
		c.Stdout = &out
		if err := c.Run(); err != nil {
			return "", fmt.Errorf("git %s in %s: %w", strings.Join(args, " "), top, err)
		}
		return out.String(), nil
	}
	out, err := git("log", "-1", "--format=%H %ct")
	if err != nil {
		return commit{}, err
	}
	f := strings.Fields(out)
	if len(f) != 2 {
		return commit{}, fmt.Errorf("git log in %s: %q", top, out)
	}
	secs, err := strconv.ParseInt(f[1], 10, 64)
	if err != nil {
		return commit{}, fmt.Errorf("git log in %s: %w", top, err)
	}
	if out, err = git("rev-list", "--count", "HEAD"); err != nil {
		return commit{}, err
	}
	count, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return commit{}, fmt.Errorf("git rev-list --count in %s: %w", top, err)
	}
	c := commit{revision: f[0], time: time.Unix(secs, 0).UTC(), count: count}
	if r.testCheckout {
		return c, nil
	}
	if out, err = git("rev-parse", "--is-shallow-repository"); err != nil {
		return commit{}, err
	}
	if strings.TrimSpace(out) == "true" {
		return commit{}, fmt.Errorf("%s is a shallow clone, so the number of commits in %s's history, which orders the tags, is not known; fetch its history with git fetch --unshallow", top, f[0])
	}
	if out, err = git("status", "--porcelain", "--untracked-files=all"); err != nil {
		return commit{}, err
	}
	if out != "" {
		return commit{}, fmt.Errorf("%s has changes git has not committed, so the artifacts would not be the render of commit %s; commit them or put them back:\n%s",
			top, f[0], strings.TrimRight(out, "\n"))
	}
	if len(read) > 0 {
		args := append([]string{"status", "--porcelain", "--ignored=matching", "--untracked-files=all", "--"}, read...)
		if out, err = git(args...); err != nil {
			return commit{}, err
		}
		var ignored []string
		for _, line := range strings.Split(out, "\n") {
			if p, ok := strings.CutPrefix(line, "!! "); ok {
				ignored = append(ignored, p)
			}
		}
		if len(ignored) > 0 {
			return commit{}, fmt.Errorf("%s holds files git ignores where the render reads them, so the artifacts would not be the render of commit %s; remove them:\n%s",
				top, f[0], strings.Join(ignored, "\n"))
		}
	}
	return c, nil
}

// readClusterInfo reads, from the module in dir, whether cluster promotes and
// where its artifacts go.
func (r *renderer) readClusterInfo(ctx context.Context, dir string, paths *pathMap, cluster string) (clusterInfo, error) {
	var stdout bytes.Buffer
	c := r.command(ctx, dir, paths, "cue", "export", "./components", "--out", "json",
		"-t", "clusterName="+cluster, "-e", `{
	enabled: Promotion.enabled
	source:  Cluster.source.repoURL
	project: ArgoCD.project
	if Promotion.enabled {
		host:       Quay.host
		candidates: Promotion.candidates
		trusted:    Promotion.trusted
		components: Promotion.artifacts.components
		apps:       Promotion.artifacts.apps
	}
}`)
	c.Stdout = &stdout
	if err := r.runCommand(c); err != nil {
		return clusterInfo{}, fmt.Errorf("reading cluster %s: is it a cluster of the platform? %w", cluster, err)
	}
	var info clusterInfo
	if err := json.Unmarshal(stdout.Bytes(), &info); err != nil {
		return clusterInfo{}, fmt.Errorf("reading cluster %s: %w", cluster, err)
	}
	if !info.Enabled {
		return clusterInfo{}, fmt.Errorf("cluster %s does not promote from artifacts (Promotion.enabled, holos/components/promotion.cue): it needs Quay and kargo", cluster)
	}
	return info, nil
}

// renderArtifacts renders one cluster into its two artifacts and pushes them
// to the cluster's candidates organization, and writes the result to stdout.
func (r *renderer) renderArtifacts(ctx context.Context, o artifactOptions, push pushTarget, stdout io.Writer) error {
	// The render reads holos/, and the command is built from cmd/render,
	// internal/ and go.mod, all of which the whole checkout's status covers.
	holosRel, err := filepath.Rel(r.top, r.holos)
	if err != nil {
		return err
	}
	src, err := r.headCommit(ctx, r.top, holosRel)
	if err != nil {
		return err
	}
	var s *site
	var siteCommit *commit
	if o.siteDir != "" {
		if s, err = readSite(o.siteDir, r.holos, r.top); err != nil {
			return err
		}
		// The artifacts are the render of a commit of each, and their tag
		// names both, so a site's change is a new tag.
		top, err := checkoutRoot(s.dir)
		if err != nil {
			return fmt.Errorf("the site directory: %w; --cluster renders a commit of the site, so keep it in a git repository", err)
		}
		cueRel, err := filepath.Rel(top, s.dir)
		if err != nil {
			return err
		}
		c, err := r.headCommit(ctx, top, cueRel)
		if err != nil {
			return err
		}
		siteCommit = &c
	}
	tag := artifactTag(src, siteCommit)
	if err := r.checkTools(ctx); err != nil {
		return err
	}

	dir, paths := r.holos, (*pathMap)(nil)
	var siteClusters []string
	if s != nil {
		m, err := r.prepareSite(ctx, s)
		if err != nil {
			return err
		}
		defer m.close()
		if !slices.Contains(m.clusters, o.cluster) {
			return fmt.Errorf("--cluster %s is not one of the site's clusters, %s", o.cluster, strings.Join(m.clusters, ", "))
		}
		dir, paths, siteClusters = m.dir, m.paths, []string{o.cluster}
	} else if err := r.vet(ctx, dir, nil); err != nil {
		return err
	}
	info, err := r.readClusterInfo(ctx, dir, paths, o.cluster)
	if err != nil {
		return err
	}
	host := info.Host
	if o.registry != "" {
		host = o.registry
	}

	work, err := os.MkdirTemp("", "holos-artifacts-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	// Pass one: the cluster's render, whose files but its Applications and
	// AppProjects are the components artifact.
	one := filepath.Join(work, "components")
	if err := r.renderCluster(ctx, dir, paths, one, o.cluster, siteClusters); err != nil {
		return err
	}
	r.log("contract-check")
	if err := contract.Check(one, r.stderr); err != nil {
		return fmt.Errorf("contract-check: %w", err)
	}
	comps, _, err := splitTree(filepath.Join(one, "clusters", o.cluster))
	if err != nil {
		return err
	}

	annotations := map[string]string{
		revisionAnnotation: src.revision,
		sourceAnnotation:   info.Source,
		clusterAnnotation:  o.cluster,
	}
	if siteCommit != nil {
		annotations[siteAnnotation] = siteCommit.revision
	}
	compArt, err := pack("components", comps, annotations)
	if err != nil {
		return err
	}
	compRepo := fmt.Sprintf("%s/%s/%s", host, info.Candidates, info.Components)

	// Pass two: the same render with the components artifact's digest, whose
	// Applications and AppProjects name it, and are the apps artifact.
	two := filepath.Join(work, "apps")
	cd := compArt.desc.Digest.String()
	if err := r.renderCluster(ctx, dir, paths, two, o.cluster, siteClusters, "--inject", "componentsDigest="+cd); err != nil {
		return err
	}
	comps2, apps, err := splitTree(filepath.Join(two, "clusters", o.cluster))
	if err != nil {
		return err
	}
	if err := sameFiles(comps, comps2); err != nil {
		return fmt.Errorf("the second pass rendered the components differently from the first, so the render is not a function of its inputs: %w", err)
	}
	trusted := func(repo string) string { return fmt.Sprintf("oci://%s/%s/%s", info.Host, info.Trusted, repo) }
	if err := checkApps(apps, comps, trusted(info.Components), trusted(info.Apps), cd, info.Project); err != nil {
		return err
	}
	appAnn := map[string]string{componentsAnnotation: cd}
	for k, v := range annotations {
		appAnn[k] = v
	}
	appArt, err := pack("apps", apps, appAnn)
	if err != nil {
		return err
	}
	appRepo := fmt.Sprintf("%s/%s/%s", host, info.Candidates, info.Apps)

	// Both passes rendered and checked: push both, then tag the apps
	// artifact and the components artifact last, so a failure never leaves
	// a new newest tag on components without its apps.
	if err := r.publish(ctx, push, tag, []published{{appRepo, appArt}, {compRepo, compArt}}); err != nil {
		return err
	}

	md, err := readManifestDigest(two)
	if err != nil {
		return err
	}
	res := result{
		Cluster:    o.cluster,
		Revision:   src.revision,
		Source:     info.Source,
		Tag:        tag,
		Manifest:   md,
		Components: artifactResultOf(compRepo, compArt),
		Apps:       artifactResultOf(appRepo, appArt),
	}
	if siteCommit != nil {
		res.Site = &siteRevision{Revision: siteCommit.revision}
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(res); err != nil {
		return err
	}
	r.log("rendered %s: components %s, apps %s, tag %s", o.cluster, res.Components.Reference, res.Apps.Reference, tag)
	return nil
}

func artifactResultOf(repo string, a *artifact) artifactResult {
	return artifactResult{
		Repository: repo,
		Digest:     a.desc.Digest.String(),
		Size:       a.desc.Size,
		Reference:  repo + "@" + a.desc.Digest.String(),
	}
}

// published is an artifact and the repository it is pushed to.
type published struct {
	repo string
	art  *artifact
}

// publish checks that tag names, in each repository, nothing or the
// artifact, then uploads the artifacts in reverse order and tags them in
// order, skipping a tag that names its artifact already.
func (r *renderer) publish(ctx context.Context, push pushTarget, tag string, arts []published) error {
	targets := make([]target, len(arts))
	tagged := make([]bool, len(arts))
	for i, p := range arts {
		t, err := push(p.repo)
		if err != nil {
			return fmt.Errorf("the %s artifact: %s: %w", p.art.artifactKind, p.repo, err)
		}
		targets[i] = t
		if tagged[i], err = p.art.tagged(ctx, t, p.repo, tag); err != nil {
			return err
		}
	}
	for i := len(arts) - 1; i >= 0; i-- {
		p := arts[i]
		r.log("push %s@%s", p.repo, p.art.desc.Digest)
		if err := p.art.upload(ctx, targets[i]); err != nil {
			return err
		}
	}
	for i, p := range arts {
		if tagged[i] {
			r.log("%s:%s names %s already", p.repo, tag, p.art.desc.Digest)
			continue
		}
		r.log("tag %s:%s", p.repo, tag)
		if err := targets[i].Tag(ctx, p.art.desc, tag); err != nil {
			return fmt.Errorf("the %s artifact: tagging %s as %s: %w", p.art.artifactKind, p.art.desc.Digest, tag, err)
		}
	}
	return nil
}

// renderCluster renders cluster from the module in dir into out, a new
// directory, with args, and checks it: every file is in the manifest, and,
// for a site's render, no file of siteClusters holds an example value.
func (r *renderer) renderCluster(ctx context.Context, dir string, paths *pathMap, out, cluster string, siteClusters []string, args ...string) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	args = append([]string{"--write-to", out, "--selector", "cluster=" + cluster}, args...)
	if err := r.render(ctx, dir, paths, args...); err != nil {
		return err
	}
	if err := checkManaged(out); err != nil {
		return err
	}
	if fi, err := os.Stat(filepath.Join(out, "clusters", cluster)); err != nil || !fi.IsDir() {
		return fmt.Errorf("the render of %s wrote no tree for it", cluster)
	}
	if len(siteClusters) > 0 {
		return r.checkExamples(siteClusters, out)
	}
	return nil
}

// readManifestDigest is the digest of the manifest in dir, and its tree.
func readManifestDigest(dir string) (manifestDigest, error) {
	data, err := os.ReadFile(filepath.Join(dir, manifestFile))
	if err != nil {
		return manifestDigest{}, err
	}
	var m struct {
		Tree string `json:"tree"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return manifestDigest{}, fmt.Errorf("%s: %w", manifestFile, err)
	}
	sum := sha256.Sum256(data)
	return manifestDigest{SHA256: hex.EncodeToString(sum[:]), Tree: m.Tree}, nil
}

// argoKinds are the kinds of the apps artifact, in group argoproj.io.
var argoKinds = map[string]bool{"Application": true, "AppProject": true}

// docHeader is what splitTree reads of a YAML document.
type docHeader struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
}

// isArgo reports whether a document is an Argo CD Application or AppProject.
func (h docHeader) isArgo() bool {
	group, _, _ := strings.Cut(h.APIVersion, "/")
	return group == "argoproj.io" && argoKinds[h.Kind]
}

// splitTree reads every file of a cluster's render in tree and divides them:
// apps, the files whose documents are Argo CD Applications and AppProjects,
// and comps, every other file. A file that holds both is refused, since it
// can go in neither artifact whole. A markdown file, such as the README.md of
// a tree of example values (components/argocd-apps), is no manifest: Argo CD
// never reads one, so it goes in comps unread. Paths are relative to tree.
func splitTree(tree string) (comps, apps []file, err error) {
	err = filepath.WalkDir(tree, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s: not a regular file", p)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(tree, p)
		if err != nil {
			return err
		}
		f := file{path: filepath.ToSlash(rel), data: data}
		if isNote(f.path) {
			comps = append(comps, f)
			return nil
		}
		argo, other, err := classify(data)
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		switch {
		case argo && other:
			return fmt.Errorf("%s holds an Argo CD Application or AppProject beside other objects; render them in files of their own", p)
		case argo:
			apps = append(apps, f)
		default:
			comps = append(comps, f)
		}
		return nil
	})
	return comps, apps, err
}

// isNote is whether the file at p, in a cluster's tree, is a markdown note,
// which Argo CD never reads: a directory source reads only .yaml, .yml,
// .json and .jsonnet files.
func isNote(p string) bool { return path.Ext(p) == ".md" }

// classify reports whether data, YAML, holds an Argo CD Application or
// AppProject, and whether it holds an object of any other kind. A document
// with no kind, such as an empty one, is neither. Data that is not YAML is an
// error, and so is any other kind of group argoproj.io, such as an
// ApplicationSet, which would sync from a source the apps artifact's checks
// never read.
func classify(data []byte) (argo, other bool, err error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var h docHeader
		err := dec.Decode(&h)
		if errors.Is(err, io.EOF) {
			return argo, other, nil
		}
		if err != nil {
			return false, false, err
		}
		group, _, _ := strings.Cut(h.APIVersion, "/")
		switch {
		case h.isArgo():
			argo = true
		case group == "argoproj.io":
			return false, false, fmt.Errorf("a %s of %s, which neither artifact takes: only Applications and AppProjects are checked to sync the components artifact", h.Kind, h.APIVersion)
		case h.Kind != "":
			other = true
		}
	}
}

// sameFiles is an error naming the first difference between a and b.
func sameFiles(a, b []file) error {
	index := func(fs []file) map[string][]byte {
		m := make(map[string][]byte, len(fs))
		for _, f := range fs {
			m[f.path] = f.data
		}
		return m
	}
	ma, mb := index(a), index(b)
	var diff []string
	for p, d := range ma {
		switch e, ok := mb[p]; {
		case !ok:
			diff = append(diff, p+": only in the first pass")
		case !bytes.Equal(d, e):
			diff = append(diff, p+": differs")
		}
	}
	for p := range mb {
		if _, ok := ma[p]; !ok {
			diff = append(diff, p+": only in the second pass")
		}
	}
	if len(diff) == 0 {
		return nil
	}
	slices.Sort(diff)
	return errors.New(strings.Join(diff, "\n"))
}

// application is what checkApps reads of an Application or AppProject.
type application struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Source        *appSource  `yaml:"source"`
		Sources       []appSource `yaml:"sources"`
		SourceRepos   []string    `yaml:"sourceRepos"`
		SignatureKeys []any       `yaml:"signatureKeys"`
	} `yaml:"spec"`
}

type appSource struct {
	RepoURL        string `yaml:"repoURL"`
	TargetRevision string `yaml:"targetRevision"`
	Path           string `yaml:"path"`
}

// checkApps checks the apps artifact against the components artifact:
//
//   - every Application syncs a directory of comps from componentsURL at
//     digest, so none syncs from git, from the apps artifact, or a directory
//     the artifact lacks, and none is the root, which would sync the apps
//     artifact itself;
//   - the platform's AppProject, project, allows exactly componentsURL and
//     appsURL, the root's, and every other AppProject, a claim's, exactly
//     componentsURL;
//   - no AppProject requires signatureKeys, which Argo CD does not check on
//     an OCI source.
func checkApps(apps, comps []file, componentsURL, appsURL, digest, project string) error {
	dirs := map[string]bool{}
	for _, f := range comps {
		for d := path.Dir(f.path); d != "."; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	var problems []string
	found := 0
	for _, f := range apps {
		dec := yaml.NewDecoder(bytes.NewReader(f.data))
		for {
			var a application
			err := dec.Decode(&a)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return fmt.Errorf("%s: %w", f.path, err)
			}
			at := fmt.Sprintf("%s: %s %s", f.path, a.Kind, a.Metadata.Name)
			switch a.Kind {
			case "Application":
				found++
				sources := a.Spec.Sources
				if a.Spec.Source != nil {
					sources = append(sources, *a.Spec.Source)
				}
				if len(sources) == 0 {
					problems = append(problems, at+": no source")
				}
				for _, s := range sources {
					switch {
					case s.RepoURL != componentsURL:
						problems = append(problems, fmt.Sprintf("%s: syncs %s, not the components artifact, %s", at, s.RepoURL, componentsURL))
					case s.TargetRevision != digest:
						problems = append(problems, fmt.Sprintf("%s: syncs revision %s, not the components artifact's digest, %s", at, s.TargetRevision, digest))
					case !dirs[s.Path]:
						problems = append(problems, fmt.Sprintf("%s: syncs %s, which is no directory of the components artifact", at, s.Path))
					}
				}
			case "AppProject":
				want := []string{componentsURL}
				if a.Metadata.Name == project {
					want = append(want, appsURL)
				}
				got := slices.Clone(a.Spec.SourceRepos)
				slices.Sort(got)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					problems = append(problems, fmt.Sprintf("%s: allows %v, want exactly %v", at, a.Spec.SourceRepos, want))
				}
				if len(a.Spec.SignatureKeys) > 0 {
					problems = append(problems, at+": requires signatureKeys, which Argo CD does not check on an OCI source")
				}
			}
		}
	}
	if found == 0 {
		problems = append(problems, "the apps artifact holds no Application")
	}
	if len(problems) > 0 {
		return fmt.Errorf("the apps artifact does not sync the components artifact:\n%s", strings.Join(problems, "\n"))
	}
	return nil
}
