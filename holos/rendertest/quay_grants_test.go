package rendertest

import (
	"fmt"
	"path/filepath"
	"strconv"
	"testing"
)

// TestQuayWritesWhereANamespaceIs checks that quay writes only into a namespace
// that quay or a component before it makes. A grant for the pull Secret of a later
// component's program fails quay's sync, the root waits for quay, and so the
// namespace never comes.
func TestQuayWritesWhereANamespaceIs(t *testing.T) {
	registries, err := filepath.Glob("../deploy/clusters/*/components/quay")
	if err != nil || len(registries) == 0 {
		t.Fatalf("no cluster renders quay: %v", err)
	}
	for _, component := range registries {
		dir := filepath.Dir(filepath.Dir(component))
		quay := decodeAll(t, component)
		waves := map[string]int{}
		for _, app := range ofKind(decodeAll(t, filepath.Join(dir, "components", "argocd-apps")), "Application") {
			wave, err := strconv.Atoi(fmt.Sprint(field(app, "metadata", "annotations", "argocd.argoproj.io/sync-wave")))
			if err != nil {
				t.Fatalf("%s: the Application %v has no wave: %v", dir, meta(app)["name"], err)
			}
			waves[fmt.Sprint(meta(app)["name"])] = wave
		}
		made := map[string]bool{"kube-system": true, "default": true}
		components, err := filepath.Glob(filepath.Join(dir, "components", "*"))
		if err != nil {
			t.Fatal(err)
		}
		for _, component := range components {
			wave, ok := waves[filepath.Base(component)]
			if name := filepath.Base(component); name != "quay" && (!ok || wave >= waves["quay"]) {
				continue
			}
			for _, ns := range ofKind(decodeAll(t, component), "Namespace") {
				made[fmt.Sprint(meta(ns)["name"])] = true
			}
		}
		for _, o := range quay {
			if ns, ok := meta(o)["namespace"].(string); ok && !made[ns] {
				t.Errorf("%s: quay writes the %v %v into %s, which nothing makes before it", dir, o["kind"], meta(o)["name"], ns)
			}
		}
	}
}
