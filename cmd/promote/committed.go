package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The committed render is the truth a candidate is checked against. The
// files of a cluster's render at a commit, with no site directory, are
// exactly the files the commit holds in deploy/clusters/<cluster>/: CI's Render job fails a pull request whose
// committed render differs from what its CUE renders, and the commit is
// signed. cmd/render's first pass renders the same files, with the same
// bytes, and its second pass changes only where the Applications sync from
// and what the AppProjects allow (holos/components/promotion.cue, Sync).
// So promote reads that tree from git objects and checks every file of both
// artifacts against it, and a render step that lied, or was made to, is
// refused: it cannot add, drop or change a file. A render with a site
// directory may differ from it only where the committed file holds an
// example value, and only by a value of the site's files at the site commit
// (substitute.go), and may add only the files of a component the signed site
// commit declares its own (sitecomponents.go). For a cluster the site owns,
// the committed render is the site commit's, and nothing may differ from it
// (siteowned.go).

// maxCommittedFiles bounds the committed render promote reads.
const maxCommittedFiles = 100000

// committedTree is the files of the committed render of cluster at rev,
// deploy/clusters/<cluster>/ below the module, by their paths below it,
// read from git objects. A file that is not a regular file, a link or a
// submodule, is refused: neither artifact can hold one.
func (c *checkout) committedTree(ctx context.Context, rev, cluster string) (map[string][]byte, error) {
	dir := c.prefix + "deploy/clusters/" + cluster + "/"
	files, err := c.tree(ctx, rev, dir)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("commit %s holds no render of %s in %s", short(rev), cluster, dir)
	}
	out := make(map[string][]byte, len(files))
	for p, data := range files {
		rel, ok := strings.CutPrefix(p, dir)
		if !ok {
			return nil, fmt.Errorf("git ls-tree %s: %s is not below %s", rev, p, dir)
		}
		out[rel] = data
	}
	return out, nil
}

// tree is the files at rev below each of paths, by their paths from the
// checkout's root, read from git objects. A file that is not a regular
// file, a link or a submodule, is refused.
func (c *checkout) tree(ctx context.Context, rev string, paths ...string) (map[string][]byte, error) {
	out, err := c.git(ctx, append([]string{"ls-tree", "-r", "-z", "--full-tree", rev, "--"}, paths...)...)
	if err != nil {
		return nil, err
	}
	type entry struct{ oid, path string }
	var entries []entry
	for _, rec := range strings.Split(strings.TrimSuffix(out, "\x00"), "\x00") {
		if rec == "" {
			continue
		}
		meta, p, ok := strings.Cut(rec, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 3 {
			return nil, fmt.Errorf("git ls-tree %s: %q", rev, rec)
		}
		if f[1] != "blob" || (f[0] != "100644" && f[0] != "100755") {
			return nil, fmt.Errorf("%s at %s is a %s of mode %s, not a regular file", p, short(rev), f[1], f[0])
		}
		entries = append(entries, entry{oid: f[2], path: p})
	}
	if len(entries) > maxCommittedFiles {
		return nil, fmt.Errorf("commit %s holds %d files in %s", short(rev), len(entries), strings.Join(paths, ", "))
	}
	files := make(map[string][]byte, len(entries))
	if len(entries) == 0 {
		return files, nil
	}
	var in bytes.Buffer
	for _, e := range entries {
		in.WriteString(e.oid + "\n")
	}
	cmd := exec.CommandContext(ctx, "git", "cat-file", "--batch")
	cmd.Dir = c.top
	cmd.Stdin = &in
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git cat-file --batch: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	r := bufio.NewReader(&stdout)
	for _, e := range entries {
		header, err := r.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("git cat-file --batch: %w", err)
		}
		f := strings.Fields(header)
		if len(f) != 3 || f[0] != e.oid || f[1] != "blob" {
			return nil, fmt.Errorf("git cat-file --batch: %q, not blob %s", strings.TrimSpace(header), e.oid)
		}
		size, err := strconv.ParseInt(f[2], 10, 64)
		if err != nil || size < 0 || size > maxLayer {
			return nil, fmt.Errorf("git cat-file --batch: the size of %s: %q", e.oid, f[2])
		}
		data := make([]byte, size)
		if _, err := io.ReadFull(r, data); err != nil {
			return nil, fmt.Errorf("git cat-file --batch: %s: %w", e.oid, err)
		}
		if b, err := r.ReadByte(); err != nil || b != '\n' {
			return nil, fmt.Errorf("git cat-file --batch: %s: no newline after its content", e.oid)
		}
		files[e.path] = data
	}
	return files, nil
}

