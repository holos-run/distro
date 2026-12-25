package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

const workerPolicy = "capability-temporal-workerdeployments.temporal.io"

// goodWorker is the WorkerDeployment that the instructions of the capability
// temporal show (definitions/capabilities.cue of holos-run/capabilities).
const goodWorker = `{
	"replicas":1,
	"workerOptions":{"connectionRef":{"name":"temporal"},"temporalNamespace":"acme"},
	"rollout":{"strategy":"AllAtOnce"},
	"sunset":{"scaledownDelay":"10m","deleteDelay":"24h"},
	"template":{"spec":{
		"serviceAccountName":"temporal-worker",
		"securityContext":{"runAsNonRoot":true,"runAsUser":65532,"seccompProfile":{"type":"RuntimeDefault"}},
		"containers":[{
			"name":"worker","image":"example.com/worker",
			"securityContext":{"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]}},
			"resources":{"requests":{"cpu":"50m","memory":"64Mi"},"limits":{"memory":"128Mi"}},
			"env":[{"name":"ENCRYPTION_KEY","valueFrom":{"secretKeyRef":{"name":"temporal-key","key":"key"}}}],
			"volumeMounts":[{"name":"token","mountPath":"/var/run/temporal"}]
		}],
		"volumes":[{"name":"token","projected":{"sources":[{"serviceAccountToken":{"path":"token","audience":"temporal-test"}}]}}]
	}}
}`

// withFields is the JSON object base with the fields at the paths of change, whose
// parts are joined with a slash, set to the JSON there, or taken out when it is empty.
func withFields(t *testing.T, base string, change map[string]string) any {
	t.Helper()
	var spec any
	if err := json.Unmarshal([]byte(base), &spec); err != nil {
		t.Fatal(err)
	}
	for path, js := range change {
		at, parts := spec, strings.Split(path, "/")
		for _, p := range parts[:len(parts)-1] {
			if l, ok := at.([]any); ok {
				at = l[0]
				continue
			}
			m := at.(map[string]any)
			if m[p] == nil {
				m[p] = map[string]any{}
			}
			at = m[p]
		}
		m, last := at.(map[string]any), parts[len(parts)-1]
		if js == "" {
			delete(m, last)
			continue
		}
		var v any
		if err := json.Unmarshal([]byte(js), &v); err != nil {
			t.Fatalf("%s: %v", js, err)
		}
		m[last] = v
	}
	return spec
}

