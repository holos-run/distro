package rendertest

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestRestoreRoom loads the policies of marina's restore-room component
// (#RestoreRoom, holos/components/restore-room.cue) into a real API server,
// beside a project's committed ResourceQuota, and writes pods, volumes, Clusters
// and Jobs at the project's limits: who may use the room for one restore, and who
// may not.
//
// No controller counts what a quota has in use here, so the test writes the figures
// that each case starts from.
func TestRestoreRoom(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd or kube-apiserver is missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)

	s.create(findKind(t, committed(t, "cloudnative-pg"), "CustomResourceDefinition", "clusters.postgresql.cnpg.io"))
	waitFor(t, "Clusters to be served", func() bool {
		code, _ := s.call("GET", "/apis/postgresql.cnpg.io/v1/clusters", nil, nil, false)
		return code == 200
	})
	const ns = "hello-two"
	project := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}}
	setLabel(project, "holos.run/project", ns)
	// state says how the project's waypoint is, as capabilities-access does.
	state := func(v string) {
		t.Helper()
		o := s.get(project)
		meta(o)["annotations"] = map[string]any{"holos.run/waypoint": v}
		if code, body := s.call("PUT", objectPath(project, true), o, nil, false); code != 200 {
			t.Fatal(code, body)
		}
	}
	s.create(project)
	s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "cnpg-system"}})
	quota := findKind(t, committed(t, "project-hello-two"), "ResourceQuota", claimQuotaName)
	s.create(quota)

	// The project's limits are 2 CPUs, 4Gi requested, 8Gi limited, 20 pods, 60Gi
	// and 3 Clusters, and the quota has room for one restore and for the waypoint on top.
	hard := map[string]string{}
	for k, v := range quota["spec"].(map[string]any)["hard"].(map[string]any) {
		hard[k] = fmt.Sprint(v)
	}
	for k, want := range map[string]string{
		"requests.cpu": "2700m", "requests.memory": "6400Mi", "limits.memory": "12Gi", "pods": "24", "requests.storage": "80Gi",
		"count/clusters.postgresql.cnpg.io": "4", "count/bucketclaims.objectstorage.k8s.io": "5", "count/workloads.capabilities.holos.run": "10", "count/agents.api.kagent.dev": "10", "count/servicemonitors.monitoring.coreos.com": "5",
	} {
		if hard[k] != want {
			t.Fatalf("the quota's %s is %q, want %s", k, hard[k], want)
		}
	}
	// use sets what the quota has in use, and none of the figures not named.
	use := func(used map[string]string) {
		t.Helper()
		all := map[string]any{}
		for k := range hard {
			all[k] = "0"
		}
		for k, v := range used {
			all[k] = v
		}
		waitFor(t, "the quota's figures", func() bool {
			o := s.get(quota)
			o["status"] = map[string]any{"hard": o["spec"].(map[string]any)["hard"], "used": all}
			code, _ := s.call("PUT", objectPath(quota, true)+"/status", o, nil, false)
			return code == 200
		})
		// The policies read the quota from a cache, a moment behind.
		time.Sleep(300 * time.Millisecond)
	}

	object := func(apiVersion, kind, name string, spec map[string]any) map[string]any {
		return map[string]any{"apiVersion": apiVersion, "kind": kind, "metadata": map[string]any{"name": name, "namespace": ns}, "spec": spec}
	}
	container := func(name, cpu, memory, limit string) map[string]any {
		return map[string]any{"name": name, "image": "example.com/app", "resources": map[string]any{
			"requests": map[string]any{"cpu": cpu, "memory": memory}, "limits": map[string]any{"memory": limit},
		}}
	}
	pod := func(cpu, memory, limit string) map[string]any {
		return object("v1", "Pod", "web", map[string]any{"containers": []any{container("web", cpu, memory, limit)}})
	}
	volume := func(size string) map[string]any {
		return object("v1", "PersistentVolumeClaim", "files", map[string]any{
			"accessModes": []any{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]any{"storage": size}},
		})
	}
	cluster := func(size string, recovers bool) map[string]any {
		o := object("postgresql.cnpg.io/v1", "Cluster", "orders", map[string]any{
			"instances": 1, "storage": map[string]any{"size": size},
			"resources": map[string]any{"requests": map[string]any{"cpu": "100m", "memory": "1Gi"}, "limits": map[string]any{"memory": "1Gi"}},
		})
		if recovers {
			o["spec"].(map[string]any)["bootstrap"] = map[string]any{"recovery": map[string]any{"source": "orders-old"}}
		}
		return o
	}
	job := func(label bool) map[string]any {
		tpl := map[string]any{"spec": map[string]any{"restartPolicy": "Never", "containers": []any{container("job", "100m", "128Mi", "128Mi")}}}
		if label {
			setLabel(tpl, "cnpg.io/jobRole", "full-recovery")
		}
		return object("batch/v1", "Job", "load", map[string]any{"template": tpl})
	}
	recovery := func(o map[string]any) map[string]any {
		setLabel(o, "cnpg.io/jobRole", "full-recovery")
		return o
	}
	proxy := func(o map[string]any) map[string]any {
		setLabel(o, "gateway.networking.k8s.io/gateway-name", "waypoint")
		return o
	}
	masters := []string{"system:masters"}
	var (
		asOperator = identity{user: "system:serviceaccount:cnpg-system:cloudnative-pg", groups: masters}
		asJobs     = identity{user: "system:serviceaccount:kube-system:job-controller", groups: masters}
		asReplicas = identity{user: "system:serviceaccount:kube-system:replicaset-controller", groups: masters}
	)

	// The policies are in force once one refuses.
	for _, o := range committed(t, "restore-room") {
		s.create(o)
	}
	use(map[string]string{"pods": "20"})
	waitFor(t, "the policies", func() bool {
		_, body := s.call("POST", objectPath(pod("1m", "1Mi", "1Mi"), false), pod("1m", "1Mi", "1Mi"), &asReplicas, true)
		return strings.Contains(body, "pods: 20 in use of 24, of which 2 and 2 is kept")
	})

	const byPolicy, byQuota = "is for one restore of a database", "exceeded quota: " + claimQuotaName
	sidecars := pod("500m", "128Mi", "128Mi")
	sidecar := container("proxy", "500m", "128Mi", "128Mi")
	sidecar["restartPolicy"] = "Always"
	sidecars["spec"].(map[string]any)["initContainers"] = []any{sidecar, container("setup", "900m", "128Mi", "128Mi")}

	for _, tc := range []struct {
		name string
		used map[string]string
		o    map[string]any
		as   identity
		// refused is part of the refusal, and empty for a write that passes.
		refused []string
	}{
		{"a pod up to the limit", map[string]string{"limits.memory": "7Gi"}, pod("100m", "1Gi", "1Gi"), asReplicas, nil},
		{"a pod into the room", map[string]string{"limits.memory": "7Gi"}, pod("100m", "1Gi", "2Gi"), asReplicas,
			[]string{"The project hello-two has no room in its limits for this Pod (limits.memory: 7Gi in use of 12Gi, of which 2Gi and 2Gi is kept).", byPolicy, "ask for a higher limit"}},
		{"a pod with sidecars up to the limit", map[string]string{"requests.cpu": "1"}, sidecars, asReplicas, nil},
		{"a pod with sidecars into the room", map[string]string{"requests.cpu": "1100m"}, sidecars, asReplicas, []string{"requests.cpu: 1100m in use of 2700m, of which 500m and 200m is kept"}},
		{"a pod into the room and past it", map[string]string{"limits.memory": "7Gi"}, pod("100m", "1Gi", "4Gi"), asReplicas, []string{byPolicy}},
		{"a pod beside a restore", map[string]string{"limits.memory": "8500Mi"}, pod("100m", "1Gi", "1Gi"), asReplicas, nil},
		{"a pod past the room, beside a restore", map[string]string{"limits.memory": "8500Mi"}, pod("100m", "1Gi", "4Gi"), asReplicas, []string{byQuota}},
		{"a pod of CloudNativePG", map[string]string{"limits.memory": "8Gi"}, pod("100m", "1Gi", "2Gi"), asOperator, nil},
		{"a pod of CloudNativePG past the room", map[string]string{"limits.memory": "8Gi"}, pod("100m", "1Gi", "5Gi"), asOperator, []string{byQuota}},
		{"a pod of the job that brings the data back", map[string]string{"limits.memory": "8Gi"}, recovery(pod("100m", "1Gi", "2Gi")), asJobs, nil},
		{"a pod of another job", map[string]string{"limits.memory": "8Gi"}, pod("100m", "1Gi", "2Gi"), asJobs, []string{byPolicy}},
		{"a person's pod with the job's label", map[string]string{"limits.memory": "8Gi"}, recovery(pod("100m", "1Gi", "2Gi")), admin, []string{byPolicy}},

		{"a pod of the waypoint", map[string]string{"limits.memory": "8Gi", "requests.cpu": "2", "pods": "20"}, proxy(pod("100m", "128Mi", "1Gi")), asReplicas, nil},
		{"a person's pod with the waypoint's label", map[string]string{"limits.memory": "8Gi"}, proxy(pod("100m", "128Mi", "1Gi")), admin, []string{byPolicy, "and for the waypoint of the project"}},

		{"a volume up to the limit", map[string]string{"requests.storage": "50Gi"}, volume("10Gi"), admin, nil},
		{"a volume into the room", map[string]string{"requests.storage": "50Gi"}, volume("11Gi"), admin, []string{"requests.storage: 50Gi in use of 80Gi, of which 20Gi is kept", byPolicy}},
		{"a volume of CloudNativePG", map[string]string{"requests.storage": "60Gi"}, volume("20Gi"), asOperator, nil},

		{"a Cluster up to the limit", map[string]string{"count/clusters.postgresql.cnpg.io": "2", "requests.storage": "40Gi"}, cluster("20Gi", false), admin, nil},
		{"one Cluster too many", map[string]string{"count/clusters.postgresql.cnpg.io": "3"}, cluster("1Gi", false), admin,
			[]string{"for this Cluster (count/clusters.postgresql.cnpg.io: 3 in use of 4, of which 1 is kept)", byPolicy}},
		{"a Cluster of KRO's too many", map[string]string{"count/clusters.postgresql.cnpg.io": "3"}, cluster("1Gi", false), identity{user: asKRO.user, groups: masters}, []string{byPolicy}},
		{"a Cluster with no room for its volume", map[string]string{"requests.storage": "50Gi"}, cluster("20Gi", false), admin, []string{"requests.storage: 50Gi in use of 80Gi, of which 20Gi is kept"}},
		{"a Cluster with no room for its pod", map[string]string{"limits.memory": "7500Mi"}, cluster("1Gi", false), admin, []string{"limits.memory: 7500Mi in use of 12Gi, of which 2Gi and 2Gi is kept"}},
		{"a restore at every limit", map[string]string{"count/clusters.postgresql.cnpg.io": "3", "requests.storage": "60Gi", "limits.memory": "8Gi", "requests.memory": "4Gi", "requests.cpu": "2", "pods": "20"},
			cluster("20Gi", true), admin, nil},
		{"a second restore", map[string]string{"count/clusters.postgresql.cnpg.io": "4"}, cluster("20Gi", true), admin, []string{byQuota}},

		{"a Job", nil, job(false), admin, nil},
		{"a Job with CloudNativePG's label", nil, job(true), admin, []string{"The label cnpg.io/jobRole is for the jobs that CloudNativePG makes"}},
		{"a Job of CloudNativePG", nil, job(true), asOperator, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			use(tc.used)
			code, body := s.call("POST", objectPath(tc.o, false), tc.o, &tc.as, true)
			if len(tc.refused) == 0 && code == 201 {
				return
			}
			missing := 0
			for _, r := range tc.refused {
				if !strings.Contains(body, r) {
					missing++
				}
			}
			if len(tc.refused) > 0 && code == 403 && missing == 0 {
				return
			}
			t.Errorf("%d %s, want %q", code, body, tc.refused)
		})
	}

	// A waypoint that runs is in what is in use, so no room is kept for it any more.
	t.Run("a waypoint that runs", func(t *testing.T) {
		state("Ready: web")
		use(map[string]string{"limits.memory": "9Gi"})
		for limit, refused := range map[string]string{"1Gi": "", "2Gi": "limits.memory: 9Gi in use of 12Gi, of which 2Gi is kept"} {
			o := pod("100m", "1Gi", limit)
			code, body := s.call("POST", objectPath(o, false), o, &asReplicas, true)
			if refused == "" && code != 201 || refused != "" && (code != 403 || !strings.Contains(body, refused)) {
				t.Errorf("a pod with %s: %d %s, want %q", limit, code, body, refused)
			}
		}
		state("Starting: the platform makes it now")
	})

	t.Run("a change", func(t *testing.T) {
		use(nil)
		o := cluster("10Gi", true)
		s.create(o)
		use(map[string]string{"requests.storage": "60Gi", "count/clusters.postgresql.cnpg.io": "4"})
		change := func(size, refused string) {
			t.Helper()
			now := s.get(o)
			now["spec"].(map[string]any)["storage"] = map[string]any{"size": size}
			setLabel(now, "size", size)
			code, body := s.call("PUT", objectPath(o, true), now, nil, true)
			if refused == "" && code == 200 || refused != "" && code == 403 && strings.Contains(body, refused) {
				return
			}
			t.Errorf("a change to %s: %d %s, want %q", size, code, body, refused)
		}
		change("10Gi", "")
		change("11Gi", byPolicy)
	})

	t.Run("a quota without the room", func(t *testing.T) {
		o := s.get(quota)
		delete(meta(o)["annotations"].(map[string]any), "holos.run/restore-room")
		if code, body := s.call("PUT", objectPath(o, true), o, nil, false); code != 200 {
			t.Fatal(code, body)
		}
		use(map[string]string{"pods": "20"})
		waitFor(t, "a pod to pass", func() bool {
			code, _ := s.call("POST", objectPath(pod("1m", "1Mi", "1Mi"), false), pod("1m", "1Mi", "1Mi"), &asReplicas, true)
			return code == 201
		})
	})
}
