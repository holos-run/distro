package main

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// # A site's own components
//
// A site directory may add a whole component to the module, a directory
// cue/components/<name>/ the module does not have, whose registry entry the
// module marks siteOnly (holos/registry.cue; cmd/render, A site directory).
// The committed render holds no file of it, and the site's render adds its
// files and its Application. Nothing of the distro's signed commit says what
// those files hold, so the signed site commit must: it commits the
// component's render, as the distro commits its own, and promote takes a file
// the distro's committed render lacks, and only such a file, where:
//
//   - the site commit's cue/ lists the component in site: components and
//     the cluster in site: clusters, each written on a line of its own at
//     the top level of a file of package holos, outside any block, as one
//     list of names:
//
//     site: clusters: ["marina"]
//     site: components: ["holos-api"]
//
//     and holds the directory cue/components/<name>/, with a CUE file in it;
//   - the distro commit's holos/registry.cue has the component's entry on a
//     line of its own, marked siteOnly, the only entry of that name:
//
//     {name: "holos-api", priority: "optional", siteOnly: true},
//
//     and the distro commit holds no holos/components/<name>/, and its
//     committed render of the cluster no file below components/<name>/ and no
//     application-<name>.yaml, so a site cannot take the name of one of the
//     module's components and replace it;
//   - in the components artifact, the files below components/<name>/ are
//     exactly the files of the site commit's committed render of it,
//     deploy/clusters/<cluster>/components/<name>/, at the same paths below
//     the cluster's directory, byte for byte: none more, none fewer. None is
//     an Application or AppProject;
//   - in the apps artifact, the component's Application is
//     application-<name>.yaml in the root Application's directory, and is
//     what the committed render would hold for it, moved to the components
//     artifact as every committed Application is (sameArgoDoc): the
//     committed Applications' own template, the one most of them share that
//     names no ignoreDifferences, with the component's name, its directory
//     and its sync wave in place of theirs. Its wave is the place the
//     registry keeps for it, a wave no committed Application of the cluster
//     holds: the site's components the cluster renders, in the order of the
//     registry, take the unused waves from 0 up, and every wave below the
//     committed render's last must then be held.
//
// A file the committed render holds is checked as before, with the
// substitution of example values; a site's component replaces none of them.
// A site that lists its components in another form, such as site: {...},
// adds nothing promote takes: the gate fails closed. A render with no site
// directory adds no file at all.

// siteRenderPrefix is where a site commit holds the render of its own
// components, by cluster: deploy/clusters/<cluster>/components/<name>/, laid
// out as the distro's holos/deploy/clusters/<cluster>/ is.
const siteRenderPrefix = "deploy/clusters/"

// packageHolos is the package clause of a file of package holos.
var packageHolos = regexp.MustCompile(`(?m)^package[ \t]+holos[ \t]*$`)

// siteListLine is a top-level site: clusters, site: components or site: owns
// list, on a line of its own, with the comments and multi-line strings blanked.
var siteListLine = regexp.MustCompile(`(?m)^site:[ \t]*(clusters|components|owns):[ \t]*\[([^\]\n]*)\][ \t]*$`)

// siteLabel and ownsLabel are the labels site and owns, in any place of a file.
var (
	siteLabel = regexp.MustCompile(`(?m)(^|[ \t{,])"?site"?[?!]?[ \t]*:`)
	ownsLabel = regexp.MustCompile(`\bowns"?[?!]?[ \t]*:`)
)

// siteNameItem is one name of such a list.
var siteNameItem = regexp.MustCompile(`^"([a-z0-9](?:[a-z0-9-]*[a-z0-9])?)"$`)

// siteComponent is a site's own component, as the signed commits give it.
type siteComponent struct {
	name string
	// order is the place of its entry in the distro commit's registry.cue,
	// which orders the sync waves (checkSiteNames).
	order int
	// files is the site commit's render of the component for the cluster,
	// by its path below the cluster's directory, components/<name>/....
	files map[string][]byte
}

