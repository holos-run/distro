package rendertest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestKROProviderGuard checks that the kro component refuses to render where
// an enabled provider has an entry in KRO.app.guard and the cluster does not
// name the component that renders the entry's policies (UnguardedProviders,
// components/kro): the child guard would leave that provider's compositions'
// children to a guard that is not there. It adds a second provider, other,
// to marina in a copy of the module, with a guard entry whose component is
// temporal, which marina does not name, and expects the render to fail with
// the sentence; and with app-definition, which marina names, expects it to
// render, with other's children left out of kro-child-guard.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestKROProviderGuard(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	probe := func(component string) string {
		return `package holos

AllProviders: other: platform: namespace: "other"
ProviderEnabled: other: true
KRO: app: guard: other: {
	component:   "` + component + `"
	policy:      "kro-other-guard"
	kindsPolicy: "kro-other-kinds-guard"
	group:       "other.holos.run"
	kinds: ["Thing"]
}
`
	}
	render := func(dir string) (string, error) {
		// holos joins --write-to to the directory it runs in, so the render
		// goes to a directory of the copy.
		return run(dir, "holos", "render", "component", "./components/kro",
			"-t", "clusterName=marina", "-t", "holos_component_name=kro", "--write-to", "rendered")
	}

	t.Run("unrendered", func(t *testing.T) {
		dir := module(t, map[string]string{filepath.Join("components", "zz_provider_probe.cue"): probe("temporal")})
		out, err := render(dir)
		if err == nil {
			t.Fatalf("the kro component rendered with a guard entry whose component marina does not name:\n%s", out)
		}
		const want = "KRO.app.guard holds an entry for the provider other whose component"
		if !strings.Contains(out, want) {
			t.Errorf("the render failed without %q:\n%s", want, out)
		}
	})

	t.Run("rendered", func(t *testing.T) {
		dir := module(t, map[string]string{filepath.Join("components", "zz_provider_probe.cue"): probe("app-definition")})
		if out, err := render(dir); err != nil {
			t.Fatalf("holos render component kro: %v:\n%s", err, out)
		}
		guard, err := os.ReadFile(filepath.Join(dir, "rendered", "clusters", "marina", "components", "kro", "validatingadmissionpolicy-kro-child-guard.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"other.holos.run", `"other":["configmaps"]`} {
			if !strings.Contains(string(guard), want) {
				t.Errorf("kro-child-guard does not hold %s", want)
			}
		}
	})
}
