package holos

import (
	"encoding/yaml"
	"list"
	"strings"

	proj "go.holos.run/distro/holos/projects"
)

// manifests.cue is a claim's own manifests: the plain YAML in
// projects/<name>/, beside the claim's projects/<name>.cue, which the project
// component copies into the claim's own directory in deploy/, where the
// claim's Application syncs them under the claim's AppProject
// (components/project). What the platform renders for a claim stays in the
// platform's own Application, project-<name>, out of the owner's reach.
//
// The kinds they may hold are a list, #ProjectKinds. The claim's AppProject
// allows those and a few more (#ProjectVisibleKinds), so the AppProject is what
// enforces the list in the cluster and the render only fails early: a manifest
// of a kind off the list, of cluster scope, or naming another namespace fails
// cue vet and the render of the claim's component, with the file in the
// message (claimManifests).

// #ProjectKinds are the kinds a claim's own manifests may hold, by kind, each
// with its API group (claimManifests). Every claim's AppProject allows them
// (components/project). Every kind is namespaced, so a cluster-scoped kind is
// off the list. A list rather than a blacklist, so a kind a later release of
// Kubernetes, Istio or any CRD adds is refused until it is added here. Each is
// here for its reason:
//
//   - Deployment, StatefulSet, Job and CronJob: the workloads. The Pod
//     Security level baseline, which Talos sets cluster-wide, refuses host
//     networking, host paths and privileged pods in them. A pod template may
//     not run as a ServiceAccount the platform renders in
//     the namespace, nor carry the labels of one of their selectors
//     (#ManifestImpersonation).
//   - Service, the workloads' address in the cluster, and only that: a
//     ClusterIP Service, with no externalIPs, externalName, load balancer
//     field or nodePort (claimManifests). A route to it from outside is the
//     platform's, not the claim's, and a LoadBalancer Service would take an
//     address from the cluster's pool on the LAN, past the ingress Gateway
//     and its sign-in; externalIPs is CVE-2020-8554.
//   - ConfigMap, a workload's configuration, but not one of the names the
//     platform or Kubernetes writes in every namespace (#ReservedManifestNames).
//   - ServiceAccount, a workload's identity, in the mesh too, but not
//     default.
//   - PersistentVolumeClaim, a workload's volume, from the cluster's default
//     StorageClass.
//   - HorizontalPodAutoscaler, which scales a workload within the namespace.
//   - NetworkPolicy, which narrows what reaches the claim's own pods, and
//     selects nothing outside the namespace.
//   - HolosAgent, the Machine Room agent (HolosAgent,
//     components/holos-agent.cue): KRO expands it into the agent's
//     ServiceAccount, its RoleBinding to admin, its StatefulSet, status
//     ConfigMap and NetworkPolicy in the claim's namespace, as KRO's own
//     writes under its child guard, so the claim holds no RoleBinding
//     itself. On a cluster where nothing serves the kind, the claim's sync
//     fails on it.
//   - TemporalNamespace, the project's namespace on the cluster's Temporal
//     (Capabilities.temporal), which names nothing outside the project. It is
//     the same on a cluster without it as a HolosAgent.
//   - ServiceMonitor, PodMonitor and PrometheusRule, by which the cluster's
//     Prometheus of the projects (Monitoring.projects) reads the claim's own pods
//     and runs its rules. None reaches past the project, and what may be in one is
//     held by the rules of the capability telemetry (components/prometheus-projects),
//     which hold Argo CD too.
//   - AlertmanagerConfig, which says who hears of the claim's alerts
//     (Monitoring.projects.alerts). It gets the alerts of the claim alone, and names
//     only hosts that the platform team lists, by the rules of the same capability. The
//     keys of its receivers are in a Secret, which Git does not have.
//   - PersesDashboard, a dashboard of the project's own telemetry (Perses,
//     components/perses.cue), held by the rules of the same capability. It names no
//     data source, so it shows a person what they may read anyway.
//   - CloudNativePG's Cluster and DatabaseRole, a Postgres server and a login
//     on it. The rules of the capability postgres say what a claim may write in
//     them (Postgres, components/cloudnative-pg/postgres.cue), and hold Argo CD too.
//   - Temporal's WorkerDeployment, whose pods are a claim's workers. The rules of
//     the capability temporal hold its pod template
//     (WorkerRules, components/temporal-worker-controller/projects.cue).
//   - kagent's Agent, AgentTemplate and Harness, an agent, what it is told and a
//     program of the project's own that runs it, and its ModelConfig, which says what
//     model it uses. The rules of the capabilities agents
//     (components/kagent/agents.cue) and model-access (ModelConfigs,
//     components/modelconfigs.cue) hold them in the same way.
//   - kagent's RemoteMCPServer, the address of a tool server, and ToolHive's MCPServer
//     and MCPAuthzConfig, a tool server and who may call its tools. The rules of the
//     capabilities agents and tool-servers (components/toolhive-operator/projects.cue)
//     hold them.
//   - Istio's AuthorizationPolicy, by which a claim lets an app of another project or
//     a block of addresses in at one of its Services. The rules of the capability
//     access-rules (components/ingress-gateway/access-rules.cue) hold it to the
//     project's waypoint, so it opens nothing around the proxy that the claim's
//     route puts in front of its workloads.
//
// capability is for a kind that is safe only with the rules of a capability. The
// AppProject of a claim has it where the cluster offers that capability, and on
// another cluster the claim's sync refuses the kind.
//
// Off the list, beside every cluster-scoped kind: Secret, since a claim's
// manifests are in a public repository; the platform's Secrets Manager holds
// a claim's secrets. Role and RoleBinding, since the claim's RBAC is the
// platform's. Istio's RequestAuthentication, whose jwksUri makes istiod fetch
// any URL, and its PeerAuthentication. Every kind of the Gateway API and of Istio's
// networking, extensions and telemetry groups, and Ingress: the platform
// renders a claim's route, and a route on the shared listener could take
// another's hostname. Substrate's WorkerPool, whose workers run privileged.
// Argo CD's kinds and holos-controller's, which are the platform's to make.
// DaemonSet, whose size is the cluster's and not the claim's;
// PodDisruptionBudget, which could hold a node's drain; Pod and ReplicaSet,
// which the controllers make (#ProjectVisibleKinds); Endpoints and
// EndpointSlice, which would put any address behind a Service.
#ProjectKinds: {
	Deployment: group:              "apps"
	StatefulSet: group:             "apps"
	Job: group:                     "batch"
	CronJob: group:                 "batch"
	Service: group:                 ""
	ConfigMap: group:               ""
	ServiceAccount: group:          ""
	PersistentVolumeClaim: group:   ""
	HorizontalPodAutoscaler: group: "autoscaling"
	NetworkPolicy: group:           "networking.k8s.io"
	HolosAgent: group:              "console.holos.run"
	TemporalNamespace: group:       "capabilities.holos.run"
	ServiceMonitor: {group: "monitoring.coreos.com", capability: "telemetry"}
	PodMonitor: {group: "monitoring.coreos.com", capability: "telemetry"}
	PrometheusRule: {group: "monitoring.coreos.com", capability: "telemetry"}
	AlertmanagerConfig: {group: "monitoring.coreos.com", capability: "telemetry"}
	PersesDashboard: {group: "perses.dev", capability: "telemetry"}
	Cluster: {group: "postgresql.cnpg.io", capability: "postgres"}
	DatabaseRole: {group: "postgresql.cnpg.io", capability: "postgres"}
	WorkerDeployment: {group: "temporal.io", capability: "temporal"}
	Agent: {group: "api.kagent.dev", capability: "agents"}
	AgentTemplate: {group: "api.kagent.dev", capability: "agents"}
	Harness: {group: "api.kagent.dev", capability: "agents"}
	RemoteMCPServer: {group: "api.kagent.dev", capability: "agents"}
	ModelConfig: {group: "api.kagent.dev", capability: "model-access"}
	MCPServer: {group: "toolhive.stacklok.dev", capability: "tool-servers"}
	MCPAuthzConfig: {group: "toolhive.stacklok.dev", capability: "tool-servers"}
	AuthorizationPolicy: {group: "security.istio.io", capability: "access-rules"}
}

