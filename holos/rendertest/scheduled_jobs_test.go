package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const scheduledJobsPolicy = "capability-scheduled-jobs-cronjobs.batch"

// scheduledJobsExample is the CronJob that the instructions of the capability
// scheduled-jobs show, as JSON.
func scheduledJobsExample(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../scheduled-jobs/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	_, block, _ := strings.Cut(string(b), "```yaml\n")
	block, _, _ = strings.Cut(block, "```")
	var o map[string]any
	if err := yaml.Unmarshal([]byte(block), &o); err != nil || o["kind"] != "CronJob" {
		t.Fatalf("the first example of SKILL.md is no CronJob: %v", err)
	}
	return asJSON(o)
}

// inlined is a schema of the API server's OpenAPI document with each part that
// it refers to in its place, as findField and refusedDefaults read one.
func inlined(parts map[string]any, at map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range at {
		if k != "allOf" && k != "$ref" {
			out[k] = v
		}
	}
	refs := []any{at}
	if all, ok := at["allOf"].([]any); ok {
		refs = append(refs, all...)
	}
	for _, r := range refs {
		if ref, ok := r.(map[string]any)["$ref"].(string); ok {
			part := inlined(parts, parts[strings.TrimPrefix(ref, "#/components/schemas/")].(map[string]any))
			for k, v := range part {
				if _, ok := out[k]; !ok {
					out[k] = v
				}
			}
		}
	}
	// {} and an empty string stand for no value in a type of Go, and are not what
	// the API server fills in.
	if d := asJSON(out["default"]); d == "{}" || d == `""` {
		delete(out, "default")
	}
	if props, ok := out["properties"].(map[string]any); ok {
		all := map[string]any{}
		for k, v := range props {
			all[k] = inlined(parts, v.(map[string]any))
		}
		out["properties"] = all
	}
	for _, k := range []string{"items", "additionalProperties"} {
		if v, ok := out[k].(map[string]any); ok {
			out[k] = inlined(parts, v)
		}
	}
	return out
}

