package verifypins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	ctrl0231 = "sha256:ab868ca6a07c16c402766ebb5bf647a56acb5e258f3d64762db3b605c9602ebd"
	ctrl0230 = "sha256:8d1bc9bad0fa253e7b93ab836dbe7ea937019c0e4b0c631a0014ae7c55ec1d0b"
	auth0220 = "sha256:9501a38c3a1ade0d0824cdc0c52f18123038cac67e0e11a394d9f3262ee07d06"
	unknown  = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	ctrlImage = "ghcr.io/holos-run/holos-controller"
	authImage = "ghcr.io/holos-run/holos-authenticator"
	ctrlOK    = "ok: ghcr.io/holos-run/holos-controller:v%s, attested by holos-run/controller/.github/workflows/release.yaml@refs/heads/main"
	authOK    = "ok: ghcr.io/holos-run/holos-authenticator:v%s, attested by holos-run/authenticator/.github/workflows/release.yaml@refs/heads/main"
)

// fake is the world the tests run in. Its cue reads the pins package of a
// holos directory the test writes, the way cue would for these files: export
// takes a disjunction's default, def keeps it. Its registry has tags, and
// its gh finds the attestations in attested, keyed by the oci:// reference,
// each the repository whose release attests it. It records every command.
type fake struct {
	tags     map[string]string // image:tag -> digest
	attested map[string]string // oci://image@digest -> repository
	cueErr   error
	ran      [][]string
}

var (
	fakeClusterRE = regexp.MustCompile(`pins: ([a-z0-9-]+): \{`)
	fakeBlockRE   = regexp.MustCompile(`(holosController|holosAuthenticator): \{[^}]*version: "([^"]*)"[^}]*digest: +\*?"([^"]*)"[^}]*\}`)
)

func (f *fake) output(_ context.Context, dir, name string, args ...string) ([]byte, error) {
	f.ran = append(f.ran, append([]string{name}, args...))
	switch name {
	case "cue":
		if f.cueErr != nil {
			return nil, f.cueErr
		}
		files, _ := filepath.Glob(filepath.Join(dir, "pins", "*.cue"))
		slices.Sort(files)
		export := map[string]map[string]image{}
		var def strings.Builder
		for _, file := range files {
			src, err := os.ReadFile(file)
			if err != nil {
				return nil, err
			}
			m := fakeClusterRE.FindSubmatch(src)
			if m == nil {
				continue
			}
			cluster := string(m[1])
			export[cluster] = map[string]image{}
			for _, b := range fakeBlockRE.FindAllSubmatch(src, -1) {
				export[cluster][string(b[1])] = image{Version: string(b[2]), Digest: string(b[3])}
			}
			def.WriteString(fakeClusterRE.ReplaceAllString(string(src[bytes.Index(src, m[0]):]), "$1: {"))
		}
		if args[0] == "def" {
			return []byte(def.String()), nil
		}
		return json.Marshal(export)
	case "gh":
		ref, repo := args[2], args[slices.Index(args, "--repo")+1]
		// gh reads the bundles verify-pins fetched, and calls no API.
		i := slices.Index(args, "--bundle")
		if i < 0 {
			return nil, errors.New("gh: no --bundle")
		}
		if b, err := os.ReadFile(args[i+1]); err != nil || string(b) != "{\"repo\":\""+repo+"\"}\n" {
			return nil, fmt.Errorf("gh: --bundle %s holds %q, %v", args[i+1], b, err)
		}
		// gh checks every flag; the fake trusts that the release workflow,
		// main and a hosted runner go with the repository.
		if want := repo + "/.github/workflows/release.yaml"; args[slices.Index(args, "--signer-workflow")+1] != want {
			return nil, fmt.Errorf("gh: unexpected signer workflow")
		}
		got, ok := f.attested[ref]
		if !ok {
			return nil, errors.New("gh: exit status 1: Error: no attestations found")
		}
		if got != repo {
			return nil, errors.New("gh: exit status 1: Error: verifying with issuer \"sigstore.dev\"")
		}
		digest := strings.TrimPrefix(ref[strings.Index(ref, "@")+1:], "sha256:")
		return []byte(`[{"verificationResult":{"statement":{"subject":[{"name":"x","digest":{"sha256":"` + digest + `"}}]}}}]`), nil
	}
	return nil, fmt.Errorf("unexpected command %s", name)
}