// #ProjectVisibleKinds are on every claim's AppProject list beside
// #ProjectKinds, and in no claim's manifests: a ReplicaSet and a Pod, which
// the claim's Deployments and Jobs make. Argo CD leaves out of an
// Application's resource tree every child its project does not permit, so
// without them a Deployment would show no pods, and an owner could read no
// pod's logs in Argo CD. The AppProject cannot tell a child from an object
// the Application syncs itself, so an owner who points the Application
// elsewhere (README.md, Owners in Argo CD) could sync a bare Pod, which Pod
// Security's baseline holds as it holds a Deployment's. Endpoints and
// EndpointSlice are on neither list.
#ProjectVisibleKinds: {
	ReplicaSet: group: "apps"
	Pod: group:        ""
}

// #ReservedManifestNames are the objects of a listed kind a claim's manifests
// may not name, by kind and then name, with why: the platform's, or
// Kubernetes', in every claim's namespace.
#ReservedManifestNames: {
	ConfigMap: {
		project:              "it is the platform's, which describes the claim"
		"kube-root-ca.crt":   "Kubernetes writes it in every namespace"
		"istio-ca-root-cert": "istiod writes it in every namespace"
		"istio-ca-crl":       "istiod writes it in every namespace"
		(PrivateCA.bundle):   "trust-manager writes the private root under that name in every namespace"
		// OutsideHosts.name, of components/outside-hosts.cue.
		"outside-hosts":  "the platform writes the hosts outside the cluster that the project may reach there"
		(ToolServerRoot): "the platform writes the root certificate of the agents' tokens there"
		// The metrics of a Postgres server.
		"cnpg-default-monitoring": "CloudNativePG writes it in every namespace with a Cluster"
	}
	ServiceAccount: {
		default:   "Kubernetes makes it in every namespace"
		ateworker: "Substrate makes it in every namespace with a WorkerPool"
	}
}

