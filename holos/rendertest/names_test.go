package rendertest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.holos.run/distro/providers/talos"
	"go.yaml.in/yaml/v3"
)

// TestTidepoolNames checks that the pieces by which a browser, kubectl and a
// pod reach a laptop cluster by name agree, though each is written in its own place
// (README.md, tidepool, "Names and trust"):
//
//   - the private root, which may sign names only under the cluster's
//     ingressDomain and the Service names, and which talosvm root reads the
//     domain from;
//   - the platform names talosvm root writes into /etc/hosts
//     (talos.PlatformHosts), each the hostname of a route on the ingress
//     Gateway in the committed render, so a Go program that asks DNS for it
//     reaches a service;
//   - the Gateway's listeners, all on 443 or 80, its Service's node ports
//     for those two, and the worker's published ports in talosvm.json,
//     which put the node ports on the host's 127.0.0.1:443 and :80;
//   - CoreDNS, which answers every name under the domain with the Gateway's
//     Service, so a pod reaches a platform name at the gateway too, and
//     istio-cni, which leaves ambient pods' DNS to CoreDNS rather than to
//     ztunnel, whose DNS proxy answers .localhost with the loopback.
func TestTidepoolNames(t *testing.T) {
	for _, cluster := range laptopClusters {
		t.Run(cluster, func(t *testing.T) { checkLaptopNames(t, cluster) })
	}
}

