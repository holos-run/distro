package rendertest

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// signedImages renders the rules of the images of production (_SignedImageRules) for
// marina with two more claims: zz-shop, which is production from a repository, and
// hello-two, which is production too and has manifests in this repository.
func signedImages(t *testing.T) map[string]map[string]map[string]any {
	t.Helper()
	if _, err := exec.LookPath("cue"); err != nil {
		if os.Getenv("RENDERTEST_TOOLS") == "1" || os.Getenv(envtestVar) == "1" {
			t.Fatal("no cue on PATH")
		}
		t.Skip("no cue on PATH")
	}
	source := "production: {repository: \"https://github.com/acme/shop\", path: \"deploy\"}\n"
	dir := module(t, map[string]string{
		"zz_images.cue": "package holos\n\nclusters: marina: imageCheck: enforce: true\n",
		filepath.Join("projects", "zz_images.cue"): "package projects\n\nprojects: \"hello-two\": " + source +
			"projects: \"zz-shop\": {\n\tclusterSelector: matchLabels: \"holos.run/cluster-name\": \"marina\"\n\towners: \"jeff@bank.internal\": _\n\t" + source + "}\n",
	})
	cmd := exec.Command("cue", "export", "-t", "clusterName=marina", "-e", "_SignedImageRules", "./components/console-project-root", "--out", "json")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		if e, ok := err.(*exec.ExitError); ok {
			t.Fatalf("%v: %s", err, e.Stderr)
		}
		t.Fatal(err)
	}
	var rules map[string]map[string]map[string]any
	if err := json.Unmarshal(out, &rules); err != nil {
		t.Fatal(err)
	}
	// What the component adds to each.
	for kind, objects := range rules {
		for name, o := range objects {
			o["apiVersion"], o["kind"] = "admissionregistration.k8s.io/v1", kind
			if kind == "ImageValidatingPolicy" {
				o["apiVersion"] = "policies.kyverno.io/v1"
			}
			if o["metadata"] == nil {
				o["metadata"] = map[string]any{}
			}
			meta(o)["name"] = name
		}
	}
	return rules
}

