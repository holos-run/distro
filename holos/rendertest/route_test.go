package rendertest

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// sharedListener is the ingress Gateway's HTTPS listener, which every
// platform service's route attaches to (IngressGateway.parentRef), and
// routesLabel the label of the namespaces whose routes it admits
// (IngressGateway.routes, components/ingress.cue).
const (
	gatewayNamespace = "istio-ingress"
	gatewayName      = "ingress"
	sharedListener   = "https"
	routesLabelKey   = "holos.run/ingress"
	routesLabelValue = "platform"
)

// routeKinds are the Gateway API's route kinds, any of which could name the
// shared listener.
var routeKinds = []string{"HTTPRoute", "GRPCRoute", "TLSRoute", "TCPRoute", "UDPRoute"}

// sharedListenerProblems returns what is wrong with the shared listener in
// the rendered tree under root, deploy/clusters, cluster by cluster:
//
//   - a route of any kind that names the shared listener, or the Gateway with
//     no listener, which the HTTPS listener would take too, from a namespace
//     whose Namespace the render does not label for it, or does not render at
//     all, since the listener would refuse it and its host would stop
//     answering;
//   - a claim's namespace, one the render labels holos.run/project, that
//     carries the label, since its owner's routes could then take a path on
//     any platform host.
//
// Each route found is also returned, as <cluster> <namespace> <kind> <name>,
// so a test can show the inventory.
func sharedListenerProblems(t *testing.T, root string) (problems, routes []string) {
	t.Helper()
	clusters, err := filepath.Glob(filepath.Join(root, "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(clusters) == 0 {
		t.Fatalf("no cluster under %s", root)
	}
	for _, dir := range clusters {
		cluster := filepath.Base(dir)
		labels := map[string]map[string]any{} // namespace -> labels
		var gateways int
		type route struct{ namespace, kind, name string }
		var found []route
		for _, o := range decodeAll(t, dir) {
			kind, _ := o["kind"].(string)
			meta, _ := o["metadata"].(map[string]any)
			name, _ := meta["name"].(string)
			namespace, _ := meta["namespace"].(string)
			switch {
			case kind == "Namespace":
				l, _ := meta["labels"].(map[string]any)
				if l == nil {
					l = map[string]any{}
				}
				labels[name] = l
			case kind == "Gateway" && name == gatewayName && namespace == gatewayNamespace:
				gateways++
			case slices.Contains(routeKinds, kind):
				spec, _ := o["spec"].(map[string]any)
				refs, _ := spec["parentRefs"].([]any)
				for _, r := range refs {
					ref, _ := r.(map[string]any)
					refKind, _ := ref["kind"].(string)
					refNamespace, _ := ref["namespace"].(string)
					refName, _ := ref["name"].(string)
					section, _ := ref["sectionName"].(string)
					if refKind == "" {
						refKind = "Gateway"
					}
					if refNamespace == "" {
						refNamespace = namespace
					}
					if refKind == "Gateway" && refNamespace == gatewayNamespace && refName == gatewayName &&
						(section == "" || section == sharedListener) {
						found = append(found, route{namespace, kind, name})
					}
				}
			}
		}
		if gateways != 1 {
			problems = append(problems, fmt.Sprintf("%s: %d ingress Gateways %s/%s, want 1", cluster, gateways, gatewayNamespace, gatewayName))
		}
		for _, r := range found {
			routes = append(routes, fmt.Sprintf("%s %s %s %s", cluster, r.namespace, r.kind, r.name))
			l, rendered := labels[r.namespace]
			switch {
			case !rendered:
				problems = append(problems, fmt.Sprintf("%s: %s %s/%s is on the shared listener, and the render has no Namespace %s to label %s=%s",
					cluster, r.kind, r.namespace, r.name, r.namespace, routesLabelKey, routesLabelValue))
			case l[routesLabelKey] != routesLabelValue:
				problems = append(problems, fmt.Sprintf("%s: %s %s/%s is on the shared listener, and its Namespace is not labelled %s=%s, so the listener refuses it",
					cluster, r.kind, r.namespace, r.name, routesLabelKey, routesLabelValue))
			}
		}
		for ns, l := range labels {
			if _, claim := l["holos.run/project"]; claim && l[routesLabelKey] != nil {
				problems = append(problems, fmt.Sprintf("%s: the claim's namespace %s is labelled %s, so its routes could take the shared listener", cluster, ns, routesLabelKey))
			}
		}
	}
	sort.Strings(problems)
	sort.Strings(routes)
	return problems, routes
}

// TestSharedListenerNamespaces checks the committed tree: every route the
// platform renders on the ingress Gateway's shared listener is in a namespace
// the render labels for it, and no claim's namespace carries the label, so
// the listener can admit the label alone and every platform host still
// answer.
func TestSharedListenerNamespaces(t *testing.T) {
	problems, routes := sharedListenerProblems(t, filepath.Join("..", "deploy", "clusters"))
	for _, p := range problems {
		t.Error(p)
	}
	if len(routes) == 0 {
		t.Fatal("no route on the shared listener in the committed tree")
	}
	t.Logf("routes on the shared listener:\n%s", strings.Join(routes, "\n"))
}

// TestSharedListenerProblemsFindsAnUnlabelledRoute checks the check: a route
// on the shared listener in a namespace without the label, one in a namespace
// the render does not have, one that names the Gateway with no listener, and
// a labelled claim's namespace are each reported, and a labelled route and a
// route on a claim's zone are not.
func TestSharedListenerProblemsFindsAnUnlabelledRoute(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "example", "components", "x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ns := func(name, labels string) string {
		return "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: " + name + "\n  labels: {" + labels + "}\n"
	}
	route := func(namespace, name, parent string) string {
		return "apiVersion: gateway.networking.k8s.io/v1\nkind: HTTPRoute\nmetadata:\n  name: " + name + "\n  namespace: " + namespace +
			"\nspec:\n  parentRefs: [" + parent + "]\n"
	}
	shared := "{name: ingress, namespace: istio-ingress, sectionName: https}"
	docs := []string{
		"apiVersion: gateway.networking.k8s.io/v1\nkind: Gateway\nmetadata: {name: ingress, namespace: istio-ingress}\n" +
			"spec:\n  listeners: [{name: https, allowedRoutes: {namespaces: {from: All}}}]\n",
		ns("platform", "holos.run/ingress: platform"),
		ns("bare", ""),
		ns("claim", "holos.run/project: claim, holos.run/ingress: platform"),
		route("platform", "ok", shared),
		route("bare", "unlabelled", shared),
		route("bare", "no-section", "{name: ingress, namespace: istio-ingress}"),
		route("missing", "no-namespace", shared),
		route("claim", "zone", "{kind: ListenerSet, name: ingress-project-claim, namespace: istio-ingress, sectionName: claim}"),
	}
	if err := os.WriteFile(filepath.Join(dir, "all.yaml"), []byte(strings.Join(docs, "---\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	problems, routes := sharedListenerProblems(t, root)
	got := strings.Join(problems, "\n")
	for _, want := range []string{
		"HTTPRoute bare/unlabelled is on the shared listener, and its Namespace is not labelled",
		"HTTPRoute bare/no-section is on the shared listener, and its Namespace is not labelled",
		"HTTPRoute missing/no-namespace is on the shared listener, and the render has no Namespace missing",
		"the claim's namespace claim is labelled holos.run/ingress",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("problems %q lack %q", got, want)
		}
	}
	for _, unwanted := range []string{"platform/ok", "claim/zone"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("problems name %s: %q", unwanted, got)
		}
	}
	if want := 4; len(routes) != want {
		t.Errorf("found the routes %v, want %d", routes, want)
	}
}