// #MeshOptOuts are the labels and annotations a claim's pod template may not
// carry, with why, since each takes its pods out of ztunnel's inbound capture,
// where the mesh's policy is enforced, or hands them to a sidecar, which
// ztunnel does not capture either: a policy in front of a claim's workload,
// such as its route's (ClaimRoute, components/project.cue), would then never
// see a request, and another claim's pod would reach the workload past
// sign-in, and past the policy that closes the claim (ProjectCallers.others).
// Every claim's pods are refused them, routed or not. allowed are the values
// that do neither: istio.io/dataplane-mode may be ambient, as the namespace is,
// and sidecar.istio.io/inject false, which many charts set.
//
// A claim's files are refused here, at the render, and a pod or a workload that
// anybody writes in a project's namespace by the admission policy
// project-pods-stay-in-the-mesh (components/istio-cni), from this same list. It
// is what istio-cni reads of a pod (cni/pkg/nodeagent/net.go and
// cni/pkg/util/podutil.go of istio/istio): read them again when Istio is bumped.
#MeshOptOuts: {
	[string]: [string]: {
		why: string
		allowed: [...string]
	}
	labels: {
		"istio.io/dataplane-mode": {
			why: "takes them out of the ambient mesh unless it is ambient"
			allowed: ["ambient"]
		}
		"sidecar.istio.io/inject": {
			why: "asks for a sidecar, whose pods ztunnel does not capture"
			allowed: ["false"]
		}
		"istio-injection": why: "asks for a sidecar, whose pods ztunnel does not capture"
		"istio.io/rev": why:    "asks a revision of istiod for a sidecar, whose pods ztunnel does not capture"
	}
	annotations: {
		"ambient.istio.io/bypass-inbound-capture": why: "has ztunnel leave their inbound traffic alone"
		"ambient.istio.io/redirection": why:            "is istio-cni's to set, and says whether ztunnel captures them"
		"sidecar.istio.io/inject": {
			why: "asks for a sidecar, whose pods ztunnel does not capture"
			allowed: ["false"]
		}
		"sidecar.istio.io/status": why:             "says that they have a sidecar, whose pods ztunnel does not capture"
		"istio.io/reroute-virtual-interfaces": why: "has ztunnel take what comes in for what they send, as if they had called themselves"
	}
}

// #ServiceRefusedFields are the fields of a Service's spec a claim's may not
// set, since each reaches the Service from outside the cluster or sends it
// outside the namespace: externalIPs (CVE-2020-8554), externalName, and the
// load balancer's.
#ServiceRefusedFields: ["externalIPs", "externalName", "loadBalancerIP", "loadBalancerSourceRanges", "loadBalancerClass"]

// #ProjectKindGroup is the API group of an apiVersion: the part before the
// slash, or "", the core group, for one without a slash, such as v1.
#ProjectKindGroup: {
	apiVersion: string
	let Parts = strings.SplitN(apiVersion, "/", 2)
	out: [if len(Parts) == 2 {Parts[0]}, ""][0]
}