// bundles stands for GitHub's API: it answers for any repository, and gh
// decides what verifies.
func (f *fake) bundles(_ context.Context, repo, digest string) ([]byte, error) {
	return []byte(`{"repo":"` + repo + `"}` + "\n"), nil
}

func (f *fake) resolve(_ context.Context, image, tag string) (string, error) {
	d, ok := f.tags[image+":"+tag]
	if !ok {
		return "", fmt.Errorf("no tag %s", tag)
	}
	return d, nil
}

func newFake() *fake {
	return &fake{
		tags: map[string]string{
			ctrlImage + ":v0.23.1": ctrl0231,
			ctrlImage + ":v0.23.0": ctrl0230,
			authImage + ":v0.22.0": auth0220,
		},
		attested: map[string]string{
			"oci://" + ctrlImage + "@" + ctrl0231: "holos-run/controller",
			"oci://" + ctrlImage + "@" + ctrl0230: "holos-run/controller",
			"oci://" + authImage + "@" + auth0220: "holos-run/authenticator",
			// An image some other repository's workflow attested.
			"oci://" + ctrlImage + "@" + unknown: "holos-run/someone-else",
		},
	}
}

// cluster is one cluster in a test's holos directory: the text of its two
// pins' digest fields, as the file writes them, and the image references
// its render has.
type cluster struct {
	authVersion, authDigest string
	ctrlVersion, ctrlDigest string
	rendered                []string // nil renders the pins
}

func clusterFile(name string, c cluster) string {
	return fmt.Sprintf(`package pins

// %s's versions.
pins: %s: {
	hello: {
		version: "v1.11.0"
		digest:  "sha256:200689790a0a0ea48ca45992e0450bc26ccab5307375b41c84dfc4f2475937ab"
	}

	holosAuthenticator: {
		version: %q
		digest:  %s
	}

	holosController: {
		version: %q
		digest:  %s
	}
}
`, name, name, c.authVersion, quoteDigest(c.authDigest), c.ctrlVersion, quoteDigest(c.ctrlDigest))
}

// quoteDigest quotes a digest, unless it is already CUE, such as a
// disjunction.
func quoteDigest(d string) string {
	if strings.HasPrefix(d, "sha256:") {
		return fmt.Sprintf("%q", d)
	}
	return d
}

// writeHolos writes a holos directory with a pins file and a rendered tree
// per cluster.
func writeHolos(t *testing.T, clusters map[string]cluster) string {
	t.Helper()
	dir := t.TempDir()
	for name, c := range clusters {
		write(t, filepath.Join(dir, "pins", name+".cue"), clusterFile(name, c))
		refs := c.rendered
		if refs == nil {
			refs = []string{
				authImage + ":v" + c.authVersion + "@" + c.authDigest,
				ctrlImage + ":v" + c.ctrlVersion + "@" + c.ctrlDigest,
			}
		}
		for i, ref := range refs {
			write(t, filepath.Join(dir, "deploy", "clusters", name, "components", fmt.Sprintf("c%d", i), "deployment.yaml"),
				"spec:\n  template:\n    spec:\n      containers:\n        - name: manager\n          image: "+ref+"\n")
		}
	}
	return dir
}

