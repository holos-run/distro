package rendertest

import (
	"os"
	"strings"
	"testing"
)

// TestProjectPodsStayInTheMesh checks, against a real API server, the policy
// project-pods-stay-in-the-mesh (components/istio-cni) from the committed render
// of the example cluster, and of marina, which also runs the projects' waypoints:
// in a project's namespace no pod, and no pod template of Kubernetes' own workload
// kinds, gets a label or an annotation that takes the pod away from ztunnel,
// whoever writes it, but for KRO, and in any other namespace each may.
//
// It needs etcd and kube-apiserver, as TestAdmissionPolicies does.
func TestProjectPodsStayInTheMesh(t *testing.T) {
	const policy = "project-pods-stay-in-the-mesh"
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	for _, cluster := range []string{exampleCluster, "marina"} {
		t.Run(cluster, func(t *testing.T) { projectPodsStayInTheMesh(t, assets, cluster, policy) })
	}
}

func projectPodsStayInTheMesh(t *testing.T, assets, cluster, policy string) {
	s := startAPIServer(t, assets)
	_, asPerson := identitiesOn(t, cluster)
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "plain"}})
	s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "shop", "labels": map[string]any{"holos.run/project": "shop"}}})

	// pod is the metadata and the spec of a pod with one label or annotation.
	pod := func(field, key, value string) map[string]any {
		md := map[string]any{"labels": map[string]any{"app": "web"}}
		if field != "" {
			if md[field] == nil {
				md[field] = map[string]any{}
			}
			md[field].(map[string]any)[key] = value
		}
		return map[string]any{"metadata": md, "spec": map[string]any{
			"containers": []any{map[string]any{"name": "app", "image": "example.com/web"}},
		}}
	}
	object := func(kind, ns, name string, pod map[string]any) map[string]any {
		if kind == "Pod" {
			o := copyObject(pod)
			o["apiVersion"], o["kind"] = "v1", kind
			meta(o)["namespace"], meta(o)["name"] = ns, name
			return o
		}
		spec := map[string]any{"template": pod}
		api := "apps/v1"
		switch kind {
		case "ReplicationController":
			api = "v1"
			spec["selector"] = map[string]any{"app": "web"}
		case "Job", "CronJob":
			api = "batch/v1"
			pod = copyObject(pod)
			pod["spec"].(map[string]any)["restartPolicy"] = "Never"
			spec["template"] = pod
			if kind == "CronJob" {
				spec = map[string]any{"schedule": "0 0 * * *", "jobTemplate": map[string]any{"spec": spec}}
			}
		default:
			spec["selector"] = map[string]any{"matchLabels": map[string]any{"app": "web"}}
			if kind == "StatefulSet" {
				spec["serviceName"] = "web"
			}
		}
		return map[string]any{"apiVersion": api, "kind": kind, "metadata": map[string]any{"namespace": ns, "name": name}, "spec": spec}
	}
	write := func(what, method string, o map[string]any, id identity, refuse string) {
		t.Helper()
		code, msg := s.call(method, objectPath(o, method != "POST"), o, &id, true)
		switch {
		case refuse == "" && (code < 200 || code >= 300):
			t.Errorf("%s: refused with %d %s; want admitted", what, code, msg)
		case refuse != "" && code < 300:
			t.Errorf("%s: admitted; want refused", what)
		case refuse != "" && (!strings.Contains(msg, "'"+policy+"'") || !strings.Contains(msg, refuse)):
			t.Errorf("%s: refused with %d %q; want %q by %s", what, code, msg, refuse, policy)
		}
	}

	// A pod that is out of the mesh from before the policy.
	old := object("Pod", "shop", "old", pod("labels", "istio.io/dataplane-mode", "none"))
	s.create(old)
	s.create(object("Pod", "shop", "web", pod("", "", "")))

	for _, o := range committedOn(t, cluster, "istio-cni") {
		if strings.HasPrefix(o["kind"].(string), "ValidatingAdmissionPolicy") {
			s.create(o)
		}
	}
	waitFor(t, policy+" to hold", func() bool {
		o := object("Pod", "shop", "new", pod("labels", "istio.io/dataplane-mode", "none"))
		code, msg := s.call("POST", objectPath(o, false), o, &admin, true)
		return code == 403 && strings.Contains(msg, "'"+policy+"'")
	})

	for _, c := range []struct {
		field, key, value string
		refused           bool
	}{
		{"labels", "istio.io/dataplane-mode", "none", true},
		{"labels", "istio.io/dataplane-mode", "ambient", false},
		{"labels", "sidecar.istio.io/inject", "true", true},
		{"labels", "sidecar.istio.io/inject", "false", false},
		{"labels", "istio-injection", "enabled", true},
		{"labels", "istio.io/rev", "canary", true},
		{"labels", "team", "web", false},
		{"annotations", "ambient.istio.io/bypass-inbound-capture", "true", true},
		{"annotations", "ambient.istio.io/redirection", "disabled", true},
		{"annotations", "sidecar.istio.io/inject", "true", true},
		{"annotations", "sidecar.istio.io/inject", "false", false},
		{"annotations", "sidecar.istio.io/status", "", true},
		{"annotations", "istio.io/reroute-virtual-interfaces", "eth0", true},
		{"annotations", "example.com/note", "x", false},
	} {
		what := strings.TrimSuffix(c.field, "s") + " " + c.key + "=" + c.value
		refuse := ""
		if c.refused {
			refuse = "the " + strings.TrimSuffix(c.field, "s") + " " + c.key + ", which"
		}
		p := pod(c.field, c.key, c.value)
		for _, kind := range []string{"Pod", "Deployment", "ReplicaSet", "StatefulSet", "DaemonSet", "ReplicationController", "Job", "CronJob"} {
			write("a person makes a "+kind+" with the "+what, "POST", object(kind, "shop", "new", p), asPerson, refuse)
		}
		// A running pod: the way out by a change.
		upd := s.get(object("Pod", "shop", "web", p))
		if meta(upd)[c.field] == nil {
			meta(upd)[c.field] = map[string]any{}
		}
		meta(upd)[c.field].(map[string]any)[c.key] = c.value
		write("a person gives a pod the "+what, "PUT", upd, asPerson, refuse)
	}

	out := pod("labels", "istio.io/dataplane-mode", "none")
	const refuse = "the label istio.io/dataplane-mode, which"
	write("the admin makes a pod out of the mesh", "POST", object("Pod", "shop", "new", out), admin, refuse)
	write("a controller makes a pod out of the mesh", "POST", object("Pod", "shop", "new", out),
		identity{user: "system:serviceaccount:kube-system:replicaset-controller", groups: []string{"system:serviceaccounts"}}, refuse)
	write("KRO makes a workspace's pod out of the mesh", "POST", object("Pod", "shop", "new", out), asKRO, "")
	write("a person makes a pod out of the mesh in no project", "POST", object("Pod", "plain", "new", out), asPerson, "")

	upd := s.get(old)
	meta(upd)["labels"].(map[string]any)["team"] = "web"
	write("a person labels a pod that was out of the mesh before", "PUT", upd, asPerson, "")

	if cluster != "marina" {
		return
	}
	// A waypoint: istiod and Kubernetes write each its own kind, and nobody else.
	const (
		label = "gateway.networking.k8s.io/gateway-name"
		only  = "is for the waypoint, which the platform runs for the project"
	)
	waypoint := pod("labels", "istio.io/dataplane-mode", "none")
	waypoint["metadata"].(map[string]any)["labels"].(map[string]any)[label] = "waypoint"
	account := func(name string) identity {
		return identity{user: "system:serviceaccount:" + name, groups: []string{"system:serviceaccounts", "system:authenticated"}}
	}
	writers := map[string]identity{
		"Deployment": account("istio-system:istiod"),
		"ReplicaSet": account("kube-system:deployment-controller"),
		"Pod":        account("kube-system:replicaset-controller"),
	}
	for _, kind := range []string{"Pod", "Deployment", "ReplicaSet", "StatefulSet", "DaemonSet", "ReplicationController", "Job"} {
		for of, id := range writers {
			// Either policy can be the first to refuse.
			o := object(kind, "shop", "waypoint", waypoint)
			code, msg := s.call("POST", objectPath(o, false), o, &id, true)
			if of == kind && code != 201 || of != kind && (code < 400 || !strings.Contains(msg, only) && !strings.Contains(msg, refuse)) {
				t.Errorf("the writer of a waypoint's %s makes a %s: %d %s", of, kind, code, msg)
			}
		}
		in := pod("labels", label, "waypoint")
		code, msg := s.call("POST", objectPath(object(kind, "shop", "fake", in), false), object(kind, "shop", "fake", in), &asPerson, true)
		if code < 400 || !strings.Contains(msg, only) {
			t.Errorf("a person makes a %s of a Gateway: %d %s; want %q", kind, code, msg, only)
		}
	}
	bad := copyObject(waypoint)
	bad["metadata"].(map[string]any)["annotations"] = map[string]any{"ambient.istio.io/bypass-inbound-capture": "true"}
	write("istiod makes a waypoint with another way out", "POST", object("Deployment", "shop", "waypoint", bad), writers["Deployment"], "the annotation ambient.istio.io/bypass-inbound-capture")

	proxy := object("Deployment", "shop", "waypoint", waypoint)
	if code, msg := s.call("POST", objectPath(proxy, false), proxy, func() *identity { id := writers["Deployment"]; return &id }(), false); code != 201 {
		t.Fatal(code, msg)
	}
	change := func(what string, id identity, refused bool, f func(o map[string]any)) {
		t.Helper()
		o := s.get(proxy)
		f(o)
		code, msg := s.call("PUT", objectPath(proxy, true), o, &id, true)
		if refused != strings.Contains(msg, only) || refused == (code == 200) {
			t.Errorf("%s: %d %s; want a refusal: %v", what, code, msg, refused)
		}
	}
	image := func(o map[string]any) {
		o["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)["image"] = "example.com/mine"
	}
	change("a person changes the image of a waypoint", asPerson, true, image)
	change("a person takes the label from a waypoint", asPerson, true, func(o map[string]any) {
		delete(meta(o["spec"].(map[string]any)["template"].(map[string]any))["labels"].(map[string]any), label)
	})
	change("a person notes something on a waypoint", asPerson, false, func(o map[string]any) { meta(o)["annotations"] = map[string]any{"note": "x"} })
	change("istiod changes the image of a waypoint", writers["Deployment"], false, image)
}
