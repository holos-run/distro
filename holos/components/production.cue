package holos

import (
	"strings"

	proj "go.holos.run/distro/holos/projects"
)

// Production is how a project becomes production, so that only a change merged in
// Git changes it (docs/production.md).
//
//   - Git asks, for a claim with #Project.production and for a console project with
//     #Cluster.productionProjects. The Namespace carries the request in annotation.
//   - capabilities-projects looks for what Git does not have, and then sets label.
//     state says what came of it.
//   - The rules that follow the label are the console-project-root component's
//     (components/console-project-root/production.cue).
Production: {
	// enabled is whether the cluster marks projects: it syncs from the repositories
	// of projects, and it runs the program that sets the mark.
	enabled: ProjectRoot.git.enabled && Capabilities.projects.enabled

	label:      "holos.run/production"
	annotation: "holos.run/production-source"
	state:      "holos.run/production-state"

	// field is the request in the spec of a ProjectRoot, which only the platform
	// broker writes, once. pattern is its shape.
	field:   "production"
	pattern: "^https://github[.]com/[-A-Za-z0-9]+/[-A-Za-z0-9._]+ [-A-Za-z0-9._/]+ [-A-Za-z0-9._/]+$"

	// #Request is the annotation (out) of a request in Git (in).
	#Request: {
		in: proj.#Production
		out: [if in.platform != _|_ {"platform"}, if in.repository != _|_ {strings.Join([in.repository, in.branch, in.path], " ")}, ""][0]
	}

	// podLabel names the pods of a Deployment. What a person or a rule says about an
	// app, such as the hosts it may reach, names its pods so.
	podLabel: "app.kubernetes.io/name"

	// kinds are what the program looks at before it sets the mark: the kinds marked
	// for Git, and the others that run something or change what runs, that a project's
	// people may write. Nobody may write one by hand in production. One that is not in
	// this list and not in byHand (production.cue) is refused too, but an object of it
	// from before the mark is not found. Each of GitKinds is here, which the
	// console-project-root component checks: to read them here would be a cycle.
	kinds: [KEY=string]: {
		group:    string
		resource: string
		kind:     string
		// platform is a kind that only the platform writes.
		platform: bool | *false
		harmless?: {field: [...string], value: int}
		// names are the objects of the kind that the platform or Kubernetes writes in
		// every project, with nothing on them that says so. One that ends with a star
		// stands for each name that begins with the rest of it.
		names?: [...string]
		_key: KEY & "\(group)/\(resource)"
	}
	for G, KINDS in {
		"": {pods: "Pod", replicationcontrollers: "ReplicationController"}
		apps: {deployments: "Deployment", replicasets: "ReplicaSet", statefulsets: "StatefulSet", daemonsets: "DaemonSet"}
		batch: {jobs: "Job", cronjobs: "CronJob"}
		autoscaling: horizontalpodautoscalers: "HorizontalPodAutoscaler"
		(Capabilities.group): {
			workloads:     "Workload", databases:        "Database", caches:                "Cache", buckets:              "Bucket"
			searchindexes: "SearchIndex", modelaccesses: "ModelAccess", temporalnamespaces: "TemporalNamespace", previews: "Preview", sharedsets: "SharedSet"
		}
		"data.capabilities.holos.run": {postgresdatabases: "PostgresDatabase", valkeycaches: "ValkeyCache"}
		"postgresql.cnpg.io": {clusters: "Cluster", databaseroles: "DatabaseRole", poolers: "Pooler", scheduledbackups: "ScheduledBackup"}
		"temporal.io": {workerdeployments: "WorkerDeployment", temporalworkerdeployments: "TemporalWorkerDeployment"}
		"api.kagent.dev": {agents: "Agent", agenttemplates: "AgentTemplate", harnesses: "Harness", modelconfigs: "ModelConfig", remotemcpservers: "RemoteMCPServer"}
		"toolhive.stacklok.dev": {mcpservers: "MCPServer", mcpauthzconfigs: "MCPAuthzConfig", mcpremoteproxies: "MCPRemoteProxy", virtualmcpservers: "VirtualMCPServer", embeddingservers: "EmbeddingServer"}
		"monitoring.coreos.com": {servicemonitors: "ServiceMonitor", podmonitors: "PodMonitor", prometheusrules: "PrometheusRule", alertmanagerconfigs: "AlertmanagerConfig"}
		"perses.dev": persesdashboards:         "PersesDashboard"
		"console.holos.run": holosagents:       "HolosAgent"
		"workspaces.holos.run": onyxworkspaces: "OnyxWorkspace"
		"policies.kyverno.io": {namespacedmutatingpolicies: "NamespacedMutatingPolicy", namespacedgeneratingpolicies: "NamespacedGeneratingPolicy", namespaceddeletingpolicies: "NamespacedDeletingPolicy"}
		"kyverno.io": {policies: "Policy", cleanuppolicies: "CleanupPolicy"}
	} for R, KIND in KINDS {
		kinds: "\(G)/\(R)": {group: G, resource: R, kind: KIND}
	}

	// What an app is made of beside its pods. Git may not have the objects of these
	// names (ProjectRoot.git.platformNames).
	for KIND, R in {ConfigMap: "configmaps", Service: "services", ServiceAccount: "serviceaccounts"} {
		kinds: "/\(R)": {
			group:    ""
			resource: R
			kind:     KIND
			if ProjectRoot.git.platformNames[KIND] != _|_ {names: ProjectRoot.git.platformNames[KIND]}
		}
	}

	// Who may call the project's services. KRO writes the platform's own for a project of
	// the console, and capabilities-access for each, and Git has neither.
	if AccessRules.enabled {
		kinds: "\(AccessRules.group)/\(AccessRules.resource)": {
			group:    AccessRules.group
			resource: AccessRules.resource
			kind:     "AuthorizationPolicy"
			names:    AccessRules.names
		}
	}

	// The pool that a kit gives the project's agents.
	kinds: "ate.dev/workerpools": {group: "ate.dev", resource: "workerpools", kind: "WorkerPool", platform: true}
	// The project's waypoint, whose pods istiod runs (project-access.cue).
	if Capabilities.access.enabled {
		kinds: "gateway.networking.k8s.io/gateways": {group: "gateway.networking.k8s.io", resource: "gateways", kind: "Gateway", platform: true}
	}

	// A repository that is connected for Argo CD alone.
	kinds: "\(Capabilities.group)/previewrepositories": {
		group:    Capabilities.group
		resource: "previewrepositories"
		kind:     "PreviewRepository"
		harmless: {field: ["spec", "previews"], value: 0}
	}

	// settings are the program's.
	settings: {
		"annotation": annotation
		"label":      label
		"state":      state
		argoCD:       ArgoCD.namespace
		"podLabel":   podLabel
		"kinds": [for K in kinds {
			group: K.group
			kind:  K.kind
			if K.platform {platform: true}
			if K.harmless != _|_ {harmless: K.harmless}
			if K.names != _|_ {names: K.names}
		}]
	}
}
