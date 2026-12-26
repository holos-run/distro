package rendertest

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// projectAccess evaluates what the lists in projectAccess give on marina. The lists
// are added to marina's own.
func projectAccess(t *testing.T, lists, expr string) ([]byte, error) {
	t.Helper()
	dir := module(t, map[string]string{"project_access_lists.cue": "package holos\n\nclusters: marina: projectAccess: " + lists + "\n"})
	cmd := exec.Command("cue", "export", "-t", "clusterName=marina", "./components/ingress-gateway", "-e", expr, "--out", "json")
	cmd.Dir = dir
	out, err := cmd.Output()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		return nil, fmt.Errorf("%w: %s", err, exit.Stderr)
	}
	return out, err
}

// TestProjectAccessMistakes checks that the render refuses a list that would do
// nothing without a word.
func TestProjectAccessMistakes(t *testing.T) {
	needsCue(t)
	t.Run("told", func(t *testing.T) {
		_, err := projectAccess(t, `{
			callers: {
				allow: [{project: "acme", serviceAccount: "web", service: "db"}]
				deny: [{project: "bad"}, {project: "acme", serviceAccount: "web", service: "queue"}]
			}
			addresses: deny: ["198.51.100.0/24", "2001:db8:1::/48"]
			projects: shop: {
				callers: allow: [
					{project: "bad", serviceAccount: "web", service: "db"},
					{project: "acme", serviceAccount: "web", service: "queue"},
					{project: "acme", serviceAccount: "other", service: "queue"},
					{project: "shop", serviceAccount: "web", service: "db"},
					{project: "istio-ingress", serviceAccount: "ingress-gateway", service: "web"},
				]
				callers: deny: [{project: "late", service: "db"}]
				addresses: allow: ["198.51.100.64/26", "192.0.2.1/24", "2001:db8:1:2::/64", "2001:db8:2::1/64", "0.0.0.0/0", "192.0.2.0/0", "::ffff:192.0.2.0/120"]
			}
			// An exception for one project of what every project allows is no mistake.
			projects: closed: {
				callers: deny: [{project: "acme"}]
				addresses: deny: ["192.0.2.0/24"]
			}
		}`, "holos")
		if err == nil {
			t.Fatal("the render takes them")
		}
		want := strings.Join([]string{
			"shop: the caller bad/web of db is allowed and denied",
			"shop: the caller acme/web of queue is allowed and denied",
			"shop: a project always calls itself",
			"shop: 192.0.2.1/24 is not the start of a block: write 192.0.2.0/24",
			"shop: 2001:db8:2::1/64 is not the start of a block: write 2001:db8:2::/64",
			"shop: 192.0.2.0/0 is not the start of a block: write 0.0.0.0/0",
			"shop: write ::ffff:192.0.2.0/120 as a block of IPv4 addresses",
			"shop: istio-ingress is the platform's, and no project",
			"shop: 198.51.100.64/26 is allowed and denied",
			"shop: 2001:db8:1:2::/64 is allowed and denied",
		}, "; ")
		if !strings.Contains(err.Error(), `"projectAccess of the cluster marina (clusters.cue): `+want+`"`) {
			t.Errorf("the render says\n%v\nwant\n%s", err, want)
		}
	})
	for what, lists := range map[string]string{
		"an allow without an app":      `callers: allow: [{project: "acme", service: "db"}]`,
		"an allow for the default one": `callers: allow: [{project: "acme", serviceAccount: "default", service: "db"}]`,
		"an allow without a service":   `callers: allow: [{project: "acme", serviceAccount: "web"}]`,
		"every project as a caller":    `callers: deny: [{project: "*"}]`,
		"an account with two dots":     `callers: deny: [{project: "acme", serviceAccount: "a..b"}]`,
		"an address without a length":  `addresses: deny: ["192.0.2.1"]`,
		"a name for an address":        `addresses: deny: ["example.com/24"]`,
	} {
		t.Run(what, func(t *testing.T) {
			if _, err := projectAccess(t, lists, "Capabilities.access.settings"); err == nil {
				t.Error("the lists take it")
			}
		})
	}
	t.Run("no program", func(t *testing.T) {
		dir := module(t, map[string]string{"project_access_lists.cue": "package holos\n\nclusters: treasury: projectAccess: addresses: deny: [\"192.0.2.0/24\"]\n"})
		cmd := exec.Command("cue", "export", "-t", "clusterName=treasury", "./components/ingress-gateway", "-e", "_ProjectAccess.mistakes", "--out", "json")
		cmd.Dir = dir
		if out, _ := cmd.CombinedOutput(); !strings.Contains(string(out), "pin the image capabilities.access") {
			t.Errorf("a cluster without the program takes the lists: %s", out)
		}
	})
}