// siteComponents is the site's own components the site's files, by their
// paths from its root at the site commit, declare for cluster: each name
// site: components lists, with its directory cue/components/<name>/ holding
// a CUE file, where site: clusters lists cluster, and with the files of its
// render the commit holds for cluster below siteRenderPrefix. It is empty
// where the site lists no such component or not the cluster, and an error
// where a list is not one of plain names, is inside a block, or names a
// component with no CUE file.
func siteComponents(files map[string][]byte, cluster string) (map[string]*siteComponent, error) {
	lists, err := siteLists(files)
	if err != nil {
		return nil, err
	}
	own := map[string]*siteComponent{}
	if !slices.Contains(lists["clusters"], cluster) {
		return own, nil
	}
	for _, c := range lists["components"] {
		dir := "cue/components/" + c + "/"
		var has, cue bool
		for p := range files {
			if strings.HasPrefix(p, dir) {
				has = true
				cue = cue || path.Ext(p) == ".cue"
			}
		}
		if !has {
			continue
		}
		if !cue {
			return nil, fmt.Errorf("site: components names %s, whose directory %s holds no CUE file", c, dir)
		}
		sc := &siteComponent{name: c, files: map[string][]byte{}}
		render := siteRenderPrefix + cluster + "/"
		for p, data := range files {
			if rel, ok := strings.CutPrefix(p, render); ok && strings.HasPrefix(rel, "components/"+c+"/") {
				sc.files[rel] = data
			}
		}
		own[c] = sc
	}
	return own, nil
}

// siteLists is the lists of names the site's files, by their paths from its
// root at the site commit, declare, by kind: clusters, components and owns.
// It is an error where a list is not one of plain names or is inside a block,
// or where a file that sets site has a label owns in another form. A form with
// no such label, such as a computed one, is not found, and lists nothing.
func siteLists(files map[string][]byte) (map[string][]string, error) {
	lists := map[string][]string{}
	for _, p := range sortedKeys(files) {
		// Only the files of package holos at the top of cue/ declare the
		// site's lists, as the site render reads them.
		if path.Dir(p) != "cue" || path.Ext(p) != ".cue" {
			continue
		}
		if strings.Contains(string(files[p]), `#"`) || strings.Contains(string(files[p]), `#'`) {
			return nil, fmt.Errorf("%s: holds a raw string, which promote does not parse; write the site's files without one", p)
		}
		if bytes.ContainsRune(files[p], '\r') {
			return nil, fmt.Errorf("%s: holds a carriage return, which promote does not parse; end its lines with a line feed alone", p)
		}
		_, code := cueStrings(string(files[p]))
		if !packageHolos.MatchString(code) {
			continue
		}
		owns := 0
		for _, idx := range siteListLine.FindAllStringSubmatchIndex(code, -1) {
			kind, items := code[idx[2]:idx[3]], code[idx[4]:idx[5]]
			if kind == "owns" {
				owns++
			}
			if depth(code[:idx[0]]) != 0 {
				return nil, fmt.Errorf("%s: site: %s is inside a block; write it at the top level of the file", p, kind)
			}
			for _, item := range strings.Split(items, ",") {
				item = strings.TrimSpace(item)
				if item == "" {
					continue
				}
				n := siteNameItem.FindStringSubmatch(item)
				if n == nil {
					return nil, fmt.Errorf("%s: site: %s holds an item that is not a name in quotes", p, kind)
				}
				lists[kind] = append(lists[kind], n[1])
			}
		}
		if siteLabel.MatchString(code) && len(ownsLabel.FindAllString(code, -1)) != owns {
			return nil, fmt.Errorf(`%s: holds an owns: that is not a line site: owns: ["<cluster>"]; write it as one`, p)
		}
	}
	return lists, nil
}

// depth is how many blocks, braces, brackets or parentheses, are open at the
// end of code, CUE with its comments and multi-line strings blanked. A
// one-line string is passed over.
func depth(code string) int {
	d := 0
	for i := 0; i < len(code); i++ {
		switch code[i] {
		case '"':
			for i++; i < len(code) && code[i] != '"' && code[i] != '\n'; i++ {
				if code[i] == '\\' {
					i++
				}
			}
		case '{', '[', '(':
			d++
		case '}', ']', ')':
			d--
		}
	}
	return d
}

// registryEntryLine is an entry of the registry on a line of its own, such
// as {name: "holos-api", priority: "optional", siteOnly: true}, in
// registry.cue with its comments blanked.
var registryEntryLine = regexp.MustCompile(`(?m)^[ \t]*\{[ \t]*name:[ \t]*"([a-z0-9-]+)"[ \t]*,([^\n{}]*)\}[ \t]*,?[ \t]*$`)

// siteOnlyTrue is siteOnly: true among an entry's other fields.
var siteOnlyTrue = regexp.MustCompile(`(^|[ \t,])siteOnly:[ \t]*true[ \t]*(,|$)`)

