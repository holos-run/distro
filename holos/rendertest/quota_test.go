package rendertest

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// claimQuotaName is the one name the project component gives a claim's
// ResourceQuota (Quota, components/project), whether or not the claim asks
// for figures.
const claimQuotaName = "platform-quota-ask-site-owners"

// quotaFigures are the figures of every claim's ResourceQuota. Where the cluster offers
// scheduled-jobs, it has cronjobsFigure too, dashboardsFigure where it has the
// dashboards, and receiversFigure where it has the metrics of the projects (figuresOn).
var quotaFigures = []string{
	"count/agents.api.kagent.dev", "count/bucketclaims.objectstorage.k8s.io", "count/clusters.postgresql.cnpg.io", "count/podmonitors.monitoring.coreos.com",
	"count/prometheusrules.monitoring.coreos.com", "count/servicemonitors.monitoring.coreos.com", "count/workloads.capabilities.holos.run",
	"limits.memory", "pods", "requests.cpu", "requests.memory", "requests.storage",
}

// cronjobsFigure is how many CronJobs a claim may have.
const cronjobsFigure = "count/cronjobs.batch"

// dashboardsFigure is how many dashboards a claim may have.
const dashboardsFigure = "count/persesdashboards.perses.dev"

// receiversFigure is how many AlertmanagerConfigs a claim may have.
const receiversFigure = "count/alertmanagerconfigs.monitoring.coreos.com"

// figuresOn are the figures of a claim's ResourceQuota on the cluster.
func figuresOn(cluster string) []string {
	if cluster != "marina" {
		return quotaFigures
	}
	return slices.Sorted(slices.Values(append(slices.Clone(quotaFigures), cronjobsFigure, dashboardsFigure, receiversFigure)))
}

// restoreRoom reads the annotation holos.run/restore-room of a ResourceQuota: the
// part of its figures that is for one restore of a database.
func restoreRoom(s string) (figures, error) {
	if !strings.Contains(s, "count/clusters.postgresql.cnpg.io=1") || !strings.Contains(s, "requests.storage=") {
		return figures{}, fmt.Errorf("%q has no room for a Cluster and its volume", s)
	}
	return quotaRoom(s)
}

// quotaRoom reads a part of a quota's figures, <figure>=<quantity>,...
func quotaRoom(s string) (figures, error) {
	var f figures
	room := map[string]string{}
	for _, part := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(part, "=")
		if !ok || !slices.Contains(quotaFigures, k) {
			return f, fmt.Errorf("%q is no figure of the quota", part)
		}
		room[k] = v
	}
	var err error
	if f.cpuMilli, err = millicores(room["requests.cpu"]); err != nil {
		return f, err
	}
	if f.memMiB, err = mebibytes(room["requests.memory"]); err != nil {
		return f, err
	}
	if f.limitMiB, err = mebibytes(room["limits.memory"]); err != nil {
		return f, err
	}
	f.pods, err = strconv.Atoi(room["pods"])
	return f, err
}

// figures are what a pod, or a namespace's quota, counts of the four figures a
// claim's ResourceQuota holds: millicores and MiB requested, MiB of memory
// limit, and pods.
type figures struct {
	cpuMilli, memMiB, limitMiB, pods int
}

func (f figures) add(g figures, n int) figures {
	return figures{f.cpuMilli + n*g.cpuMilli, f.memMiB + n*g.memMiB, f.limitMiB + n*g.limitMiB, f.pods + n*g.pods}
}

func (f figures) String() string {
	return fmt.Sprintf("requests.cpu %dm, requests.memory %dMi, limits.memory %dMi, pods %d", f.cpuMilli, f.memMiB, f.limitMiB, f.pods)
}

// over names each figure of f above hard.
func (f figures) over(hard figures) []string {
	var out []string
	if f.cpuMilli > hard.cpuMilli {
		out = append(out, fmt.Sprintf("requests.cpu %dm > %dm", f.cpuMilli, hard.cpuMilli))
	}
	if f.memMiB > hard.memMiB {
		out = append(out, fmt.Sprintf("requests.memory %dMi > %dMi", f.memMiB, hard.memMiB))
	}
	if f.limitMiB > hard.limitMiB {
		out = append(out, fmt.Sprintf("limits.memory %dMi > %dMi", f.limitMiB, hard.limitMiB))
	}
	if f.pods > hard.pods {
		out = append(out, fmt.Sprintf("pods %d > %d", f.pods, hard.pods))
	}
	return out
}