// #RefusedKindReasons are why a kind off #ProjectKinds is refused, for the
// render's message, where the list says more than "not on the list". A kind
// is looked up by kind, then by group.
#RefusedKindReasons: {
	kinds: {
		Secret:              "a claim's manifests are in a public repository, so keep a secret in the platform's Secrets Manager"
		Role:                "the claim's RBAC is the platform's"
		RoleBinding:         "the claim's RBAC is the platform's"
		Ingress:             "the platform renders a claim's route"
		ReplicaSet:          "the claim's Deployments make them; the AppProject allows them only so Argo CD shows a workload's pods"
		Pod:                 "the claim's workloads make them; the AppProject allows them only so Argo CD shows a workload's pods"
		Endpoints:           "it would put any address behind a Service"
		EndpointSlice:       "it would put any address behind a Service"
		DaemonSet:           "its size is the cluster's, not the claim's"
		PodDisruptionBudget: "it could hold up a node's drain"
		ResourceQuota:       "the claim's quota is the platform's; ask for other figures with quota in the claim"
		LimitRange:          "the claim's container defaults are the platform's"
		for K, R in Kagent.refused {
			(K): R.why
		}
		for K in ["Namespace", "Node", "PersistentVolume", "StorageClass", "ClusterRole", "ClusterRoleBinding", "CustomResourceDefinition", "PriorityClass", "RuntimeClass", "IngressClass", "MutatingWebhookConfiguration", "ValidatingWebhookConfiguration", "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding", "MutatingAdmissionPolicy", "MutatingAdmissionPolicyBinding", "APIService", "CSIDriver", "ClusterIssuer", "CertificateRequestPolicy", "ClusterSecretStore", "CiliumClusterwideNetworkPolicy", "GatewayClass"] {
			(K): "it is cluster-scoped, and a claim syncs into its own namespace alone"
		}
	}
	groups: {
		"security.istio.io":         "a RequestAuthentication's jwksUri makes istiod fetch any URL, and a PeerAuthentication could let callers in with no identity"
		"gateway.networking.k8s.io": "the platform renders a claim's route"
		"networking.istio.io":       "the platform renders a claim's route, and Istio's networking kinds reach beyond the namespace"
		"extensions.istio.io":       "it runs code in the mesh's proxies"
		"telemetry.istio.io":        "it changes what the mesh's proxies record"
		"ate.dev":                   "Substrate's workers run privileged"
		"argoproj.io":               "Argo CD's kinds are the platform's"
		"keycloak.holos.run":        "holos-controller's kinds are the platform's"
		"quay.holos.run":            "holos-controller's kinds are the platform's"
		"security.holos.run":        "holos-controller's kinds are the platform's"
	}
}

