package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

// component is one of the images whose pins are checked: the #Pins field that
// pins it, the image, and the repository whose release workflow builds and
// attests it.
type component struct {
	pin       string // the field of #Pins, holos/pins/pins.cue
	component string // the directory in holos/components that vendors its release
	image     string
	repo      string
}

// components is every pin checked. The image and the repository of each are
// here and not read from the CUE, so a change that edits a pin cannot also
// move where its attestation is looked for.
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

var (
	digestRE  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	versionRE = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?$`)
)

func checkVersion(v string) error {
	if !versionRE.MatchString(v) {
		return fmt.Errorf("version %q is not a release version, such as 0.23.1", v)
	}
	return nil
}

// tagOf is the tag a release is published under: v<version>, which is how
// components/holos-controller.cue and holos-authenticator.cue name the image.
func tagOf(version string) string {
	if strings.HasPrefix(version, "v") {
		return version
	}
	return "v" + version
}

// subject is one distinct pin, a component at a version and digest, and the
// clusters that pin it.
type subject struct {
	component
	version  string
	digest   string
	clusters []string
}

func (s subject) String() string {
	return fmt.Sprintf("%s %s %s (%s)", s.pin, s.version, s.digest, strings.Join(s.clusters, ", "))
}

func (s subject) failLine(problems []string) string {
	return fmt.Sprintf("%s: FAIL: %s", s, strings.Join(problems, "; "))
}

// parsePins reads the output of cue export ./pins -e pins --out json, every
// cluster's pins keyed by cluster, into the distinct pins of each component,
// sorted by pin, version and digest. A cluster that lacks a pin, or whose pin
// is not a version and a digest, is an error: cue vet refuses both, so the
// tree is broken and nothing is checked.
func parsePins(data []byte) ([]subject, error) {
	var clusters map[string]map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&clusters); err != nil {
		return nil, fmt.Errorf("reading the pins: %w", err)
	}
	if len(clusters) == 0 {
		return nil, fmt.Errorf("the pins hold no cluster")
	}
	names := make([]string, 0, len(clusters))
	for name := range clusters {
		names = append(names, name)
	}
	slices.Sort(names)

	byKey := map[string]*subject{}
	var out []*subject
	for _, cluster := range names {
		for _, comp := range components {
			raw, ok := clusters[cluster][comp.pin]
			if !ok {
				return nil, fmt.Errorf("cluster %s has no %s pin", cluster, comp.pin)
			}
			var img struct {
				Version string `json:"version"`
				Digest  string `json:"digest"`
			}
			if err := json.Unmarshal(raw, &img); err != nil {
				return nil, fmt.Errorf("cluster %s: %s: %w", cluster, comp.pin, err)
			}
			if err := checkVersion(img.Version); err != nil {
				return nil, fmt.Errorf("cluster %s: %s: %w", cluster, comp.pin, err)
			}
			if !digestRE.MatchString(img.Digest) {
				return nil, fmt.Errorf("cluster %s: %s: digest %q is not sha256:<64 hex>", cluster, comp.pin, img.Digest)
			}
			key := comp.pin + " " + img.Version + " " + img.Digest
			s, ok := byKey[key]
			if !ok {
				s = &subject{component: comp, version: img.Version, digest: img.Digest}
				byKey[key] = s
				out = append(out, s)
			}
			s.clusters = append(s.clusters, cluster)
		}
	}
	slices.SortFunc(out, func(a, b *subject) int {
		return strings.Compare(a.pin+" "+a.version+" "+a.digest, b.pin+" "+b.version+" "+b.digest)
	})
	subjects := make([]subject, len(out))
	for i, s := range out {
		subjects[i] = *s
	}
	return subjects, nil
}

// rewritePin sets the version and digest of pin in a cluster's file. The
// pin's block is the one #Image of that name, which has no nested braces:
//
//	holosController: {
//		version: "0.23.1"
//		digest:  "sha256:..."
//	}
//
// Its version and digest must each appear exactly once, or the file is left
// alone and the error says so.
func rewritePin(src []byte, pin, version, digest string) ([]byte, error) {
	block := regexp.MustCompile(`\b` + regexp.QuoteMeta(pin) + `:\s*\{[^{}]*\}`)
	locs := block.FindAllIndex(src, -1)
	if len(locs) != 1 {
		return nil, fmt.Errorf("found %d %s blocks, want 1", len(locs), pin)
	}
	start, end := locs[0][0], locs[0][1]
	b := src[start:end]
	for _, f := range []struct{ name, value string }{{"version", version}, {"digest", digest}} {
		field := regexp.MustCompile(`(\b` + f.name + `:\s*)"[^"]*"`)
		if n := len(field.FindAllIndex(b, -1)); n != 1 {
			return nil, fmt.Errorf("found %d %s fields in the %s block, want 1", n, f.name, pin)
		}
		b = field.ReplaceAll(b, []byte(`${1}`+strings.ReplaceAll(fmt.Sprintf("%q", f.value), "$", "$$")))
	}
	out := slices.Concat(src[:start], b, src[end:])
	return out, nil
}

func rewritePinFile(file, pin, version, digest string) error {
	src, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	out, err := rewritePin(src, pin, version, digest)
	if err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	info, err := os.Stat(file)
	if err != nil {
		return err
	}
	return os.WriteFile(file, out, info.Mode().Perm())
}
