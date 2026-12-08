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

// commit is a git commit's hash and committer time.
type commit struct {
	revision string
	time     time.Time
}

// headCommit is the commit checked out in dir, refused when the checkout has
// a change under paths, tracked or not ignored, since the artifacts would not
// be that commit's render. paths is relative to dir; none is the whole
// checkout.
func (r *renderer) headCommit(ctx context.Context, dir string, paths ...string) (commit, error) {
	var out bytes.Buffer
	c := r.command(ctx, dir, nil, "git", "log", "-1", "--format=%H %ct")
	c.Stdout = &out
	if err := c.Run(); err != nil {
		return commit{}, fmt.Errorf("git log in %s: %w", dir, err)
	}
	f := strings.Fields(out.String())
	if len(f) != 2 {
		return commit{}, fmt.Errorf("git log in %s: %q", dir, out.String())
	}
	secs, err := strconv.ParseInt(f[1], 10, 64)
	if err != nil {
		return commit{}, fmt.Errorf("git log in %s: %w", dir, err)
	}
	if !r.allowDirty {
		out.Reset()
		args := append([]string{"status", "--porcelain", "--untracked-files=normal", "--"}, paths...)
		c := r.command(ctx, dir, nil, "git", args...)
		c.Stdout = &out
		if err := c.Run(); err != nil {
			return commit{}, fmt.Errorf("git status in %s: %w", dir, err)
		}
		if out.Len() > 0 {
			return commit{}, fmt.Errorf("%s has changes git has not committed, so the artifacts would not be the render of commit %s; commit them or put them back:\n%s",
				filepath.Join(dir, filepath.Join(paths...)), f[0], strings.TrimRight(out.String(), "\n"))
		}
	}
	return commit{revision: f[0], time: time.Unix(secs, 0).UTC()}, nil
}

// readClusterInfo reads, from the module in dir, whether cluster promotes and
// where its artifacts go.
func (r *renderer) readClusterInfo(ctx context.Context, dir string, paths *pathMap, cluster string) (clusterInfo, error) {
	var stdout bytes.Buffer
	c := r.command(ctx, dir, paths, "cue", "export", "./components", "--out", "json",
		"-t", "clusterName="+cluster, "-e", `{
	enabled: Promotion.enabled
	source:  Cluster.source.repoURL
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
	src, err := r.headCommit(ctx, r.top, "holos")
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
		c, err := r.headCommit(ctx, top)
		if err != nil {
			return err
		}
		siteCommit = &c
	}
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

	tag := artifactTag(src.time, src.revision, "")
	annotations := map[string]string{
		revisionAnnotation: src.revision,
		sourceAnnotation:   info.Source,
		clusterAnnotation:  o.cluster,
	}
	if siteCommit != nil {
		when := src.time
		if siteCommit.time.After(when) {
			when = siteCommit.time
		}
		tag = artifactTag(when, src.revision, siteCommit.revision)
	}
	compArt, err := pack("components", comps, annotations)
	if err != nil {
		return err
	}
	compRepo := fmt.Sprintf("%s/%s/%s", host, info.Candidates, info.Components)
	if err := r.pushArtifact(ctx, push, compRepo, tag, compArt); err != nil {
		return err
	}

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
	trusted := fmt.Sprintf("oci://%s/%s/%s", info.Host, info.Trusted, info.Components)
	if err := checkApps(apps, comps, trusted, cd); err != nil {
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
	if err := r.pushArtifact(ctx, push, appRepo, tag, appArt); err != nil {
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

func (r *renderer) pushArtifact(ctx context.Context, push pushTarget, repo, tag string, a *artifact) error {
	t, err := push(repo)
	if err != nil {
		return fmt.Errorf("the %s artifact: %s: %w", a.artifactKind, repo, err)
	}
	r.log("push %s:%s, %s", repo, tag, a.desc.Digest)
	return a.push(ctx, t, tag)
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
// can go in neither artifact whole. Paths are relative to tree.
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

// classify reports whether data, YAML, holds an Argo CD Application or
// AppProject, and whether it holds any other object. A file that is not YAML
// is another object.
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
		switch {
		case h.isArgo():
			argo = true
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
		Source      *appSource  `yaml:"source"`
		Sources     []appSource `yaml:"sources"`
		SourceRepos []string    `yaml:"sourceRepos"`
	} `yaml:"spec"`
}

type appSource struct {
	RepoURL        string `yaml:"repoURL"`
	TargetRevision string `yaml:"targetRevision"`
	Path           string `yaml:"path"`
}

// checkApps checks the apps artifact against the components artifact: every
// Application syncs a directory of comps from repoURL at digest, so none
// syncs from git or names a directory the artifact lacks, and none is the
// root, which would sync the apps artifact itself; every AppProject allows
// only OCI repositories.
func checkApps(apps, comps []file, repoURL, digest string) error {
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
					case s.RepoURL != repoURL:
						problems = append(problems, fmt.Sprintf("%s: syncs %s, not the components artifact, %s", at, s.RepoURL, repoURL))
					case s.TargetRevision != digest:
						problems = append(problems, fmt.Sprintf("%s: syncs revision %s, not the components artifact's digest, %s", at, s.TargetRevision, digest))
					case !dirs[s.Path]:
						problems = append(problems, fmt.Sprintf("%s: syncs %s, which is no directory of the components artifact", at, s.Path))
					}
				}
			case "AppProject":
				for _, u := range a.Spec.SourceRepos {
					if !strings.HasPrefix(u, "oci://") {
						problems = append(problems, fmt.Sprintf("%s: allows %s, which is not an OCI repository", at, u))
					}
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
