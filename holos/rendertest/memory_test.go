package rendertest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// controlPlaneRole is the label and the taint of a control plane node, as
// Talos sets them.
const controlPlaneRole = "node-role.kubernetes.io/control-plane"

// claimPodsMiB is the allowance for the pods of a newcomer's first claim: its
// atespace-setup Job, 32Mi (components/ate-api-job.cue), and room for an
// oauth2-proxy or a small workload behind sign-in, which the gVisor spike put
// at about 38 MiB.
const claimPodsMiB = 128

// packagePodsMiB is the allowance on tidepool-large for the packages a fork
// adds, which no render here holds (docs/packages.md): 64 MiB each for the API,
// the program that serves the static sites and the broker. The sites themselves
// run in the gVisor worker, whose own request has them.
const packagePodsMiB = 3 * 64

// laptopClusters are the clusters cmd/tidepool brings up on one machine.
var laptopClusters = []string{"tidepool", "tidepool-large"}

// workload is one entry of the breakdown: what makes the pods, how many, and
// the memory each requests.
type workload struct {
	name     string
	pods     int
	podMiB   int
	totalMiB int
}

// TestTidepoolWorkerMemoryRequests checks that the memory requests of every
// pod the scheduler places on a laptop cluster's one worker fit the worker's
// allocatable. The control plane keeps its NoSchedule
// taint, so every pod but those pinned to it lands on the worker, and the
// scheduler places by requests, not use: a total above allocatable leaves pods
// Pending with "Insufficient memory" on the first boot.
//
// It reads the committed render, holos/deploy/clusters/<cluster>, which CI's
// Render job holds to the CUE, and counts:
//
//   - each Deployment, StatefulSet and ReplicaSet at its replicas, each Job at
//     its parallelism, each CronJob and Pod once, and each DaemonSet once, the
//     worker's copy;
//   - the pods operators and controllers make from the render: a CloudNativePG
//     Cluster's and a Keycloak's instances at their resources, a
//     KeycloakRealmImport's Job at its Keycloak's, which it inherits, each
//     WorkerPool's workers at their template's, and each Gateway of class
//     istio at the replicas its parameters ConfigMap gives
//     istiod, each pod at istiod's proxy request;
//   - an allowance for what no render holds: one claim's pods (claimPodsMiB)
//     and, on tidepool-large, the packages a fork adds (packagePodsMiB).
//
// A pod's request is the larger of its containers' with its native sidecars
// (init containers that always restart) and its largest init container's with
// the sidecars started before it, as the scheduler computes it. A pod that
// tolerates the control plane's taint and selects control plane nodes is not
// on the worker and is left out. The mesh is ambient, so no pod gets an
// injected sidecar. A Keycloak, the realm import's fallback to it, and
// istiod's proxy must each state a memory request, and
// a kind that is neither counted nor listed in noPods fails the test, so a
// hole in the render or a new operator's resource is not counted as nothing.
//
// Allocatable is the worker's memory limit, memoryMiB of its pool in
// providers/talos/clusters/<cluster>/talosvm.json, less the pool's
// evictionMarginMiB there, from which talosvm gen sets the kubelet's
// memory.available threshold to the host's memory less (limit - margin), and
// less the kubelet's systemReserved and kubeReserved memory in worker.yaml
// beside it. It logs the breakdown, largest first, with -v and
// whenever the total does not fit.
func TestTidepoolWorkerMemoryRequests(t *testing.T) {
	for _, cluster := range laptopClusters {
		t.Run(cluster, func(t *testing.T) { checkWorkerMemoryRequests(t, cluster) })
	}
}

