package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	ctrl0231 = "sha256:ab868ca6a07c16c402766ebb5bf647a56acb5e258f3d64762db3b605c9602ebd"
	ctrl0230 = "sha256:8d1bc9bad0fa253e7b93ab836dbe7ea937019c0e4b0c631a0014ae7c55ec1d0b"
	auth0220 = "sha256:9501a38c3a1ade0d0824cdc0c52f18123038cac67e0e11a394d9f3262ee07d06"
	unknown  = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

// fake is the world the tests run in: the pins cue exports, the tags each
// registry has, and the attestations gh finds, keyed by the oci:// reference
// and the repository asked for. It records every command run.
type fake struct {
	pins     string
	tags     map[string]string // image:tag -> digest
	attested map[string]string // oci://image@digest -> repository whose release attests it
	cueErr   error
	ran      [][]string
}

func (f *fake) output(_ context.Context, dir, name string, args ...string) ([]byte, error) {
	f.ran = append(f.ran, append([]string{name}, args...))
	switch name {
	case "cue":
		if f.cueErr != nil {
			return nil, f.cueErr
		}
		return []byte(f.pins), nil
	case "gh":
		ref, repo := args[2], args[slices.Index(args, "--repo")+1]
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
			return nil, errors.New("gh: exit status 1: Error: verifying with issuer \"sigstore.dev\": no matching attestations")
		}
		digest := strings.TrimPrefix(ref[strings.Index(ref, "@")+1:], "sha256:")
		return []byte(`[{"verificationResult":{"statement":{"subject":[{"name":"x","digest":{"sha256":"` + digest + `"}}]}}}]`), nil
	}
	return nil, fmt.Errorf("unexpected command %s", name)
}

func (f *fake) resolve(_ context.Context, image, tag string) (string, error) {
	d, ok := f.tags[image+":"+tag]
	if !ok {
		return "", fmt.Errorf("no tag %s", tag)
	}
	return d, nil
}

func newFake(pins string) *fake {
	return &fake{
		pins: pins,
		tags: map[string]string{
			"ghcr.io/holos-run/holos-controller:v0.23.1":    ctrl0231,
			"ghcr.io/holos-run/holos-controller:v0.23.0":    ctrl0230,
			"ghcr.io/holos-run/holos-authenticator:v0.22.0": auth0220,
		},
		attested: map[string]string{
			"oci://ghcr.io/holos-run/holos-controller@" + ctrl0231:    "holos-run/controller",
			"oci://ghcr.io/holos-run/holos-controller@" + ctrl0230:    "holos-run/controller",
			"oci://ghcr.io/holos-run/holos-authenticator@" + auth0220: "holos-run/authenticator",
			// An image some other repository's workflow attested.
			"oci://ghcr.io/holos-run/holos-controller@" + unknown: "holos-run/someone-else",
		},
	}
}

func pinsJSON(clusters map[string][4]string) string {
	var parts []string
	for name, p := range clusters {
		parts = append(parts, fmt.Sprintf(`%q: {"cilium": {"version": "1.0.0"}, "holosAuthenticator": {"version": %q, "digest": %q}, "holosController": {"version": %q, "digest": %q}}`,
			name, p[0], p[1], p[2], p[3]))
	}
	slices.Sort(parts)
	return "{" + strings.Join(parts, ", ") + "}"
}

