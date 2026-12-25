package rendertest

import (
	"os"
	"strings"
	"testing"
)

// TestAppObjectRules loads the rules of the Services, ConfigMaps and
// ServiceAccounts of a project from marina's render into a real API server, and
// writes there by hand and as Argo CD: for a repository of the project, and for the
// platform's own Application.
//
// Everybody holds cluster-admin there, so each refusal is a rule's.
func TestAppObjectRules(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	for _, n := range []string{"shop", "elsewhere", "released"} {
		ns := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": n}}
		if n != "elsewhere" {
			setLabel(ns, "holos.run/project", n)
		}
		if n == "released" {
			setLabel(ns, "console.holos.run/released", "true")
		}
		s.create(ns)
	}

	const track = "argocd.argoproj.io/tracking-id"
	object := func(apiVersion, kind, name string, more map[string]any) map[string]any {
		o := map[string]any{"apiVersion": apiVersion, "kind": kind, "metadata": map[string]any{"name": name, "namespace": "shop"}}
		for k, v := range more {
			o[k] = v
		}
		return o
	}
	configMap := func(name string) map[string]any { return object("v1", "ConfigMap", name, nil) }
	account := func(name string) map[string]any { return object("v1", "ServiceAccount", name, nil) }
	service := func(name string, spec map[string]any) map[string]any {
		all := map[string]any{"selector": map[string]any{"app": "web"}, "ports": []any{map[string]any{"port": 80}}}
		for k, v := range spec {
			all[k] = v
		}
		return object("v1", "Service", name, map[string]any{"spec": all})
	}
	owned := func(o map[string]any, apiVersion, kind string) map[string]any {
		meta(o)["ownerReferences"] = []any{map[string]any{"apiVersion": apiVersion, "kind": kind, "name": "db", "uid": "6a4c8b1e-0000-4000-8000-000000000001", "controller": true}}
		return o
	}
	annotated := func(o map[string]any, k, v string) map[string]any { setAnnotation(o, k, v); return o }
	labelled := func(o map[string]any, k, v string) map[string]any { setLabel(o, k, v); return o }
	pod := func(sa string) map[string]any {
		spec := map[string]any{"containers": []any{map[string]any{"name": "web", "image": "example.com/web:1"}}}
		if sa != "" {
			spec["serviceAccountName"] = sa
		}
		return spec
	}
	template := func(sa string) map[string]any {
		return map[string]any{"metadata": map[string]any{"labels": map[string]any{"app": "web"}}, "spec": pod(sa)}
	}
	deployment := func(name, sa string) map[string]any {
		return object("apps/v1", "Deployment", name, map[string]any{"spec": map[string]any{
			"selector": map[string]any{"matchLabels": map[string]any{"app": "web"}}, "template": template(sa),
		}})
	}
	cronJob := func(name, sa string) map[string]any {
		of := template(sa)
		of["spec"].(map[string]any)["restartPolicy"] = "Never"
		return object("batch/v1", "CronJob", name, map[string]any{"spec": map[string]any{
			"schedule": "0 0 * * *", "jobTemplate": map[string]any{"spec": map[string]any{"template": of}},
		}})
	}

	// What there is before the rules.
	for _, o := range []map[string]any{
		configMap("project"), configMap("settings"), configMap("outside-hosts"),
		account("default"), account("web"),
		annotated(account("ate-client"), track, "project-shop:/ServiceAccount:shop/ate-client"),
		annotated(account("signin"), track, "project-shop:/ServiceAccount:shop/signin"),
		owned(account("db"), "postgresql.cnpg.io/v1", "Cluster"),
		owned(account("temporal-worker"), "capabilities.holos.run/v1alpha1", "TemporalNamespace"),
		labelled(account("db-ca-reader"), "kro.run/instance-kind", "Database"),
		owned(service("db-rw", nil), "postgresql.cnpg.io/v1", "Cluster"),
		owned(service("driver", nil), "v1", "Pod"),
		service("web", nil),
		service("old-door", map[string]any{"type": "NodePort"}),
		annotated(configMap("claims"), track, "shop:/ConfigMap:shop/claims"),
		annotated(configMap("from-git"), track, "shop_resources:/ConfigMap:shop/from-git"),
		annotated(account("old-role"), "eks.amazonaws.com/role-arn", "arn:aws:iam::1:role/x"),
		deployment("old", "signin"),
	} {
		if code, msg := s.call("POST", objectPath(o, false), o, nil, false); code >= 300 && code != 409 {
			t.Fatalf("%v: %d %s", meta(o)["name"], code, msg)
		}
	}
	for _, o := range committed(t, "console-project-root") {
		if name, _ := meta(o)["name"].(string); name == "project-app-objects" || name == "project-platform-accounts" {
			s.create(o)
		}
	}

	user := func(ns, name string) identity {
		return identity{user: "system:serviceaccount:" + ns + ":" + name, groups: []string{"system:serviceaccounts", "system:authenticated"}}
	}
	owner := identity{user: "oidc:ann@example.com", groups: []string{"oidc:/projects/shop/roles/owner", "system:authenticated"}}
	siteOwner := identity{user: "oidc:jeff@example.com", groups: []string{"oidc:/platform/owners", "system:authenticated"}}
	page := siteOwner
	page.extra = map[string]string{"api.holos.run/client": "x"}
	argo, robot := user("argocd", "argocd-application-controller"), user("shop", "web")

	waitFor(t, "the rules to hold", func() bool {
		o, d := configMap("project"), deployment("x", "ate-client")
		code, _ := s.call("DELETE", objectPath(o, true), nil, &owner, true)
		other, _ := s.call("POST", objectPath(d, false), d, &owner, true)
		return code == 403 && other == 403
	})
	check := func(t *testing.T, method string, o map[string]any, id identity, refuse string) {
		t.Helper()
		var body any = o
		if method == "DELETE" {
			body = nil
		}
		code, msg := s.call(method, objectPath(o, method != "POST"), body, &id, true)
		switch {
		case refuse == "" && code >= 300:
			t.Errorf("%s %d %s; want admitted", id.user, code, msg)
		case refuse != "" && (code != 403 || !strings.Contains(msg, refuse)):
			t.Errorf("%s %d %s; want refused with %q", id.user, code, msg, refuse)
		}
	}
	// As Argo CD writes it for an Application.
	from := func(app string, o map[string]any) map[string]any {
		return annotated(copyObject(o), track, app+":/"+o["kind"].(string)+":shop/"+meta(o)["name"].(string))
	}

	// What is refused, and what is not, is the same for a person, a ServiceAccount of
	// the project and a repository of the project.
	const platforms, runs = "is the platform's, or belongs to an object that made it", "may not run as the ServiceAccount "
	for name, c := range map[string]struct {
		make   map[string]any
		refuse string
	}{
		"a ConfigMap":                    {configMap("new"), ""},
		"a ServiceAccount":               {account("new"), ""},
		"one that pulls images":          {object("v1", "ServiceAccount", "new", map[string]any{"imagePullSecrets": []any{map[string]any{"name": "s"}}}), ""},
		"a Service":                      {service("new", nil), ""},
		"a headless Service":             {service("new", map[string]any{"clusterIP": "None"}), ""},
		"a name of a host":               {service("new", map[string]any{"type": "ExternalName", "externalName": "api.example.com"}), ""},
		"the name istio-ca-crl":          {configMap("istio-ca-crl"), platforms},
		"the name ateworker":             {account("ateworker"), platforms},
		"a name of a tool server":        {account("x-proxy-runner"), platforms},
		"a load balancer":                {service("new", map[string]any{"type": "LoadBalancer"}), "may not set the type LoadBalancer"},
		"a node port":                    {service("new", map[string]any{"type": "NodePort"}), "may not set the type NodePort"},
		"an external address":            {service("new", map[string]any{"externalIPs": []any{"192.0.2.1"}}), "may not set externalIPs"},
		"a Secret of a ServiceAccount":   {object("v1", "ServiceAccount", "new", map[string]any{"secrets": []any{map[string]any{"name": "s"}}}), "may not name secrets"},
		"a role of AWS":                  {annotated(account("new"), "eks.amazonaws.com/role-arn", "x"), "identity of a cloud"},
		"an account of Google Cloud":     {annotated(account("new"), "iam.gke.io/gcp-service-account", "x"), "identity of a cloud"},
		"an identity of Azure":           {labelled(account("new"), "azure.workload.identity/use", "true"), "identity of a cloud"},
		"a Deployment":                   {deployment("new", "web"), ""},
		"a Deployment with no account":   {deployment("new", ""), ""},
		"a Deployment as ate-client":     {deployment("new", "ate-client"), runs + "ate-client"},
		"a Deployment as ateworker":      {deployment("new", "ateworker"), runs + "ateworker"},
		"a Deployment as signin":         {deployment("new", "signin"), runs + "signin"},
		"a Deployment as a database":     {deployment("new", "db"), runs + "db"},
		"a Temporal worker":              {deployment("new", "temporal-worker"), ""},
		"a CronJob":                      {cronJob("new", "web"), ""},
		"a CronJob as a reader of KRO's": {cronJob("new", "db-ca-reader"), runs + "db-ca-reader"},
		"a Pod":                          {object("v1", "Pod", "new", map[string]any{"spec": pod("web")}), ""},
		"a Pod as a database":            {object("v1", "Pod", "new", map[string]any{"spec": pod("db")}), runs + "db"},
	} {
		t.Run("make "+name, func(t *testing.T) {
			check(t, "POST", c.make, owner, c.refuse)
			check(t, "POST", c.make, robot, c.refuse)
			check(t, "POST", c.make, page, c.refuse)
			check(t, "POST", from("shop_resources", c.make), argo, c.refuse)
			// An object that names no Application is held too.
			check(t, "POST", c.make, argo, c.refuse)
			// The platform's own.
			check(t, "POST", c.make, siteOwner, "")
			check(t, "POST", c.make, user("kube-system", "replicaset-controller"), "")
			check(t, "POST", c.make, user("cnpg-system", "cnpg-cloudnative-pg"), "")
			check(t, "POST", from("project-shop", c.make), argo, "")
			// No project.
			elsewhere := copyObject(c.make)
			meta(elsewhere)["namespace"] = "elsewhere"
			if elsewhere["kind"] != "Pod" {
				check(t, "POST", elsewhere, owner, "")
			}
		})
	}

	// change and delete are what they may do with what there is.
	for name, c := range map[string]struct {
		o      map[string]any
		refuse string
	}{
		"a ConfigMap":                             {configMap("settings"), ""},
		"one from Git":                            {configMap("from-git"), ""},
		"one of a claim's own manifests":          {configMap("claims"), ""},
		"a Service":                               {service("web", nil), ""},
		"a Service that an app made":              {service("driver", nil), ""},
		"a Service with a node port from before":  {service("old-door", nil), ""},
		"a ServiceAccount":                        {account("web"), ""},
		"a ServiceAccount with a role before":     {account("old-role"), ""},
		"the list of the owners":                  {configMap("project"), platforms},
		"the list of the hosts":                   {configMap("outside-hosts"), platforms},
		"the account of the project on Substrate": {account("ate-client"), platforms},
		"the account of the sign-in proxy":        {account("signin"), platforms},
		"the account of a database":               {account("db"), platforms},
		"the account of the Temporal workers":     {account("temporal-worker"), platforms},
		"an account of KRO's":                     {account("db-ca-reader"), platforms},
		"the Service of a database":               {service("db-rw", nil), platforms},
	} {
		t.Run("change "+name, func(t *testing.T) {
			live := s.get(c.o)
			changed := labelled(copyObject(live), "a", "b")
			check(t, "PUT", changed, owner, c.refuse)
			check(t, "PUT", changed, robot, c.refuse)
			check(t, "PUT", from("shop_resources", changed), argo, c.refuse)
			check(t, "PUT", changed, siteOwner, "")
			check(t, "PUT", from("project-shop", changed), argo, "")
			check(t, "DELETE", live, owner, c.refuse)
			check(t, "DELETE", live, siteOwner, "")
			check(t, "DELETE", live, user("kube-system", "namespace-controller"), "")
			// Argo CD prunes what its Application has, and a hook in a repository can
			// have it delete an object that has no Application.
			if id, _ := field(live, "metadata", "annotations", track).(string); !strings.HasPrefix(id, "project-") && !strings.HasPrefix(id, "shop:") {
				check(t, "DELETE", live, argo, c.refuse)
			}
		})
	}
	t.Run("the ServiceAccount default", func(t *testing.T) {
		o := s.get(account("default"))
		o["imagePullSecrets"] = []any{map[string]any{"name": "s"}}
		check(t, "PUT", o, owner, "")
		check(t, "PUT", from("shop_resources", o), argo, platforms)
	})
	t.Run("a name that the API server makes", func(t *testing.T) {
		for _, o := range []map[string]any{configMap(""), account(""), deployment("", "web")} {
			delete(meta(o), "name")
			meta(o)["generateName"] = "web-"
			check(t, "POST", o, owner, "")
		}
	})
	t.Run("every object of a kind at once", func(t *testing.T) {
		code, msg := s.call("DELETE", "/api/v1/namespaces/shop/configmaps", nil, &owner, true)
		if code != 403 || !strings.Contains(msg, platforms) {
			t.Errorf("%d %s; want refused with %q", code, msg, platforms)
		}
		code, msg = s.call("DELETE", "/api/v1/namespaces/shop/configmaps?fieldSelector=metadata.name%3Dsettings", nil, &owner, true)
		if code >= 300 {
			t.Errorf("%d %s; want admitted", code, msg)
		}
	})
	t.Run("a released project", func(t *testing.T) {
		o := configMap("new")
		meta(o)["namespace"] = "released"
		check(t, "POST", o, user("kro", "kro"), "")
		setAnnotation(o, track, "released_resources:/ConfigMap:released/new")
		check(t, "POST", o, argo, "the project is released")
	})
	t.Run("a Service that is opened later", func(t *testing.T) {
		o := s.get(service("web", nil))
		o["spec"].(map[string]any)["type"] = "LoadBalancer"
		check(t, "PUT", o, owner, "may not set the type LoadBalancer")
	})
	t.Run("a workload from before", func(t *testing.T) {
		o := s.get(deployment("old", ""))
		o["spec"].(map[string]any)["replicas"] = 2
		check(t, "PUT", o, owner, "")
		o = s.get(deployment("old", ""))
		o["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["serviceAccountName"] = "db"
		o["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["serviceAccount"] = "db"
		check(t, "PUT", o, owner, runs+"db")
	})
}