func write(t *testing.T, file, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRun(t *testing.T) {
	current := cluster{authVersion: "0.22.0", authDigest: auth0220, ctrlVersion: "0.23.1", ctrlDigest: ctrl0231}
	with := func(c cluster, edit func(*cluster)) cluster { edit(&c); return c }
	authLine := "holosAuthenticator 0.22.0 " + auth0220
	for _, tc := range []struct {
		name     string
		clusters map[string]cluster
		failed   int // 0 for a passing run
		want     []string
	}{
		{
			name:     "current",
			clusters: map[string]cluster{"marina": current, "treasury": current},
			want: []string{
				authLine + " (pinned: marina, treasury; rendered: marina, treasury): " + fmt.Sprintf(authOK, "0.22.0"),
				"holosController 0.23.1 " + ctrl0231 + " (pinned: marina, treasury; rendered: marina, treasury): " + fmt.Sprintf(ctrlOK, "0.23.1"),
				"2 images checked, from 2 clusters' pins and 4 rendered references; 0 failed",
			},
		},
		{
			name: "one cluster on v0.23.0",
			clusters: map[string]cluster{
				"marina":   current,
				"tidepool": with(current, func(c *cluster) { c.ctrlVersion, c.ctrlDigest = "0.23.0", ctrl0230 }),
			},
			want: []string{
				authLine + " (pinned: marina, tidepool; rendered: marina, tidepool): " + fmt.Sprintf(authOK, "0.22.0"),
				"holosController 0.23.0 " + ctrl0230 + " (pinned: tidepool; rendered: tidepool): " + fmt.Sprintf(ctrlOK, "0.23.0"),
				"holosController 0.23.1 " + ctrl0231 + " (pinned: marina; rendered: marina): " + fmt.Sprintf(ctrlOK, "0.23.1"),
				"3 images checked, from 2 clusters' pins and 4 rendered references; 0 failed",
			},
		},
		{
			// The authenticator's digest in the controller's pin: the
			// controller's tag is another digest, and the authenticator's
			// release attests it, not the controller's.
			name:     "other component's digest",
			clusters: map[string]cluster{"marina": with(current, func(c *cluster) { c.ctrlDigest = auth0220 })},
			failed:   1,
			want: []string{
				authLine + " (pinned: marina; rendered: marina): " + fmt.Sprintf(authOK, "0.22.0"),
				"holosController 0.23.1 " + auth0220 + " (pinned: marina; rendered: marina): FAIL: ghcr.io/holos-run/holos-controller:v0.23.1 is " + ctrl0231 + ", not this digest; pin the version's digest; no attestation of ghcr.io/holos-run/holos-controller@" + auth0220 + " by holos-run/controller/.github/workflows/release.yaml@refs/heads/main on a GitHub-hosted runner: gh: exit status 1: Error: no attestations found",
				"2 images checked, from 1 clusters' pins and 2 rendered references; 1 failed",
			},
		},
		{
			name:     "attested by another repository",
			clusters: map[string]cluster{"marina": with(current, func(c *cluster) { c.ctrlDigest = unknown })},
			failed:   1,
			want: []string{
				authLine + " (pinned: marina; rendered: marina): " + fmt.Sprintf(authOK, "0.22.0"),
				"holosController 0.23.1 " + unknown + " (pinned: marina; rendered: marina): FAIL: ghcr.io/holos-run/holos-controller:v0.23.1 is " + ctrl0231 + ", not this digest; pin the version's digest; no attestation of ghcr.io/holos-run/holos-controller@" + unknown + " by holos-run/controller/.github/workflows/release.yaml@refs/heads/main on a GitHub-hosted runner: gh: exit status 1: Error: verifying with issuer \"sigstore.dev\"",
				"2 images checked, from 1 clusters' pins and 2 rendered references; 1 failed",
			},
		},
		{
			// An attested digest under the wrong version.
			name:     "version and digest disagree",
			clusters: map[string]cluster{"marina": with(current, func(c *cluster) { c.ctrlDigest = ctrl0230 })},
			failed:   1,
			want: []string{
				authLine + " (pinned: marina; rendered: marina): " + fmt.Sprintf(authOK, "0.22.0"),
				"holosController 0.23.1 " + ctrl0230 + " (pinned: marina; rendered: marina): FAIL: ghcr.io/holos-run/holos-controller:v0.23.1 is " + ctrl0231 + ", not this digest; pin the version's digest",
				"2 images checked, from 1 clusters' pins and 2 rendered references; 1 failed",
			},
		},
		{
			name:     "version with no tag",
			clusters: map[string]cluster{"marina": with(current, func(c *cluster) { c.ctrlVersion = "0.99.0" })},
			failed:   1,
			want: []string{
				authLine + " (pinned: marina; rendered: marina): " + fmt.Sprintf(authOK, "0.22.0"),
				"holosController 0.99.0 " + ctrl0231 + " (pinned: marina; rendered: marina): FAIL: could not resolve ghcr.io/holos-run/holos-controller:v0.99.0: no tag v0.99.0",
				"2 images checked, from 1 clusters' pins and 2 rendered references; 1 failed",
			},
		},
		{
			// The pin's default is attested, so cue export passes, while
			// something outside the pins package picks the other arm and the
			// render runs it: the disjunction fails, the render differs from
			// the pin, and its digest is checked and fails on its own.
			name: "disjunction and an override",
			clusters: map[string]cluster{"marina": with(current, func(c *cluster) {
				c.ctrlDigest = `*"` + ctrl0231 + `" | "` + unknown + `"`
				c.rendered = []string{authImage + ":v0.22.0@" + auth0220, ctrlImage + ":v0.23.1@" + unknown}
			})},
			failed: 3,
			want: []string{
				"FAIL: pins.marina.holosController is a disjunction in cue def ./pins -e pins; pin one version and one digest",
				"FAIL: $H/deploy/clusters/marina/components/c1/deployment.yaml:6: renders ghcr.io/holos-run/holos-controller:v0.23.1@" + unknown + ", but marina's holosController pin is 0.23.1 " + ctrl0231 + "; render from the pin (holos/README.md, Render), and override it nowhere",
				authLine + " (pinned: marina; rendered: marina): " + fmt.Sprintf(authOK, "0.22.0"),
				"holosController 0.23.1 " + unknown + " (rendered: marina): FAIL: ghcr.io/holos-run/holos-controller:v0.23.1 is " + ctrl0231 + ", not this digest; pin the version's digest; no attestation of ghcr.io/holos-run/holos-controller@" + unknown + " by holos-run/controller/.github/workflows/release.yaml@refs/heads/main on a GitHub-hosted runner: gh: exit status 1: Error: verifying with issuer \"sigstore.dev\"",
				"holosController 0.23.1 " + ctrl0231 + " (pinned: marina): " + fmt.Sprintf(ctrlOK, "0.23.1"),
				"3 images checked, from 1 clusters' pins and 2 rendered references; 3 failed",
			},
		},
		{
			// A component that names the image by tag alone, or by digest
			// alone, or by another image whose name starts the same.
			name: "references not in the pinned form",
			clusters: map[string]cluster{"marina": with(current, func(c *cluster) {
				c.rendered = []string{
					authImage + ":v0.22.0@" + auth0220,
					ctrlImage + ":v0.23.1@" + ctrl0231,
					ctrlImage + ":v0.23.1",
					ctrlImage + "@" + ctrl0231,
					ctrlImage + "-debug:v0.23.1@" + ctrl0231,
				}
			})},
			failed: 3,
			want: []string{
				"FAIL: $H/deploy/clusters/marina/components/c2/deployment.yaml:6: ghcr.io/holos-run/holos-controller:v0.23.1 is not <image>:v<version>@sha256:<digest>; render the image from its pin",
				"FAIL: $H/deploy/clusters/marina/components/c3/deployment.yaml:6: ghcr.io/holos-run/holos-controller@" + ctrl0231 + " is not <image>:v<version>@sha256:<digest>; render the image from its pin",
				"FAIL: $H/deploy/clusters/marina/components/c4/deployment.yaml:6: ghcr.io/holos-run/holos-controller-debug:v0.23.1@" + ctrl0231 + " is not <image>:v<version>@sha256:<digest>; render the image from its pin",
				authLine + " (pinned: marina; rendered: marina): " + fmt.Sprintf(authOK, "0.22.0"),
				"holosController 0.23.1 " + ctrl0231 + " (pinned: marina; rendered: marina): " + fmt.Sprintf(ctrlOK, "0.23.1"),
				"2 images checked, from 1 clusters' pins and 2 rendered references; 3 failed",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeHolos(t, tc.clusters)
			f := newFake()
			var stdout, stderr bytes.Buffer
			err := run(context.Background(), []string{"-holos", dir}, &stdout, &stderr, f, f, f)
			if tc.failed == 0 && err != nil {
				t.Fatalf("run: %v\n%s", err, stdout.String())
			}
			if tc.failed > 0 {
				var fe failedError
				if !errors.As(err, &fe) || int(fe) != tc.failed {
					t.Fatalf("run: got %v, want %d failed\n%s", err, tc.failed, stdout.String())
				}
			}
			got := strings.Split(strings.TrimSpace(strings.ReplaceAll(stdout.String(), dir, "$H")), "\n")
			if !slices.Equal(got, tc.want) {
				t.Errorf("output:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
			if !slices.Equal(f.ran[0], append([]string{"cue"}, cueExportArgs...)) || !slices.Equal(f.ran[1], append([]string{"cue"}, cueDefArgs...)) {
				t.Errorf("first commands: %v", f.ran[:2])
			}
		})
	}
}

func TestNoRenderedTree(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "pins", "marina.cue"), clusterFile("marina", cluster{"0.22.0", auth0220, "0.23.1", ctrl0231, nil}))
	f := newFake()
	err := run(context.Background(), []string{"-holos", dir}, new(bytes.Buffer), new(bytes.Buffer), f, f, f)
	if err == nil || !strings.Contains(err.Error(), "the rendered tree") {
		t.Errorf("got %v", err)
	}
}

func TestGhVerifyArgs(t *testing.T) {
	c, _ := componentByPin("holosController")
	got := ghVerifyArgs(subject{component: c, version: "0.23.0", digest: ctrl0230}, "/tmp/b.jsonl")
	want := []string{
		"attestation", "verify", "oci://ghcr.io/holos-run/holos-controller@" + ctrl0230,
		"--bundle", "/tmp/b.jsonl",
		"--repo", "holos-run/controller",
		"--signer-workflow", "holos-run/controller/.github/workflows/release.yaml",
		"--source-ref", "refs/heads/main",
		"--deny-self-hosted-runners",
		"--format", "json",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestCheckVerified(t *testing.T) {
	ok := `[{"verificationResult":{"statement":{"subject":[{"digest":{"sha256":"` + strings.TrimPrefix(ctrl0231, "sha256:") + `"}}]}}}]`
	if err := checkVerified([]byte(ok), ctrl0231); err != nil {
		t.Errorf("matching subject: %v", err)
	}
	for name, out := range map[string]string{
		"empty":         `[]`,
		"other subject": ok,
		"not json":      `verified`,
	} {
		if err := checkVerified([]byte(out), ctrl0230); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestParsePinsErrors(t *testing.T) {
	pin := func(av, ad, cv, cd string) string {
		return fmt.Sprintf(`{"marina": {"holosAuthenticator": {"version": %q, "digest": %q}, "holosController": {"version": %q, "digest": %q}}}`, av, ad, cv, cd)
	}
	for name, tc := range map[string]struct{ pins, want string }{
		"no cluster": {`{}`, "no cluster"},
		"missing pin": {`{"marina": {"holosAuthenticator": {"version": "0.22.0", "digest": "` + auth0220 + `"}}}`,
			"cluster marina has no holosController pin"},
		"bad digest": {pin("0.22.0", "sha256:abc", "0.23.1", ctrl0231),
			`cluster marina: holosAuthenticator: digest "sha256:abc" is not sha256:<64 hex>`},
		"bad version": {pin("0.22.0", auth0220, "main", ctrl0231),
			`cluster marina: holosController: version "main" is not a release version`},
		"version with v": {pin("0.22.0", auth0220, "v0.23.1", ctrl0231),
			`cluster marina: holosController: version "v0.23.1" is not a release version without its v`},
	} {
		_, err := parsePins([]byte(tc.pins))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", name, err, tc.want)
		}
	}
}

func TestDisjunctions(t *testing.T) {
	// As cue def ./pins -e pins prints the pins.
	def := `
{
	[string]: PINS.#x
}
marina: {
	hello: {
		version: *"v1.11.0" | "v1.12.0"
	}
	holosAuthenticator: {
		version: "0.22.0"
		digest:  "` + auth0220 + `"
	}
	holosController: {
		version: "0.23.1"
		digest:  *"` + ctrl0231 + `" | "` + unknown + `"
	}
}
treasury: {
	holosAuthenticator: *{
		version: "0.22.0"
	} | {
		version: "0.21.0"
	}
	holosController: {
		version: "0.23.1"
		digest:  "` + ctrl0231 + `"
	}
}
"tide-pool": {
	holosController: *_a | _b
}
`
	got := disjunctions([]byte(def))
	want := []string{"marina.holosController", "treasury.holosAuthenticator", "tide-pool.holosController"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestCueFailure(t *testing.T) {
	f := newFake()
	f.cueErr = errors.New("cue: exit status 1: pinned.\"marina.holosController.digest\": conflicting values")
	err := run(context.Background(), nil, new(bytes.Buffer), new(bytes.Buffer), f, f, f)
	if err == nil || !strings.Contains(err.Error(), "evaluating holos/pins") {
		t.Errorf("got %v", err)
	}
}

func TestRewritePin(t *testing.T) {
	src := clusterFile("marina", cluster{"0.22.0", auth0220, "0.23.1", ctrl0231, nil})
	got, err := rewritePin([]byte(src), "holosController", "0.23.0", ctrl0230)
	if err != nil {
		t.Fatal(err)
	}
	want := clusterFile("marina", cluster{"0.22.0", auth0220, "0.23.0", ctrl0230, nil})
	if string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	if _, err := rewritePin([]byte(src), "holosRelay", "0.1.0", ctrl0230); err == nil {
		t.Error("a pin the file lacks: no error")
	}
	twice := src + "\npins: other: holosController: {\n\tversion: \"0.1.0\"\n\tdigest: \"" + ctrl0230 + "\"\n}\n"
	if _, err := rewritePin([]byte(twice), "holosController", "0.23.0", ctrl0230); err == nil {
		t.Error("two blocks: no error")
	}
	disjunct := clusterFile("marina", cluster{"0.22.0", auth0220, "0.23.1", `*"` + ctrl0231 + `" | "` + unknown + `"`, nil})
	if _, err := rewritePin([]byte(disjunct), "holosController", "0.23.0", ctrl0230); err == nil {
		t.Error("a disjunction: no error")
	}
}

func TestBump(t *testing.T) {
	current := cluster{"0.22.0", auth0220, "0.23.1", ctrl0231, nil}
	dir := writeHolos(t, map[string]cluster{"marina": current, "treasury": current})
	marina, treasury := filepath.Join(dir, "pins", "marina.cue"), filepath.Join(dir, "pins", "treasury.cue")
	f := newFake()
	var stdout bytes.Buffer
	err := run(context.Background(), []string{"-holos", dir, "bump", "holosController", "0.23.0", "marina"}, &stdout, new(bytes.Buffer), f, f, f)
	if err != nil {
		t.Fatalf("bump: %v\n%s", err, stdout.String())
	}
	got, _ := os.ReadFile(marina)
	if string(got) != clusterFile("marina", cluster{"0.22.0", auth0220, "0.23.0", ctrl0230, nil}) {
		t.Errorf("marina not bumped:\n%s", got)
	}
	if got, _ := os.ReadFile(treasury); string(got) != clusterFile("treasury", current) {
		t.Errorf("treasury moved:\n%s", got)
	}
	// The check after the bump reads the rewritten file, and not the render,
	// which is not yet done.
	out := stdout.String()
	for _, want := range []string{
		"next: vendor the 0.23.0 release",
		"holosController 0.23.0 " + ctrl0230 + " (pinned: marina): ok",
		"holosController 0.23.1 " + ctrl0231 + " (pinned: treasury): ok",
		"3 images checked, from 2 clusters' pins; 0 failed; the rendered tree was not scanned",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	// The render still has 0.23.1 for marina, which the next full check
	// reports.
	if err := run(context.Background(), []string{"-holos", dir}, new(bytes.Buffer), new(bytes.Buffer), f, f, f); err == nil {
		t.Error("full check before the render: no error")
	}

	// A version whose digest is not attested by the controller's release
	// leaves the files alone.
	f.attested["oci://"+ctrlImage+"@"+ctrl0231] = "holos-run/someone-else"
	err = run(context.Background(), []string{"-holos", dir, "bump", "holosController", "0.23.1", "marina"}, new(bytes.Buffer), new(bytes.Buffer), f, f, f)
	if err == nil || !strings.Contains(err.Error(), "refusing to pin holosController 0.23.1") {
		t.Errorf("unattested bump: got %v", err)
	}
	if after, _ := os.ReadFile(marina); !bytes.Equal(after, got) {
		t.Error("a refused bump changed the file")
	}

	// A cluster that is not in the pins, named with one that is, writes
	// nothing.
	f.attested["oci://"+ctrlImage+"@"+ctrl0231] = "holos-run/controller"
	before, _ := os.ReadFile(treasury)
	for _, args := range [][]string{
		{"bump", "holosController", "0.23.1", "treasury", "../marina"},
		{"bump", "holosController", "0.23.1", "treasury", "nowhere"},
		{"bump", "holosRelay", "0.1.0", "treasury"},
		{"bump", "holosController", "main", "treasury"},
		{"bump", "holosController", "v0.23.1", "treasury"},
		{"bump", "holosController", "0.23.1"},
	} {
		if err := run(context.Background(), append([]string{"-holos", dir}, args...), new(bytes.Buffer), new(bytes.Buffer), f, f, f); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
	if after, _ := os.ReadFile(treasury); !bytes.Equal(after, before) {
		t.Error("a refused bump changed treasury")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "pins", ".*")); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestParseBearer(t *testing.T) {
	got, ok := parseBearer(`Bearer realm="https://ghcr.io/token",service="ghcr.io",scope="repository:holos-run/holos-controller:pull"`)
	if !ok || got["realm"] != "https://ghcr.io/token" || got["service"] != "ghcr.io" || got["scope"] != "repository:holos-run/holos-controller:pull" {
		t.Errorf("got %v %v", got, ok)
	}
	if _, ok := parseBearer(`Basic realm="x"`); ok {
		t.Error("Basic: ok")
	}
}

// TestRegistry runs the resolver against a local server that behaves as
// ghcr.io does for a public image: 401 with a challenge, an anonymous token,
// then the digest.
func TestRegistry(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			if r.URL.Query().Get("scope") != "repository:holos-run/holos-controller:pull" {
				http.Error(w, "scope", http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"token":"anon"}`)
		case r.Header.Get("Authorization") != "Bearer anon":
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+srv.URL+`/token",service="test",scope="repository:holos-run/holos-controller:pull"`)
			w.WriteHeader(http.StatusUnauthorized)
		case r.Method == http.MethodHead && r.URL.Path == "/v2/holos-run/holos-controller/manifests/v0.23.0":
			if !strings.HasPrefix(r.Header.Get("Accept"), "application/vnd.oci.image.index.v1+json") {
				http.Error(w, "accept", http.StatusBadRequest)
				return
			}
			w.Header().Set("Docker-Content-Digest", ctrl0230)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	r := &registry{client: srv.Client(), scheme: "http"}
	image := strings.TrimPrefix(srv.URL, "http://") + "/holos-run/holos-controller"
	got, err := r.resolve(context.Background(), image, "v0.23.0")
	if err != nil || got != ctrl0230 {
		t.Errorf("v0.23.0: got %q, %v", got, err)
	}
	if _, err := r.resolve(context.Background(), image, "v9.9.9"); err == nil || !strings.Contains(err.Error(), "no tag v9.9.9") {
		t.Errorf("v9.9.9: got %v", err)
	}
}

// TestVerifyDeployDir checks Verify, what cmd/promote runs: the rendered
// tree is the directory it names, not holos/deploy/clusters, and the images
// that passed come back.
func TestVerifyDeployDir(t *testing.T) {
	good := cluster{authVersion: "0.22.0", authDigest: auth0220, ctrlVersion: "0.23.1", ctrlDigest: ctrl0231}
	dir := writeHolos(t, map[string]cluster{"marina": good})
	// The committed tree renders a digest no one attested; the tree Verify
	// is given renders the pins.
	write(t, filepath.Join(dir, "deploy", "clusters", "marina", "components", "c1", "deployment.yaml"), "image: "+ctrlImage+":v0.23.1@"+unknown+"\n")
	deploy := t.TempDir()
	write(t, filepath.Join(deploy, "marina", "components", "c0", "deployment.yaml"), "image: "+ctrlImage+":v0.23.1@"+ctrl0231+"\n")
	f := newFake()
	images, err := verify(context.Background(), dir, deploy, new(bytes.Buffer), f, f, f)
	if err != nil {
		t.Fatal(err)
	}
	if len(images) != 2 || images[1].Pin != "holosController" || images[1].Digest != ctrl0231 || !slices.Equal(images[1].Rendered, []string{"marina"}) {
		t.Errorf("images: %+v", images)
	}
	write(t, filepath.Join(deploy, "marina", "components", "c1", "deployment.yaml"), "image: "+ctrlImage+":v0.23.1@"+unknown+"\n")
	if _, err := verify(context.Background(), dir, deploy, new(bytes.Buffer), f, f, f); err == nil {
		t.Error("a rendered digest that is not the pin passed")
	}
	if err := run(context.Background(), []string{"-holos", dir, "-deploy", deploy, "bump", "holosController", "0.23.1", "marina"}, new(bytes.Buffer), new(bytes.Buffer), f, f, f); err == nil {
		t.Error("-deploy with bump was taken")
	}
}

// limitedSource answers for the digests in limited with a rate limit, and as
// the fake does for the rest.
type limitedSource struct {
	*fake
	limited map[string]time.Time
}

func (l limitedSource) bundles(ctx context.Context, repo, digest string) ([]byte, error) {
	if until, ok := l.limited[digest]; ok {
		return nil, &rateLimitError{where: "x", status: "403 Forbidden", until: until}
	}
	return l.fake.bundles(ctx, repo, digest)
}

// TestVerifyRateLimited: Verify says the rate limit is what failed, and until
// when, only where nothing else failed.
func TestVerifyRateLimited(t *testing.T) {
	soon, later := time.Unix(1700000000, 0), time.Unix(1700000900, 0)
	good := cluster{authVersion: "0.22.0", authDigest: auth0220, ctrlVersion: "0.23.1", ctrlDigest: ctrl0231}
	dir := writeHolos(t, map[string]cluster{"marina": good})
	deploy := t.TempDir()
	write(t, filepath.Join(deploy, "marina", "components", "c0", "deployment.yaml"), "image: "+ctrlImage+":v0.23.1@"+ctrl0231+"\n")
	var limit *RateLimitedError

	f := newFake()
	att := limitedSource{f, map[string]time.Time{ctrl0231: soon, auth0220: later}}
	_, err := verify(context.Background(), dir, deploy, new(bytes.Buffer), f, f, att)
	if !errors.As(err, &limit) || limit.Failed != 2 || !limit.Until.Equal(later) {
		t.Errorf("both limited: got %v", err)
	}

	// One image is limited, and another has no attestation: final.
	att = limitedSource{f, map[string]time.Time{ctrl0231: soon}}
	delete(f.attested, "oci://"+authImage+"@"+auth0220)
	if _, err := verify(context.Background(), dir, deploy, new(bytes.Buffer), f, f, att); err == nil || errors.As(err, &limit) {
		t.Errorf("one limited, one not attested: got %v", err)
	}

	// The limited image's tag has moved too: final.
	f = newFake()
	f.tags[ctrlImage+":v0.23.1"] = ctrl0230
	att = limitedSource{f, map[string]time.Time{ctrl0231: soon}}
	if _, err := verify(context.Background(), dir, deploy, new(bytes.Buffer), f, f, att); err == nil || errors.As(err, &limit) {
		t.Errorf("limited, and the tag moved: got %v", err)
	}
}
