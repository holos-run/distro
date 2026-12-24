package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// fake answers with fixed records in place of a cluster.
type fake struct {
	namespaces, pods, log, oldest, metric string
}

func (f fake) list(_ context.Context, args ...string) (*objects, error) {
	var o objects
	if args[0] == "pods" {
		return &o, json.Unmarshal([]byte(f.pods), &o)
	}
	return &o, json.Unmarshal([]byte(f.namespaces), &o)
}

func (f fake) metrics(context.Context) ([][]byte, error) { return [][]byte{[]byte(f.metric)}, nil }

func (f fake) query(_ context.Context, _, query string) ([]byte, error) {
	if strings.Contains(query, "k8s.node.name") {
		return []byte(f.oldest), nil
	}
	return []byte(f.log), nil
}

const namespaces = `{"items":[
{"metadata":{"name":"shop","labels":{"holos.run/project":"shop","istio.io/dataplane-mode":"ambient"}}},
{"metadata":{"name":"idle","labels":{"holos.run/project":"idle","istio.io/dataplane-mode":"ambient"}}},
{"metadata":{"name":"apart","labels":{"holos.run/project":"apart"}}},
{"metadata":{"name":"ate-system"}},{"metadata":{"name":"cnpg-system"}},{"metadata":{"name":"istio-ingress"}}]}`

const pods = `{"items":[
{"metadata":{"namespace":"shop","name":"web-1","annotations":{"ambient.istio.io/redirection":"enabled"}},"status":{"phase":"Running"}},
{"metadata":{"namespace":"shop","name":"workspace"},"status":{"phase":"Running"}},
{"metadata":{"namespace":"shop","name":"finished"},"status":{"phase":"Succeeded"}},
{"metadata":{"namespace":"cnpg-system","name":"operator"},"status":{"phase":"Running"}}]}`

const oldest = `{"resource.attribute.k8s.node.name":"worker-1","first":"2026-12-23T17:33:56.801622698Z"}`

func metric(what, source, principal, pod, value string) string {
	ns, name, _ := strings.Cut(source, "/")
	return `istio_tcp_connections_` + what + `_total{reporter="destination",source_workload="` + name + `",source_workload_namespace="` + ns +
		`",source_principal="` + principal + `",destination_workload="` + pod + `",destination_workload_namespace="shop"} ` + value + "\n"
}