// siteOnlyEntries is the names of the registry's siteOnly entries, in the
// order of registry.cue, the distro's: each an entry on a line of its own
// (registryEntryLine) that sets siteOnly: true. An entry written another way
// is not one, and promote refuses a site's component of its name.
func siteOnlyEntries(registry []byte) []string {
	_, code := cueStrings(string(registry))
	var out []string
	for _, m := range registryEntryLine.FindAllStringSubmatch(code, -1) {
		if siteOnlyTrue.MatchString(strings.TrimSpace(m[2])) {
			out = append(out, m[1])
		}
	}
	return out
}

// checkSiteNames checks each of own, the site's own components, against the
// distro commit: its name is a siteOnly entry of registry, the commit's
// registry.cue, and the only entry that names it there; module, the files of
// the commit's holos/components/, holds no directory of it; and committed,
// the commit's render of the cluster, holds no file below components/<name>/
// and no application-<name>.yaml. It sets each component's order, its place
// among the siteOnly entries.
func checkSiteNames(own map[string]*siteComponent, registry []byte, module, committed map[string][]byte) error {
	siteOnly := siteOnlyEntries(registry)
	_, code := cueStrings(string(registry))
	for _, name := range sortedKeys(own) {
		i := slices.Index(siteOnly, name)
		if i < 0 {
			return fmt.Errorf("site: components names %s, which the distro's registry.cue does not mark siteOnly on an entry of its own line", name)
		}
		if n := len(regexp.MustCompile(`\bname:[ \t]*"`+regexp.QuoteMeta(name)+`"`).FindAllStringIndex(code, -1)); n != 1 {
			return fmt.Errorf("site: components names %s, which the distro's registry.cue names %d times", name, n)
		}
		for _, p := range sortedKeys(module) {
			if strings.HasPrefix(p, "components/"+name+"/") {
				return fmt.Errorf("site: components names %s, but the distro has holos/components/%s/ of its own", name, name)
			}
		}
		for _, p := range sortedKeys(committed) {
			if strings.HasPrefix(p, "components/"+name+"/") || path.Base(p) == "application-"+name+".yaml" {
				return fmt.Errorf("site: components names %s, but the distro's committed render holds %s", name, p)
			}
		}
		own[name].order = i
	}
	return nil
}

// siteComponentOf is the site's own component that file, a path of the
// components artifact, is in, or empty.
func (s *substitution) siteComponentOf(file string) string {
	if s == nil {
		return ""
	}
	parts := strings.SplitN(file, "/", 3)
	if len(parts) == 3 && parts[0] == "components" && parts[2] != "" && s.components[parts[1]] != nil {
		return parts[1]
	}
	return ""
}

// checkFile checks file, a file of the components artifact the committed
// render lacks, in c, the site's own component: it is the file at the same
// path of the site commit's render of c, byte for byte, and no Application or
// AppProject.
func (c *siteComponent) checkFile(file string, data []byte) error {
	want, ok := c.files[file]
	switch {
	case !ok:
		return fmt.Errorf("%s, a file of the site's component %s, is not in the site commit's %s render of it", file, c.name, siteRenderPrefix)
	case !bytes.Equal(data, want):
		return fmt.Errorf("%s, a file of the site's component %s, is not the site commit's render of it", file, c.name)
	}
	if _, isArgo, err := argoDocs(data); err != nil || isArgo {
		return fmt.Errorf("%s, a file of the site's component %s, is not YAML or holds an Application or AppProject", file, c.name)
	}
	return nil
}

// errNotSiteApp is a file of the apps artifact that is no site component's
// Application at all, which the caller reports as it reports any other.
var errNotSiteApp = errors.New("not a site component's Application")

// siteAppName is the site's own component whose Application file is, a file
// of the apps artifact: application-<name>.yaml in rootDir, the root
// Application's directory.
func (s *substitution) siteAppName(file, rootDir string) (string, error) {
	if s == nil || path.Dir(file) != rootDir {
		return "", errNotSiteApp
	}
	name, ok := strings.CutPrefix(path.Base(file), "application-")
	if name, ok = strings.CutSuffix(name, ".yaml"); !ok || s.components[name] == nil {
		return "", errNotSiteApp
	}
	return name, nil
}

// waveKey is the annotation holding an Application's sync wave.
const waveKey = "argocd.argoproj.io/sync-wave"