// TestWorkerRules loads the rules of what a project may write in a
// WorkerDeployment (holos/components/temporal-worker-controller/projects.cue) from
// marina's render into a real API server, beside the kind's definition, and
// writes one as a person and as Argo CD.
func TestWorkerRules(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd or kube-apiserver is missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)
	s.create(findKind(t, committed(t, "temporal-worker-controller-crds"), "CustomResourceDefinition", "workerdeployments.temporal.io"))
	waitFor(t, "workerdeployments to be served", func() bool {
		code, _ := s.call("GET", "/apis/temporal.io/v1alpha1/workerdeployments", nil, nil, false)
		return code == 200
	})
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	ns := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "acme"}}
	setLabel(ns, "holos.run/project", "acme")
	s.create(ns)
	// The platform's own workers are in a namespace that is no project.
	s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "platform"}})

	ours := committed(t, "temporal-worker-controller")
	for _, kind := range []string{"ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding"} {
		s.create(findKind(t, ours, kind, workerPolicy))
	}

	// of is goodWorker with the fields of change (withFields).
	of := func(change map[string]string) map[string]any {
		t.Helper()
		spec := withFields(t, goodWorker, change)
		return map[string]any{"apiVersion": "temporal.io/v1alpha1", "kind": "WorkerDeployment",
			"metadata": map[string]any{"name": "hello", "namespace": "acme"}, "spec": spec}
	}
	as := func(user string) identity { return identity{user: user, groups: []string{"system:authenticated"}} }
	ann, argoCD := as("oidc:ann@example.com"), as(asArgoCD.user)
	waitFor(t, "the rules", func() bool {
		o := of(map[string]string{"template/spec/hostNetwork": "true"})
		code, _ := s.call("POST", objectPath(o, false), o, &ann, true)
		return code == 403
	})

	const pod, c0 = "template/spec/", "template/spec/containers/0/"
	const initContainer = `[{"name":"i","image":"example.com/i","securityContext":{"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]}%s},"resources":{"requests":{"cpu":"10m","memory":"16Mi"},"limits":{"memory":"32Mi"}}}]`
	for _, c := range []struct {
		name   string
		change map[string]string
		want   string
	}{
		{"the example", nil, ""},
		{"a step by step rollout with a gate", map[string]string{"rollout": `{"strategy":"Progressive","steps":[{"rampPercentage":10,"pauseDuration":"10m"}],"gate":{"workflowType":"Check","input":{"a":"b"}}}`}, ""},
		{"probes, ports and hooks", map[string]string{
			c0 + "ports":         `[{"name":"http","containerPort":8080}]`,
			c0 + "livenessProbe": `{"httpGet":{"path":"/","port":8080}}`,
			c0 + "startupProbe":  `{"grpc":{"port":8080}}`,
			c0 + "lifecycle":     `{"preStop":{"exec":{"command":["/stop"]}}}`,
		}, ""},
		{"volumes of the project", map[string]string{pod + "volumes": `[{"name":"token","secret":{"secretName":"a"}},{"name":"b","configMap":{"name":"b"}},{"name":"c","emptyDir":{}},{"name":"d","persistentVolumeClaim":{"claimName":"d"}},{"name":"e","downwardAPI":{}}]`}, ""},
		{"security of the containers alone", map[string]string{
			pod + "securityContext": "",
			c0 + "securityContext":  `{"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]},"runAsNonRoot":true,"seccompProfile":{"type":"RuntimeDefault"}}`,
		}, ""},
		{"a container before it", map[string]string{pod + "initContainers": fmt.Sprintf(initContainer, "")}, ""},
		{"ten replicas", map[string]string{"replicas": "10"}, ""},

		{"eleven replicas", map[string]string{"replicas": "11"}, "spec.replicas may be at most 10"},
		{"eleven replicas of old versions", map[string]string{"drainingDeployment": `{"replicas":11}`}, "spec.drainingDeployment.replicas may be at most 10"},
		{"another connection", map[string]string{"workerOptions/connectionRef/name": `"other"`}, "spec.workerOptions.connectionRef.name may only be temporal"},
		{"another project's namespace", map[string]string{"workerOptions/temporalNamespace": `"other"`}, "spec.workerOptions.temporalNamespace has to be the project's name"},
		{"a version of its own words", map[string]string{"workerOptions/unsafeCustomBuildID": `"a"`}, "a project may not set spec.workerOptions.unsafeCustomBuildID"},
		{"the input of the gate from a Secret", map[string]string{"rollout": `{"strategy":"AllAtOnce","gate":{"workflowType":"a","inputFrom":{"secretKeyRef":{"name":"a","key":"b"}}}}`}, "a project may not set spec.rollout.gate.inputFrom"},
		{"another ServiceAccount", map[string]string{pod + "serviceAccountName": `"default"`}, "spec.template.spec.serviceAccountName may only be temporal-worker"},
		{"no ServiceAccount", map[string]string{pod + "serviceAccountName": ""}, "spec.template.spec.serviceAccountName is required"},
		{"the older field of the ServiceAccount", map[string]string{pod + "serviceAccount": `"default"`}, "a project may not set spec.template.spec.serviceAccount"},

		{"no request", map[string]string{c0 + "resources/requests/cpu": ""}, "spec.template.spec.containers[].resources.requests.cpu is required"},
		{"no limit", map[string]string{c0 + "resources/limits": ""}, "spec.template.spec.containers[].resources.limits.memory is required"},
		{"a device", map[string]string{c0 + "resources/limits": `{"memory":"128Mi","nvidia.com/gpu":"1"}`}, "a project may not set spec.template.spec.containers[].resources.limits.nvidia.com/gpu"},

		{"the network of the node", map[string]string{pod + "hostNetwork": "true"}, "a project may not set spec.template.spec.hostNetwork"},
		{"the processes of the node", map[string]string{pod + "hostPID": "true"}, "a project may not set spec.template.spec.hostPID"},
		{"a port of the node", map[string]string{c0 + "ports": `[{"containerPort":80,"hostPort":80}]`}, "a project may not set spec.template.spec.containers[].ports[].hostPort"},
		{"a directory of the node", map[string]string{pod + "volumes": `[{"name":"token","hostPath":{"path":"/"}}]`}, "a project may not set spec.template.spec.volumes[].hostPath"},
		{"an NFS server", map[string]string{pod + "volumes": `[{"name":"token","nfs":{"server":"a","path":"/"}}]`}, "a project may not set spec.template.spec.volumes[].nfs"},
		{"a node", map[string]string{pod + "nodeName": `"a"`}, "a project may not set spec.template.spec.nodeName"},
		{"a tolerance", map[string]string{pod + "tolerations": `[{"operator":"Exists"}]`}, "a project may not set spec.template.spec.tolerations"},
		{"a priority", map[string]string{pod + "priorityClassName": `"system-node-critical"`}, "a project may not set spec.template.spec.priorityClassName"},
		{"another runtime", map[string]string{pod + "runtimeClassName": `"a"`}, "a project may not set spec.template.spec.runtimeClassName"},
		{"a probe of another host", map[string]string{c0 + "readinessProbe": `{"httpGet":{"host":"10.0.0.1","port":80}}`}, "a project may not set spec.template.spec.containers[].readinessProbe.httpGet.host"},
		{"a hook to another host", map[string]string{c0 + "lifecycle": `{"postStart":{"httpGet":{"host":"10.0.0.1","port":80}}}`}, "a project may not set spec.template.spec.containers[].lifecycle.postStart.httpGet.host"},

		{"a privileged container", map[string]string{c0 + "securityContext/privileged": "true"}, "a project may not set spec.template.spec.containers[].securityContext.privileged"},
		{"a capability", map[string]string{c0 + "securityContext/capabilities": `{"drop":["ALL"],"add":["NET_ADMIN"]}`}, "a project may not set spec.template.spec.containers[].securityContext.capabilities.add"},
		{"capabilities that it keeps", map[string]string{c0 + "securityContext/capabilities": `{"drop":["CHOWN"]}`}, "each container has to drop ALL"},
		{"more rights", map[string]string{c0 + "securityContext/allowPrivilegeEscalation": "true"}, "allowPrivilegeEscalation may only be false"},
		{"more rights, not said", map[string]string{c0 + "securityContext/allowPrivilegeEscalation": ""}, "each container has to set securityContext.allowPrivilegeEscalation to false"},
		{"root", map[string]string{pod + "securityContext/runAsUser": "0"}, "securityContext.runAsUser may not be 0"},
		{"root in a container", map[string]string{c0 + "securityContext/runAsUser": "0"}, "securityContext.runAsUser may not be 0"},
		{"any user", map[string]string{pod + "securityContext/runAsNonRoot": ""}, "securityContext.runAsNonRoot has to be true"},
		{"any user in a container", map[string]string{c0 + "securityContext/runAsNonRoot": "false"}, "securityContext.runAsNonRoot has to be true"},
		{"no seccomp", map[string]string{pod + "securityContext/seccompProfile": ""}, "securityContext.seccompProfile.type has to be RuntimeDefault"},
		{"another seccomp", map[string]string{c0 + "securityContext/seccompProfile": `{"type":"Unconfined"}`}, "securityContext.seccompProfile.type may only be RuntimeDefault"},
		{"AppArmor off", map[string]string{pod + "securityContext/appArmorProfile": `{"type":"Unconfined"}`}, "a project may not set spec.template.spec.securityContext.appArmorProfile"},
		{"AppArmor off by an annotation", map[string]string{"template/metadata": `{"annotations":{"container.apparmor.security.beta.kubernetes.io/worker":"unconfined"}}`}, "take out the annotations container.apparmor.security.beta.kubernetes.io/"},
		{"a setting of the kernel", map[string]string{pod + "securityContext/sysctls": `[{"name":"a","value":"b"}]`}, "a project may not set spec.template.spec.securityContext.sysctls"},
		{"root in a container before it", map[string]string{pod + "initContainers": fmt.Sprintf(initContainer, `,"runAsUser":0`)}, "securityContext.runAsUser may not be 0"},
		{"a container before it with no limits", map[string]string{pod + "initContainers": `[{"name":"i","image":"a"}]`}, "spec.template.spec.initContainers[].resources.limits.memory is required"},
		{"a container to look into it", map[string]string{pod + "ephemeralContainers": `[{"name":"e"}]`}, "a project may not set spec.template.spec.ephemeralContainers"},
	} {
		t.Run(c.name, func(t *testing.T) {
			o := of(c.change)
			for _, id := range []identity{ann, argoCD} {
				code, got := s.call("POST", objectPath(o, false), o, &id, true)
				switch {
				case c.want == "" && code != 201:
					t.Errorf("%s: %d %s, want it admitted", id.user, code, got)
				case c.want != "" && (code != 403 || !strings.Contains(got, c.want)):
					t.Errorf("%s: %d %s, want it refused with %q", id.user, code, got, c.want)
				}
			}
		})
	}

	// The template can also be in spec.deployment, where the rules would not look.
	old := of(map[string]string{"template": "", "replicas": ""})
	old["spec"].(map[string]any)["deployment"] = map[string]any{"replicas": 1, "template": of(nil)["spec"].(map[string]any)["template"]}
	if code, got := s.call("POST", objectPath(old, false), old, &ann, true); code != 403 || !strings.Contains(got, "a project may not set spec.deployment") {
		t.Errorf("the template in spec.deployment: %d %s", code, got)
	}

	// The platform's own are not held.
	worker := of(map[string]string{pod + "serviceAccountName": `"other"`})
	meta(worker)["namespace"] = "platform"
	if code, got := s.call("POST", objectPath(worker, false), worker, &argoCD, true); code != 201 {
		t.Errorf("a worker of the platform: %d %s, want it admitted", code, got)
	}

	// The controller keeps its finalizer and its status on one that is there.
	o := of(nil)
	s.create(o)
	put := func(change func(map[string]any)) string {
		t.Helper()
		got := s.get(o)
		change(got)
		if code, msg := s.call("PUT", objectPath(o, true), got, &ann, true); code != 200 {
			return msg
		}
		return ""
	}
	if got := put(func(o map[string]any) { meta(o)["finalizers"] = []any{"temporal.io/delete-protection"} }); got != "" {
		t.Errorf("the finalizer: %s", got)
	}
	if got := put(func(o map[string]any) { setAnnotation(o, "temporal.io/a", "b") }); !strings.Contains(got, "the annotation temporal.io/a") {
		t.Errorf("an annotation of the controller's: %q", got)
	}
}