// TestSignedImages holds the two rules of the images of production to each other, and
// loads the one that the API server evaluates into a real API server. Kyverno's own
// part, the signature, needs a registry: docs/production-images.md says how it was tried.
func TestSignedImages(t *testing.T) {
	rules := signedImages(t)
	const name = "project-production-images"
	shape := rules["ValidatingAdmissionPolicy"][name]
	if shape == nil {
		t.Fatalf("no ValidatingAdmissionPolicy %s", name)
	}

	// Each project has a policy of its own that looks at the same writes.
	if n := len(rules["ImageValidatingPolicy"]); n != 2 {
		t.Errorf("%d ImageValidatingPolicies; want 2", n)
	}
	for _, project := range []string{"hello-two", "zz-shop"} {
		p := rules["ImageValidatingPolicy"][name+"-"+project]
		if p == nil {
			t.Errorf("no ImageValidatingPolicy for %s", project)
			continue
		}
		for _, f := range [][]string{{"spec", "matchConditions"}, {"spec", "matchConstraints", "resourceRules"}} {
			if !reflect.DeepEqual(field(p, f...), field(shape, f...)) {
				t.Errorf("%s: %s is not that of %s", project, strings.Join(f, "."), name)
			}
		}
		if got, want := field(p, "spec", "matchConstraints", "namespaceSelector", "matchLabels"), (map[string]any{productionLabel: "true", "kubernetes.io/metadata.name": project}); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: it holds %v; want %v", project, got, want)
		}
		if got := strs(field(p, "spec", "credentials", "secrets")); !reflect.DeepEqual(got, []string{"images-" + project}) {
			t.Errorf("%s: it reads with %v", project, got)
		}
		if got := field(p, "spec", "failurePolicy"); got != "Fail" {
			t.Errorf("%s: failurePolicy %v with enforce", project, got)
		}
		if got := strs(field(p, "spec", "validationActions")); !reflect.DeepEqual(got, []string{"Deny"}) {
			t.Errorf("%s: validationActions %v with enforce", project, got)
		}
	}

	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)
	kinds := map[string][2]string{
		"Workload":         {"capabilities.holos.run", "workloads"},
		"WorkerDeployment": {"temporal.io", "workerdeployments"},
		"Agent":            {"api.kagent.dev", "agents"},
		"AgentTemplate":    {"api.kagent.dev", "agenttemplates"},
		"Harness":          {"api.kagent.dev", "harnesses"},
	}
	for kind, k := range kinds {
		o := kindCRD(kind, k[1])
		meta(o)["name"] = k[1] + "." + k[0]
		spec := o["spec"].(map[string]any)
		spec["group"], spec["scope"] = k[0], "Namespaced"
		s.create(o)
	}
	for _, k := range kinds {
		waitFor(t, k[1]+" to be served", func() bool {
			code, _ := s.call("GET", "/apis/"+k[0]+"/v1alpha1/"+k[1], nil, nil, false)
			return code == 200
		})
	}
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	for _, n := range []string{"zz-shop", "hello-two", "console", "test"} {
		labels := map[string]any{"holos.run/project": n}
		if n != "test" {
			labels[productionLabel] = "true"
		}
		s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": n, "labels": labels}})
	}

	const (
		digest = "@sha256:200689790a0a0ea48ca45992e0450bc26ccab5307375b41c84dfc4f2475937ab"
		quay   = "quay.marina.bank.internal/"
		mine   = quay + "zz-shop/web" + digest
		nginx  = "docker.io/library/nginx" + digest
		// Images of the platform's.
		postgres = "ghcr.io/cloudnative-pg/postgresql:18.6-system-trixie"
		operator = "ghcr.io/cloudnative-pg/cloudnative-pg:1.30.1"
		envoy    = "docker.io/istio/proxyv2:1.32.2-distroless" + digest
	)
	// helloTwo is the image of projects/hello-two.
	helloTwo := field(field(findKind(t, decodeAll(t, filepath.Join("..", "deploy", "clusters", "marina", "projects", "hello-two")), "Deployment", "web"), "spec", "template", "spec", "containers").([]any)[0], "image").(string)

	pods := func(images ...string) map[string]any {
		var cs []any
		for _, i := range images {
			cs = append(cs, map[string]any{"name": "c" + string(rune('a'+len(cs))), "image": i})
		}
		return map[string]any{"containers": cs}
	}
	object := func(apiVersion, kind string, spec map[string]any) func(ns, track string) map[string]any {
		return func(ns, track string) map[string]any {
			m := map[string]any{"name": "x", "namespace": ns}
			if track != "" {
				m["annotations"] = map[string]any{"argocd.argoproj.io/tracking-id": track + ":" + kind + ":" + ns + "/x"}
			}
			return map[string]any{"apiVersion": apiVersion, "kind": kind, "metadata": m, "spec": spec}
		}
	}
	pod := func(images ...string) func(ns, track string) map[string]any {
		return object("v1", "Pod", pods(images...))
	}
	deployment := func(images ...string) func(ns, track string) map[string]any {
		return object("apps/v1", "Deployment", map[string]any{
			"selector": map[string]any{"matchLabels": map[string]any{"app": "x"}},
			"template": map[string]any{"metadata": map[string]any{"labels": map[string]any{"app": "x"}}, "spec": pods(images...)},
		})
	}
	cron := func(image string) func(ns, track string) map[string]any {
		p := pods(image)
		p["restartPolicy"] = "Never"
		return object("batch/v1", "CronJob", map[string]any{"schedule": "0 3 * * *", "jobTemplate": map[string]any{"spec": map[string]any{"template": map[string]any{"spec": p}}}})
	}
	source := func(image string) []any { return []any{map[string]any{"source": map[string]any{"oci": image}}} }

	account := func(ns, name string) identity {
		return identity{user: "system:serviceaccount:" + ns + ":" + name, groups: []string{"system:serviceaccounts", "system:authenticated"}}
	}
	argo, replicas, cnpg, istiod := asArgoCD, account("kube-system", "replicaset-controller"), account("cnpg-system", "cnpg-manager"), account("istio-system", "istiod")
	argo.groups = append(argo.groups, "system:authenticated")
	owner := identity{user: "oidc:ann@example.com", groups: []string{"oidc:/projects/zz-shop/roles/owner", "system:authenticated"}}
	siteOwner := identity{user: "oidc:jeff@example.com", groups: []string{"oidc:/platform/owners", "system:authenticated"}}

	s.create(shape)
	s.create(rules["ValidatingAdmissionPolicyBinding"][name])
	waitFor(t, "the rule of the images to hold", func() bool {
		o := pod(nginx)("zz-shop", "")
		code, msg := s.call("POST", objectPath(o, false), o, &replicas, true)
		return code == 403 && strings.Contains(msg, "'"+name+"'")
	})

	const (
		outside = "an image has to be in the project's own registry, below " + quay
		loose   = "an image has to be named by its digest"
		app     = "zz-shop_app"
	)
	for name, c := range map[string]struct {
		make   func(ns, track string) map[string]any
		ns     string
		track  string
		id     identity
		refuse string
	}{
		"its own image":                         {deployment(mine), "zz-shop", app, argo, ""},
		"its own image, with a tag too":         {deployment(quay + "zz-shop/web:v1" + digest), "zz-shop", app, argo, ""},
		"its own image, by a tag":               {deployment(quay + "zz-shop/web:v1"), "zz-shop", app, argo, loose},
		"an image from elsewhere":               {deployment(nginx), "zz-shop", app, argo, "deployments x may not run " + nginx + ": " + outside},
		"one of two from elsewhere":             {deployment(mine, nginx), "zz-shop", app, argo, "may not run " + nginx + ": " + outside},
		"an image of another project":           {deployment(quay + "hello-two/web" + digest), "zz-shop", app, argo, outside + "zz-shop/"},
		"a project whose name begins the same":  {deployment(quay + "zz-shop-two/web" + digest), "zz-shop", app, argo, outside},
		"no image":                              {deployment(""), "zz-shop", app, argo, "image: Required value"},
		"an image of the platform in its app":   {deployment(postgres), "zz-shop", app, argo, outside},
		"one that Argo CD wrote for nobody":     {deployment(postgres), "zz-shop", "", argo, outside},
		"the platform's own Deployment":         {deployment(helloTwo), "hello-two", "hello-two", argo, ""},
		"its pod":                               {pod(helloTwo), "hello-two", "", replicas, ""},
		"another image there":                   {deployment(nginx), "hello-two", "hello-two", argo, outside},
		"that image in another project":         {deployment(helloTwo), "zz-shop", "zz-shop", argo, outside},
		"a waypoint":                            {deployment(envoy), "zz-shop", "", istiod, ""},
		"a waypoint, by a person":               {deployment(envoy), "zz-shop", "", owner, outside},
		"a CronJob from elsewhere":              {cron(nginx), "zz-shop", app, argo, "cronjobs x may not run"},
		"a CronJob":                             {cron(mine), "zz-shop", app, argo, ""},
		"a Workload from elsewhere":             {object("capabilities.holos.run/v1alpha1", "Workload", pods(nginx)), "zz-shop", app, argo, "workloads x may not run"},
		"a Workload":                            {object("capabilities.holos.run/v1alpha1", "Workload", pods(mine)), "zz-shop", app, argo, ""},
		"a WorkerDeployment from elsewhere":     {object("temporal.io/v1alpha1", "WorkerDeployment", map[string]any{"template": map[string]any{"spec": pods(nginx)}}), "zz-shop", app, argo, "workerdeployments x may not run"},
		"a Harness from elsewhere":              {object("api.kagent.dev/v1alpha1", "Harness", map[string]any{"workload": map[string]any{"image": nginx}}), "zz-shop", app, argo, "harnesses x may not run"},
		"a Harness with no image":               {object("api.kagent.dev/v1alpha1", "Harness", map[string]any{"workload": map[string]any{}}), "zz-shop", app, argo, ""},
		"an Agent's skill from elsewhere":       {object("api.kagent.dev/v1alpha1", "Agent", map[string]any{"template": map[string]any{"inline": map[string]any{"skills": source(nginx)}}}), "zz-shop", app, argo, "agents x may not run"},
		"an AgentTemplate's plugin":             {object("api.kagent.dev/v1alpha1", "AgentTemplate", map[string]any{"plugins": source(nginx)}), "zz-shop", app, argo, "agenttemplates x may not run"},
		"a database's pod":                      {pod(postgres, operator), "zz-shop", "", cnpg, ""},
		"a database's pod with something else":  {pod(postgres, nginx), "zz-shop", "", cnpg, outside},
		"a repository that begins the same":     {pod("ghcr.io/cloudnative-pg/postgresql-x:1"), "zz-shop", "", cnpg, outside},
		"a pod of a Deployment, from elsewhere": {pod(nginx), "zz-shop", "", replicas, "pods x may not run"},
		"a pod of a Deployment":                 {pod(mine), "zz-shop", "", replicas, ""},
		"the platform team's pod":               {pod(nginx), "zz-shop", "", siteOwner, outside},
		"the platform team's database":          {pod(postgres), "zz-shop", "", siteOwner, outside},
		"the cluster's administrator":           {pod(nginx), "zz-shop", "", admin, outside},
		"an account of the project":             {pod(postgres), "zz-shop", "", account("zz-shop", "web"), outside},
		"a project with no registry":            {deployment(quay + "console/web" + digest), "console", "console_app", argo, "the platform signs no image for this project"},
		"the database of such a project":        {pod(postgres), "console", "", cnpg, ""},
		"a project that is not production":      {deployment(nginx), "test", "test_app", argo, ""},
	} {
		t.Run(name, func(t *testing.T) {
			o := c.make(c.ns, c.track)
			code, msg := s.call("POST", objectPath(o, false), o, &c.id, true)
			switch {
			case c.refuse == "" && code != 201:
				t.Errorf("%d %s; want admitted", code, msg)
			case c.refuse != "" && (code != 403 && code != 422 || !strings.Contains(msg, c.refuse)):
				t.Errorf("%d %s; want %q", code, msg, c.refuse)
			}
		})
	}

	// What runs.
	run := pod(mine)("zz-shop", "")
	s.create(run)
	container := func(image string) map[string]any {
		o := s.get(run)
		o["spec"].(map[string]any)["ephemeralContainers"] = []any{map[string]any{"name": "d", "image": image, "terminationMessagePolicy": "File", "imagePullPolicy": "Always"}}
		return o
	}
	for name, c := range map[string]struct {
		path   string
		body   map[string]any
		refuse string
	}{
		"a container is added from elsewhere": {"/ephemeralcontainers", container(nginx), "pods x may not run " + nginx},
		"a container of its own is added":     {"/ephemeralcontainers", container(mine), ""},
		"its image is changed": {"", func() map[string]any {
			o := s.get(run)
			field(o, "spec", "containers").([]any)[0].(map[string]any)["image"] = nginx
			return o
		}(), "pods x may not run " + nginx},
	} {
		t.Run(name, func(t *testing.T) {
			code, msg := s.call("PUT", objectPath(run, true)+c.path, c.body, &siteOwner, true)
			if c.refuse == "" && code != 200 || c.refuse != "" && !strings.Contains(msg, c.refuse) {
				t.Errorf("%d %s; want %q", code, msg, c.refuse)
			}
		})
	}
}

