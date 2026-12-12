package rendertest

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// appKindLabelKeys are the label keys each rendered AppKind carries, by
// cluster and kind: its capability labels and its provider label
// (AppKinds, components/app-kinds.cue; the Deployment_Provider_Interface
// planning project, interview Q10c and Q15). machines-api is on the apps'
// request path on marina and shipyard, so every kind that runs a Machine
// carries sleep-wake there; onyx-root runs none.
var appKindLabelKeys = map[string]map[string][]string{
	"marina":   demoKindLabelKeys,
	"treasury": demoKindLabelKeys,
	"shipyard": {
		"app": {"capability.holos.run/sleep-wake", "provider.holos.run/name"},
	},
}

// demoKindLabelKeys are the label keys of the kinds the demo clusters,
// demoClusters, render.
var demoKindLabelKeys = map[string][]string{
	"app": {"capability.holos.run/sleep-wake", "provider.holos.run/name"},
	"onyx-app": {
		"capability.holos.run/compose-containers",
		"capability.holos.run/egress-credentials",
		"capability.holos.run/sets",
		"capability.holos.run/sleep-wake",
		"provider.holos.run/name",
	},
	"onyx-data": {
		"capability.holos.run/compose-containers",
		"capability.holos.run/creator-clients",
		"capability.holos.run/egress-credentials",
		"capability.holos.run/sets",
		"capability.holos.run/sleep-wake",
		"provider.holos.run/name",
	},
	"onyx-live": {
		"capability.holos.run/compose-containers",
		"capability.holos.run/creator-clients",
		"capability.holos.run/egress-credentials",
		"capability.holos.run/sets",
		"capability.holos.run/sleep-wake",
		"provider.holos.run/name",
	},
	"onyx-root": {
		"capability.holos.run/creator-clients",
		"capability.holos.run/sets",
		"provider.holos.run/name",
	},
	"onyx-root-v2": {
		"capability.holos.run/creator-clients",
		"capability.holos.run/sets",
		"provider.holos.run/name",
	},
	"onyx-standalone": {
		"capability.holos.run/compose-containers",
		"capability.holos.run/egress-credentials",
		"capability.holos.run/sleep-wake",
		"provider.holos.run/name",
	},
	"onyx-standalone-v2": {
		"capability.holos.run/compose-containers",
		"capability.holos.run/egress-credentials",
		"capability.holos.run/sleep-wake",
		"provider.holos.run/name",
	},
}

// TestAppKindLabels checks the label keys of every AppKind the committed
// render holds against appKindLabelKeys: each cluster renders exactly the
// kinds listed, each with exactly those keys, every capability label "true"
// and the provider label machinesAPI. A kind that gains or loses a
// capability changes this list in the same change. The labels are the one
// difference the move of machines-api behind the provider interface made to
// the render; they change no behavior, since machines-api lists every AppKind
// with no selector, Argo CD tracks a resource by annotation, the CRD's rules
// read metadata.name alone, and only Argo CD writes an AppKind.
func TestAppKindLabels(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "machines-api"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		want, ok := appKindLabelKeys[cluster]
		kinds := map[string]bool{}
		for _, o := range decodeAll(t, dir) {
			if o["kind"] != "AppKind" {
				continue
			}
			name, _ := dig(o, "metadata", "name").(string)
			kinds[name] = true
			if !ok {
				t.Errorf("%s renders AppKind %s, and appKindLabelKeys lists no kind for it", cluster, name)
				continue
			}
			labels, _ := dig(o, "metadata", "labels").(map[string]any)
			var got []string
			for k, v := range labels {
				got = append(got, k)
				switch {
				case k == "provider.holos.run/name":
					if v != "machinesAPI" {
						t.Errorf("%s: AppKind %s: %s = %v, want machinesAPI", cluster, name, k, v)
					}
				case strings.HasPrefix(k, "capability.holos.run/"):
					if v != "true" {
						t.Errorf("%s: AppKind %s: %s = %v, want \"true\"", cluster, name, k, v)
					}
				}
			}
			sort.Strings(got)
			if strings.Join(got, " ") != strings.Join(want[name], " ") {
				t.Errorf("%s: AppKind %s label keys = %v, want %v", cluster, name, got, want[name])
			}
		}
		if ok {
			seen[cluster] = true
			for name := range want {
				if !kinds[name] {
					t.Errorf("%s renders no AppKind %s", cluster, name)
				}
			}
		}
	}
	for cluster := range appKindLabelKeys {
		if !seen[cluster] {
			t.Errorf("%s renders no machines-api component", cluster)
		}
	}
}