// TestWorkerOffer checks that the rules of the WorkerDeployment, the roles and the
// entry for Git go together on each cluster, and that marina has them: without the
// rules, a project could write any pod template there. The rule of who may use the
// capability is in the site's own component capabilities.
func TestWorkerOffer(t *testing.T) {
	clusters, err := os.ReadDir("../deploy/clusters")
	if err != nil {
		t.Fatal(err)
	}
	parts := []string{workerPolicy, "capability-temporal-edit", "capability-temporal-view", "git"}
	for _, c := range clusters {
		have := map[string]bool{}
		for _, o := range decodeAll(t, "../deploy/clusters/"+c.Name()) {
			name := fmt.Sprint(meta(o)["name"])
			switch {
			case (o["kind"] == "ValidatingAdmissionPolicy" || o["kind"] == "ClusterRole") && slices.Contains(parts, name):
				have[name] = true
			case o["kind"] == "ValidatingAdmissionPolicy" && name == "capability-temporal":
				t.Errorf("%s has the rule of who may use temporal twice: the site renders it", c.Name())
			// The AppProject of a claim in Git, which holds a Deployment too.
			case o["kind"] == "AppProject" && strings.Contains(asJSON(o["spec"]), `"WorkerDeployment"`) && strings.Contains(asJSON(o["spec"]), `"CronJob"`):
				have["git"] = true
			}
		}
		if len(have) != 0 && len(have) != len(parts) || c.Name() == "marina" && len(have) == 0 {
			t.Errorf("%s has %v, want all of %v or none", c.Name(), have, parts)
		}
	}
}
