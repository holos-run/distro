// Command project-callers lists who calls the pods of each claimed project from
// outside its namespace: the caller, the pod and the port. Closing a project to
// other projects cuts off whatever calls it today, so this list is read first.
//
//	go run ./cmd/project-callers
//	go run ./cmd/project-callers -since 7d -kubeconfig <file>
//
// It only reads. It takes the cluster from the kubeconfig, and its user has to be
// allowed to list namespaces and pods, to port-forward in the namespace of the log
// store and to get pods/proxy in istio-system. A project is a namespace with the
// label holos.run/project.
//
// It reads two records of ztunnel, which is in front of every pod in the mesh:
//
//   - Its log of connections, in the cluster's log store (holos/README.md, Logs).
//     It names the caller's identity, or its address when the caller is not in the
//     mesh. A record is written when a connection ends.
//   - Its metrics, which count connections from when they open, since ztunnel
//     started. What they count beyond the log has a row of its own, with no port,
//     since the metrics do not name one.
//
// A call inside a project is left out, unless the caller has no identity in the mesh.
//
// What it cannot see: a call to a namespace or a pod that is not in the mesh, which
// it names, a call from before both records, and the kubelet's probes, which ztunnel
// does not log and a policy does not refuse. An app on Agent Substrate calls through
// atenet-egress, so the list names that and not the app.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
)

func main() {
	kubeconfig := flag.String("kubeconfig", "", "kubeconfig file (kubectl's default when empty)")
	since := flag.String("since", "7d", "how far back to read the log, as LogsQL writes a duration")
	store := flag.String("store", "telemetry/victoria-logs", "namespace/name of the log store's Service")
	flag.Parse()
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "project-callers: unexpected argument %q\n", flag.Arg(0))
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Stdout, &cluster{kubeconfig: *kubeconfig}, *store, *since); err != nil {
		fmt.Fprintf(os.Stderr, "project-callers: %v\n", err)
		os.Exit(1)
	}
}