// layerFiles is the files of a tar+gzip layer, by path. Directories are
// passed over; anything else that is not a regular file at a clean relative
// path, or a path twice, is refused.
func layerFiles(layer []byte) (map[string][]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(layer))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(zr)
	files := map[string][]byte{}
	var total int64
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(h.Name, "/")
		if name == "" || path.IsAbs(name) || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, "\\") {
			return nil, fmt.Errorf("%q is not a clean relative path", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeReg:
		default:
			return nil, fmt.Errorf("%q is of tar type %q, not a file or a directory", h.Name, h.Typeflag)
		}
		if _, ok := files[name]; ok {
			return nil, fmt.Errorf("%q is in the layer twice", name)
		}
		if total += h.Size; h.Size < 0 || total > maxLayer {
			return nil, errors.New("the layer's files are too large")
		}
		data, err := io.ReadAll(io.LimitReader(tr, h.Size))
		if err != nil {
			return nil, err
		}
		files[name] = data
	}
}

// renderTarget is where the apps artifact must sync from: the trusted
// repositories of the cluster's registry, at the components artifact's
// digest, in place of the cluster's git source, from which the committed
// render syncs.
type renderTarget struct {
	cluster       string
	source        string // the cluster's git source, the committed Applications' repoURL
	deployPrefix  string // the committed render's path in the source: holos/deploy/clusters/<cluster>/
	componentsURL string // oci://<host>/trusted/components
	appsURL       string // oci://<host>/trusted/apps
	digest        string // the components artifact's digest
}

// maxProblems bounds how many differences a refusal names.
const maxProblems = 10

// problems collects what is wrong, up to maxProblems, and counts the rest.
type problems struct {
	list []string
	more int
}

func (p *problems) add(format string, args ...any) {
	if len(p.list) < maxProblems {
		p.list = append(p.list, fmt.Sprintf(format, args...))
		return
	}
	p.more++
}

func (p *problems) err(what string) error {
	if len(p.list) == 0 {
		return nil
	}
	msg := what + ": " + strings.Join(p.list, "; ")
	if p.more > 0 {
		msg += fmt.Sprintf("; and %d more", p.more)
	}
	return errors.New(msg)
}