func checkLaptopNames(t *testing.T, cluster string) {
	tree := filepath.Join("..", "deploy", "clusters", cluster, "components")
	read := func(rel string, v any) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(tree, rel))
		if err != nil {
			t.Fatal(err)
		}
		if err := yaml.Unmarshal(data, v); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
	}

	// The root's domain.
	var root struct {
		Spec struct {
			NameConstraints struct {
				Critical  bool `yaml:"critical"`
				Permitted struct {
					DNSDomains []string `yaml:"dnsDomains"`
				} `yaml:"permitted"`
			} `yaml:"nameConstraints"`
		} `yaml:"spec"`
	}
	read("private-ca/certificate-private-ca-root.yaml", &root)
	var domains []string
	for _, d := range root.Spec.NameConstraints.Permitted.DNSDomains {
		if d != "svc" && !strings.HasPrefix(d, "svc.") {
			domains = append(domains, d)
		}
	}
	if !root.Spec.NameConstraints.Critical || len(domains) != 1 {
		t.Fatalf("the root's permitted domains are %q, critical %v: want one ingress domain beside the Service names, critically", root.Spec.NameConstraints.Permitted.DNSDomains, root.Spec.NameConstraints.Critical)
	}
	domain := domains[0]
	if want := cluster + ".localhost"; domain != want {
		t.Fatalf("%s's domain is %s, want %s", cluster, domain, want)
	}
	line := talos.HostLine(cluster, domain)
	if line == "" {
		t.Fatalf("talosvm root writes no /etc/hosts line for %s", domain)
	}

	// Every route's hostnames, from every component.
	routed := map[string][]string{}
	files, err := filepath.Glob(filepath.Join(tree, "*", "*route-*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		rel, _ := filepath.Rel(tree, f)
		var route struct {
			Kind string `yaml:"kind"`
			Spec struct {
				Hostnames  []string `yaml:"hostnames"`
				ParentRefs []struct {
					Namespace string `yaml:"namespace"`
					Name      string `yaml:"name"`
				} `yaml:"parentRefs"`
			} `yaml:"spec"`
		}
		read(rel, &route)
		onIngress := slices.ContainsFunc(route.Spec.ParentRefs, func(p struct {
			Namespace string `yaml:"namespace"`
			Name      string `yaml:"name"`
		}) bool {
			return p.Namespace == "istio-ingress" && p.Name == "ingress"
		})
		if !onIngress {
			continue
		}
		for _, h := range route.Spec.Hostnames {
			routed[h] = append(routed[h], rel)
		}
	}
	for _, h := range talos.PlatformHosts {
		name := h + "." + domain
		if len(routed[name]) == 0 {
			t.Errorf("no route on the ingress Gateway has the hostname %s, which talosvm root names in /etc/hosts", name)
		}
		if !strings.Contains(line, " "+name+" ") {
			t.Errorf("the hosts line %q lacks %s", line, name)
		}
	}

	// The Gateway's listeners and node ports, and the host's ports.
	var gw struct {
		Spec struct {
			Listeners []struct {
				Name     string `yaml:"name"`
				Hostname string `yaml:"hostname"`
				Port     int    `yaml:"port"`
			} `yaml:"listeners"`
		} `yaml:"spec"`
	}
	read("ingress-gateway/gateway-ingress.yaml", &gw)
	for _, l := range gw.Spec.Listeners {
		if l.Port != 443 && l.Port != 80 {
			t.Errorf("listener %s is on %d: the host publishes 443 and 80 alone", l.Name, l.Port)
		}
		if l.Hostname != "*."+domain && !strings.HasSuffix(l.Hostname, "."+domain) {
			t.Errorf("listener %s is for %s, outside %s", l.Name, l.Hostname, domain)
		}
	}
	var params struct {
		Data struct {
			Service string `yaml:"service"`
		} `yaml:"data"`
	}
	read("ingress-gateway/configmap-ingress-gateway.yaml", &params)
	var svc struct {
		Spec struct {
			Ports []struct {
				Port     int `yaml:"port"`
				NodePort int `yaml:"nodePort"`
			} `yaml:"ports"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(params.Data.Service), &svc); err != nil {
		t.Fatal(err)
	}
	nodePort := map[int]int{}
	for _, p := range svc.Spec.Ports {
		nodePort[p.Port] = p.NodePort
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "providers", "talos", "clusters", cluster, "talosvm.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vm struct {
		Pools []struct {
			Count          int `json:"count"`
			PublishedPorts []struct {
				HostAddress string `json:"hostAddress"`
				HostPort    int    `json:"hostPort"`
				Port        int    `json:"port"`
			} `json:"publishedPorts"`
		} `json:"pools"`
	}
	if err := json.Unmarshal(data, &vm); err != nil {
		t.Fatal(err)
	}
	published := map[int]int{}
	for _, p := range vm.Pools {
		for _, q := range p.PublishedPorts {
			if p.Count != 1 {
				t.Errorf("a pool of %d workers publishes %d: only one container can hold the host's port", p.Count, q.HostPort)
			}
			if q.HostAddress != "" && q.HostAddress != "127.0.0.1" {
				t.Errorf("host port %d is published on %s, want 127.0.0.1, where .localhost resolves", q.HostPort, q.HostAddress)
			}
			published[q.HostPort] = q.Port
		}
	}
	for _, port := range []int{443, 80} {
		if nodePort[port] == 0 || published[port] != nodePort[port] {
			t.Errorf("the gateway's %d is node port %d, and the host's %d is published to %d", port, nodePort[port], port, published[port])
		}
	}

	// CoreDNS answers every name under the domain with the Gateway's
	// Service.
	var cm struct {
		Data struct {
			Corefile string `yaml:"Corefile"`
		} `yaml:"data"`
	}
	read("coredns/configmap-coredns.yaml", &cm)
	want := `rewrite name regex \.` + strings.ReplaceAll(domain, ".", `\.`) + `\.$ ingress-istio.istio-ingress.svc.cluster.local answer auto`
	if !strings.Contains(cm.Data.Corefile, want) {
		t.Errorf("the Corefile lacks %q:\n%s", want, cm.Data.Corefile)
	}

	// An ambient pod's DNS goes to CoreDNS, not to ztunnel's proxy.
	var cni struct {
		Data map[string]string `yaml:"data"`
	}
	read("istio-cni/configmap-istio-cni-config.yaml", &cni)
	if got := cni.Data["AMBIENT_DNS_CAPTURE"]; got != "false" {
		t.Errorf("istio-cni's AMBIENT_DNS_CAPTURE is %q, want \"false\": with it on, ztunnel answers %s's names with an ambient pod's own loopback", got, domain)
	}
}

// TestDNSCaptureAndServiceEntries checks every committed cluster: istio-cni
// leaves its ambient pods' DNS off ztunnel exactly where the cluster's
// ingress domain, which its private root permits, is localhost or under it,
// the predicate talosvm root writes /etc/hosts lines by
// (talos.UnderLocalhost); and no cluster with the capture off renders a
// ServiceEntry, whose hosts only ztunnel's DNS proxy answers
// (components/istio-cni).
func TestDNSCaptureAndServiceEntries(t *testing.T) {
	clusters, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil || len(clusters) == 0 {
		t.Fatalf("no clusters: %v", err)
	}
	for _, dir := range clusters {
		name := filepath.Base(dir)
		components := filepath.Join(dir, "components")
		var cni struct {
			Data map[string]string `yaml:"data"`
		}
		data, err := os.ReadFile(filepath.Join(components, "istio-cni", "configmap-istio-cni-config.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if err := yaml.Unmarshal(data, &cni); err != nil {
			t.Fatal(err)
		}
		off := cni.Data["AMBIENT_DNS_CAPTURE"] == "false"

		var root struct {
			Spec struct {
				NameConstraints struct {
					Permitted struct {
						DNSDomains []string `yaml:"dnsDomains"`
					} `yaml:"permitted"`
				} `yaml:"nameConstraints"`
			} `yaml:"spec"`
		}
		data, err = os.ReadFile(filepath.Join(components, "private-ca", "certificate-private-ca-root.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if err := yaml.Unmarshal(data, &root); err != nil {
			t.Fatal(err)
		}
		local := false
		for _, d := range root.Spec.NameConstraints.Permitted.DNSDomains {
			if d != "svc" && !strings.HasPrefix(d, "svc.") && talos.UnderLocalhost(d) {
				local = true
			}
		}
		if off != local {
			t.Errorf("cluster %s: ztunnel's DNS capture off is %v, and its domain under localhost is %v: the two must agree", name, off, local)
		}
		if !off {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(components, "*", "*.yaml"))
		for _, f := range files {
			if strings.HasPrefix(filepath.Base(f), "customresourcedefinition-") {
				continue
			}
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, doc := range strings.Split(string(data), "\n---") {
				var obj struct {
					Kind string `yaml:"kind"`
				}
				if yaml.Unmarshal([]byte(doc), &obj) == nil && obj.Kind == "ServiceEntry" {
					rel, _ := filepath.Rel(dir, f)
					t.Errorf("cluster %s renders a ServiceEntry, %s, though its ambient pods' DNS is off ztunnel, which alone answers a ServiceEntry's hosts", name, rel)
				}
			}
		}
	}
}
