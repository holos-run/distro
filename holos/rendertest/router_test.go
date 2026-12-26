package rendertest

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// proxyClientID is the SPIFFE ID kubectl ate proxy presents to the router: a
// pod certificate for ServiceAccount atenet-client of ate-system, which no pod
// runs as (Substrate.proxyClient, components/substrate.cue).
const proxyClientID = "spiffe://cluster.local/ns/ate-system/sa/atenet-client"

// allowedFlag is the router's flag that lists the SPIFFE IDs it admits.
const allowedFlag = "--ingress-allowed-spiffe-ids="

// routerDeployment is the fields of the rendered atenet-router the test reads.
type routerDeployment struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Template struct {
			Spec struct {
				Containers []struct {
					Name string   `yaml:"name"`
					Args []string `yaml:"args"`
				} `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

// TestRouterAdmitsProxyClient checks that the router of every cluster that
// runs Substrate admits kubectl ate proxy's identity, which it otherwise
// refuses with "tls: unknown certificate". The identity is on every cluster's
// list, not on a chosen few: minting it takes create on PodCertificateRequests
// in ate-system, which mints ate-api-server's and atelet's identities as
// well, and only cluster admins and Argo CD's application controller, that
// is, whatever merges to main, hold it.
//
// The ServiceAccount is the one kubectl ate requests its certificate for at
// the cluster's pin, routerClientServiceAccount in internal/ateclient/router.go
// of the cluster's vendored Substrate tree, holos/vendor/substrate/<commit>,
// which the render reads. The test reads it too, after checking that the
// tree's record names the cluster's pin, so the constant here cannot drift
// from the source.
//
// proxyClientID is written by hand on purpose. The render follows a pin whose
// routerClientServiceAccount has a new name, and admits the new identity on
// every cluster, but this test then fails until proxyClientID is updated by
// hand, so that a person reviews the identity the router newly admits.
func TestRouterAdmitsProxyClient(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "substrate", "deployment-atenet-router.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	clusters := []string{}
	for _, file := range files {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(file))))
		clusters = append(clusters, cluster)
		ids := allowedIDs(t, file)
		if !slices.Contains(ids, proxyClientID) {
			t.Errorf("%s: %s%s does not admit kubectl ate proxy's %s", file, allowedFlag, strings.Join(ids, ","), proxyClientID)
		}
		checkProxyClientSource(t, cluster)
	}
	for _, want := range []string{"tidepool", exampleCluster, "treasury", "marina", "shipyard", "ate1"} {
		if !slices.Contains(clusters, want) {
			t.Errorf("no rendered atenet-router for cluster %s; found %v", want, clusters)
		}
	}
}

// allowedIDs is the router container's allowed list in the rendered
// Deployment file.
func allowedIDs(t *testing.T, file string) []string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var d routerDeployment
		if err := dec.Decode(&d); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if d.Kind != "Deployment" || d.Metadata.Name != "atenet-router" {
			continue
		}
		for _, c := range d.Spec.Template.Spec.Containers {
			if c.Name != "atenet-router" {
				continue
			}
			var ids []string
			for _, arg := range c.Args {
				if v, ok := strings.CutPrefix(arg, allowedFlag); ok {
					if ids != nil {
						t.Errorf("%s: %s given more than once", file, allowedFlag)
					}
					ids = strings.Split(v, ",")
				}
			}
			if ids == nil {
				t.Fatalf("%s: container atenet-router has no %s", file, allowedFlag)
			}
			return ids
		}
	}
	t.Fatalf("%s: no Deployment atenet-router with a container atenet-router", file)
	return nil
}

var (
	substratePin  = regexp.MustCompile(`(?m)^\s*substrate:\s*\{\s*\n\s*commit:\s*"([0-9a-f]{40})"`)
	routerAccount = regexp.MustCompile(`(?m)^\s*routerClientServiceAccount\s*=\s*"([a-z0-9-]+)"`)
)

// checkProxyClientSource checks that proxyClientID is the identity kubectl ate
// requests at the cluster's Substrate pin, read from the source of the
// vendored tree of the pin, whose record (VENDOR.json) must name the pin.
func checkProxyClientSource(t *testing.T, cluster string) {
	t.Helper()
	pins := filepath.Join("..", "pins", cluster+".cue")
	data, err := os.ReadFile(pins)
	if err != nil {
		t.Fatal(err)
	}
	m := substratePin.FindSubmatch(data)
	if m == nil {
		t.Fatalf("%s: no substrate commit", pins)
	}
	tree := filepath.Join("..", "vendor", "substrate", string(m[1]))
	record, err := os.ReadFile(filepath.Join(tree, "VENDOR.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vendored struct{ Commit string }
	if err := json.Unmarshal(record, &vendored); err != nil {
		t.Fatal(err)
	}
	if vendored.Commit != string(m[1]) {
		t.Fatalf("%s pins Substrate %s, but %s is %s: run go generate ./...", cluster, m[1], tree, vendored.Commit)
	}
	source := filepath.Join(tree, "internal", "ateclient", "router.go")
	src, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	a := routerAccount.FindSubmatch(src)
	if a == nil {
		t.Fatalf("%s: no routerClientServiceAccount", source)
	}
	if got := "spiffe://cluster.local/ns/ate-system/sa/" + string(a[1]); got != proxyClientID {
		t.Errorf("%s: kubectl ate proxy presents %s at %s's pin, the test expects %s", source, got, cluster, proxyClientID)
	}
}