// ProjectKindList is #ProjectKinds as the sentence the render's message ends
// with.
let ProjectKindList = strings.Join([for K, _ in #ProjectKinds {K}], ", ")

// projectManifests are each claim's own manifests, by claim name and then a
// key for each object, <kind>/<name>, read from the files of
// projects/<name>/ (proj.manifests): file is the file's path from the
// module's root, object the document, and labels and serviceAccount what its
// pod template, if it is a workload, carries and runs as. A claim with no
// directory has none. A document that is empty, such as one after a trailing
// ---, is skipped. The project component renders object into the claim's
// namespace; claimManifests is what checks it first.
projectManifests: {
	for NAME, _ in projects {
		(NAME): {
			let OK = [for D in projectManifestDocuments[NAME] if D.ok {D}]
			for I, DOC in OK
			if len([for J, E in OK if J < I && E.kind == DOC.kind && E.name == DOC.name {E}]) == 0 {
				("\(DOC.kind)/\(DOC.name)"): {
					file:           DOC.file
					kind:           DOC.kind
					name:           DOC.name
					object:         DOC.object
					labels:         DOC.labels
					serviceAccount: DOC.serviceAccount
				}
			}
		}
	}
}

// projectManifestTexts are the manifests' text by path from projects/, .yaml
// and .yml together: every file a claim's directory may hold.
let projectManifestTexts = {
	for PATH, TEXT in proj.manifests.yaml {(PATH): TEXT}
	for PATH, TEXT in proj.manifests.yml {(PATH): TEXT}
}

// projectManifestParsed are the documents of each file, by its path from the
// module's root, so a file that is not YAML fails cue vet and the render here,
// in a call to yaml.UnmarshalStream under its path:
//
//	projectManifestParsed."projects/sample/bad.yaml": error in call to
//	encoding/yaml.UnmarshalStream: ...
projectManifestParsed: {
	for PATH, TEXT in projectManifestTexts {
		("projects/\(PATH)"): yaml.UnmarshalStream(TEXT)
	}
}

// projectManifestPaths are the files under projects/ that no claim reads
// (proj.manifests.files), each with why, by the claim whose directory it is
// in, or under "" for a directory of no claim: anything but <claim>/<file>
// with a name that ends .yaml or .yml and does not start with a dot.
projectManifestPaths: {
	for PATH, _ in proj.manifests.files
	let DIR = strings.SplitN(PATH, "/", 2)[0]
	if projectManifestTexts[PATH] == _|_ || projects[DIR] == _|_ {
		let NESTED = len(strings.Split(PATH, "/")) > 2
		([if projects[DIR] != _|_ {DIR}, ""][0]): {
			("projects/\(PATH)"): [
				if projects[DIR] == _|_ {"projects/\(DIR)/ is no claim's directory: there is no claim \(DIR) (projects/\(DIR).cue)"},
				if projects[DIR] != _|_ && NESTED {"projects/\(PATH) is in a directory below its claim's, which nothing reads: a claim's manifests are the files directly in projects/<claim>/"},
				"projects/\(PATH) is not a manifest, which is a file named <name>.yaml or <name>.yml, not starting with a dot, directly in projects/<claim>/",
			][0]
		}
	}
}

// projectManifestDocuments are each claim's documents, by claim name, in the
// order of their files' paths and then within each file, each with what the
// check reads of it: ok is whether it may be rendered, and problems, where it
// may not, the sentences that say why, each naming the file and, in a file of
// several documents, the document by its place among them.
projectManifestDocuments: {
	for NAME, _ in projects {
		(NAME): list.FlattenN([
			for FILE in list.SortStrings([for F, _ in projectManifestParsed {F}])
			if strings.HasPrefix(FILE, "projects/\(NAME)/") {
				// A file that is not YAML is one problem of its own, so that the
				// claim's entry names it as every other problem is named.
				if projectManifestParsed[FILE] == _|_ {
					[{
						file:  FILE
						where: FILE
						kind:  ""
						name:  ""
						problems: ["\(FILE) is not YAML"]
						ok: false
					}]
				}
				if projectManifestParsed[FILE] != _|_ {
					let DOCS = [for D in projectManifestParsed[FILE] if D != null {D}]
					[for I, D in DOCS {
						let WHERE = [if len(DOCS) > 1 {"\(FILE), document \(I+1)"}, FILE][0]
						let IsObject = (D & {...}) != _|_
						let API = *(D.apiVersion & string) | ""
						let KIND = *(D.kind & string) | ""
						let OBJ = *(D.metadata.name & string) | ""
						let HasNS = [if IsObject if D.metadata.namespace != _|_ {true}, false][0]
						let NS = [if HasNS {D.metadata.namespace}, NAME][0]
						let GROUP = (#ProjectKindGroup & {apiVersion: API}).out
						let LISTED = [if #ProjectKinds[KIND] != _|_ {#ProjectKinds[KIND].group == GROUP}, false][0]
						let REASON = [
							if #RefusedKindReasons.kinds[KIND] != _|_ {#RefusedKindReasons.kinds[KIND]},
							if #RefusedKindReasons.groups[GROUP] != _|_ {#RefusedKindReasons.groups[GROUP]},
							"it is not on the list",
						][0]
						let RESERVED = [if LISTED if #ReservedManifestNames[KIND][OBJ] != _|_ {#ReservedManifestNames[KIND][OBJ]}, ""][0]

						// The pod template of a workload: a CronJob's is in its
						// jobTemplate.
						let TEMPLATE = [
							if LISTED if KIND == "CronJob" if D.spec.jobTemplate.spec.template != _|_ {D.spec.jobTemplate.spec.template},
							if LISTED if list.Contains(["Deployment", "StatefulSet", "Job", "WorkerDeployment"], KIND) if D.spec.template != _|_ {D.spec.template},
							{},
						][0]
						let SPEC = [if LISTED if KIND == "Service" if (D.spec & {...}) != _|_ {D.spec}, {}][0]
						let TLABELS = [if TEMPLATE.metadata.labels != _|_ if (TEMPLATE.metadata.labels & {...}) != _|_ {TEMPLATE.metadata.labels}, {}][0]
						let TANNOTATIONS = [if TEMPLATE.metadata.annotations != _|_ if (TEMPLATE.metadata.annotations & {...}) != _|_ {TEMPLATE.metadata.annotations}, {}][0]
						let PORTS = [if SPEC.ports != _|_ if (SPEC.ports & [...]) != _|_ {SPEC.ports}, []][0]
						let PROBLEMS = [
							if !IsObject {"\(WHERE) is not a Kubernetes object"},
							if IsObject && (API == "" || KIND == "") {"\(WHERE) has no apiVersion or no kind"},
							if IsObject && API != "" && KIND != "" && OBJ == "" {"\(WHERE): \(KIND) has no metadata.name; a claim's object is named, so Argo CD can track it"},
							if IsObject && API != "" && KIND != "" && !LISTED {"\(WHERE): \(KIND) (\(API)) is not a kind a claim may sync, since \(REASON)"},
							if IsObject && NS != NAME {"\(WHERE): \(KIND) \(OBJ) names the namespace \"\(NS)\", and a claim syncs into its own namespace, \(NAME), alone"},
							if RESERVED != "" {"\(WHERE): \(KIND) \(OBJ) is not the claim's to make, since \(RESERVED)"},
							if SPEC.type != _|_ if SPEC.type != "ClusterIP" {"\(WHERE): Service \(OBJ) is of type \(SPEC.type), and a claim's Service is a ClusterIP, reached from outside the cluster only through the route the platform renders"},
							for F in #ServiceRefusedFields if SPEC[F] != _|_ {"\(WHERE): Service \(OBJ) sets \(F), which reaches it from outside the cluster or sends it outside the namespace"},
							for P in PORTS if (P & {...}) != _|_ if P.nodePort != _|_ {"\(WHERE): Service \(OBJ) sets a nodePort, which opens it on every node"},
							for K, WHY in #MeshOptOuts.labels if TLABELS[K] != _|_ if !list.Contains(WHY.allowed, TLABELS[K]) {"\(WHERE): \(KIND) \(OBJ)'s pods carry the label \(K), which \(WHY.why); a claim's pods stay in the mesh, where ztunnel enforces the policy in front of them"},
							for K, WHY in #MeshOptOuts.annotations if TANNOTATIONS[K] != _|_ if !list.Contains(WHY.allowed, TANNOTATIONS[K]) {"\(WHERE): \(KIND) \(OBJ)'s pods carry the annotation \(K), which \(WHY.why); a claim's pods stay in the mesh, where ztunnel enforces the policy in front of them"},
						]
						{
							file:     FILE
							where:    WHERE
							kind:     KIND
							name:     OBJ
							object:   D
							problems: PROBLEMS
							ok:       len(PROBLEMS) == 0
							labels: [if TEMPLATE.metadata.labels != _|_ {TEMPLATE.metadata.labels}, {}][0]
							serviceAccount: [
								if TEMPLATE.spec.serviceAccountName != _|_ {TEMPLATE.spec.serviceAccountName},
								if TEMPLATE.spec.serviceAccount != _|_ {TEMPLATE.spec.serviceAccount},
								"",
							][0]
						}
					}]
				}
			},
		], 1)
	}
}

// claimManifests checks each claim's own manifests, by claim name: the claim's
// name where every document may be rendered, and otherwise also a sentence
// naming each file and what is wrong with it, which conflicts with the name
// and fails cue vet, as claimSandboxClasses does. A document is refused when
// its kind is not on #ProjectKinds, which every cluster-scoped kind is not,
// when it names a namespace other than the claim's, "" included, when it is
// not an object with an apiVersion, a kind and a name, when it has one of
// #ReservedManifestNames, when it is a Service of a type other than ClusterIP
// or with a field of #ServiceRefusedFields or a nodePort, when its pod
// template carries a label or annotation of #MeshOptOuts, and when another
// document has its kind and name. A file under projects/<claim>/ that is not a
// manifest is refused by its path (projectManifestPaths), and a directory of
// no claim fails every claim's entry, so it fails every claim's render. The
// project component folds the entry into the claim's name
// (components/project), so the render fails on it too:
//
//	claimManifests.sample: conflicting values "claim sample's manifests
//	(projects/sample/) hold what a claim may not sync: projects/sample/secret.yaml:
//	Secret (v1) is not a kind a claim may sync, since a claim's manifests are in
//	a public repository, so keep a secret in the platform's Secrets Manager. A
//	claim may sync Deployment, ... (manifests.cue, #ProjectKinds)" and "sample"
//
// The claim's AppProject refuses kinds off its list in the cluster, so a
// manifest that got past this, such as one written into deploy/ by hand,
// fails the claim's sync instead. What the render checks of a listed kind,
// such as a Service's type, only the render checks.
claimManifests: {
	let ORPHANS = [for F, WHY in *projectManifestPaths[""] | {} {WHY}]
	for NAME, DOCS in projectManifestDocuments {
		let OK = [for D in DOCS if D.ok {D}]
		let DUPLICATES = [
			for I, D in OK
			let FIRST = [for J, E in OK if J < I && E.kind == D.kind && E.name == D.name {E}]
			if len(FIRST) > 0 {
				"\(D.where): \(D.kind) \(D.name) is also in \(FIRST[0].where)"
			},
		]
		let PATHS = [for F, WHY in *projectManifestPaths[NAME] | {} {WHY}]
		let PROBLEMS = list.Concat([PATHS, [for D in DOCS for P in D.problems {P}], DUPLICATES])
		let SENTENCES = [
			if len(PROBLEMS) > 0 {"claim \(NAME)'s manifests (projects/\(NAME)/) hold what a claim may not sync: \(strings.Join(PROBLEMS, "; "))"},
			if len(ORPHANS) > 0 {"projects/ holds files no claim reads: \(strings.Join(list.SortStrings(ORPHANS), "; "))"},
		]
		(NAME): NAME
		if len(SENTENCES) > 0 {
			(NAME): "\(strings.Join(SENTENCES, ". ")). A claim may sync \(ProjectKindList) (manifests.cue, #ProjectKinds)"
		}
	}
}

// #ManifestImpersonation finds the claim's own workloads that would pass for
// an object the platform renders in the claim's namespace:
// a pod template that runs as one of their ServiceAccounts, and so holds its
// grants and its mesh identity, and one whose labels match one of their
// selectors, a Service's, a workload's or a policy's, and so joins its
// endpoints or falls under its policy. owner names whose objects they are, and
// objects are theirs, as kind, name and object; problems are by the
// manifest's key, each sentence naming the file and the object. Only
// matchLabels is read of a selector, and a selector with none, which selects
// every pod or none, is passed over. The project component reads it with the
// objects of its own platform Application (components/project), and fails its
// render on a problem.
#ManifestImpersonation: {
	claim: string
	owner: string
	objects: [...{kind: string, name: string, object: _}]
	manifests: [string]: _

	let InNamespace = [
		for R in objects
		if [if R.object.metadata.namespace != _|_ {R.object.metadata.namespace}, ""][0] == claim {R},
	]
	problems: {
		for KEY, M in manifests {
			(KEY): list.Concat([
				[
					if strings.HasSuffix(M.serviceAccount, ToolServerProxyAccount) {
						"\(M.file): \(M.kind) \(M.name) runs as the ServiceAccount \(M.serviceAccount), and one whose name ends in \(ToolServerProxyAccount) is for the proxy of a tool server, which ToolHive runs; give it another ServiceAccount of the claim's own"
					},
				],
				[
					if M.serviceAccount != ""
					for R in InNamespace
					if R.kind == "ServiceAccount" && R.name == M.serviceAccount {
						"\(M.file): \(M.kind) \(M.name) runs as the ServiceAccount \(R.name), which is \(owner)'s; give it a ServiceAccount of the claim's own"
					},
				],
				[
					if len(M.labels) > 0
					for R in InNamespace
					let SEL = [
						if R.object.spec.selector.matchLabels != _|_ {R.object.spec.selector.matchLabels},
						if R.kind == "Service" if R.object.spec.selector != _|_ {R.object.spec.selector},
						{},
					][0]
					if len(SEL) > 0
					let MISSES = [
						for K, V in SEL if M.labels[K] == _|_ {K},
						for K, V in SEL if M.labels[K] != _|_ if M.labels[K] != V {K},
					]
					if len(MISSES) == 0 {
						"\(M.file): \(M.kind) \(M.name)'s pods carry the labels \(R.kind) \(R.name) selects, which is \(owner)'s, so they would join it; give them labels of the claim's own"
					},
				],
			])
		}
	}
	all: [for P in problems for S in P {S}]
}