// TestScheduledJobsRules loads the rules of what a project may write in a CronJob
// (holos/components/provides-labels/scheduled-jobs.cue), and its label, from marina's render
// into a real API server, and writes one as a person and as Argo CD.
func TestScheduledJobsRules(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd or kube-apiserver is missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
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
	ns := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "my-project"}}
	setLabel(ns, "holos.run/project", "my-project")
	s.create(ns)
	s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "platform"}})

	example := scheduledJobsExample(t)
	// of is the example with the fields of change (withFields).
	of := func(change map[string]string) map[string]any {
		t.Helper()
		return withFields(t, example, change).(map[string]any)
	}
	// What is there from before the rules, which they would refuse.
	before := of(map[string]string{"metadata/name": `"before"`, "spec/concurrencyPolicy": ""})
	s.create(before)

	ours := committed(t, "provides-labels")
	policy := findKind(t, ours, "ValidatingAdmissionPolicy", scheduledJobsPolicy)
	s.create(policy)
	s.create(findKind(t, ours, "ValidatingAdmissionPolicyBinding", scheduledJobsPolicy))
	for _, kind := range []string{"MutatingAdmissionPolicy", "MutatingAdmissionPolicyBinding"} {
		s.create(findKind(t, ours, kind, "provides-labels-cronjobs.batch"))
	}
	as := func(user string) identity { return identity{user: user, groups: []string{"system:authenticated"}} }
	ann, argoCD := as("oidc:ann@example.com"), as(asArgoCD.user)
	waitFor(t, "the rules and the label", func() bool {
		bad, good := of(map[string]string{"spec/concurrencyPolicy": ""}), of(nil)
		code, _ := s.call("POST", objectPath(bad, false), bad, &ann, true)
		_, body := s.call("POST", objectPath(good, false), good, &ann, true)
		return code == 403 && strings.Contains(body, providesDomain+"schedule")
	})

	// Each field that the rules name is one that the API server has.
	code, body := s.call("GET", "/openapi/v3/apis/batch/v1", nil, nil, false)
	var doc struct {
		Components struct{ Schemas map[string]any }
	}
	if err := json.Unmarshal([]byte(body), &doc); code != 200 || err != nil {
		t.Fatalf("the schema of batch/v1: %d %v", code, err)
	}
	schema := inlined(doc.Components.Schemas, doc.Components.Schemas["io.k8s.api.batch.v1.CronJob"].(map[string]any))
	var fields kindFields
	if err := json.Unmarshal([]byte(field(policy, "metadata", "annotations", "capabilities.holos.run/fields").(string)), &fields); err != nil {
		t.Fatal(err)
	}
	for _, m := range wrongFields(map[string]any{"spec": map[string]any{"versions": []any{map[string]any{"name": "v1", "served": true, "schema": map[string]any{"openAPIV3Schema": schema}}}}}, fields) {
		t.Error(m)
	}

	const (
		job, pod      = "spec/jobTemplate/spec/", "spec/jobTemplate/spec/template/spec/"
		c0            = pod + "containers/0/"
		template      = "spec.jobTemplate.spec.template.spec"
		times         = "spec.schedule may start it at most 12 times in an hour: write */5 or less often"
		form          = "write spec.schedule as five fields with one space between them"
		initContainer = `[{"name":"i","image":"example.com/i","securityContext":{"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]}%s},"resources":{"requests":{"cpu":"10m","memory":"16Mi"},"limits":{"memory":"32Mi"}}}]`
	)
	cases := []struct {
		name   string
		change map[string]string
		want   string
	}{
		{"the example", nil, ""},
		{"the last run stopped", map[string]string{"spec/concurrencyPolicy": `"Replace"`}, ""},
		{"every field of the CronJob and the Job", map[string]string{
			"spec/suspend": "true", "spec/startingDeadlineSeconds": "300", "spec/successfulJobsHistoryLimit": "0", "spec/failedJobsHistoryLimit": "3",
			"spec/jobTemplate/metadata":     `{"labels":{"a":"b"},"annotations":{"c":"d"}}`,
			job + "ttlSecondsAfterFinished": "60", job + "parallelism": "5", job + "completions": "20", job + "backoffLimit": "6", job + "activeDeadlineSeconds": "21600",
		}, ""},
		{"a ServiceAccount of the project", map[string]string{pod + "serviceAccountName": `"report"`, pod + "automountServiceAccountToken": "false"}, ""},
		{"a restart of the container", map[string]string{pod + "restartPolicy": `"OnFailure"`}, ""},
		{"probes, ports, hooks and Secrets", map[string]string{
			c0 + "ports":         `[{"name":"http","containerPort":8080}]`,
			c0 + "livenessProbe": `{"httpGet":{"path":"/","port":8080}}`,
			c0 + "startupProbe":  `{"grpc":{"port":8080}}`,
			c0 + "lifecycle":     `{"preStop":{"exec":{"command":["/stop"]}}}`,
			c0 + "env":           `[{"name":"A","valueFrom":{"secretKeyRef":{"name":"a","key":"b"}}},{"name":"N","valueFrom":{"fieldRef":{"fieldPath":"metadata.name"}}}]`,
		}, ""},
		{"volumes of the project", map[string]string{pod + "volumes": `[{"name":"a","secret":{"secretName":"a"}},{"name":"b","configMap":{"name":"b"}},{"name":"c","emptyDir":{}},{"name":"d","persistentVolumeClaim":{"claimName":"d"}},{"name":"e","downwardAPI":{}},{"name":"f","projected":{"sources":[{"serviceAccountToken":{"path":"t"}}]}}]`}, ""},
		{"a container beside it", map[string]string{pod + "initContainers": strings.Replace(fmt.Sprintf(initContainer, ""), `"name":"i"`, `"name":"i","restartPolicy":"Always"`, 1)}, ""},

		{"runs that pile up", map[string]string{"spec/concurrencyPolicy": `"Allow"`}, "spec.concurrencyPolicy may only be one of: Forbid, Replace"},
		{"no policy for two runs", map[string]string{"spec/concurrencyPolicy": ""}, "spec.concurrencyPolicy may only be one of: Forbid, Replace"},
		{"no deadline", map[string]string{job + "activeDeadlineSeconds": ""}, "spec.jobTemplate.spec.activeDeadlineSeconds is required"},
		{"a long deadline", map[string]string{job + "activeDeadlineSeconds": "21601"}, "spec.jobTemplate.spec.activeDeadlineSeconds may be at most 21600"},
		{"a long history", map[string]string{"spec/successfulJobsHistoryLimit": "4"}, "spec.successfulJobsHistoryLimit may be at most 3"},
		{"a long history of failures", map[string]string{"spec/failedJobsHistoryLimit": "4"}, "spec.failedJobsHistoryLimit may be at most 3"},
		{"many pods at once", map[string]string{job + "parallelism": "6"}, "spec.jobTemplate.spec.parallelism may be at most 5"},
		{"many pods in a run", map[string]string{job + "completions": "21"}, "spec.jobTemplate.spec.completions may be at most 20"},
		{"many tries", map[string]string{job + "backoffLimit": "7"}, "spec.jobTemplate.spec.backoffLimit may be at most 6"},
		{"another controller", map[string]string{job + "managedBy": `"example.com/a"`}, "a project may not set spec.jobTemplate.spec.managedBy"},
		{"a policy of failures", map[string]string{job + "podFailurePolicy": `{"rules":[{"action":"Ignore","onPodConditions":[{"type":"DisruptionTarget","status":"True"}]}]}`}, "a project may not set spec.jobTemplate.spec.podFailurePolicy"},
		{"a label of the Job controller's", map[string]string{"metadata/labels": `{"batch.kubernetes.io/a":"b"}`}, "the label batch.kubernetes.io/a"},

		{"no request", map[string]string{c0 + "resources/requests/cpu": ""}, template + ".containers[].resources.requests.cpu is required"},
		{"no limit", map[string]string{c0 + "resources/limits": ""}, template + ".containers[].resources.limits.memory is required"},
		{"a device", map[string]string{c0 + "resources/limits": `{"memory":"128Mi","nvidia.com/gpu":"1"}`}, "a project may not set " + template + ".containers[].resources.limits.nvidia.com/gpu"},
		{"the network of the node", map[string]string{pod + "hostNetwork": "true"}, "a project may not set " + template + ".hostNetwork"},
		{"the processes of the node", map[string]string{pod + "hostPID": "true"}, "a project may not set " + template + ".hostPID"},
		{"the users of the node", map[string]string{pod + "hostUsers": "true"}, "a project may not set " + template + ".hostUsers"},
		{"a port of the node", map[string]string{c0 + "ports": `[{"containerPort":80,"hostPort":80}]`}, "a project may not set " + template + ".containers[].ports[].hostPort"},
		{"a directory of the node", map[string]string{pod + "volumes": `[{"name":"a","hostPath":{"path":"/"}}]`}, "a project may not set " + template + ".volumes[].hostPath"},
		{"an NFS server", map[string]string{pod + "volumes": `[{"name":"a","nfs":{"server":"a","path":"/"}}]`}, "a project may not set " + template + ".volumes[].nfs"},
		{"a node", map[string]string{pod + "nodeName": `"a"`}, "a project may not set " + template + ".nodeName"},
		{"a choice of nodes", map[string]string{pod + "nodeSelector": `{"a":"b"}`}, "a project may not set " + template + ".nodeSelector"},
		{"a tolerance", map[string]string{pod + "tolerations": `[{"operator":"Exists"}]`}, "a project may not set " + template + ".tolerations"},
		{"a priority", map[string]string{pod + "priorityClassName": `"system-node-critical"`}, "a project may not set " + template + ".priorityClassName"},
		{"another runtime", map[string]string{pod + "runtimeClassName": `"a"`}, "a project may not set " + template + ".runtimeClassName"},
		{"another scheduler", map[string]string{pod + "schedulerName": `"a"`}, template + ".schedulerName may only be default-scheduler"},
		{"the resolver of the node", map[string]string{pod + "dnsPolicy": `"Default"`}, template + ".dnsPolicy may only be ClusterFirst"},
		{"a slow end", map[string]string{pod + "terminationGracePeriodSeconds": "601"}, template + ".terminationGracePeriodSeconds may be at most 600"},
		{"a probe of another host", map[string]string{c0 + "readinessProbe": `{"httpGet":{"host":"10.0.0.1","port":80}}`}, "a project may not set " + template + ".containers[].readinessProbe.httpGet.host"},
		// The API server refuses privileged itself.
		{"a label of SELinux", map[string]string{c0 + "securityContext/seLinuxOptions": `{"level":"s0"}`}, "a project may not set " + template + ".containers[].securityContext.seLinuxOptions"},
		{"a capability", map[string]string{c0 + "securityContext/capabilities": `{"drop":["ALL"],"add":["NET_ADMIN"]}`}, "a project may not set " + template + ".containers[].securityContext.capabilities.add"},
		{"more rights", map[string]string{c0 + "securityContext/allowPrivilegeEscalation": ""}, "each container has to set securityContext.allowPrivilegeEscalation to false"},
		{"root", map[string]string{pod + "securityContext/runAsUser": "0"}, "securityContext.runAsUser may not be 0"},
		{"any user", map[string]string{pod + "securityContext/runAsNonRoot": ""}, "securityContext.runAsNonRoot has to be true"},
		{"no seccomp", map[string]string{pod + "securityContext/seccompProfile": ""}, "securityContext.seccompProfile.type has to be RuntimeDefault"},
		{"AppArmor off", map[string]string{pod + "securityContext/appArmorProfile": `{"type":"Unconfined"}`}, "a project may not set " + template + ".securityContext.appArmorProfile"},
		{"AppArmor off by an annotation", map[string]string{job + "template/metadata/annotations": `{"container.apparmor.security.beta.kubernetes.io/report":"unconfined"}`}, "take out the annotations container.apparmor.security.beta.kubernetes.io/"},
		{"root in a container before it", map[string]string{pod + "initContainers": fmt.Sprintf(initContainer, `,"runAsUser":0`)}, "securityContext.runAsUser may not be 0"},
	}
	// Twelve starts in an hour, and one more, in each way to write them.
	for schedule, want := range map[string]string{
		"*/5 * * * *": "", "0/5 * * * *": "", "?/5 * * * *": "", "0-11 * * * *": "", "0-59/5 3 * * MON-FRI": "", "0,5,10,15,20,25,30,35,40,45,50,55 * * * *": "",
		"30 2 * * *": "", "7 * * * *": "", "0 9 1,15 JAN,JUL *": "", "48/1 * * * *": "", "0-30/5,30-59/6 * * * *": "",
		// The same minute twice is one start.
		"5,5,5,5,5,5,5,5,5,5,5,5,5 * * * *": "", "*/90 * * * *": "",
		"@hourly": "", "@daily": "", "@midnight": "", "@weekly": "", "@monthly": "", "@yearly": "", "@annually": "",
		"* * * * *": times, "? * * * *": times, "*/4 * * * *": times, "*/1 0 1 1 *": times, "0-12 * * * *": times, "47/1 * * * *": times, "0-59 * * * *": times,
		"*/5,1 * * * *": times, "0,1,2,3,4,5,6,7,8,9,10,11,12 * * * *": times, "00-59/04 * * * *": times,
		// What Kubernetes takes and the rules do not.
		"@every 5m": form, "@every 1s": form, "30  2 * * *": form, " 30 2 * * *": form, "*-5 * * * *": form, "5, * * * *": form, "30\t2 * * *": form,
	} {
		cases = append(cases, struct {
			name   string
			change map[string]string
			want   string
		}{"the schedule " + schedule, map[string]string{"spec/schedule": asJSON(schedule)}, want})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := of(c.change)
			for _, id := range []identity{ann, argoCD} {
				code, got := s.call("POST", objectPath(o, false), o, &id, true)
				switch {
				case c.want == "" && code != 201:
					t.Errorf("%s: %d %s, want it admitted", id.user, code, got)
				case c.want == "" && !strings.Contains(got, `"`+providesDomain+`schedule":"true"`):
					t.Errorf("%s: no label: %s", id.user, got)
				case c.want != "" && (code != 403 || !strings.Contains(got, c.want)):
					t.Errorf("%s: %d %s, want it refused with %q", id.user, code, got, c.want)
				}
			}
		})
	}

	// The platform's own are not held.
	theirs := of(map[string]string{"metadata/namespace": `"platform"`, "spec/schedule": `"* * * * *"`, "spec/concurrencyPolicy": `"Allow"`})
	if code, got := s.call("POST", objectPath(theirs, false), theirs, &argoCD, true); code != 201 {
		t.Errorf("one of the platform: %d %s, want it admitted", code, got)
	}

	// One from before the rules keeps its status, and its next change obeys them.
	put := func(sub string, change func(map[string]any)) string {
		t.Helper()
		got := s.get(before)
		change(got)
		if code, msg := s.call("PUT", objectPath(before, true)+sub, got, &ann, true); code != 200 {
			return msg
		}
		return ""
	}
	if got := put("/status", func(o map[string]any) { o["status"] = map[string]any{"lastScheduleTime": "2026-12-25T00:00:00Z"} }); got != "" {
		t.Errorf("the status of one from before: %s", got)
	}
	suspend := func(o map[string]any) { o["spec"].(map[string]any)["suspend"] = true }
	if got := put("", suspend); !strings.Contains(got, "spec.concurrencyPolicy may only be one of: Forbid, Replace") {
		t.Errorf("a change of one from before: %q", got)
	}
	if got := put("", func(o map[string]any) { suspend(o); o["spec"].(map[string]any)["concurrencyPolicy"] = "Forbid" }); got != "" {
		t.Errorf("a change that makes it good: %s", got)
	}
}