func checkWorkerMemoryRequests(t *testing.T, cluster string) {
	allocatable := workerAllocatable(t, cluster)
	loads := workerMemoryRequests(t, filepath.Join("..", "deploy", "clusters", cluster))
	if cluster == "tidepool-large" {
		loads = append(loads, workload{name: "allowance: the packages a fork adds", pods: 1, podMiB: packagePodsMiB, totalMiB: packagePodsMiB})
	}

	total := 0
	for _, w := range loads {
		total += w.totalMiB
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s's worker: %d MiB of memory requested, %d MiB allocatable, %d MiB to spare\n", cluster, total, allocatable, allocatable-total)
	for _, w := range loads {
		fmt.Fprintf(&b, "  %6d MiB  %d x %4d MiB  %s\n", w.totalMiB, w.pods, w.podMiB, w.name)
	}
	if total > allocatable {
		t.Errorf("the pods on %s's worker request %d MiB of memory, above its allocatable %d MiB: lower the largest in clusters.cue's %s sizing\n%s", cluster, total, allocatable, cluster, b.String())
		return
	}
	t.Log(b.String())
}

// workerAllocatable is the worker's allocatable memory in MiB, from
// talosvm.json and worker.yaml, by the formula in providers/talos/README.md.
func workerAllocatable(t *testing.T, cluster string) int {
	t.Helper()
	dir := filepath.Join("..", "..", "providers", "talos", "clusters", cluster)

	data, err := os.ReadFile(filepath.Join(dir, "talosvm.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vm struct {
		Pools []struct {
			Name              string `json:"name"`
			Count             int    `json:"count"`
			MemoryMiB         int    `json:"memoryMiB"`
			EvictionMarginMiB int    `json:"evictionMarginMiB"`
		} `json:"pools"`
	}
	if err := json.Unmarshal(data, &vm); err != nil {
		t.Fatalf("talosvm.json: %v", err)
	}
	// One worker: the test counts every pod on it. Its margin is required on
	// Docker, and talosvm refuses a config without one.
	if len(vm.Pools) != 1 || vm.Pools[0].Count != 1 || vm.Pools[0].MemoryMiB <= 0 || vm.Pools[0].EvictionMarginMiB <= 0 {
		t.Fatalf("talosvm.json has pools %+v, want one pool of one worker with a memoryMiB and an evictionMarginMiB", vm.Pools)
	}
	limit, margin := vm.Pools[0].MemoryMiB, vm.Pools[0].EvictionMarginMiB

	patch := filepath.Join(dir, "worker.yaml")
	data, err = os.ReadFile(patch)
	if err != nil {
		t.Fatal(err)
	}
	var kubelet struct {
		Kind   string `yaml:"kind"`
		Config struct {
			SystemReserved map[string]string `yaml:"systemReserved"`
			KubeReserved   map[string]string `yaml:"kubeReserved"`
		} `yaml:"config"`
	}
	if err := yaml.Unmarshal(data, &kubelet); err != nil {
		t.Fatalf("%s: %v", patch, err)
	}
	if kubelet.Kind != "KubeletConfig" {
		t.Fatalf("%s is a %q, want a KubeletConfig", patch, kubelet.Kind)
	}
	reserved := 0
	for _, q := range []string{kubelet.Config.SystemReserved["memory"], kubelet.Config.KubeReserved["memory"]} {
		mib, err := mebibytes(q)
		if err != nil || mib == 0 {
			t.Fatalf("%s: reserved memory %q: %v", patch, q, err)
		}
		reserved += mib
	}
	return limit - margin - reserved
}

// object is the part of a rendered object the test reads. Spec is decoded
// again by kind.
type object struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name        string            `yaml:"name"`
		Namespace   string            `yaml:"namespace"`
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
	Data map[string]string `yaml:"data"`
	Spec yaml.Node         `yaml:"spec"`
	path string
}

type container struct {
	Name          string `yaml:"name"`
	RestartPolicy string `yaml:"restartPolicy"`
	Resources     struct {
		Requests map[string]string `yaml:"requests"`
	} `yaml:"resources"`
}

type nodeSelectorTerm struct {
	MatchExpressions []struct {
		Key      string   `yaml:"key"`
		Operator string   `yaml:"operator"`
		Values   []string `yaml:"values"`
	} `yaml:"matchExpressions"`
}

type podSpec struct {
	Containers     []container       `yaml:"containers"`
	InitContainers []container       `yaml:"initContainers"`
	NodeSelector   map[string]string `yaml:"nodeSelector"`
	Tolerations    []struct {
		Key      string `yaml:"key"`
		Operator string `yaml:"operator"`
		Effect   string `yaml:"effect"`
	} `yaml:"tolerations"`
	Affinity struct {
		NodeAffinity struct {
			Required struct {
				Terms []nodeSelectorTerm `yaml:"nodeSelectorTerms"`
			} `yaml:"requiredDuringSchedulingIgnoredDuringExecution"`
		} `yaml:"nodeAffinity"`
	} `yaml:"affinity"`
}

type podTemplate struct {
	Spec podSpec `yaml:"spec"`
}

// workerMemoryRequests reads every object in tree and returns the workloads on
// the worker, largest first.
func workerMemoryRequests(t *testing.T, tree string) []workload {
	t.Helper()
	objects := readObjects(t, tree)
	key := func(kind, namespace, name string) string { return kind + " " + namespace + "/" + name }
	byKey := map[string]object{}
	for _, o := range objects {
		byKey[key(o.Kind, o.Metadata.Namespace, o.Metadata.Name)] = o
	}

	// istiod's requests for the gateway Deployments it makes.
	values, ok := byKey[key("ConfigMap", "istio-system", "values")]
	if !ok {
		t.Fatalf("%s has no ConfigMap istio-system/values, istiod's", tree)
	}
	var merged struct {
		Global struct {
			Proxy struct {
				Resources struct {
					Requests map[string]string `json:"requests"`
				} `json:"resources"`
			} `json:"proxy"`
		} `json:"global"`
	}
	if err := json.Unmarshal([]byte(values.Data["merged-values"]), &merged); err != nil {
		t.Fatalf("%s: merged-values: %v", values.path, err)
	}
	// It is required: a bump that moved it would otherwise count every
	// Gateway's pods as nothing.
	proxyMiB := requiredMebibytes(t, values.path, "global.proxy.resources.requests.memory", merged.Global.Proxy.Resources.Requests["memory"])

	var loads []workload
	add := func(o object, pods, podMiB int) {
		loads = append(loads, workload{
			name:     key(o.Kind, o.Metadata.Namespace, o.Metadata.Name),
			pods:     pods,
			podMiB:   podMiB,
			totalMiB: pods * podMiB,
		})
	}
	decode := func(o object, v any) {
		if err := o.Spec.Decode(v); err != nil {
			t.Fatalf("%s: %s %s/%s: %v", o.path, o.Kind, o.Metadata.Namespace, o.Metadata.Name, err)
		}
	}
	pod := func(o object, spec podSpec) (int, bool) {
		mib, err := podRequest(spec)
		if err != nil {
			t.Fatalf("%s: %s %s/%s: %v", o.path, o.Kind, o.Metadata.Namespace, o.Metadata.Name, err)
		}
		return mib, !onControlPlane(spec)
	}
	instances := func(o object) (int, string) {
		var spec struct {
			Instances *int `yaml:"instances"`
			Resources struct {
				Requests map[string]string `yaml:"requests"`
			} `yaml:"resources"`
		}
		decode(o, &spec)
		n := 1
		if spec.Instances != nil {
			n = *spec.Instances
		}
		return n, spec.Resources.Requests["memory"]
	}

	var unknown []string
	for _, o := range objects {
		group, _, versioned := strings.Cut(o.APIVersion, "/")
		if !versioned {
			group = ""
		}
		switch {
		case (o.Kind == "Deployment" || o.Kind == "StatefulSet" || o.Kind == "ReplicaSet") && group == "apps":
			var spec struct {
				Replicas *int        `yaml:"replicas"`
				Template podTemplate `yaml:"template"`
			}
			decode(o, &spec)
			n := 1
			if spec.Replicas != nil {
				n = *spec.Replicas
			}
			if mib, ok := pod(o, spec.Template.Spec); ok {
				add(o, n, mib)
			}
		case o.Kind == "DaemonSet" && group == "apps":
			var spec struct {
				Template podTemplate `yaml:"template"`
			}
			decode(o, &spec)
			if mib, ok := pod(o, spec.Template.Spec); ok {
				add(o, 1, mib)
			}
		case o.Kind == "Job" && group == "batch":
			var spec struct {
				Parallelism *int        `yaml:"parallelism"`
				Template    podTemplate `yaml:"template"`
			}
			decode(o, &spec)
			n := 1
			if spec.Parallelism != nil {
				n = *spec.Parallelism
			}
			if mib, ok := pod(o, spec.Template.Spec); ok {
				add(o, n, mib)
			}
		case o.Kind == "CronJob" && group == "batch":
			var spec struct {
				JobTemplate struct {
					Spec struct {
						Template podTemplate `yaml:"template"`
					} `yaml:"spec"`
				} `yaml:"jobTemplate"`
			}
			decode(o, &spec)
			if mib, ok := pod(o, spec.JobTemplate.Spec.Template.Spec); ok {
				add(o, 1, mib)
			}
		case o.Kind == "Pod" && group == "":
			var spec podSpec
			decode(o, &spec)
			if mib, ok := pod(o, spec); ok {
				add(o, 1, mib)
			}
		case o.Kind == "Cluster" && group == "postgresql.cnpg.io":
			n, q := instances(o)
			add(o, n, mustMebibytes(t, o.path, q))
		case o.Kind == "Keycloak" && group == "k8s.keycloak.org":
			// Required: without one the operator applies a default of its
			// own, which the realm import's Job inherits too.
			n, q := instances(o)
			add(o, n, requiredMebibytes(t, o.path, "Keycloak "+o.Metadata.Namespace+"/"+o.Metadata.Name+" spec.resources.requests.memory", q))
		case o.Kind == "KeycloakRealmImport" && group == "k8s.keycloak.org":
			// The import Job's pod inherits its Keycloak's resources unless it
			// states its own.
			var spec struct {
				KeycloakCRName string `yaml:"keycloakCRName"`
				Resources      struct {
					Requests map[string]string `yaml:"requests"`
				} `yaml:"resources"`
			}
			decode(o, &spec)
			q := spec.Resources.Requests["memory"]
			if q == "" {
				kc, ok := byKey[key("Keycloak", o.Metadata.Namespace, spec.KeycloakCRName)]
				if !ok {
					t.Fatalf("%s: KeycloakRealmImport %s/%s names Keycloak %q, which is not rendered", o.path, o.Metadata.Namespace, o.Metadata.Name, spec.KeycloakCRName)
				}
				_, q = instances(kc)
			}
			add(o, 1, requiredMebibytes(t, o.path, "KeycloakRealmImport "+o.Metadata.Namespace+"/"+o.Metadata.Name+"'s memory request, its own or its Keycloak's", q))
		case o.Kind == "WorkerPool" && group == "ate.dev":
			var spec struct {
				Replicas *int `yaml:"replicas"`
				Template struct {
					NodeSelector map[string]string `yaml:"nodeSelector"`
					Resources    struct {
						Requests map[string]string `yaml:"requests"`
					} `yaml:"resources"`
				} `yaml:"template"`
			}
			decode(o, &spec)
			n := 1
			if spec.Replicas != nil {
				n = *spec.Replicas
			}
			if _, ok := spec.Template.NodeSelector[controlPlaneRole]; !ok {
				add(o, n, mustMebibytes(t, o.path, spec.Template.Resources.Requests["memory"]))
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
			decode(o, &spec)
			mib := 0
			switch spec.GatewayClassName {
			case "istio":
				mib = proxyMiB
			default:
				t.Fatalf("%s: Gateway %s/%s of class %q, which the test does not know the pods of", o.path, o.Metadata.Namespace, o.Metadata.Name, spec.GatewayClassName)
			}
			n := 1
			if ref := spec.Infrastructure.ParametersRef; ref.Name != "" {
				cm, ok := byKey[key(ref.Kind, o.Metadata.Namespace, ref.Name)]
				if !ok {
					t.Fatalf("%s: Gateway %s/%s's parameters, %s %s, are not rendered", o.path, o.Metadata.Namespace, o.Metadata.Name, ref.Kind, ref.Name)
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
			add(o, n, mib)
		default:
			if !noPods[group+"/"+o.Kind] {
				unknown = append(unknown, fmt.Sprintf("%s (%s, %s)", group+"/"+o.Kind, o.APIVersion, o.path))
			}
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		t.Fatalf("%s renders kinds the test has not classified; add each to noPods if it makes no pods, or count the pods it makes in workerMemoryRequests:\n  %s", tree, strings.Join(slices.Compact(unknown), "\n  "))
	}

	loads = append(loads,
		workload{name: "allowance: a claim's pods, its atespace-setup Job and a workload", pods: 1, podMiB: claimPodsMiB, totalMiB: claimPodsMiB},
	)
	slices.SortStableFunc(loads, func(a, b workload) int {
		if a.totalMiB != b.totalMiB {
			return b.totalMiB - a.totalMiB
		}
		return strings.Compare(a.name, b.name)
	})
	if len(loads) < 10 {
		t.Fatalf("%s: only %d workloads read", tree, len(loads))
	}
	return loads
}

// readObjects decodes every document of every YAML file under tree.
func readObjects(t *testing.T, tree string) []object {
	t.Helper()
	var objects []object
	err := filepath.WalkDir(tree, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".yaml") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		for {
			var o object
			if err := dec.Decode(&o); errors.Is(err, io.EOF) {
				return nil
			} else if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			o.path = path
			objects = append(objects, o)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return objects
}

// podRequest is a pod's memory request in MiB as the scheduler computes it:
// the larger of its containers' sum with every native sidecar, and of each
// init container's with the sidecars started before it.
func podRequest(spec podSpec) (int, error) {
	sidecars, initPeak := 0, 0
	for _, c := range spec.InitContainers {
		mib, err := mebibytes(c.Resources.Requests["memory"])
		if err != nil {
			return 0, fmt.Errorf("init container %s: %w", c.Name, err)
		}
		if c.RestartPolicy == "Always" {
			sidecars += mib
			initPeak = max(initPeak, sidecars)
			continue
		}
		initPeak = max(initPeak, sidecars+mib)
	}
	running := sidecars
	for _, c := range spec.Containers {
		mib, err := mebibytes(c.Resources.Requests["memory"])
		if err != nil {
			return 0, fmt.Errorf("container %s: %w", c.Name, err)
		}
		running += mib
	}
	return max(running, initPeak), nil
}

// onControlPlane is whether a pod is pinned to control plane nodes: it
// tolerates their NoSchedule taint and selects them, by nodeSelector or by a
// required node affinity every term of which asks for the role.
func onControlPlane(spec podSpec) bool {
	tolerates := false
	for _, tol := range spec.Tolerations {
		if (tol.Key == controlPlaneRole || (tol.Key == "" && tol.Operator == "Exists")) && (tol.Effect == "" || tol.Effect == "NoSchedule") {
			tolerates = true
		}
	}
	if !tolerates {
		return false
	}
	if _, ok := spec.NodeSelector[controlPlaneRole]; ok {
		return true
	}
	terms := spec.Affinity.NodeAffinity.Required.Terms
	if len(terms) == 0 {
		return false
	}
	for _, term := range terms {
		asks := false
		for _, e := range term.MatchExpressions {
			if e.Key == controlPlaneRole && (e.Operator == "Exists" || e.Operator == "In") {
				asks = true
			}
		}
		if !asks {
			return false
		}
	}
	return true
}

// noPods are the kinds, by API group and kind, that make no pods, which the
// test reads past. Every other kind is one it counts the pods of, or fails
// on, so a new operator's resource is not left out unseen. The core group is
// the empty string.
var noPods = map[string]bool{}

func init() {
	for group, kinds := range map[string][]string{
		"":                               {"ConfigMap", "LimitRange", "Namespace", "PersistentVolumeClaim", "ResourceQuota", "Secret", "Service", "ServiceAccount"},
		"admissionregistration.k8s.io":   {"MutatingAdmissionPolicy", "MutatingAdmissionPolicyBinding", "MutatingWebhookConfiguration", "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding", "ValidatingWebhookConfiguration"},
		"apiextensions.k8s.io":           {"CustomResourceDefinition"},
		"apiregistration.k8s.io":         {"APIService"},
		"argoproj.io":                    {"AppProject", "Application"},
		"ate.dev":                        {"SandboxConfig"},
		"authenticator.holos.run":        {"Backend", "GroupGrant"},
		"cert-manager.io":                {"Certificate", "ClusterIssuer", "Issuer"},
		"cilium.io":                      {"CiliumClusterwideNetworkPolicy"},
		"extensions.istio.io":            {"TrafficExtension"},
		"external-secrets.io":            {"ExternalSecret", "SecretStore"},
		"gateway.networking.k8s.io":      {"HTTPRoute", "ListenerSet", "ReferenceGrant", "TLSRoute"},
		"generators.external-secrets.io": {"Password"},
		"keycloak.holos.run":             {"Client", "Group", "GroupMembership", "Instance", "User"},
		"kro.run":                        {"ResourceGraphDefinition"},
		"networking.istio.io":            {"DestinationRule", "EnvoyFilter"},
		"networking.k8s.io":              {"NetworkPolicy"},
		"policy":                         {"PodDisruptionBudget"},
		"policy.cert-manager.io":         {"CertificateRequestPolicy"},
		"rbac.authorization.k8s.io":      {"ClusterRole", "ClusterRoleBinding", "Role", "RoleBinding"},
		"security.holos.run":             {"ReferenceGrant"},
		"security.istio.io":              {"AuthorizationPolicy", "RequestAuthentication"},
		"telemetry.istio.io":             {"Telemetry"},
		"storage.k8s.io":                 {"StorageClass"},
		"substrate.holos.run":            {"Atespace"},
		"trust.cert-manager.io":          {"Bundle"},
	} {
		for _, kind := range kinds {
			noPods[group+"/"+kind] = true
		}
	}
}

var quantity = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)(Ki|Mi|Gi|Ti|k|M|G|T)?$`)

// mebibytes is a Kubernetes memory quantity in MiB, rounded up; an empty one,
// no request, is 0.
func mebibytes(q string) (int, error) {
	if q == "" {
		return 0, nil
	}
	m := quantity.FindStringSubmatch(q)
	if m == nil {
		return 0, fmt.Errorf("memory quantity %q is not one the test reads", q)
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, err
	}
	unit := map[string]float64{
		"": 1, "Ki": 1 << 10, "Mi": 1 << 20, "Gi": 1 << 30, "Ti": 1 << 40,
		"k": 1e3, "M": 1e6, "G": 1e9, "T": 1e12,
	}[m[2]]
	return int(math.Ceil(n * unit / (1 << 20))), nil
}

// requiredMebibytes is mustMebibytes for a request that must be there, what
// names it, since an empty one would count as nothing.
func requiredMebibytes(t *testing.T, path, what, q string) int {
	t.Helper()
	if q == "" {
		t.Fatalf("%s: %s is empty; the test cannot count pods whose request it does not know", path, what)
	}
	return mustMebibytes(t, path, q)
}

func mustMebibytes(t *testing.T, path, q string) int {
	t.Helper()
	mib, err := mebibytes(q)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return mib
}