// TestPlatformImagesInProjects holds the list of what the platform runs in a project's
// namespace to the render of marina: each repository on it is there, and each image that
// the platform renders for a claim is on it.
func TestPlatformImagesInProjects(t *testing.T) {
	policy := findKind(t, committed(t, "console-project-root"), "ValidatingAdmissionPolicy", "project-production-images")
	var own []string
	for _, c := range field(policy, "spec", "matchConditions").([]any) {
		if field(c, "name") == "not-the-platforms-own" {
			_, list, _ := strings.Cut(field(c, "expression").(string), ".all(i, ")
			list, _, _ = strings.Cut(list, ".exists(r")
			if err := json.Unmarshal([]byte(list), &own); err != nil {
				t.Fatalf("%v: %s", err, list)
			}
		}
	}
	if len(own) == 0 {
		t.Fatal("no repository in the condition not-the-platforms-own")
	}
	components := filepath.Join("..", "deploy", "clusters", "marina", "components")
	missing := map[string]bool{}
	for _, r := range own {
		missing[r] = true
	}
	err := filepath.WalkDir(components, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() || strings.HasPrefix(e.Name(), "validatingadmissionpolicy-project-production-images") {
			return err
		}
		b, err := os.ReadFile(path)
		for r := range missing {
			if strings.Contains(string(b), r+":") || strings.Contains(string(b), r+"@") {
				delete(missing, r)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for r := range missing {
		t.Errorf("%s is on the list, and nothing of marina's names it: the platform runs another image now (components/console-project-root/signed_images.cue)", r)
	}

	dirs, err := filepath.Glob(filepath.Join(components, "project-*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dirs {
		project := strings.TrimPrefix(filepath.Base(d), "project-")
		for _, o := range committed(t, filepath.Base(d)) {
			// What the claim's own files hold is let through by the exact image.
			if ns, _ := meta(o)["namespace"].(string); ns != project || strings.Contains(mustJSON(t, o), "quay.marina.bank.internal/"+project+"/") {
				continue
			}
			containers, _ := field(o, "spec", "template", "spec", "containers").([]any)
			for _, c := range containers {
				image, _ := field(c, "image").(string)
				found := false
				for _, r := range own {
					found = found || strings.HasPrefix(image, r+":") || strings.HasPrefix(image, r+"@")
				}
				if !found {
					t.Errorf("%s runs %s in %s, which is not on the list of components/console-project-root/signed_images.cue", meta(o)["name"], image, project)
				}
			}
		}
	}
}
