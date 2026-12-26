package rendertest

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	productionLabel  = "holos.run/production"
	productionSource = "holos.run/production-source"
	productionState  = "holos.run/production-state"
	projectsUser     = "system:serviceaccount:capabilities-projects:capabilities-projects"
	demoSource       = "https://github.com/acme/demo main deploy"
)

// TestProductionRules loads the rules of a production project from marina's
// render into a real API server, and writes in a production project and in
// another one: as its people, by hand and with a token of its ServiceAccounts, as
// Argo CD, as the platform's programs and as the platform team.
//
// Everybody holds cluster-admin there, so each refusal is a rule's.
func TestProductionRules(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)

	s.create(findKind(t, committed(t, "argocd"), "CustomResourceDefinition", "applications.argoproj.io"))
	for group, kinds := range map[string]map[string]string{
		"capabilities.holos.run": {"Workload": "workloads", "Database": "databases"},
		"api.kagent.dev":         {"Agent": "agents"},
		"postgresql.cnpg.io":     {"Cluster": "clusters"},
		"later.example.com":      {"Widget": "widgets"},
	} {
		for kind, plural := range kinds {
			o := kindCRD(kind, plural)
			meta(o)["name"] = plural + "." + group
			spec := o["spec"].(map[string]any)
			spec["group"], spec["scope"] = group, "Namespaced"
			s.create(o)
		}
	}
	for _, path := range []string{"argoproj.io/v1alpha1/applications", "capabilities.holos.run/v1alpha1/workloads", "capabilities.holos.run/v1alpha1/databases", "api.kagent.dev/v1alpha1/agents", "postgresql.cnpg.io/v1alpha1/clusters", "later.example.com/v1alpha1/widgets"} {
		waitFor(t, path+" to be served", func() bool {
			code, _ := s.call("GET", "/apis/"+path, nil, nil, false)
			return code == 200
		})
	}
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	namespace := func(name, source string) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{
			"name": name, "labels": map[string]any{"holos.run/project": name}, "annotations": map[string]any{productionSource: source},
		}}
	}
	for _, n := range []string{"prod", "test"} {
		source := ""
		if n == "prod" {
			source = demoSource
		}
		s.create(namespace(n, source))
	}

	object := func(apiVersion, kind, ns, name string, more map[string]any) map[string]any {
		o := map[string]any{"apiVersion": apiVersion, "kind": kind, "metadata": map[string]any{"name": name, "namespace": ns}}
		for k, v := range more {
			o[k] = v
		}
		return o
	}
	container := []any{map[string]any{"name": "web", "image": "example.com/web:1"}}
	deployment := func(ns, name string, labels map[string]any) map[string]any {
		labels["app"] = name
		return object("apps/v1", "Deployment", ns, name, map[string]any{"spec": map[string]any{
			"selector": map[string]any{"matchLabels": map[string]any{"app": name}},
			"template": map[string]any{"metadata": map[string]any{"labels": labels}, "spec": map[string]any{"containers": container}},
		}})
	}
	named := func(name string) map[string]any { return map[string]any{"app.kubernetes.io/name": name} }
	pod := func(ns, name string) map[string]any {
		return object("v1", "Pod", ns, name, map[string]any{"spec": map[string]any{"containers": container}})
	}
	job := func(ns, name string) map[string]any {
		return object("batch/v1", "Job", ns, name, map[string]any{"spec": map[string]any{"template": map[string]any{"spec": map[string]any{"restartPolicy": "Never", "containers": container}}}})
	}
	spec := func(v map[string]any) map[string]any { return map[string]any{"spec": v} }
	application := func(ns, name string) map[string]any {
		return object("argoproj.io/v1alpha1", "Application", ns, name, spec(map[string]any{
			"project":     "project-" + ns,
			"destination": map[string]any{"server": "https://kubernetes.default.svc", "namespace": ns},
			"source":      map[string]any{"repoURL": "https://github.com/acme/demo", "targetRevision": "main", "path": "deploy", "directory": map[string]any{"recurse": true}},
			"syncPolicy":  map[string]any{"automated": map[string]any{"prune": true, "selfHeal": true}},
		}))
	}
	for _, ns := range []string{"prod", "test"} {
		for _, o := range []map[string]any{
			deployment(ns, "web", named("web")), pod(ns, "web-1"), application(ns, "resources"),
			object("capabilities.holos.run/v1alpha1", "Database", ns, "db", spec(map[string]any{"size": "small"})),
			object("postgresql.cnpg.io/v1alpha1", "Cluster", ns, "db", spec(map[string]any{"instances": 1})),
			object("api.kagent.dev/v1alpha1", "Agent", ns, "in-git", spec(map[string]any{"x": "y"})),
			object("v1", "ServiceAccount", ns, "web", nil),
			object("v1", "PersistentVolumeClaim", ns, "data", spec(map[string]any{"accessModes": []any{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]any{"storage": "1Gi"}}})),
		} {
			s.create(o)
		}
	}
	for _, o := range committed(t, "console-project-root") {
		if name, _ := meta(o)["name"].(string); strings.HasPrefix(name, "project-production") || name == "project-root-applications" {
			s.create(o)
		}
	}

	owner := identity{user: "oidc:ann@example.com", groups: []string{"oidc:/projects/prod/roles/owner", "system:authenticated"}}
	siteOwner := identity{user: "oidc:jeff@example.com", groups: []string{"oidc:/platform/owners", "system:authenticated"}}
	account := func(ns, name string) identity {
		return identity{user: "system:serviceaccount:" + ns + ":" + name, groups: []string{"system:serviceaccounts", "system:authenticated"}}
	}
	argo, kro, program := account("argocd", "argocd-application-controller"), account("kro", "kro"), account("capabilities-projects", "capabilities-projects")
	if program.user != projectsUser {
		t.Fatal(program.user)
	}
	replicas, worker, kagent := account("kube-system", "replicaset-controller"), account("capabilities", "capabilities-controller"), account("kagent", "kagent-controller")

	// call makes one request, dry run unless real, and checks that it is admitted,
	// or refused with a message that holds refuse.
	call := func(t *testing.T, method, path string, body any, id identity, refuse string, real bool) {
		t.Helper()
		code, msg := s.call(method, path, body, &id, !real)
		refused := code == 403 || code == 422
		switch {
		case refuse == "" && refused:
			t.Errorf("refused with %d %s; want admitted", code, msg)
		case refuse == "" && code >= 300 && !strings.Contains(path, "/exec") && !strings.Contains(path, "/portforward"):
			t.Errorf("%d %s", code, msg)
		case refuse != "" && !refused:
			t.Errorf("not refused: %d %s; want %q", code, tail(msg, 3), refuse)
		case refuse != "" && !strings.Contains(msg, refuse):
			t.Errorf("refused with %d %q; want %q", code, msg, refuse)
		}
	}

	// The mark.
	change := func(ns string, set func(o map[string]any)) map[string]any {
		o := s.get(namespace(ns, ""))
		set(o)
		return o
	}
	prod := objectPath(namespace("prod", ""), true)
	mark := func(o map[string]any) {
		setLabel(o, productionLabel, "true")
		setAnnotation(o, productionState, "Production")
	}
	waitFor(t, "the rules of the mark to hold", func() bool {
		code, msg := s.call("PUT", prod, change("prod", mark), &siteOwner, true)
		return code == 403 && strings.Contains(msg, "'project-production-mark'")
	})
	waitFor(t, "the rule of the program to hold", func() bool {
		o := change("prod", func(o map[string]any) { setLabel(o, "a", "b") })
		code, msg := s.call("PUT", prod, o, &program, true)
		return code == 403 && strings.Contains(msg, "'project-production-marker'")
	})
	source := func(v string) func(map[string]any) {
		return func(o map[string]any) { setAnnotation(o, productionSource, v) }
	}
	for name, c := range map[string]struct {
		id     identity
		set    func(o map[string]any)
		refuse string
	}{
		"an owner marks":                                     {owner, mark, "Only capabilities-projects writes"},
		"Argo CD marks":                                      {argo, mark, "Only capabilities-projects writes"},
		"an owner asks":                                      {owner, source("https://github.com/acme/x main y"), "Only Git makes Namespace prod production"},
		"the platform team ends it by hand":                  {siteOwner, source(""), "Only Git makes Namespace prod production"},
		"the program asks":                                   {program, source(""), "Namespace prod"},
		"Argo CD asks":                                       {argo, source("platform"), ""},
		"KRO asks, for a project that is no root":            {kro, source("platform"), "Only Git makes Namespace prod production"},
		"KRO asks, for a root":                               {kro, func(o map[string]any) { source("platform")(o); setLabel(o, "console.holos.run/project-root", "prod") }, ""},
		"the platform team changes something else":           {siteOwner, func(o map[string]any) { setLabel(o, "a", "b") }, ""},
		"the program changes something else beside the mark": {program, func(o map[string]any) { mark(o); setAnnotation(o, "a", "b") }, "may change only"},
	} {
		t.Run("mark/"+name, func(t *testing.T) { call(t, "PUT", prod, change("prod", c.set), c.id, c.refuse, false) })
	}
	t.Run("mark/the program marks no other namespace", func(t *testing.T) {
		other := namespace("kube-public", "")
		o := s.get(other)
		mark(o)
		call(t, "PUT", objectPath(other, true), o, program, "it marks the namespace of a project", false)
	})
	call(t, "PUT", prod, change("prod", mark), program, "", true)

	waitFor(t, "the rules of production to hold", func() bool {
		o := pod("prod", "x")
		code, msg := s.call("POST", objectPath(o, false), o, &owner, true)
		return code == 403 && strings.Contains(msg, "'project-production'")
	})
	waitFor(t, "the rule of Argo CD's Deployments to hold", func() bool {
		o := deployment("prod", "x", map[string]any{})
		code, msg := s.call("POST", objectPath(o, false), o, &argo, true)
		return code == 403 && strings.Contains(msg, "'project-production-from-git'")
	})

	const byHand = "there by hand. A change gets there when it is merged in Git: the branch main of https://github.com/acme/demo, under deploy."
	workload := func(ns string) map[string]any {
		return object("capabilities.holos.run/v1alpha1", "Workload", ns, "new", spec(map[string]any{"image": "x"}))
	}
	agent := func(ns string) map[string]any {
		return object("api.kagent.dev/v1alpha1", "Agent", ns, "a", spec(map[string]any{"x": "y"}))
	}
	widget := func(ns string) map[string]any {
		return object("later.example.com/v1alpha1", "Widget", ns, "w", nil)
	}
	secret := func(ns, kind string) map[string]any {
		return object("v1", "Secret", ns, "s", map[string]any{"type": kind, "metadata": map[string]any{"name": "s", "namespace": ns, "annotations": map[string]any{"kubernetes.io/service-account.name": "web"}}})
	}
	service := func(ns string) map[string]any {
		return object("v1", "Service", ns, "web", spec(map[string]any{"ports": []any{map[string]any{"port": 80}}}))
	}
	config := func(ns string) map[string]any { return object("v1", "ConfigMap", ns, "c", nil) }
	// The proxy of a tool server makes its server's StatefulSet and Services itself.
	stateful := func(name string) map[string]any {
		o := deployment("prod", name, named(name))
		o["kind"] = "StatefulSet"
		return o
	}
	headless := func(name string) map[string]any {
		o := service("prod")
		meta(o)["name"] = name
		return o
	}
	proxy := account("prod", "orders-proxy-runner")
	proxy.extra = map[string]string{"authentication.kubernetes.io/pod-name": "orders-7d9f-x"}
	noPod := account("prod", "orders-proxy-runner")
	otherPod := noPod
	otherPod.extra = map[string]string{"authentication.kubernetes.io/pod-name": "web-7d9f-x"}
	elsewhere := account("test", "orders-proxy-runner")
	elsewhere.extra = proxy.extra

	// What a person makes. Each is admitted in the project that is not production.
	for name, c := range map[string]struct {
		make   func(ns string) map[string]any
		refuse string
	}{
		"a Workload":               {workload, "create workloads new " + byHand},
		"a Deployment":             {func(ns string) map[string]any { return deployment(ns, "new", named("new")) }, byHand},
		"a Job":                    {func(ns string) map[string]any { return job(ns, "j") }, byHand},
		"a Pod":                    {func(ns string) map[string]any { return pod(ns, "p") }, byHand},
		"an agent":                 {agent, byHand},
		"a kind nobody thought of": {widget, byHand},
		"an Application":           {func(ns string) map[string]any { return application(ns, "second") }, byHand},
		"a Secret":                 {func(ns string) map[string]any { return secret(ns, "Opaque") }, ""},
		"a Secret with a token":    {func(ns string) map[string]any { return secret(ns, "kubernetes.io/service-account-token") }, "make a token of a ServiceAccount"},
		"a Service":                {service, byHand},
		"a ConfigMap":              {config, byHand},
		"a ServiceAccount":         {func(ns string) map[string]any { return object("v1", "ServiceAccount", ns, "new", nil) }, byHand},
	} {
		t.Run("a person makes "+name, func(t *testing.T) {
			o := c.make("test")
			call(t, "POST", objectPath(o, false), o, owner, "", false)
			o = c.make("prod")
			call(t, "POST", objectPath(o, false), o, owner, c.refuse, false)
			// With a token of a ServiceAccount of the project, and of another project.
			call(t, "POST", objectPath(o, false), o, account("prod", "web"), c.refuse, false)
			call(t, "POST", objectPath(o, false), o, account("test", "web"), c.refuse, false)
			// A form of the console, which writes as the person.
			form := owner
			form.extra = map[string]string{"delegated.holos.run/project": "prod", "delegated.holos.run/kind": strings.ToLower(o["kind"].(string)) + "s"}
			call(t, "POST", objectPath(o, false), o, form, c.refuse, false)
			// The platform team's way in.
			call(t, "POST", objectPath(o, false), o, siteOwner, "", false)
			// It is not the console or a connector.
			for _, extra := range []string{"api.holos.run/client", "delegated.holos.run/project"} {
				page := siteOwner
				page.extra = map[string]string{extra: "prod"}
				call(t, "POST", objectPath(o, false), o, page, strings.ReplaceAll(c.refuse, "ann@", "jeff@"), false)
			}
		})
	}

	// What there is.
	web, db := deployment("prod", "web", map[string]any{}), object("capabilities.holos.run/v1alpha1", "Database", "prod", "db", nil)
	inGit := object("api.kagent.dev/v1alpha1", "Agent", "prod", "in-git", nil)
	pvc := object("v1", "PersistentVolumeClaim", "prod", "data", nil)
	edited := func(o map[string]any, set func(o map[string]any)) map[string]any {
		o = s.get(o)
		set(o)
		return o
	}
	scale := func(o map[string]any) { o["spec"].(map[string]any)["replicas"] = 3 }
	for name, c := range map[string]struct {
		method, path string
		body         any
		id           identity
		refuse       string
	}{
		"a person changes a Deployment": {"PUT", objectPath(web, true), edited(web, scale), owner, byHand},
		"a person labels a Deployment":  {"PUT", objectPath(web, true), edited(web, func(o map[string]any) { setLabel(o, "a", "b") }), owner, byHand},
		"a person deletes a Database":   {"DELETE", objectPath(db, true), nil, owner, byHand},
		"a person deletes a pod":        {"DELETE", objectPath(pod("prod", "web-1"), true), nil, owner, byHand},
		"a person deletes a volume":     {"DELETE", objectPath(pvc, true), nil, owner, byHand},
		"a person scales":               {"PUT", objectPath(web, true) + "/scale", map[string]any{"apiVersion": "autoscaling/v1", "kind": "Scale", "metadata": map[string]any{"name": "web", "namespace": "prod"}, "spec": map[string]any{"replicas": 3}}, owner, "update deployments/scale web " + byHand},
		"a person evicts":               {"POST", objectPath(pod("prod", "web-1"), true) + "/eviction", map[string]any{"apiVersion": "policy/v1", "kind": "Eviction", "metadata": map[string]any{"name": "web-1", "namespace": "prod"}}, owner, byHand},
		"a person takes a token":        {"POST", objectPath(object("v1", "ServiceAccount", "prod", "web", nil), true) + "/token", map[string]any{"apiVersion": "authentication.k8s.io/v1", "kind": "TokenRequest", "spec": map[string]any{"audiences": []any{"x"}}}, owner, byHand},
		"a person opens a shell":        {"POST", objectPath(pod("prod", "web-1"), true) + "/exec?command=ls&stdout=true", nil, owner, "open a shell in pods/exec web-1"},
		"a person attaches":             {"POST", objectPath(pod("prod", "web-1"), true) + "/attach?stdout=true", nil, owner, "open a shell in"},
		"a person adds an ephemeral container": {"PUT", objectPath(pod("prod", "web-1"), true) + "/ephemeralcontainers", edited(pod("prod", "web-1"), func(o map[string]any) {
			o["spec"].(map[string]any)["ephemeralContainers"] = []any{map[string]any{"name": "d", "image": "x", "terminationMessagePolicy": "File", "imagePullPolicy": "Always"}}
		}), owner, "add a container to it"},
		"the platform team opens a shell":        {"POST", objectPath(pod("prod", "web-1"), true) + "/exec?command=ls&stdout=true", nil, siteOwner, ""},
		"a person opens a shell elsewhere":       {"POST", objectPath(pod("test", "web-1"), true) + "/exec?command=ls&stdout=true", nil, owner, ""},
		"a person forwards a port":               {"POST", objectPath(pod("prod", "web-1"), true) + "/portforward?ports=80", nil, owner, ""},
		"a person asks what they may do":         {"POST", "/apis/authorization.k8s.io/v1/namespaces/prod/localsubjectaccessreviews", map[string]any{"apiVersion": "authorization.k8s.io/v1", "kind": "LocalSubjectAccessReview", "metadata": map[string]any{"namespace": "prod"}, "spec": map[string]any{"user": "x", "resourceAttributes": map[string]any{"namespace": "prod", "verb": "get", "resource": "pods"}}}, owner, ""},
		"Argo CD changes a Deployment":           {"PUT", objectPath(web, true), edited(web, scale), argo, ""},
		"Argo CD deletes a Database":             {"DELETE", objectPath(db, true), nil, argo, ""},
		"Argo CD makes a Workload":               {"POST", objectPath(workload("prod"), false), workload("prod"), argo, ""},
		"Argo CD makes a Service":                {"POST", objectPath(service("prod"), false), service("prod"), argo, ""},
		"Argo CD makes a ConfigMap":              {"POST", objectPath(config("prod"), false), config("prod"), argo, ""},
		"Argo CD makes a Deployment, not named":  {"POST", objectPath(web, false), deployment("prod", "new", map[string]any{}), argo, "the pods of Deployment new must have the label app.kubernetes.io/name"},
		"Kubernetes makes a pod":                 {"POST", objectPath(pod("prod", "x"), false), pod("prod", "web-2"), replicas, ""},
		"a controller of the platform makes one": {"POST", objectPath(web, false), deployment("prod", "made", map[string]any{}), worker, ""},
		"kagent makes an agent for a person":     {"POST", objectPath(agent("prod"), false), agent("prod"), kagent, "create agents a there for a person."},
		"kagent changes an agent for a person":   {"PUT", objectPath(inGit, true), edited(inGit, func(o map[string]any) { o["spec"].(map[string]any)["x"] = "z" }), kagent, "update agents in-git there for a person."},
		"kagent deletes an agent for a person":   {"DELETE", objectPath(inGit, true), nil, kagent, "delete agents in-git there for a person."},
		"kagent writes a finalizer":              {"PUT", objectPath(inGit, true), edited(inGit, func(o map[string]any) { meta(o)["finalizers"] = []any{"kagent.dev/x"} }), kagent, ""},
		"a proxy makes its server":               {"POST", objectPath(stateful("orders"), false), stateful("orders"), proxy, ""},
		"a proxy makes its Service":              {"POST", objectPath(headless("mcp-orders"), false), headless("mcp-orders"), proxy, ""},
		"a proxy makes its headless Service":     {"POST", objectPath(headless("mcp-orders-headless"), false), headless("mcp-orders-headless"), proxy, ""},
		"a proxy makes another's server":         {"POST", objectPath(stateful("other"), false), stateful("other"), proxy, byHand},
		"a proxy makes another Service":          {"POST", objectPath(headless("web2"), false), headless("web2"), proxy, byHand},
		"a proxy makes a Deployment":             {"POST", objectPath(web, false), deployment("prod", "orders", named("orders")), proxy, byHand},
		"a person with the token of a proxy":     {"POST", objectPath(stateful("orders"), false), stateful("orders"), noPod, byHand},
		"a proxy's token of another pod":         {"POST", objectPath(stateful("orders"), false), stateful("orders"), otherPod, byHand},
		"a proxy of another project":             {"POST", objectPath(stateful("orders"), false), stateful("orders"), elsewhere, byHand},
		"a proxy opens a shell":                  {"POST", objectPath(pod("prod", "web-1"), true) + "/exec?command=ls&stdout=true", nil, proxy, "open a shell in"},
		"a proxy attaches to another pod":        {"POST", objectPath(pod("prod", "web-1"), true) + "/attach?stdout=true", nil, proxy, "open a shell in"},
		"kagent makes one elsewhere":             {"POST", objectPath(agent("test"), false), agent("test"), kagent, ""},
	} {
		t.Run(name, func(t *testing.T) {
			// A connection has no dry run. None of these pods runs, so none is made.
			connect := strings.Contains(c.path, "/pods/web-1/") && strings.Contains(c.path, "?")
			call(t, c.method, c.path, c.body, c.id, c.refuse, connect)
		})
	}

	// The project's Application.
	app := application("prod", "resources")
	app = s.get(app)
	app["status"] = map[string]any{"sync": map[string]any{"status": "Synced"}}
	call(t, "PUT", objectPath(app, true), app, argo, "", true)
	for name, c := range map[string]struct {
		set    func(o map[string]any)
		refuse string
	}{
		"another branch": {func(o map[string]any) {
			o["spec"].(map[string]any)["source"].(map[string]any)["targetRevision"] = "dev"
		}, "change Application resources"},
		"no prune":           {func(o map[string]any) { delete(o["spec"].(map[string]any), "syncPolicy") }, "change Application resources"},
		"its status":         {func(o map[string]any) { o["status"].(map[string]any)["sync"].(map[string]any)["status"] = "OutOfSync" }, "change Application resources"},
		"to skip its work":   {func(o map[string]any) { setAnnotation(o, "argocd.argoproj.io/skip-reconcile", "true") }, "change Application resources"},
		"a refresh":          {func(o map[string]any) { setAnnotation(o, "argocd.argoproj.io/refresh", "normal") }, ""},
		"a sync":             {func(o map[string]any) { o["operation"] = map[string]any{"sync": map[string]any{"prune": true}} }, ""},
		"a sync of a commit": {func(o map[string]any) { o["operation"] = map[string]any{"sync": map[string]any{"revision": "0123"}} }, "change Application resources"},
		"a sync of a source": {func(o map[string]any) {
			o["operation"] = map[string]any{"sync": map[string]any{"source": map[string]any{"repoURL": "https://github.com/acme/x"}}}
		}, "change Application resources"},
	} {
		t.Run("a person sets on the Application "+name, func(t *testing.T) {
			call(t, "PUT", objectPath(app, true), edited(app, c.set), owner, c.refuse, false)
		})
	}

	// CloudNativePG's pods run as a ServiceAccount of the project.
	cluster := object("postgresql.cnpg.io/v1alpha1", "Cluster", "prod", "db", nil)
	own := account("prod", "db")
	call(t, "PUT", objectPath(cluster, true), edited(cluster, func(o map[string]any) { meta(o)["finalizers"] = []any{"cnpg.io/x"} }), own, "", false)
	call(t, "PUT", objectPath(cluster, true), edited(cluster, func(o map[string]any) { o["spec"].(map[string]any)["instances"] = 2 }), own, byHand, false)

	// Without a mark nothing is held.
	call(t, "PUT", prod, change("prod", source("")), argo, "", true)
	call(t, "PUT", prod, change("prod", func(o map[string]any) {
		delete(meta(o)["labels"].(map[string]any), productionLabel)
		delete(meta(o)["annotations"].(map[string]any), productionState)
	}), program, "", true)
	waitFor(t, "the project to be open again", func() bool {
		o := pod("prod", "x")
		code, _ := s.call("POST", objectPath(o, false), o, &owner, true)
		return code == 201
	})
}