var cpuQuantity = regexp.MustCompile(`^([0-9]+)(m?)$`)

// millicores is a Kubernetes CPU quantity in millicores; an empty one is 0.
func millicores(q string) (int, error) {
	if q == "" {
		return 0, nil
	}
	m := cpuQuantity.FindStringSubmatch(q)
	if m == nil {
		return 0, fmt.Errorf("CPU quantity %q is not one the test reads", q)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, err
	}
	if m[2] == "" {
		n *= 1000
	}
	return n, nil
}

// resources are a container's, or a LimitRange's defaults.
type resources struct {
	Requests map[string]string `yaml:"requests" json:"requests"`
	Limits   map[string]string `yaml:"limits" json:"limits"`
}

type quotaContainer struct {
	Name          string    `yaml:"name"`
	RestartPolicy string    `yaml:"restartPolicy"`
	Resources     resources `yaml:"resources"`
}

type quotaPodSpec struct {
	Containers     []quotaContainer `yaml:"containers"`
	InitContainers []quotaContainer `yaml:"initContainers"`
}

// limitRange is a LimitRange's container defaults.
type limitRange struct {
	DefaultRequest map[string]string
	Default        map[string]string
}

// containerFigures are a container's figures as admission leaves them: a
// limit with no request is the request too, as the API server defaults it,
// and then the LimitRange gives what is still missing its default request and
// default limit.
func containerFigures(c quotaContainer, lr limitRange) (figures, error) {
	q := func(m map[string]string, k string) string {
		if m == nil {
			return ""
		}
		return m[k]
	}
	cpu, mem, limit := q(c.Resources.Requests, "cpu"), q(c.Resources.Requests, "memory"), q(c.Resources.Limits, "memory")
	if cpu == "" {
		cpu = q(c.Resources.Limits, "cpu")
	}
	if mem == "" {
		mem = limit
	}
	if cpu == "" {
		cpu = q(lr.DefaultRequest, "cpu")
	}
	if mem == "" {
		mem = q(lr.DefaultRequest, "memory")
	}
	if limit == "" {
		limit = q(lr.Default, "memory")
	}
	var f figures
	var err error
	if f.cpuMilli, err = millicores(cpu); err != nil {
		return f, err
	}
	if f.memMiB, err = mebibytes(mem); err != nil {
		return f, err
	}
	if f.limitMiB, err = mebibytes(limit); err != nil {
		return f, err
	}
	var missing []string
	for _, m := range []struct{ figure, q string }{{"requests.cpu", cpu}, {"requests.memory", mem}, {"limits.memory", limit}} {
		if m.q == "" {
			missing = append(missing, m.figure)
		}
	}
	if len(missing) > 0 {
		return f, fmt.Errorf("container %s states no %s and the namespace's LimitRange gives none, so the quota refuses its pod", c.Name, strings.Join(missing, ", "))
	}
	if f.memMiB > f.limitMiB {
		return f, fmt.Errorf("container %s requests %s of memory, above its limit %s, which admission refuses", c.Name, mem, limit)
	}
	return f, nil
}

// podFigures are a pod's figures as the quota counts them: the larger of its
// containers' sum with every native sidecar and of each init container's with
// the sidecars started before it, figure by figure.
func podFigures(spec quotaPodSpec, lr limitRange) (figures, error) {
	var sidecars, peak figures
	for _, c := range spec.InitContainers {
		f, err := containerFigures(c, lr)
		if err != nil {
			return figures{}, fmt.Errorf("init %w", err)
		}
		if c.RestartPolicy == "Always" {
			sidecars = sidecars.add(f, 1)
			peak = maxFigures(peak, sidecars)
			continue
		}
		peak = maxFigures(peak, sidecars.add(f, 1))
	}
	running := sidecars
	for _, c := range spec.Containers {
		f, err := containerFigures(c, lr)
		if err != nil {
			return figures{}, err
		}
		running = running.add(f, 1)
	}
	out := maxFigures(running, peak)
	out.pods = 1
	return out, nil
}