// TestScheduledJobsOffer checks that the parts of the capability scheduled-jobs go
// together on each cluster, and that marina has them: its rules, the rule of who may
// use it, its label, its quota, and its leave to come from a project's repository.
func TestScheduledJobsOffer(t *testing.T) {
	clusters, err := os.ReadDir("../deploy/clusters")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range clusters {
		have := map[string]bool{}
		parts := map[string]func(o map[string]any) bool{
			"the rules": func(o map[string]any) bool {
				return o["kind"] == "ValidatingAdmissionPolicyBinding" && meta(o)["name"] == scheduledJobsPolicy
			},
			"who may use it": func(o map[string]any) bool {
				return o["kind"] == "ValidatingAdmissionPolicyBinding" && meta(o)["name"] == "capability-scheduled-jobs-create"
			},
			"the label": func(o map[string]any) bool {
				return o["kind"] == "MutatingAdmissionPolicyBinding" && meta(o)["name"] == "provides-labels-cronjobs.batch"
			},
			"the quota": func(o map[string]any) bool {
				return o["kind"] == "ResourceQuota" && field(o, "spec", "hard", "count/cronjobs.batch") != nil
			},
			"Git": func(o map[string]any) bool {
				return o["kind"] == "ValidatingAdmissionPolicy" && meta(o)["name"] == "kro-argocd-namespace-guard" && strings.Contains(asJSON(o["spec"]), "batch/cronjobs")
			},
		}
		for _, o := range decodeAll(t, "../deploy/clusters/"+c.Name()) {
			for name, is := range parts {
				if is(o) {
					have[name] = true
				}
			}
		}
		if len(have) != 0 && len(have) != len(parts) || c.Name() == "marina" && len(have) == 0 {
			t.Errorf("%s has %v, want all %d parts or none", c.Name(), have, len(parts))
		}
	}
}