// TestProductionRender holds what a claim and a cluster say to what the
// namespace carries.
func TestProductionRender(t *testing.T) {
	if _, err := exec.LookPath("cue"); err != nil {
		if os.Getenv("RENDERTEST_TOOLS") == "1" {
			t.Fatal("RENDERTEST_TOOLS=1 and no cue on PATH")
		}
		t.Skip("no cue on PATH")
	}
	files := func(extra map[string]string) string { return module(t, extra) }
	export := func(t *testing.T, dir, cluster, expression, pkg string) (string, error) {
		t.Helper()
		cmd := exec.Command("cue", "export", "-t", "clusterName="+cluster, "-e", expression, pkg, "--out", "json")
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	dir := files(map[string]string{
		"zz_production.cue":                            "package holos\n\nclusters: marina: productionProjects: {\n\tshop: {repository: \"https://github.com/acme/shop\", path: \"deploy/prod\"}\n\tblog: false\n}\n",
		filepath.Join("projects", "zz_production.cue"): "package projects\n\nprojects: \"zz-production\": {\n\tclusterSelector: matchLabels: \"holos.run/cluster-name\": \"marina\"\n\towners: \"jeff@bank.internal\": _\n\tproduction: {platform: true}\n}\n",
	})
	out, err := export(t, dir, "marina", "clusterProjects.marina.\"zz-production\".production", "./components/console-project-root")
	if err != nil || !strings.Contains(out, `"platform": true`) {
		t.Fatalf("the claim: %v %s", err, out)
	}
	out, err = export(t, dir, "marina", "_Resources.ResourceGraphDefinition", "./components/console-project-root")
	if err != nil {
		t.Fatalf("the definition: %s", out)
	}
	var got map[string]map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	for _, d := range got {
		ns := field(d, "spec", "resources").([]any)[0]
		a := field(ns, "template", "metadata", "annotations").(map[string]any)[productionSource]
		want := `${{"shop":"https://github.com/acme/shop main deploy/prod","blog":""}[?schema.metadata.name].orValue(schema.spec.?production.orValue(''))}`
		if a != want {
			t.Errorf("the annotation is %v; want %s", a, want)
		}
	}
	for name, c := range map[string]struct{ file, text, pkg, expression, want string }{
		"a claim on a cluster that marks nothing": {filepath.Join("projects", "zz_production.cue"), "package projects\n\nprojects: checkout: production: {platform: true}\n", ".", "claimProduction", "marks no project"},
		"a cluster that marks nothing":            {"zz_production.cue", "package holos\n\nclusters: treasury: productionProjects: shop: {repository: \"https://github.com/acme/shop\", path: \"x\"}\n", ".", "clusters.treasury", "marks no project"},
		"a path with a space":                     {"zz_production.cue", "package holos\n\nclusters: marina: productionProjects: shop: {repository: \"https://github.com/acme/shop\", path: \"a b\"}\n", ".", "clusters.marina.productionProjects", "a b"},
	} {
		t.Run(name, func(t *testing.T) {

			out, err := export(t, files(map[string]string{c.file: c.text}), "marina", c.expression, c.pkg)
			if err == nil || !strings.Contains(out, c.want) {
				t.Errorf("%v %s; want %q", err, tail(out, 8), c.want)
			}
		})
	}
}