func TestRun(t *testing.T) {
	const egress = "spiffe://cluster.local/ns/ate-system/sa/atenet-egress"
	f := fake{
		namespaces: namespaces,
		pods:       pods,
		oldest:     oldest,
		log: `{"src_ip":"10.0.0.1","src.workload":"atenet-egress-8587cc9cc8-mtmm4","src.namespace":"ate-system","src.identity":"` + egress + `","dst.addr":"10.0.1.1:15008","dst.hbone_addr":"10.0.1.1:5432","dst.workload":"db-21d0c3629783f7d8-1","dst.namespace":"shop","connections":"3","refused":"0","failed":"1","first":"2026-12-24T01:00:00.1Z","last":"2026-12-24T02:00:00.1Z"}
{"src_ip":"10.0.0.2","src.workload":"atenet-egress-5d4f9697bb-5hlgh","src.namespace":"ate-system","src.identity":"` + egress + `","dst.addr":"10.0.1.2:15008","dst.hbone_addr":"10.0.1.2:5432","dst.workload":"db-43dab5994e2f559c-1","dst.namespace":"shop","connections":"4","refused":"0","failed":"0","first":"2026-12-24T00:30:00.1Z","last":"2026-12-24T01:30:00.1Z"}
{"src_ip":"10.0.0.3","src.workload":"cloudnative-pg-555656bdcc-8ttg5","src.namespace":"cnpg-system","dst.addr":"10.0.1.1:8000","dst.workload":"db-21d0c3629783f7d8-1","dst.namespace":"shop","connections":"2","refused":"0","failed":"0","first":"2026-12-24T01:00:00.1Z","last":"2026-12-24T01:00:00.1Z"}
{"src_ip":"192.0.2.7","dst.addr":"10.0.1.3:8080","dst.workload":"web-6cb9965649-pvbrz","dst.namespace":"shop","connections":"1","refused":"0","failed":"0","first":"2026-12-24T01:00:00.1Z","last":"2026-12-24T01:00:00.1Z"}
{"src_ip":"10.0.0.4","src.workload":"client","src.namespace":"trial","src.identity":"spiffe://cluster.local/ns/trial/sa/client","dst.addr":"10.0.1.3:15008","dst.hbone_addr":"10.0.1.3:8080","dst.workload":"web-6cb9965649-pvbrz","dst.namespace":"shop","connections":"2","refused":"2","failed":"2","first":"2026-12-24T01:00:00.1Z","last":"2026-12-24T01:00:00.1Z"}
{"src_ip":"10.0.1.9","src.workload":"job","src.namespace":"shop","dst.addr":"10.0.1.3:8080","dst.workload":"web-6cb9965649-pvbrz","dst.namespace":"shop","connections":"9","refused":"0","failed":"0","first":"2026-12-24T01:00:00.1Z","last":"2026-12-24T01:00:00.1Z"}
{"src_ip":"10.0.1.8","src.workload":"job","src.namespace":"shop","src.identity":"spiffe://cluster.local/ns/shop/sa/default","dst.addr":"10.0.1.3:8080","dst.workload":"web-6cb9965649-pvbrz","dst.namespace":"shop","connections":"5","refused":"0","failed":"0","first":"2026-12-24T01:00:00.1Z","last":"2026-12-24T01:00:00.1Z"}
`,
		metric: "# TYPE istio_tcp_connections_opened counter\n" +
			// More than the log has, and fewer with one still open.
			metric("opened", "cnpg-system/cloudnative-pg", "unknown", "db-21d0c3629783f7d8-1", "6") +
			metric("closed", "cnpg-system/cloudnative-pg", "unknown", "db-21d0c3629783f7d8-1", "6") +
			metric("closed", "ate-system/atenet-egress", egress, "db-21d0c3629783f7d8-1", "4") +
			metric("opened", "ate-system/atenet-egress", egress, "db-21d0c3629783f7d8-1", "5") +
			// All in the log by its address, and on another pod not.
			metric("opened", "unknown/unknown", "unknown", "web", "1") +
			metric("closed", "unknown/unknown", "unknown", "web", "1") +
			metric("opened", "unknown/unknown", "unknown", "api", "1") +
			// Never logged, from two versions of the caller.
			metric("opened", "istio-ingress/ingress-istio", "spiffe://cluster.local/ns/istio-ingress/sa/ingress-gateway", "web", "2") +
			metric("opened", "istio-ingress/ingress-istio", "spiffe://cluster.local/ns/istio-ingress/sa/ingress-gateway", "web", "1"),
	}
	var got strings.Builder
	if err := run(t.Context(), &got, f, "telemetry/victoria-logs", "7d"); err != nil {
		t.Fatal(err)
	}
	want := `| Project | Pod | Port | Caller | Identity in the mesh | Connections | Refused by a policy | Failed | First | Last |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| shop | api | not known | an address that is no pod's | none | 1 more, not in the log | | | | |
| shop | db-* | not known | ate-system/atenet-egress | ` + egress + ` | 1 more, not in the log | | | | |
| shop | db-* | not known | cnpg-system/cloudnative-pg | none | 4 more, not in the log | | | | |
| shop | db-* | 5432 | ate-system/atenet-egress | ` + egress + ` | 7 | 0 | 1 | 2026-12-24T00:30Z | 2026-12-24T02:00Z |
| shop | db-* | 8000 | cnpg-system/cloudnative-pg | none | 2 | 0 | 0 | 2026-12-24T01:00Z | 2026-12-24T01:00Z |
| shop | web | not known | istio-ingress/ingress-istio | spiffe://cluster.local/ns/istio-ingress/sa/ingress-gateway | 3 more, not in the log | | | | |
| shop | web | 8080 | 192.0.2.7 | none | 1 | 0 | 0 | 2026-12-24T01:00Z | 2026-12-24T01:00Z |
| shop | web | 8080 | shop/job | none | 9 | 0 | 0 | 2026-12-24T01:00Z | 2026-12-24T01:00Z |
| shop | web | 8080 | trial/client (its namespace is gone) | spiffe://cluster.local/ns/trial/sa/client | 2 | 2 | 0 | 2026-12-24T01:00Z | 2026-12-24T01:00Z |

No record of a call from outside to: idle.

Not in the mesh, so nothing is known of these: apart.

Pods that are not in the mesh, whose callers are not known and which no policy holds: shop/workspace.

The log goes back to:

- worker-1: 2026-12-23T17:33Z
`
	if got.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", got.String(), want)
	}
}

// An empty store would read as a cluster where nobody calls anybody.
func TestRunRefusesAnEmptyLog(t *testing.T) {
	err := run(t.Context(), &strings.Builder{}, fake{namespaces: namespaces, pods: pods}, "telemetry/victoria-logs", "7d")
	if err == nil || !strings.Contains(err.Error(), "no record of ztunnel") {
		t.Errorf("got %v, want an error that names the empty log", err)
	}
}

func TestSinceCannotAddToTheQuery(t *testing.T) {
	if _, err := logQuery("7d | delete", []string{"shop"}); err == nil {
		t.Error("a -since that is not a duration was accepted")
	}
}

func TestWorkload(t *testing.T) {
	for pod, want := range map[string]string{
		"web-6cb9965649-pvbrz":                    "web",
		"db-21d0c3629783f7d8-1":                   "db-*",
		"kv-73334cec6235b2e2-0":                   "kv-*",
		"kv-73334cec6235b2e2":                     "kv-*",
		"sg-0813ac651a66f647-a2a-8d4dc8c9d-v565c": "sg-*-a2a",
		"substrate-db-1":                          "substrate-db",
		"client":                                  "client",
	} {
		if got := workload(pod); got != want {
			t.Errorf("workload(%q) = %q, want %q", pod, got, want)
		}
	}
}
