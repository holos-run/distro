package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// claimQuotaNames are the two names the project component gives a claim's
// ResourceQuota (Quota, components/project): the platform's default, and the
// figures a claim asks for.
var claimQuotaNames = []string{"platform-default-ask-site-owners", "claim-quota-ask-site-owners"}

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

// claimLoad is one workload in a claim's namespace.
type claimLoad struct {
	name   string
	pods   int
	pod    figures
	rolls  bool
	source string
}

// claimNamespaceKinds are the kinds the render puts in a claim's namespace
// that make no pods there, by group/kind, beyond noPods. kagent's run every
// agent as a Substrate actor in the claim's atespace, on a worker in
// ate-workers (components/kagent), and Quay's are the registry's.
var claimNamespaceKinds = map[string]bool{
	"api.kagent.dev/Agent":             true,
	"api.kagent.dev/AgentTemplate":     true,
	"api.kagent.dev/EgressPolicy":      true,
	"api.kagent.dev/Harness":           true,
	"api.kagent.dev/ModelConfig":       true,
	"networking.istio.io/ServiceEntry": true,
	"quay.holos.run/Organization":      true,
	"quay.holos.run/Repository":        true,
}

// TestClaimPodsFitQuota checks, on every cluster of the committed render, that
// every claim's namespace has the platform's ResourceQuota and LimitRange,
// and that what the render runs there fits the quota with room for one
// Deployment's rollout: the claim's own manifests, its route's sign-in proxy,
// and a bound product's pods, such as Planboard's waypoint, at istiod's
// waypoint requests and limits, and its proxy. A container that states no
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
			if !slices.Contains(claimQuotaNames, o.Metadata.Name) {
				t.Errorf("%s: claim %s has a ResourceQuota %s, which is not one of the platform's names %v", o.path, o.Metadata.Namespace, o.Metadata.Name, claimQuotaNames)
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
			if f.cpuMilli == 0 || len(spec.Hard) != 4 {
				t.Errorf("%s: spec.hard is %v, want requests.cpu, requests.memory, limits.memory and pods", o.path, spec.Hard)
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
				add(n, quotaPodSpec{Containers: []quotaContainer{{Name: "worker", Resources: spec.Template.Resources}}}, true)
			}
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
			n := 1
			if ref := spec.Infrastructure.ParametersRef; ref.Name != "" {
				cm, ok := byKey[ref.Kind+" "+ns+"/"+ref.Name]
				if !ok {
					t.Fatalf("%s: %s's parameters, %s %s, are not rendered", o.path, name, ref.Kind, ref.Name)
				}
				var deployment struct {
					Spec struct {
						Replicas *int `yaml:"replicas"`
					} `yaml:"spec"`
				}
				if err := yaml.Unmarshal([]byte(cm.Data["deployment"]), &deployment); err != nil {
					t.Fatalf("%s: deployment: %v", cm.path, err)
				}
				if deployment.Spec.Replicas != nil {
					n = *deployment.Spec.Replicas
				}
			}
			add(n, waypointPod, true)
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
// figure, the cluster and whom to ask in the message; at or under it, the
// render names the quota claim-quota-ask-site-owners and holds the figures
// asked for, as the API server writes them back (4000m as 4), beside the
// cluster's default for the rest; and with none, it is
// platform-default-ask-site-owners at the cluster's default.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does, for the
// same reasons.
func TestClaimQuota(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	for _, tc := range []struct {
		name    string
		cluster string
		quota   string
		message string
		quotaAs string
		hard    map[string]string
	}{
		{name: "above the cap on treasury", cluster: "treasury", quota: `quota: {"limits.memory": "64Gi", pods: 30}`,
			message: `claim quota-test asks for limits.memory 64Gi, above the 16Gi cluster treasury allows a claim (claimQuota.max, clusters.cue): ask the owners of site garage, jeff@bank.internal, to raise it`},
		{name: "above the cap on tidepool", cluster: "tidepool", quota: `quota: {"requests.memory": "1Gi"}`,
			message: `claim quota-test asks for requests.memory 1Gi, above the 512Mi cluster tidepool allows a claim (claimQuota.max, clusters.cue): ask the owners of site laptop, admin@example.com, to raise it`},
		{name: "at the cap on treasury", cluster: "treasury", quota: `quota: {"requests.cpu": "4000m", "limits.memory": "16384Mi"}`,
			quotaAs: "claim-quota-ask-site-owners",
			hard:    map[string]string{"requests.cpu": "4", "requests.memory": "4Gi", "limits.memory": "16Gi", "pods": "20"}},
		{name: "none on tidepool", cluster: "tidepool",
			quotaAs: "platform-default-ask-site-owners",
			hard:    map[string]string{"requests.cpu": "1", "requests.memory": "256Mi", "limits.memory": "1Gi", "pods": "10"}},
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
					Name string `yaml:"name"`
				} `yaml:"metadata"`
				Spec struct {
					Hard map[string]string `yaml:"hard"`
				} `yaml:"spec"`
			}
			if err := yaml.Unmarshal(data, &rq); err != nil {
				t.Fatal(err)
			}
			if rq.Metadata.Name != tc.quotaAs {
				t.Errorf("the ResourceQuota is %s, want %s", rq.Metadata.Name, tc.quotaAs)
			}
			for k, v := range tc.hard {
				if rq.Spec.Hard[k] != v {
					t.Errorf("spec.hard %s is %q, want %q", k, rq.Spec.Hard[k], v)
				}
			}
		})
	}
}