// checkRender checks the two artifacts' files against the committed render:
//
//   - the components artifact holds exactly the committed files that are not
//     Argo CD Applications or AppProjects, byte for byte;
//   - the apps artifact holds exactly the committed Applications and
//     AppProjects, at the same paths, but the root Application, which
//     bootstrap applies and the apps artifact never holds. Each document is
//     the committed one, with each Application's source moved from the
//     committed render in git to its directory in the components artifact
//     at its digest, a directory the artifact holds, and each AppProject
//     allowing the trusted repositories alone, the platform's project, the
//     root's, the apps artifact too, with no signature keys, which Argo CD
//     does not check on an OCI source. Nothing else may differ.
//
// With sub, for a candidate rendered with a site directory, each file and
// document may differ from the committed one at its example values, as sub
// records (substitute.go), and nowhere else; and the artifacts may add the
// files of the site's own components the site commit declares, and their
// Applications, which the committed render never holds (sitecomponents.go).
func checkRender(committed, comps, apps map[string][]byte, t renderTarget, sub *substitution) error {
	argo := map[string][]any{}
	var p problems
	for _, file := range sortedKeys(committed) {
		// A markdown note, such as the README.md of a tree of example
		// values, is no manifest, and Argo CD never reads one: it is
		// compared as a file of the components artifact, unread.
		var docs []any
		var isArgo bool
		if path.Ext(file) != ".md" {
			var err error
			if docs, isArgo, err = argoDocs(committed[file]); err != nil {
				return fmt.Errorf("the committed %s: %w", file, err)
			}
		}
		if isArgo {
			argo[file] = docs
			continue
		}
		got, ok := comps[file]
		switch {
		case !ok:
			p.add("%s is committed but not in the components artifact", file)
		case sub != nil:
			if err := sub.matchFile(file, committed[file], got); err != nil {
				p.add("the components artifact's %v", err)
			}
		case !bytes.Equal(got, committed[file]):
			p.add("%s in the components artifact is not the committed file", file)
		}
	}
	for _, file := range sortedKeys(comps) {
		if _, ok := committed[file]; !ok {
			// A file of a site's own component, which the committed render
			// never holds (sitecomponents.go).
			if c := sub.siteComponentOf(file); c != "" {
				if err := sub.components[c].checkFile(file, comps[file]); err != nil {
					p.add("%v", err)
				} else {
					sub.added++
				}
				continue
			}
			p.add("%s is in the components artifact but not committed", file)
		} else if _, ok := argo[file]; ok {
			p.add("%s is in the components artifact but is an Application or AppProject", file)
		}
	}
	// A file of the site commit's render of its own component that the
	// components artifact lacks.
	if sub != nil {
		for _, c := range sortedKeys(sub.components) {
			for _, file := range sortedKeys(sub.components[c].files) {
				if _, ok := comps[file]; !ok {
					p.add("%s, a file of the site commit's render of its component %s, is not in the components artifact", file, c)
				}
			}
		}
	}
	if err := p.err("the components artifact is not the committed render"); err != nil {
		return err
	}

	dirs := map[string]bool{}
	for file := range comps {
		for d := path.Dir(file); d != "."; d = path.Dir(d) {
			dirs[d] = true
		}
	}

	// The root Application syncs the directory it is in, argocd-apps'.
	var rootFile, project string
	for _, file := range sortedKeys(argo) {
		for _, d := range argo[file] {
			m, _ := d.(map[string]any)
			if kindOf(m) != "Application" {
				continue
			}
			for _, s := range sourcesOf(m) {
				pth, _ := s["path"].(string)
				if rel, ok := strings.CutPrefix(pth, t.deployPrefix); ok && rel == path.Dir(file) {
					if rootFile != "" {
						return fmt.Errorf("the committed render has two root Applications, in %s and %s", rootFile, file)
					}
					if len(argo[file]) != 1 {
						return fmt.Errorf("the committed root Application's file %s holds other documents", file)
					}
					rootFile = file
					project, _ = specOf(m)["project"].(string)
				}
			}
		}
	}
	if rootFile == "" || project == "" {
		return errors.New("the committed render has no root Application naming its project, so the platform's AppProject is not known")
	}

	// sameArgoDoc moves each committed document to the components artifact
	// in place; the site's components' Applications are modelled on the
	// committed ones as they are (sitecomponents.go).
	var pristine map[string][]any
	if sub != nil {
		pristine = map[string][]any{}
		for file, docs := range argo {
			pristine[file], _ = deepCopy(docs).([]any)
		}
	}
	for _, file := range sortedKeys(argo) {
		if file == rootFile {
			if _, ok := apps[file]; ok {
				p.add("%s, the root Application, is in the apps artifact", file)
			}
			continue
		}
		data, ok := apps[file]
		if !ok {
			p.add("%s is committed but not in the apps artifact", file)
			continue
		}
		got, isArgo, err := argoDocs(data)
		if err != nil || !isArgo {
			p.add("%s in the apps artifact is not Applications and AppProjects: %v", file, err)
			continue
		}
		want := argo[file]
		if len(got) != len(want) {
			p.add("%s in the apps artifact holds %d documents, not the committed %d", file, len(got), len(want))
			continue
		}
		for i := range want {
			if err := sameArgoDoc(file, want[i], got[i], t, project, dirs, sub); err != nil {
				p.add("%s: %v", file, err)
			}
		}
	}
	// The Applications of a site's own components (sitecomponents.go).
	siteApps := map[string]string{}
	for _, file := range sortedKeys(apps) {
		if _, ok := argo[file]; !ok {
			if name, err := sub.siteAppName(file, path.Dir(rootFile)); err == nil {
				siteApps[name] = file
			} else {
				p.add("%s is in the apps artifact but is no committed Application or AppProject", file)
			}
		}
	}
	if sub != nil {
		sub.checkSiteApps(siteApps, apps, pristine, rootFile, t, project, dirs, &p)
	}
	return p.err("the apps artifact is not the committed render's Applications and AppProjects")
}