// checkSiteApps checks the Applications of the site's own components, found
// by their files in the apps artifact (siteAppName), each against the
// Application the committed render would hold for it: argo is the committed
// render's Applications and AppProjects by file, rootFile the root
// Application's, the rest as sameArgoDoc takes them. A component with a file
// in the components artifact, a directory of dirs, must have an Application.
func (s *substitution) checkSiteApps(found map[string]string, apps map[string][]byte, argo map[string][]any, rootFile string, t renderTarget, project string, dirs map[string]bool, p *problems) {
	rootDir := path.Dir(rootFile)
	// The site's components the cluster renders, in the registry's order.
	var rendered []*siteComponent
	for _, name := range sortedKeys(s.components) {
		if dirs["components/"+name] {
			rendered = append(rendered, s.components[name])
		}
	}
	slices.SortFunc(rendered, func(a, b *siteComponent) int { return a.order - b.order })
	for _, c := range rendered {
		if _, ok := found[c.name]; !ok {
			p.add("the site's component %s has files in the components artifact but no Application, %s/application-%s.yaml, in the apps artifact", c.name, rootDir, c.name)
		}
	}

	// The committed Applications' waves, and their template.
	held := map[int]bool{}
	last := -1
	counts := map[string]int{}
	templates := map[string]map[string]any{}
	var order []string
	for _, file := range sortedKeys(argo) {
		if path.Dir(file) != rootDir {
			continue
		}
		for _, d := range argo[file] {
			m, _ := d.(map[string]any)
			if kindOf(m) != "Application" {
				continue
			}
			md, _ := m["metadata"].(map[string]any)
			ann, _ := md["annotations"].(map[string]any)
			ws, _ := ann[waveKey].(string)
			w, err := strconv.Atoi(ws)
			if err != nil || w < 0 {
				continue
			}
			held[w] = true
			last = max(last, w)
			if file == rootFile || len(argo[file]) != 1 {
				continue
			}
			if _, ok := specOf(m)["ignoreDifferences"]; ok {
				continue
			}
			if _, ok := specOf(m)["source"].(map[string]any); !ok {
				continue
			}
			tmpl := withApp(m, "", "", "")
			key := fmt.Sprint(tmpl)
			if counts[key] == 0 {
				templates[key] = tmpl
				order = append(order, key)
			}
			counts[key]++
		}
	}
	var tmpl map[string]any
	best := 0
	for _, key := range order {
		if counts[key] > best {
			tmpl, best = templates[key], counts[key]
		}
	}
	if tmpl == nil && len(found) > 0 {
		p.add("the committed render has no Application to model the site's components' Applications on")
		return
	}

	// The site's components take the unused waves, in order.
	wave := 0
	for _, c := range rendered {
		for held[wave] {
			wave++
		}
		// A site component fills a hole the committed render leaves below
		// its last wave, so the signed distro commit decides that the
		// cluster takes it. A wave past the last would add a component the
		// distro does not render on the cluster.
		if wave >= last {
			p.add("the site's component %s has no unused sync wave below the committed render's last, %d: the distro does not render it on the cluster", c.name, last)
			return
		}
		file, ok := found[c.name]
		if !ok {
			wave++
			continue
		}
		docs, isArgo, err := argoDocs(apps[file])
		if err != nil || !isArgo || len(docs) != 1 {
			p.add("%s, the Application of the site's component %s, does not hold one Application alone", file, c.name)
		} else {
			want := withApp(tmpl, c.name, strconv.Itoa(wave), t.deployPrefix+"components/"+c.name)
			if err := sameArgoDoc(file, want, docs[0], t, project, dirs, s); err != nil {
				p.add("%s, the Application of the site's component %s at wave %d: %v", file, c.name, wave, err)
			} else {
				s.added++
			}
		}
		wave++
	}
	for w := wave; w < last; w++ {
		if !held[w] {
			p.add("no Application holds sync wave %d of the cluster, below the committed render's last, %d: a siteOnly component the cluster takes is not rendered", w, last)
			break
		}
	}
	for name, file := range found {
		if !dirs["components/"+name] {
			p.add("%s, the Application of the site's component %s, syncs components/%s, which is no directory of the components artifact", file, name, name)
		}
	}
}

// withApp is a deep copy of m, an Application, with its name, its sync wave
// and its source's path set to name, wave and dir.
func withApp(m map[string]any, name, wave, dir string) map[string]any {
	out, _ := deepCopy(m).(map[string]any)
	md, _ := out["metadata"].(map[string]any)
	if md == nil {
		md = map[string]any{}
		out["metadata"] = md
	}
	md["name"] = name
	ann, _ := md["annotations"].(map[string]any)
	if ann == nil {
		ann = map[string]any{}
		md["annotations"] = ann
	}
	ann[waveKey] = wave
	if src, ok := specOf(out)["source"].(map[string]any); ok {
		src["path"] = dir
	}
	return out
}

// deepCopy is a copy of v, decoded YAML, that shares no map or slice with it.
func deepCopy(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = deepCopy(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = deepCopy(e)
		}
		return out
	default:
		return v
	}
}
