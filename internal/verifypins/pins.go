package verifypins

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// component is one of the images checked: the #Pins field that pins it, the
// directory that vendors its release, the image, and the repository whose
// release workflow builds and attests it.
type component struct {
	pin       string // the field of #Pins, holos/pins/pins.cue
	component string // the directory in holos/components that vendors its release
	image     string
	repo      string
}

// components is every image checked. The image and the repository of each
// are here and not read from the CUE, so a change that edits a pin cannot
// also move where its attestation is looked for.
var components = []component{
	{
		pin:       "holosAuthenticator",
		component: "holos-authenticator",
		image:     "ghcr.io/holos-run/holos-authenticator",
		repo:      "holos-run/authenticator",
	},
	{
		pin:       "holosController",
		component: "holos-controller",
		image:     "ghcr.io/holos-run/holos-controller",
		repo:      "holos-run/controller",
	},
}

// releaseRef is the ref every release is dispatched from: both repositories'
// release workflows run on workflow_dispatch from main only.
const releaseRef = "refs/heads/main"

// signerWorkflow is the workflow that must have signed the attestation.
func (c component) signerWorkflow() string {
	return c.repo + "/.github/workflows/release.yaml"
}

func componentByPin(pin string) (component, bool) {
	for _, c := range components {
		if c.pin == pin {
			return c, true
		}
	}
	return component{}, false
}

func pinNames() string {
	var names []string
	for _, c := range components {
		names = append(names, c.pin)
	}
	return strings.Join(names, " and ")
}

const versionPattern = `[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?`

var (
	digestRE  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	versionRE = regexp.MustCompile(`^` + versionPattern + `$`)
	clusterRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
)

// checkVersion accepts a release version as the pins write it, with no v:
// the components add the v of the tag.
func checkVersion(v string) error {
	if !versionRE.MatchString(v) {
		return fmt.Errorf("version %q is not a release version without its v, such as 0.23.1", v)
	}
	return nil
}

// tagOf is the tag a release is published under, v<version>, which is how
// components/keycloak.cue and holos-authenticator.cue name the image.
func tagOf(version string) string {
	return "v" + version
}

// image is a version and a digest, as a pin holds them.
type image struct {
	Version string `json:"version"`
	Digest  string `json:"digest"`
}

// clusterPins is each cluster's pins of the components, keyed by cluster and
// then by pin.
type clusterPins map[string]map[string]image

func (p clusterPins) names() []string {
	names := make([]string, 0, len(p))
	for name := range p {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// parsePins reads the output of cue export ./pins -e pins --out json, every
// cluster's pins keyed by cluster. A cluster that lacks a pin, or whose pin
// is not a version and a digest, is an error: cue vet refuses both, so the
// tree is broken and nothing is checked.
func parsePins(data []byte) (clusterPins, error) {
	var clusters map[string]map[string]json.RawMessage
	if err := json.NewDecoder(bytes.NewReader(data)).Decode(&clusters); err != nil {
		return nil, fmt.Errorf("reading the pins: %w", err)
	}
	if len(clusters) == 0 {
		return nil, fmt.Errorf("the pins hold no cluster")
	}
	out := clusterPins{}
	for cluster, pins := range clusters {
		out[cluster] = map[string]image{}
		for _, comp := range components {
			raw, ok := pins[comp.pin]
			if !ok {
				return nil, fmt.Errorf("cluster %s has no %s pin", cluster, comp.pin)
			}
			var img image
			if err := json.Unmarshal(raw, &img); err != nil {
				return nil, fmt.Errorf("cluster %s: %s: %w", cluster, comp.pin, err)
			}
			if err := checkVersion(img.Version); err != nil {
				return nil, fmt.Errorf("cluster %s: %s: %w", cluster, comp.pin, err)
			}
			if !digestRE.MatchString(img.Digest) {
				return nil, fmt.Errorf("cluster %s: %s: digest %q is not sha256:<64 hex>", cluster, comp.pin, img.Digest)
			}
			out[cluster][comp.pin] = img
		}
	}
	return out, nil
}

// disjunctions reads cue def ./pins -e pins, where a value that is still a
// disjunction keeps its |, and returns the cluster and pin of every
// holosController or holosAuthenticator block that has one. cue export
// resolves a disjunction to its default, so the default is what the other
// checks see, while another evaluation, such as the render's with a value
// from outside the package, can pick the other arm. A pin is to be one value.
//
// cue def prints each cluster as a top-level field, "<cluster>: {", and each
// pin as a field of it, one tab in. The two pins' blocks are read from the
// line that opens one to the line that closes it.
func disjunctions(def []byte) []string {
	var found []string
	cluster, pin := "", ""
	open := regexp.MustCompile(`^([A-Za-z0-9_"-]+):\s*\{\s*$`)
	for _, line := range strings.Split(string(def), "\n") {
		if m := open.FindStringSubmatch(line); m != nil {
			cluster, pin = strings.Trim(m[1], `"`), ""
			continue
		}
		if pin == "" {
			for _, c := range components {
				if after, ok := strings.CutPrefix(line, "\t"+c.pin+":"); ok {
					if strings.Contains(after, "|") {
						found = append(found, cluster+"."+c.pin)
					}
					if strings.HasSuffix(strings.TrimSpace(after), "{") {
						pin = c.pin
					}
				}
			}
			continue
		}
		if strings.Contains(line, "|") {
			found = append(found, cluster+"."+pin)
		}
		if line == "\t}" {
			pin = ""
		}
	}
	return slices.Compact(found)
}

// subject is one distinct image, version and digest, the clusters that pin
// it, and the clusters whose render names it.
type subject struct {
	component
	version  string
	digest   string
	pinned   []string
	rendered []string
}

func (s subject) key() string { return s.pin + " " + s.version + " " + s.digest }

func (s subject) String() string {
	var where []string
	if len(s.pinned) > 0 {
		where = append(where, "pinned: "+strings.Join(s.pinned, ", "))
	}
	if len(s.rendered) > 0 {
		where = append(where, "rendered: "+strings.Join(s.rendered, ", "))
	}
	return fmt.Sprintf("%s %s %s (%s)", s.pin, s.version, s.digest, strings.Join(where, "; "))
}

func (s subject) failLine(problems []string) string {
	return fmt.Sprintf("%s: FAIL: %s", s, strings.Join(problems, "; "))
}

// subjects collects the distinct images of the pins and of the rendered
// references.
type subjects map[string]*subject

func (ss subjects) add(comp component, version, digest, cluster string, rendered bool) {
	s := &subject{component: comp, version: version, digest: digest}
	if have, ok := ss[s.key()]; ok {
		s = have
	} else {
		ss[s.key()] = s
	}
	list := &s.pinned
	if rendered {
		list = &s.rendered
	}
	if !slices.Contains(*list, cluster) {
		*list = append(*list, cluster)
		slices.Sort(*list)
	}
}

// sorted is every subject, by pin, version and digest.
func (ss subjects) sorted() []subject {
	out := make([]subject, 0, len(ss))
	for _, s := range ss {
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b subject) int { return strings.Compare(a.key(), b.key()) })
	return out
}