func maxFigures(a, b figures) figures {
	return figures{max(a.cpuMilli, b.cpuMilli), max(a.memMiB, b.memMiB), max(a.limitMiB, b.limitMiB), max(a.pods, b.pods)}
}

// waypointParameters reads a waypoint Gateway's parameters ConfigMap, whose
// keys istiod merges into what it generates: the deployment's replicas, and
// the istio-proxy container's resources over istiod's waypoint resources,
// key by key. Anything else that changes the pods' count or size, such as
// another container, an init container or an autoscaler, is a problem the
// test cannot count, and so is refused.
func waypointParameters(data map[string]string, base quotaPodSpec) (int, quotaPodSpec, []string) {
	var problems []string
	for k := range data {
		if k != "deployment" && k != "service" && k != "serviceAccount" {
			problems = append(problems, fmt.Sprintf("key %q", k))
		}
	}
	var deployment struct {
		Spec struct {
			Replicas *int `yaml:"replicas"`
			Template struct {
				Spec struct {
					Containers []struct {
						Name      string     `yaml:"name"`
						Resources *resources `yaml:"resources"`
					} `yaml:"containers"`
					InitContainers []any `yaml:"initContainers"`
				} `yaml:"spec"`
			} `yaml:"template"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(data["deployment"]), &deployment); err != nil {
		return 0, base, append(problems, fmt.Sprintf("deployment: %v", err))
	}
	n := 1
	if deployment.Spec.Replicas != nil {
		n = *deployment.Spec.Replicas
	}
	if len(deployment.Spec.Template.Spec.InitContainers) > 0 {
		problems = append(problems, "init containers")
	}
	pod := quotaPodSpec{Containers: slices.Clone(base.Containers)}
	for _, c := range deployment.Spec.Template.Spec.Containers {
		if c.Name != "istio-proxy" {
			problems = append(problems, fmt.Sprintf("container %q", c.Name))
			continue
		}
		if c.Resources == nil {
			continue
		}
		merged := resources{Requests: map[string]string{}, Limits: map[string]string{}}
		for k, v := range base.Containers[0].Resources.Requests {
			merged.Requests[k] = v
		}
		for k, v := range base.Containers[0].Resources.Limits {
			merged.Limits[k] = v
		}
		for k, v := range c.Resources.Requests {
			merged.Requests[k] = v
		}
		for k, v := range c.Resources.Limits {
			merged.Limits[k] = v
		}
		pod.Containers[0].Resources = merged
	}
	return n, pod, problems
}

// claimLoad is one workload in a claim's namespace.
type claimLoad struct {
	name   string
	pods   int
	pod    figures
	rolls  bool
	source string
}

// databaseSidecar is the container that sends a PostgreSQL server's backups, as
// Backups.spec states it (components/backups.cue).
var databaseSidecar = quotaContainer{Name: "plugin-barman-cloud", Resources: resources{
	Requests: map[string]string{"cpu": "10m", "memory": "64Mi"},
	Limits:   map[string]string{"memory": "512Mi"},
}}

// claimNamespaceKinds are the kinds the render puts in a claim's namespace
// that make no pods there, by group/kind, beyond noPods. kagent's run every
// agent as a Substrate actor in the claim's atespace, on a worker in
// ate-workers (components/kagent), and Quay's are the registry's. A claim that
// opts in to Temporal adds a Webhook generator, which External Secrets runs in
// its own namespace, and GroupAttributes, which holos-controller writes to
// Keycloak, and on a cluster with temporal-worker-controller a Connection,
// which makes no pods. A WorkerDeployment makes pods and is counted in
// checkClaimQuotas: the claim's people write most, but the platform renders
// the layer workflows' worker in the claim previews.
var claimNamespaceKinds = map[string]bool{
	"api.kagent.dev/Agent":                   true,
	"api.kagent.dev/AgentTemplate":           true,
	"api.kagent.dev/EgressPolicy":            true,
	"api.kagent.dev/Harness":                 true,
	"api.kagent.dev/ModelConfig":             true,
	"generators.external-secrets.io/Webhook": true,
	"keycloak.holos.run/GroupAttribute":      true,
	"networking.istio.io/ServiceEntry":       true,
	"quay.holos.run/Organization":            true,
	"quay.holos.run/Repository":              true,
	"temporal.io/Connection":                 true,
}

// TestClaimPodsFitQuota checks, on every cluster of the committed render, that
// every claim's namespace has the platform's ResourceQuota and LimitRange,
// and that what the render runs there fits the quota with room for one
// Deployment's rollout: the claim's own manifests and its route's sign-in
// proxy. A container that states no
// requests is counted at the LimitRange's defaults, as admission gives them,
// and one the quota would refuse fails the test. Each Deployment, StatefulSet
// and WorkerPool counts at its replicas, a Job at its parallelism, a CronJob
// once, and one surge pod of the largest Deployment for a rolling update.
//
// The render is what the platform and the claim's manifests ask for; what an
// owner runs with kubectl is theirs to fit, and the quota refuses it.
func TestClaimPodsFitQuota(t *testing.T) {
	trees, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(trees) == 0 {
		t.Fatal("no cluster in deploy/clusters")
	}
	for _, tree := range trees {
		cluster := filepath.Base(tree)
		t.Run(cluster, func(t *testing.T) {
			checkClaimQuotas(t, tree)
		})
	}
}

func checkClaimQuotas(t *testing.T, tree string) {
	objects := readObjects(t, tree)

	// The claims are the namespaces project-<claim> renders.
	claims := map[string]bool{}
	for _, o := range objects {
		if o.Kind == "Namespace" && strings.Contains(o.path, string(filepath.Separator)+"project-"+o.Metadata.Name+string(filepath.Separator)) {
			claims[o.Metadata.Name] = true
		}
	}
	if len(claims) == 0 {
		t.Skipf("%s renders no claim", tree)
	}

	hard := map[string]figures{}
	ranges := map[string]limitRange{}
	waypointPod := quotaPodSpec{}
	byKey := map[string]object{}
	for _, o := range objects {
		byKey[o.Kind+" "+o.Metadata.Namespace+"/"+o.Metadata.Name] = o
		switch {
		case o.Kind == "ConfigMap" && o.Metadata.Namespace == "istio-system" && o.Metadata.Name == "values":
			var merged struct {
				Global struct {
					Waypoint struct {
						Resources resources `json:"resources"`
					} `json:"waypoint"`
				} `json:"global"`
			}
			if err := json.Unmarshal([]byte(o.Data["merged-values"]), &merged); err != nil {
				t.Fatalf("%s: merged-values: %v", o.path, err)
			}
			waypointPod.Containers = []quotaContainer{{Name: "istio-proxy", Resources: merged.Global.Waypoint.Resources}}
		case !claims[o.Metadata.Namespace]:
		case o.Kind == "ResourceQuota":
			if o.Metadata.Name != claimQuotaName {
				t.Errorf("%s: claim %s has a ResourceQuota %s, not the platform's %s", o.path, o.Metadata.Namespace, o.Metadata.Name, claimQuotaName)
				continue
			}
			if _, ok := hard[o.Metadata.Namespace]; ok {
				t.Errorf("%s: claim %s has a second ResourceQuota", o.path, o.Metadata.Namespace)
			}
			var spec struct {
				Hard map[string]string `yaml:"hard"`
			}
			if err := o.Spec.Decode(&spec); err != nil {
				t.Fatalf("%s: %v", o.path, err)
			}
			var f figures
			var err error
			if f.cpuMilli, err = millicores(spec.Hard["requests.cpu"]); err != nil {
				t.Fatalf("%s: %v", o.path, err)
			}
			f.memMiB = requiredMebibytes(t, o.path, "spec.hard requests.memory", spec.Hard["requests.memory"])
			f.limitMiB = requiredMebibytes(t, o.path, "spec.hard limits.memory", spec.Hard["limits.memory"])
			if f.pods, err = strconv.Atoi(spec.Hard["pods"]); err != nil {
				t.Fatalf("%s: spec.hard pods: %v", o.path, err)
			}
			keys := slices.Sorted(maps.Keys(spec.Hard))
			if f.cpuMilli == 0 || !slices.Equal(keys, figuresOn(filepath.Base(tree))) {
				t.Errorf("%s: spec.hard has %v, want %v", o.path, keys, figuresOn(filepath.Base(tree)))
			}
			// What the render runs has to fit without the rooms for a restore and for
			// the project's waypoint.
			room, err := restoreRoom(o.Metadata.Annotations["holos.run/restore-room"])
			if err != nil {
				t.Errorf("%s: holos.run/restore-room: %v", o.path, err)
			}
			f = f.add(room, -1)
			if v := o.Metadata.Annotations["holos.run/waypoint-room"]; v != "" {
				room, err := quotaRoom(v)
				if err != nil || room.pods == 0 || room.limitMiB == 0 {
					t.Errorf("%s: holos.run/waypoint-room %q has no room for a waypoint: %v", o.path, v, err)
				}
				f = f.add(room, -1)
			}
			hard[o.Metadata.Namespace] = f
		case o.Kind == "LimitRange":
			var spec struct {
				Limits []struct {
					Type           string            `yaml:"type"`
					Default        map[string]string `yaml:"default"`
					DefaultRequest map[string]string `yaml:"defaultRequest"`
				} `yaml:"limits"`
			}
			if err := o.Spec.Decode(&spec); err != nil {
				t.Fatalf("%s: %v", o.path, err)
			}
			if o.Metadata.Name != "platform-default" || len(spec.Limits) != 1 || spec.Limits[0].Type != "Container" {
				t.Errorf("%s: claim %s's LimitRange %s is not the platform's one Container default", o.path, o.Metadata.Namespace, o.Metadata.Name)
				continue
			}
			ranges[o.Metadata.Namespace] = limitRange{DefaultRequest: spec.Limits[0].DefaultRequest, Default: spec.Limits[0].Default}
		}
	}

	loads := map[string][]claimLoad{}
	var unknown []string
	for _, o := range objects {
		ns := o.Metadata.Namespace
		if !claims[ns] {
			continue
		}
		group, _, versioned := strings.Cut(o.APIVersion, "/")
		if !versioned {
			group = ""
		}
		name := o.Kind + " " + o.Metadata.Name
		add := func(n int, spec quotaPodSpec, rolls bool) {
			f, err := podFigures(spec, ranges[ns])
			if err != nil {
				t.Errorf("%s: %s in claim %s: %v", o.path, name, ns, err)
				return
			}
			loads[ns] = append(loads[ns], claimLoad{name: name, pods: n, pod: f, rolls: rolls, source: o.path})
		}
		decode := func(v any) {
			if err := o.Spec.Decode(v); err != nil {
				t.Fatalf("%s: %s: %v", o.path, name, err)
			}
		}
		type template struct {
			Spec quotaPodSpec `yaml:"spec"`
		}
		switch {
		case (o.Kind == "Deployment" || o.Kind == "StatefulSet") && group == "apps":
			var spec struct {
				Replicas *int     `yaml:"replicas"`
				Template template `yaml:"template"`
			}
			decode(&spec)
			n := 1
			if spec.Replicas != nil {
				n = *spec.Replicas
			}
			add(n, spec.Template.Spec, o.Kind == "Deployment")
		case o.Kind == "WorkerDeployment" && group == "temporal.io":
			// temporal-worker-controller runs each version as a
			// Deployment of the template's pods at replicas; a rollout
			// runs the new version beside the old until the old drains,
			// which the surge pod counts.
			var spec struct {
				Replicas *int     `yaml:"replicas"`
				Template template `yaml:"template"`
			}
			decode(&spec)
			n := 1
			if spec.Replicas != nil {
				n = *spec.Replicas
			}
			add(n, spec.Template.Spec, true)
		case o.Kind == "Job" && group == "batch":
			var spec struct {
				Parallelism *int     `yaml:"parallelism"`
				Template    template `yaml:"template"`
			}
			decode(&spec)
			n := 1
			if spec.Parallelism != nil {
				n = *spec.Parallelism
			}
			add(n, spec.Template.Spec, false)
		case o.Kind == "CronJob" && group == "batch":
			var spec struct {
				JobTemplate struct {
					Spec struct {
						Template template `yaml:"template"`
					} `yaml:"spec"`
				} `yaml:"jobTemplate"`
			}
			decode(&spec)
			add(1, spec.JobTemplate.Spec.Template.Spec, false)
		case o.Kind == "WorkerPool" && group == "ate.dev":
			// Its workers are a Deployment in the pool's namespace.
			var spec struct {
				Replicas *int `yaml:"replicas"`
				Template struct {
					Resources resources `yaml:"resources"`
				} `yaml:"template"`
			}
			decode(&spec)
			n := 1
			if spec.Replicas != nil {
				n = *spec.Replicas
			}
			if n > 0 {
				// A worker that states nothing would be counted at the
				// LimitRange's default, and stopped at its limit, which no
				// worker is sized for.
				r := spec.Template.Resources
				if r.Requests["cpu"] == "" || r.Requests["memory"] == "" || r.Limits["memory"] == "" {
					t.Errorf("%s: %s in claim %s runs %d workers in the claim's namespace and its template states resources %+v; a scaled pool must state requests.cpu, requests.memory and limits.memory, or the LimitRange's container defaults size its workers", o.path, name, ns, n, r)
					continue
				}
				add(n, quotaPodSpec{Containers: []quotaContainer{{Name: "worker", Resources: r}}}, true)
			}
		case o.Kind == "Cluster" && group == "postgresql.cnpg.io":
			// A pod for each instance. One starts again in its place, with no surge. In a
			// production project each also has the container that sends the backups, of
			// the size of databaseSidecar.
			var spec struct {
				Instances int       `yaml:"instances"`
				Resources resources `yaml:"resources"`
			}
			decode(&spec)
			add(spec.Instances, quotaPodSpec{Containers: []quotaContainer{{Name: "postgres", Resources: spec.Resources}, databaseSidecar}}, false)
		case o.Kind == "Gateway" && group == "gateway.networking.k8s.io":
			var spec struct {
				GatewayClassName string `yaml:"gatewayClassName"`
				Infrastructure   struct {
					ParametersRef struct {
						Kind string `yaml:"kind"`
						Name string `yaml:"name"`
					} `yaml:"parametersRef"`
				} `yaml:"infrastructure"`
			}
			decode(&spec)
			if spec.GatewayClassName != "istio-waypoint" {
				t.Errorf("%s: %s in claim %s is of class %q, whose pods the test does not know", o.path, name, ns, spec.GatewayClassName)
				continue
			}
			if len(waypointPod.Containers) == 0 {
				t.Fatalf("%s renders no ConfigMap istio-system/values, istiod's, for the waypoint's resources", tree)
			}
			n, pod := 1, waypointPod
			if ref := spec.Infrastructure.ParametersRef; ref.Name != "" {
				cm, ok := byKey[ref.Kind+" "+ns+"/"+ref.Name]
				if !ok {
					t.Fatalf("%s: %s's parameters, %s %s, are not rendered", o.path, name, ref.Kind, ref.Name)
				}
				var problems []string
				n, pod, problems = waypointParameters(cm.Data, waypointPod)
				if len(problems) > 0 {
					t.Errorf("%s: %s's parameters change its pods in ways the test cannot count: %s", cm.path, name, strings.Join(problems, "; "))
					continue
				}
			}
			add(n, pod, true)
		case noPods[group+"/"+o.Kind] || claimNamespaceKinds[group+"/"+o.Kind]:
		default:
			unknown = append(unknown, fmt.Sprintf("%s (%s, %s)", group+"/"+o.Kind, o.APIVersion, o.path))
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		t.Fatalf("%s renders kinds into a claim's namespace that the test has not classified; add each to claimNamespaceKinds if it makes no pods there, or count its pods in checkClaimQuotas:\n  %s", tree, strings.Join(slices.Compact(unknown), "\n  "))
	}

	for claim := range claims {
		h, ok := hard[claim]
		if !ok {
			t.Errorf("claim %s renders no ResourceQuota", claim)
			continue
		}
		if _, ok := ranges[claim]; !ok {
			t.Errorf("claim %s renders no LimitRange", claim)
			continue
		}
		var total, surge figures
		var b strings.Builder
		for _, l := range loads[claim] {
			total = total.add(l.pod, l.pods)
			if l.rolls && l.pods > 0 {
				surge = maxFigures(surge, l.pod)
			}
			fmt.Fprintf(&b, "  %d x {%s}  %s\n", l.pods, l.pod, l.name)
		}
		surge.pods = min(surge.pods, 1)
		fmt.Fprintf(&b, "  1 x {%s}  one rollout's surge pod\n", surge)
		total = total.add(surge, 1)
		if over := total.over(h); len(over) > 0 {
			t.Errorf("claim %s: the render runs {%s} in its namespace, above its quota {%s}: %s\n%s", claim, total, h, strings.Join(over, ", "), b.String())
			continue
		}
		t.Logf("claim %s: {%s} of {%s}\n%s", claim, total, h, b.String())
	}
}

// quotaClaim is the test's claim on cluster, with quota, which is CUE or
// empty.
func quotaClaim(cluster, quota string) string {
	return `package projects

projects: "quota-test": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "` + cluster + `"
	owners: "quota-owner@bank.internal": _
	` + quota + `
}
`
}

// TestClaimQuota checks that a claim may ask for quota figures up to its
// clusters' caps (claimQuotas, collections.cue): above one, cue vet at the
// root and holos's render of the claim's component fail with the claim, the
// figure, the cluster and whom to ask in the message, and so does a claim
// whose figures, its own with the default for the rest, would request more
// memory than they limit. Otherwise the render names the quota
// platform-quota-ask-site-owners, holds the figures asked for, as the API
// server writes them back (4000m as 4), beside the cluster's default for the
// rest, with the room for one restore on top, says in its description whether they are the default or the claim's,
// and syncs the LimitRange a wave before the quota.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does, for the
// same reasons.
func TestClaimQuota(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	for _, tc := range []struct {
		name     string
		cluster  string
		quota    string
		message  string
		describe string
		hard     map[string]string
	}{
		{name: "above the cap on treasury", cluster: "treasury", quota: `quota: {"limits.memory": "64Gi", pods: 30}`,
			message: `claim quota-test asks for limits.memory 64Gi, above the 16Gi cluster treasury allows a claim (claimQuota.max, clusters.cue): ask the owners of site garage, jeff@bank.internal, to raise it`},
		{name: "above the cap on tidepool", cluster: "tidepool", quota: `quota: {"requests.memory": "1Gi"}`,
			message: `claim quota-test asks for requests.memory 1Gi, above the 512Mi cluster tidepool allows a claim (claimQuota.max, clusters.cue): ask the owners of site laptop, admin@example.com, to raise it`},
		{name: "requests above limits on treasury", cluster: "treasury", quota: `quota: {"requests.memory": "8Gi", "limits.memory": "6Gi"}`,
			message: `claim quota-test's quota on cluster treasury would allow requests.memory 8Gi, above its limits.memory 6Gi`},
		{name: "a limit below the default request on tidepool", cluster: "tidepool", quota: `quota: {"limits.memory": "200Mi"}`,
			message: `claim quota-test's quota on cluster tidepool would allow requests.memory 256Mi, above its limits.memory 200Mi`},
		{name: "at the cap on treasury", cluster: "treasury", quota: `quota: {"requests.cpu": "4000m", "limits.memory": "16384Mi"}`,
			describe: "The quota claim quota-test asks for on cluster treasury (quota, projects/quota-test.cue)",
			hard:     map[string]string{"requests.cpu": "4500m", "requests.memory": "6Gi", "limits.memory": "18Gi", "pods": "22", "requests.storage": "80Gi", "count/clusters.postgresql.cnpg.io": "4"}},
		{name: "none on tidepool", cluster: "tidepool",
			describe: "The platform's default quota for claim quota-test on cluster tidepool",
			hard:     map[string]string{"requests.cpu": "1100m", "requests.memory": "384Mi", "limits.memory": "1536Mi", "pods": "12", "requests.storage": "15Gi", "count/clusters.postgresql.cnpg.io": "2"}},
		{name: "above the cap of Clusters on treasury", cluster: "treasury", quota: `quota: {"count/clusters.postgresql.cnpg.io": 11, "requests.storage": "300Gi"}`,
			message: `claim quota-test asks for count/clusters.postgresql.cnpg.io 11, above the 10, and requests.storage 300Gi, above the 200Gi cluster treasury allows a claim`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := module(t, map[string]string{
				filepath.Join("projects", "quota-test.cue"): quotaClaim(tc.cluster, tc.quota),
				testPeopleFile: testPerson("quota-owner@bank.internal"),
			})
			fails := tc.message != ""
			// holos joins --write-to to the directory it runs in, even when
			// it is absolute, so the render goes to a directory of the copy.
			for _, args := range [][]string{
				{"cue", "vet", "."},
				{"holos", "render", "component", "./components/project",
					"-t", "project=quota-test", "-t", "clusterName=" + tc.cluster,
					"-t", "holos_component_name=project-quota-test",
					"--write-to", "rendered"},
			} {
				got, err := run(dir, args...)
				command := strings.Join(args[:min(len(args), 4)], " ")
				switch {
				case fails && err == nil:
					t.Errorf("%s: passed, want it to fail with %q", command, tc.message)
				case fails && !strings.Contains(got, tc.message):
					t.Errorf("%s: failed without %q:\n%s", command, tc.message, got)
				case !fails && err != nil:
					t.Fatalf("%s: %v:\n%s", command, err, got)
				}
			}
			if fails {
				return
			}
			matches, err := filepath.Glob(filepath.Join(dir, "rendered", "clusters", tc.cluster, "components", "project-quota-test", "resourcequota-*.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if len(matches) != 1 {
				t.Fatalf("the render holds ResourceQuotas %v, want one", matches)
			}
			data, err := os.ReadFile(matches[0])
			if err != nil {
				t.Fatal(err)
			}
			var rq struct {
				Metadata struct {
					Name        string            `yaml:"name"`
					Annotations map[string]string `yaml:"annotations"`
				} `yaml:"metadata"`
				Spec struct {
					Hard map[string]string `yaml:"hard"`
				} `yaml:"spec"`
			}
			if err := yaml.Unmarshal(data, &rq); err != nil {
				t.Fatal(err)
			}
			if rq.Metadata.Name != claimQuotaName {
				t.Errorf("the ResourceQuota is %s, want %s", rq.Metadata.Name, claimQuotaName)
			}
			if d := rq.Metadata.Annotations["holos.run/description"]; !strings.Contains(d, tc.describe) {
				t.Errorf("the ResourceQuota's description is %q, want it to say %q", d, tc.describe)
			}
			// The LimitRange's defaults are in place before the quota that
			// needs them.
			lr := readYAMLMap(t, filepath.Join(filepath.Dir(matches[0]), "limitrange-platform-default.yaml"))
			lrWave, _ := lr["metadata"].(map[string]any)["annotations"].(map[string]any)["argocd.argoproj.io/sync-wave"].(string)
			rqWave := rq.Metadata.Annotations["argocd.argoproj.io/sync-wave"]
			lw, err1 := strconv.Atoi(lrWave)
			rw, err2 := strconv.Atoi(rqWave)
			if err1 != nil || err2 != nil || lw >= rw {
				t.Errorf("the LimitRange syncs in wave %q and the ResourceQuota in %q, want the LimitRange's earlier", lrWave, rqWave)
			}
			for k, v := range tc.hard {
				if rq.Spec.Hard[k] != v {
					t.Errorf("spec.hard %s is %q, want %q", k, rq.Spec.Hard[k], v)
				}
			}
		})
	}
}