// sameArgoDoc checks got, a document of the apps artifact, against want, the
// committed one, moved to the components artifact.
func sameArgoDoc(file string, want, got any, t renderTarget, project string, dirs map[string]bool, sub *substitution) error {
	w, _ := want.(map[string]any)
	g, _ := got.(map[string]any)
	if w == nil || g == nil {
		if sub != nil {
			return sub.matchDoc(file, want, got)
		}
		if reflect.DeepEqual(want, got) {
			return nil
		}
		return errors.New("a document differs from the committed one")
	}
	name := kindOf(w) + " " + nameOf(w)
	if kindOf(g) != kindOf(w) || nameOf(g) != nameOf(w) {
		return fmt.Errorf("%s %s in place of the committed %s", kindOf(g), nameOf(g), name)
	}
	switch kindOf(w) {
	case "Application":
		for _, s := range sourcesOf(w) {
			pth, _ := s["path"].(string)
			rel, ok := strings.CutPrefix(pth, t.deployPrefix)
			if s["repoURL"] != t.source || !ok {
				return fmt.Errorf("the committed %s does not sync a directory of the committed render in %s", name, t.source)
			}
			if !dirs[rel] {
				return fmt.Errorf("the committed %s syncs %s, which is no directory of the components artifact", name, rel)
			}
			s["repoURL"], s["targetRevision"], s["path"] = t.componentsURL, t.digest, rel
		}
	case "AppProject":
		spec := specOf(w)
		delete(spec, "signatureKeys")
		if d, ok := spec["description"].(string); ok {
			spec["description"] = strings.ReplaceAll(d, t.source, t.componentsURL)
		}
		allowed := []any{t.componentsURL}
		if nameOf(w) == project {
			allowed = append(allowed, t.appsURL)
		}
		gs := specOf(g)
		if gs == nil || !sameSet(gs["sourceRepos"], allowed) {
			return fmt.Errorf("%s allows %v, not exactly %v", name, gs["sourceRepos"], allowed)
		}
		spec["sourceRepos"] = gs["sourceRepos"]
	}
	if sub != nil {
		if err := sub.matchDoc(file, w, g); err != nil {
			return fmt.Errorf("%s differs from the committed one in more than where it syncs from and its example values", name)
		}
		return nil
	}
	if !reflect.DeepEqual(w, g) {
		return fmt.Errorf("%s differs from the committed one in more than where it syncs from", name)
	}
	return nil
}

// argoDocs decodes data, YAML, and reports whether it holds Argo CD
// Applications or AppProjects, which must then be all it holds. Empty
// documents are dropped. Any other kind of group argoproj.io is refused, as
// cmd/render refuses it, and so is a list that holds an object of the group.
func argoDocs(data []byte) (docs []any, isArgo bool, err error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	other := false
	for {
		var d any
		err := dec.Decode(&d)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			// The decoder's error may quote a value of the file, which a
			// gate's detail never names.
			return nil, false, errors.New("it does not decode as YAML")
		}
		if d == nil {
			continue
		}
		m, _ := d.(map[string]any)
		api, _ := m["apiVersion"].(string)
		group, _, _ := strings.Cut(api, "/")
		if listsArgo(m) {
			return nil, false, errors.New("a list that holds an object of argoproj.io, which neither artifact takes")
		}
		switch kind := kindOf(m); {
		case group == "argoproj.io" && (kind == "Application" || kind == "AppProject"):
			isArgo = true
		case group == "argoproj.io":
			return nil, false, fmt.Errorf("a %s of %s, which neither artifact takes", kind, api)
		default:
			other = true
		}
		docs = append(docs, d)
	}
	if isArgo && other {
		return nil, false, errors.New("it holds an Application or AppProject beside other objects")
	}
	return docs, isArgo, nil
}

// listsArgo reports whether m is a list, such as a v1 List, that holds an
// object of group argoproj.io, which Argo CD would apply from it.
func listsArgo(m map[string]any) bool {
	items, _ := m["items"].([]any)
	return slices.ContainsFunc(items, func(item any) bool {
		i, _ := item.(map[string]any)
		api, _ := i["apiVersion"].(string)
		return strings.HasPrefix(api, "argoproj.io/") || listsArgo(i)
	})
}

func kindOf(m map[string]any) string { k, _ := m["kind"].(string); return k }

func nameOf(m map[string]any) string {
	md, _ := m["metadata"].(map[string]any)
	n, _ := md["name"].(string)
	return n
}

func specOf(m map[string]any) map[string]any { s, _ := m["spec"].(map[string]any); return s }

// sourcesOf is an Application's source and sources, as maps that may be
// changed in place.
func sourcesOf(m map[string]any) []map[string]any {
	spec := specOf(m)
	var out []map[string]any
	if s, ok := spec["source"].(map[string]any); ok {
		out = append(out, s)
	}
	if ss, ok := spec["sources"].([]any); ok {
		for _, s := range ss {
			if sm, ok := s.(map[string]any); ok {
				out = append(out, sm)
			}
		}
	}
	return out
}

// sameSet reports whether v, a YAML list, holds exactly the strings of want,
// each once.
func sameSet(v any, want []any) bool {
	got, ok := v.([]any)
	if !ok || len(got) != len(want) {
		return false
	}
	var gs, ws []string
	for _, x := range got {
		s, ok := x.(string)
		if !ok {
			return false
		}
		gs = append(gs, s)
	}
	for _, x := range want {
		ws = append(ws, x.(string))
	}
	slices.Sort(gs)
	slices.Sort(ws)
	return slices.Equal(gs, ws) && len(slices.Compact(gs)) == len(gs)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
