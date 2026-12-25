package holos

// ProjectViewer is what a project's viewers may do with kubectl in its
// namespace: read it, and change nothing. The viewer group is bound to
// Kubernetes' own aggregated ClusterRole view, in that namespace alone, by the
// RoleBinding <project>-viewers, for a claim in Git
// (components/project/claim.cue) and for a project of the console
// (components/console-project-root).
//
// view reads no Secret, and has no exec, attach, port-forward or proxy. It
// takes in the read of each capability's kinds. It reads ConfigMaps, the
// environment variables in a pod's spec, and the logs of pods and of
// workloads that run. The lines that the cluster keeps, of an app that sleeps
// or is gone, stay with the owners and editors (TelemetryReader.bindings).
//
// TestProjectViewerRole holds each role that aggregates into view to reads, of
// no Secret.
ProjectViewer: {
	// enabled is the cluster's pin, holosAuthenticator.viewers. Elsewhere a
	// viewer has no kubectl access.
	enabled: [if Cluster.pins.holosAuthenticator.viewers != _|_ {Cluster.pins.holosAuthenticator.viewers}, false][0]

	// role is the ClusterRole the viewer group is bound to.
	role: "view"

	// binding is the name of a project's RoleBinding, for a project of name
	// %s.
	binding: "%s-viewers"

	// kubectlRoles are the project roles whose people reach the namespace
	// with kubectl on this cluster, in the order of #ProjectRoles.
	kubectlRoles: [for R in #ProjectBoundRoles {R}, if enabled {"viewer"}]
}