func TestRun(t *testing.T) {
	current := [4]string{"0.22.0", auth0220, "0.23.1", ctrl0231}
	for _, tc := range []struct {
		name   string
		pins   map[string][4]string
		failed int // 0 for a passing run
		want   []string
	}{
		{
			name: "current",
			pins: map[string][4]string{"marina": current, "treasury": current},
			want: []string{
				"holosAuthenticator 0.22.0 " + auth0220 + " (marina, treasury): ok: ghcr.io/holos-run/holos-authenticator:v0.22.0, attested by holos-run/authenticator/.github/workflows/release.yaml@refs/heads/main",
				"holosController 0.23.1 " + ctrl0231 + " (marina, treasury): ok: ghcr.io/holos-run/holos-controller:v0.23.1, attested by holos-run/controller/.github/workflows/release.yaml@refs/heads/main",
				"2 pins checked, 0 failed",
			},
		},
		{
			name: "one cluster on v0.23.0",
			pins: map[string][4]string{"marina": current, "tidepool": {"0.22.0", auth0220, "0.23.0", ctrl0230}},
			want: []string{
				"holosAuthenticator 0.22.0 " + auth0220 + " (marina, tidepool): ok: ghcr.io/holos-run/holos-authenticator:v0.22.0, attested by holos-run/authenticator/.github/workflows/release.yaml@refs/heads/main",
				"holosController 0.23.0 " + ctrl0230 + " (tidepool): ok: ghcr.io/holos-run/holos-controller:v0.23.0, attested by holos-run/controller/.github/workflows/release.yaml@refs/heads/main",
				"holosController 0.23.1 " + ctrl0231 + " (marina): ok: ghcr.io/holos-run/holos-controller:v0.23.1, attested by holos-run/controller/.github/workflows/release.yaml@refs/heads/main",
				"3 pins checked, 0 failed",
			},
		},
		{
			// The authenticator's digest in the controller's pin: the
			// controller's tag is another digest, and the authenticator's
			// release attests it, not the controller's.
			name:   "other component's digest",
			pins:   map[string][4]string{"marina": {"0.22.0", auth0220, "0.23.1", auth0220}},
			failed: 1,
			want: []string{
				"holosAuthenticator 0.22.0 " + auth0220 + " (marina): ok: ghcr.io/holos-run/holos-authenticator:v0.22.0, attested by holos-run/authenticator/.github/workflows/release.yaml@refs/heads/main",
				"holosController 0.23.1 " + auth0220 + " (marina): FAIL: ghcr.io/holos-run/holos-controller:v0.23.1 is " + ctrl0231 + ", not the pinned digest; pin the version's digest; no attestation of ghcr.io/holos-run/holos-controller@" + auth0220 + " by holos-run/controller/.github/workflows/release.yaml@refs/heads/main on a GitHub-hosted runner: gh: exit status 1: Error: no attestations found",
				"2 pins checked, 1 failed",
			},
		},
		{
			name:   "attested by another repository",
			pins:   map[string][4]string{"marina": {"0.22.0", auth0220, "0.23.1", unknown}},
			failed: 1,
			want: []string{
				"holosAuthenticator 0.22.0 " + auth0220 + " (marina): ok: ghcr.io/holos-run/holos-authenticator:v0.22.0, attested by holos-run/authenticator/.github/workflows/release.yaml@refs/heads/main",
				"holosController 0.23.1 " + unknown + " (marina): FAIL: ghcr.io/holos-run/holos-controller:v0.23.1 is " + ctrl0231 + ", not the pinned digest; pin the version's digest; no attestation of ghcr.io/holos-run/holos-controller@" + unknown + " by holos-run/controller/.github/workflows/release.yaml@refs/heads/main on a GitHub-hosted runner: gh: exit status 1: Error: verifying with issuer \"sigstore.dev\": no matching attestations",
				"2 pins checked, 1 failed",
			},
		},
		{
			// An attested digest under the wrong version.
			name:   "version and digest disagree",
			pins:   map[string][4]string{"marina": {"0.22.0", auth0220, "0.23.1", ctrl0230}},
			failed: 1,
			want: []string{
				"holosAuthenticator 0.22.0 " + auth0220 + " (marina): ok: ghcr.io/holos-run/holos-authenticator:v0.22.0, attested by holos-run/authenticator/.github/workflows/release.yaml@refs/heads/main",
				"holosController 0.23.1 " + ctrl0230 + " (marina): FAIL: ghcr.io/holos-run/holos-controller:v0.23.1 is " + ctrl0231 + ", not the pinned digest; pin the version's digest",
				"2 pins checked, 1 failed",
			},
		},
		{
			name:   "version with no tag",
			pins:   map[string][4]string{"marina": {"0.22.0", auth0220, "0.99.0", ctrl0231}},
			failed: 1,
			want: []string{
				"holosAuthenticator 0.22.0 " + auth0220 + " (marina): ok: ghcr.io/holos-run/holos-authenticator:v0.22.0, attested by holos-run/authenticator/.github/workflows/release.yaml@refs/heads/main",
				"holosController 0.99.0 " + ctrl0231 + " (marina): FAIL: could not resolve ghcr.io/holos-run/holos-controller:v0.99.0: no tag v0.99.0",
				"2 pins checked, 1 failed",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(pinsJSON(tc.pins))
			var stdout, stderr bytes.Buffer
			err := run(context.Background(), nil, &stdout, &stderr, f, f)
			if tc.failed == 0 && err != nil {
				t.Fatalf("run: %v", err)
			}
			if tc.failed > 0 {
				var fe failedError
				if !errors.As(err, &fe) || int(fe) != tc.failed {
					t.Fatalf("run: got %v, want %d failed", err, tc.failed)
				}
			}
			got := strings.Split(strings.TrimSpace(stdout.String()), "\n")
			if !slices.Equal(got, tc.want) {
				t.Errorf("output:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
			// Every distinct pin is verified once, and cue reads the pins
			// package from the holos directory.
			if !slices.Equal(f.ran[0], append([]string{"cue"}, cueExportArgs...)) {
				t.Errorf("first command: %v", f.ran[0])
			}
			if n := len(f.ran) - 1; n != len(tc.want)-1 {
				t.Errorf("gh ran %d times, want %d", n, len(tc.want)-1)
			}
		})
	}
}

func TestGhVerifyArgs(t *testing.T) {
	c, _ := componentByPin("holosController")
	got := ghVerifyArgs(subject{component: c, version: "0.23.0", digest: ctrl0230})
	want := []string{
		"attestation", "verify", "oci://ghcr.io/holos-run/holos-controller@" + ctrl0230,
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
	for name, tc := range map[string]struct{ pins, want string }{
		"no cluster": {`{}`, "no cluster"},
		"missing pin": {`{"marina": {"holosAuthenticator": {"version": "0.22.0", "digest": "` + auth0220 + `"}}}`,
			"cluster marina has no holosController pin"},
		"bad digest": {pinsJSON(map[string][4]string{"marina": {"0.22.0", "sha256:abc", "0.23.1", ctrl0231}}),
			`cluster marina: holosAuthenticator: digest "sha256:abc" is not sha256:<64 hex>`},
		"bad version": {pinsJSON(map[string][4]string{"marina": {"0.22.0", auth0220, "main", ctrl0231}}),
			`cluster marina: holosController: version "main" is not a release version`},
	} {
		_, err := parsePins([]byte(tc.pins))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", name, err, tc.want)
		}
	}
}

func TestCueFailure(t *testing.T) {
	f := newFake("")
	f.cueErr = errors.New("cue: exit status 1: pinned.\"marina.holosController.digest\": conflicting values")
	err := run(context.Background(), nil, new(bytes.Buffer), new(bytes.Buffer), f, f)
	if err == nil || !strings.Contains(err.Error(), "evaluating holos/pins") {
		t.Errorf("got %v", err)
	}
}

const marinaCue = `package pins

pins: marina: {
	hello: {
		version: "v1.11.0"
		digest:  "sha256:200689790a0a0ea48ca45992e0450bc26ccab5307375b41c84dfc4f2475937ab"
	}

	holosAuthenticator: {
		version: "0.22.0"
		digest:  "` + auth0220 + `"
	}

	holosController: {
		version: "0.23.1"
		digest:  "` + ctrl0231 + `"
	}
}
`

func TestRewritePin(t *testing.T) {
	got, err := rewritePin([]byte(marinaCue), "holosController", "0.23.0", ctrl0230)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(strings.Replace(marinaCue, `"0.23.1"`, `"0.23.0"`, 1), ctrl0231, ctrl0230, 1)
	if string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	if _, err := rewritePin([]byte(marinaCue), "holosRelay", "0.1.0", ctrl0230); err == nil {
		t.Error("a pin the file lacks: no error")
	}
	twice := marinaCue + "\npins: other: holosController: {\n\tversion: \"0.1.0\"\n\tdigest: \"" + ctrl0230 + "\"\n}\n"
	if _, err := rewritePin([]byte(twice), "holosController", "0.23.0", ctrl0230); err == nil {
		t.Error("two blocks: no error")
	}
}

func TestBump(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "pins"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "pins", "marina.cue")
	if err := os.WriteFile(file, []byte(marinaCue), 0o644); err != nil {
		t.Fatal(err)
	}
	f := newFake(pinsJSON(map[string][4]string{"marina": {"0.22.0", auth0220, "0.23.0", ctrl0230}}))
	var stdout bytes.Buffer
	err := run(context.Background(), []string{"-holos", dir, "bump", "holosController", "0.23.0", "marina"}, &stdout, new(bytes.Buffer), f, f)
	if err != nil {
		t.Fatalf("bump: %v\n%s", err, stdout.String())
	}
	got, _ := os.ReadFile(file)
	if !strings.Contains(string(got), `version: "0.23.0"`) || !strings.Contains(string(got), ctrl0230) {
		t.Errorf("file not bumped:\n%s", got)
	}
	if !strings.Contains(stdout.String(), "next: vendor the 0.23.0 release") {
		t.Errorf("no vendor step:\n%s", stdout.String())
	}

	// A version whose digest is not attested by the controller's release
	// leaves the file alone.
	f.attested["oci://ghcr.io/holos-run/holos-controller@"+ctrl0231] = "holos-run/someone-else"
	err = run(context.Background(), []string{"-holos", dir, "bump", "holosController", "0.23.1", "marina"}, new(bytes.Buffer), new(bytes.Buffer), f, f)
	if err == nil || !strings.Contains(err.Error(), "refusing to pin holosController 0.23.1") {
		t.Errorf("unattested bump: got %v", err)
	}
	after, _ := os.ReadFile(file)
	if !bytes.Equal(after, got) {
		t.Error("a refused bump changed the file")
	}

	for _, args := range [][]string{
		{"bump", "holosRelay", "0.1.0", "marina"},
		{"bump", "holosController", "main", "marina"},
		{"bump", "holosController", "0.23.0"},
	} {
		if err := run(context.Background(), append([]string{"-holos", dir}, args...), new(bytes.Buffer), new(bytes.Buffer), f, f); err == nil {
			t.Errorf("%v: no error", args)
		}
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