// TestProjectAccessGuard gives capabilities-access its rights on an API server with
// Istio's own definitions, and writes as it.
func TestProjectAccessGuard(t *testing.T) {
	needsCue(t)
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd and kube-apiserver are missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	out, err := projectAccess(t, `addresses: deny: ["198.51.100.0/24"]`, "{access: Capabilities.access, guard: _ProjectAccess.resources}")
	if err != nil {
		t.Fatal(err)
	}
	type objects map[string]map[string]map[string]any
	var got struct {
		Access struct {
			Enabled   bool     `json:"enabled"`
			User      string   `json:"user"`
			Zones     []string `json:"zones"`
			Resources objects  `json:"resources"`
		} `json:"access"`
		Guard objects `json:"guard"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Access.Enabled || len(got.Access.Zones) != 4 || len(got.Guard) != 2 {
		t.Fatalf("on marina the program runs: %v, with the zones %v and %d kinds of the guard", got.Access.Enabled, got.Access.Zones, len(got.Guard))
	}
	domain, sites := got.Access.Zones[0], got.Access.Zones[1]

	s := startAPIServer(t, assets)
	s.create(findKind(t, committed(t, "istio-base"), "CustomResourceDefinition", "authorizationpolicies.security.istio.io"))
	waitFor(t, "the kind to be served", func() bool {
		code, _ := s.call("GET", "/apis/security.istio.io/v1/authorizationpolicies", nil, nil, false)
		return code == 200
	})
	for name, project := range map[string]string{"shop": "shop", "shop-data": "shop", "istio-ingress": "", "platform": "", "capabilities-access": ""} {
		o := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": name}}
		if project != "" {
			setLabel(o, "holos.run/project", project)
		}
		if name == "shop" {
			// What its owners let in.
			meta(o)["annotations"] = map[string]any{"holos.run/approved-access": "Addresses/192.0.2.0/24,App/acme/web/api 1767323045 *,App/acme/web/db 1767323045 GET+POST /orders /orders/*,App/kagent/web/db 1767323045 *"}
		}
		s.create(o)
	}
	for _, set := range []struct {
		api  string
		from objects
	}{{"rbac.authorization.k8s.io/v1", got.Access.Resources}, {"admissionregistration.k8s.io/v1", got.Guard}} {
		for kind, byName := range set.from {
			for name, o := range byName {
				o["kind"], o["apiVersion"] = kind, set.api
				if o["metadata"] == nil {
					o["metadata"] = map[string]any{}
				}
				meta(o)["name"] = name
				s.create(o)
			}
		}
	}

	program := &identity{user: got.Access.User, groups: []string{"system:serviceaccounts", "system:authenticated"}}
	policy := func(ns, name, spec string) map[string]any {
		t.Helper()
		var sp map[string]any
		if err := json.Unmarshal([]byte(spec), &sp); err != nil {
			t.Fatalf("%s: %v", spec, err)
		}
		return map[string]any{
			"apiVersion": "security.istio.io/v1", "kind": "AuthorizationPolicy", "spec": sp,
			"metadata": map[string]any{"namespace": ns, "name": name, "labels": map[string]any{"app.kubernetes.io/managed-by": "capabilities-access"}},
		}
	}
	// atWaypoint is a policy that goes with the project's waypoint.
	atWaypoint := func(name, spec string) map[string]any {
		o := policy("shop", name, spec)
		setLabel(o, "app.kubernetes.io/managed-by", "capabilities-access-waypoint")
		return o
	}
	const (
		ingress  = `"targetRefs":[{"group":"gateway.networking.k8s.io","kind":"Gateway","name":"ingress"}]`
		waypoint = `"targetRefs":[{"group":"gateway.networking.k8s.io","kind":"Gateway","name":"waypoint"}]`
		service  = `"targetRefs":[{"group":"","kind":"Service","name":"db"}]`
		pods     = `"selector":{"matchLabels":{"app":"db"}}`
		other    = `{"source":{"principals":["cluster.local/ns/acme/sa/web"]}}`
		own      = `{"from":[{"source":{"namespaces":["shop"]}}]}`
	)
	blocks := func(target, action, names, rest string) string {
		return `{` + target + `,"action":"` + action + `","rules":[{"from":[{"source":{"remoteIpBlocks":["198.51.100.0/24"]` + rest + `}}],"when":[{"key":"connection.sni","values":[` + names + `]}]}]}`
	}
	shop := `"*.shop.` + domain + `","*.shop.` + sites + `"`
	gate := blocks(ingress, "DENY", shop, "")
	denies := func(target, from string) string {
		return `{` + target + `"action":"DENY","rules":[{"from":[` + from + `]}]}`
	}
	allows := func(target, from string) string {
		return `{` + target + `"action":"ALLOW","rules":[` + own + `,{"from":[` + from + `],"to":[{"operation":{"ports":["5432"]}}]}]}`
	}
	const gateway = `{"source":{"principals":["cluster.local/ns/istio-ingress/sa/ingress-gateway"]}}`
	lets := func(target, from string) string {
		return `{` + target + `,"action":"ALLOW","rules":[{"from":[` + from + `]}]}`
	}
	// opens is the policy of an app that an owner let in.
	opens := func(target, from, to string) map[string]any {
		return policy("shop", "platform-approved-acme-db-0123abcd", `{`+target+`,"action":"ALLOW","rules":[{"from":[`+from+`]`+to+`}]}`)
	}
	const orders = `,"to":[{"operation":{"methods":["GET","POST"],"paths":["/orders","/orders/*"]}}]`
	api := strings.Replace(service, `"db"`, `"api"`, 1)
	ofProject := `{` + waypoint + `,"action":"ALLOW","rules":[` + own + `]}`
	unlabelled := policy("istio-ingress", "project-addresses-shop", gate)
	delete(meta(unlabelled), "labels")
	dry := policy("shop", "platform-denied-pods", denies("", other))
	meta(dry)["annotations"] = map[string]any{"istio.io/dry-run": "true"}
	waitFor(t, "the guard", func() bool {
		o := policy("platform", "platform-denied-pods", denies("", other))
		code, _ := s.call("POST", objectPath(o, false), o, program, true)
		return code == 403
	})
	const (
		name    = "and no other"
		address = "each by the address of the client"
		callers = "names each caller"
		itself  = "never denies a project its own calls"
		label   = "writes only policies that have the label"
		carried = "lets the project itself in at its waypoint"
		word    = "that an owner of this project approved"
	)
	for _, c := range []struct {
		what  string
		o     map[string]any
		words string
	}{
		{"blocks of a project", policy("istio-ingress", "project-addresses-shop", gate), ""},
		{"blocks to leave open", policy("istio-ingress", "project-addresses-shop", strings.Replace(gate, "remoteIpBlocks", "notRemoteIpBlocks", 1)), ""},
		{"a denied caller", policy("shop", "platform-denied-pods", denies("", other)), ""},
		{"a denied project", policy("shop", "platform-denied-waypoint", denies(waypoint+",", `{"source":{"namespaces":["acme"]}}`)), ""},
		{"a denied caller of a service", policy("shop", "platform-denied-pods-db", denies(pods+",", other)), ""},
		{"an allowed caller", policy("shop", "platform-allowed-pods-db", allows(pods+",", other)), ""},
		{"an allowed caller at a waypoint", policy("shop", "platform-allowed-waypoint-db", allows(service+",", other)), ""},

		{"the project at its waypoint", atWaypoint("platform-waypoint", ofProject), ""},
		{"the Gateway at a service", atWaypoint("platform-waypoint-callers-db", lets(service, gateway)), ""},
		{"a namespace of the platform at a port of a service", atWaypoint("platform-waypoint-callers-db", `{`+service+`,"action":"ALLOW","rules":[{"from":[{"source":{"namespaces":["istio-ingress"]}}],"to":[{"operation":{"ports":["80"]}}]}]}`), ""},

		{"an app that an owner let in", opens(service, other, orders), ""},
		{"an app that an owner let in at every path", opens(api, other, ""), ""},

		{"an app that no owner let in", opens(service, strings.Replace(other, "acme", "bad", 1), orders), word},
		{"another app of the project", opens(service, strings.Replace(other, "sa/web", "sa/old", 1), orders), word},
		{"an app at another service", opens(strings.Replace(service, `"db"`, `"web"`, 1), other, orders), word},
		{"an app with every path", opens(service, other, ""), word},
		{"an app with another method", opens(service, other, strings.Replace(orders, "POST", "PUT", 1)), word},
		{"an app with one path more", opens(service, other, strings.Replace(orders, `"/orders",`, `"/admin","/orders",`, 1)), word},
		{"an app with other hosts beside", opens(service, other, strings.Replace(orders, `"paths"`, `"hosts":["x"],"paths"`, 1)), callers},
		{"an app with a port beside", opens(service, other, strings.Replace(orders, `"paths"`, `"ports":["80"],"paths"`, 1)), word},
		{"an app with two operations", opens(service, other, strings.Replace(orders, `[{"operation"`, `[{"operation":{"paths":["/admin"]}},{"operation"`, 1)), word},
		{"two apps in one", opens(service, other+`,`+strings.Replace(other, "acme", "bad", 1), orders), word},
		{"a whole project", opens(service, `{"source":{"namespaces":["acme"]}}`, orders), word},
		{"an app at the pods", opens(pods, other, orders), word},
		{"an app at the whole waypoint", opens(waypoint, other, orders), word},
		{"a namespace of the platform that an owner let in", opens(service, strings.Replace(other, "acme", "kagent", 1), ""), callers},

		{"without the label", unlabelled, label},
		{"the project at its waypoint, with the label of the lists", policy("shop", "platform-waypoint", ofProject), label},
		{"a denied caller with the label of the waypoint", atWaypoint("platform-denied-pods", denies("", other)), label},
		{"another project at the whole waypoint", atWaypoint("platform-waypoint", lets(waypoint, `{"source":{"namespaces":["acme"]}}`)), carried},
		{"the project at another Gateway", atWaypoint("platform-waypoint", strings.Replace(ofProject, `"waypoint"`, `"other"`, 1)), carried},
		{"a deny at the waypoint", atWaypoint("platform-waypoint", strings.Replace(ofProject, `"ALLOW"`, `"DENY"`, 1)), carried},
		{"the Gateway at another service", atWaypoint("platform-waypoint-callers-web", lets(service, gateway)), carried},
		{"the Gateway at the whole waypoint", atWaypoint("platform-waypoint-callers-waypoint", lets(waypoint, gateway)), carried},
		{"everybody at a service", atWaypoint("platform-waypoint-callers-db", `{`+service+`,"action":"ALLOW","rules":[{}]}`), callers},
		{"every caller at a service", atWaypoint("platform-waypoint-callers-db", lets(service, `{"source":{"principals":["*"]}}`)), callers},
		{"another name at the Gateway", policy("istio-ingress", "public-upload-sources", gate), name},
		{"another name in a project", policy("shop", "refuse-other-projects", denies("", other)), name},
		{"a namespace of the platform", policy("platform", "platform-denied-pods", denies("", other)), name},
		{"a namespace that is not the project's own", policy("shop-data", "platform-denied-pods", denies("", other)), name},
		{"an allow at the Gateway", policy("istio-ingress", "project-addresses-shop", blocks(ingress, "ALLOW", shop, "")), address},
		{"another Gateway", policy("istio-ingress", "project-addresses-shop", blocks(strings.Replace(ingress, `"ingress"`, `"public"`, 1), "DENY", shop, "")), address},
		{"the names of another project", policy("istio-ingress", "project-addresses-shop", blocks(ingress, "DENY", `"*.acme.`+domain+`"`, "")), address},
		{"the platform's names", policy("istio-ingress", "project-addresses-shop", blocks(ingress, "DENY", `"*.`+domain+`"`, "")), address},
		{"no name", policy("istio-ingress", "project-addresses-shop", `{`+ingress+`,"action":"DENY","rules":[{"from":[{"source":{"remoteIpBlocks":["0.0.0.0/0"]}}]}]}`), address},
		{"the address of the connection", policy("istio-ingress", "project-addresses-shop", strings.Replace(gate, "remoteIpBlocks", "ipBlocks", 1)), address},
		{"a host beside", policy("istio-ingress", "project-addresses-shop", strings.Replace(gate, `"when":`, `"to":[{"operation":{"hosts":["x"]}}],"when":`, 1)), address},
		{"no target", policy("istio-ingress", "project-addresses-shop", strings.Replace(gate, ingress+",", "", 1)), address},
		{"a zone of every project", policy("istio-ingress", "project-addresses-sites", blocks(ingress, "DENY", `"*.sites.`+domain+`"`, "")), name},
		{"the platform's agents", policy("istio-ingress", "project-addresses-kagent", blocks(ingress, "DENY", `"*.kagent.`+got.Access.Zones[3]+`"`, "")), name},
		{"a policy that only logs", dry, "none that only logs"},
		{"a deny of the platform's Gateway", policy("shop", "platform-denied-pods", denies("", `{"source":{"principals":["cluster.local/ns/istio-ingress/sa/ingress-gateway"]}}`)), callers},
		{"a deny of a namespace of the platform", policy("shop", "platform-denied-pods", denies("", `{"source":{"namespaces":["kube-system"]}}`)), callers},
		{"a rule for everybody", policy("shop", "platform-denied-pods", `{"action":"DENY","rules":[{}]}`), callers},
		{"every caller", policy("shop", "platform-allowed-pods-db", allows(pods+",", `{"source":{"principals":["*"]}}`)), callers},
		{"every other caller", policy("shop", "platform-denied-pods", denies("", `{"source":{"notNamespaces":["shop"]}}`)), callers},
		{"no rule", policy("shop", "platform-allowed-pods-db", `{`+pods+`,"action":"ALLOW"}`), callers},
		{"a deny of the project", policy("shop", "platform-denied-pods", denies("", `{"source":{"namespaces":["shop"]}}`)), itself},
		{"a deny of an app of the project", policy("shop", "platform-denied-pods", denies("", `{"source":{"principals":["cluster.local/ns/shop/sa/web"]}}`)), itself},
		{"an allow without the project", policy("shop", "platform-allowed-pods-db", strings.Replace(allows(pods+",", other), own+",", "", 1)), itself},
		{"an allow for the whole project", policy("shop", "platform-allowed-pods-db", allows("", other)), itself},
		{"an allow at the whole waypoint", policy("shop", "platform-allowed-waypoint-db", allows(waypoint+",", other)), itself},
		{"an allow with a name of a deny", policy("shop", "platform-denied-pods-db", allows(pods+",", other)), itself},
	} {
		code, body := s.call("POST", objectPath(c.o, false), c.o, program, true)
		if ok := code == 201; ok != (c.words == "") || !ok && !strings.Contains(body, c.words) {
			t.Errorf("%s: %d %s; want %q", c.what, code, body, c.words)
		}
	}

	// It takes away its own policies, and no other.
	made := policy("istio-ingress", "project-addresses-shop", gate)
	if code, body := s.call("POST", objectPath(made, false), made, program, false); code != 201 {
		t.Fatalf("%d %s", code, body)
	}
	// A change is held as a new policy is.
	is := s.get(made)
	is["spec"] = policy("", "", blocks(ingress, "DENY", `"*.`+domain+`"`, ""))["spec"]
	if code, body := s.call("PUT", objectPath(is, true), is, program, false); code == 200 || !strings.Contains(body, address) {
		t.Errorf("a change to the platform's names: %d %s", code, body)
	}
	if code, body := s.call("DELETE", objectPath(made, true), nil, program, false); code != 200 {
		t.Errorf("a deletion: %d %s", code, body)
	}
	for _, o := range []map[string]any{policy("istio-ingress", "public-upload-sources", gate), policy("shop", "refuse-other-projects", denies("", other))} {
		// The rule is for the program alone, so another user makes these.
		if code, body := s.call("POST", objectPath(o, false), o, nil, false); code != 201 {
			t.Fatalf("somebody else: %d %s", code, body)
		}
		if code, body := s.call("DELETE", objectPath(o, true), nil, program, false); code != 403 {
			t.Errorf("the program deletes %s: %d %s", objectKey(o), code, body)
		}
	}
}
