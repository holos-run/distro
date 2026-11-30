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
// The kinds they may hold are a list, #ProjectKinds, which is also every
// claim's AppProject's namespaceResourceWhitelist, so the AppProject is what
// enforces it in the cluster and the render only fails early: a manifest of a
// kind off the list, of cluster scope, or naming another namespace fails cue
// vet and the render of the claim's component, with the file in the message
// (claimManifests).

// #ProjectKinds are the kinds a claim's own Application may sync, by kind,
// each with its API group: the claim's AppProject allows these and nothing
// else (components/project), a claim's own manifests may hold these and
// nothing else (claimManifests), and so may a bound product's project bucket
// (#ProductComponent, components/product.cue). Every kind is namespaced, so a
// cluster-scoped kind is off the list. A list rather than a blacklist, so a
// kind a later release of Kubernetes, Istio or any CRD adds is refused until
// it is added here. Each is here for its reason:
//
//   - Deployment, StatefulSet, Job and CronJob: the workloads. The Pod
//     Security level baseline, which Talos sets cluster-wide, refuses host
//     networking, host paths and privileged pods in them.
//   - Service, the workloads' address in the cluster. A route to it from
//     outside is the platform's, not the claim's.
//   - ConfigMap, a workload's configuration, but not project, the claim's
//     own, which the platform renders (claimManifests).
//   - ServiceAccount, a workload's identity, in the mesh too.
//   - PersistentVolumeClaim, a workload's volume, from the cluster's default
//     StorageClass.
//   - HorizontalPodAutoscaler, which scales a workload within the namespace.
//   - NetworkPolicy, which narrows what reaches the claim's own pods, and
//     selects nothing outside the namespace.
//   - AuthorizationPolicy and RequestAuthentication, Istio's
//     security.istio.io, which act on the namespace's own workloads and
//     waypoints. A bound product leaves both in the claim's directory for the
//     owner to edit (Editing a bound claim's policy live, README.md), and the
//     owners' admin covers them on a cluster with a binding (istio-base).
//
// Off the list, beside every cluster-scoped kind: Secret, since a claim's
// manifests are in a public repository; the platform's Secrets Manager holds a
// claim's secrets. Role and RoleBinding, since the claim's RBAC is the
// platform's. Every kind of the Gateway API and of Istio's networking,
// extensions and telemetry groups, and Ingress: the platform renders a
// claim's route, and a route on the shared listener could take another's
// hostname. Substrate's WorkerPool, whose workers run privileged. Argo CD's
// kinds, holos-controller's, and machines-api's Release and Machine, which
// are the platform's or the server's to make. DaemonSet, whose size is the
// cluster's and not the claim's; PodDisruptionBudget, which could hold a
// node's drain; Pod, ReplicaSet and EndpointSlice, which the controllers
// make; ResourceQuota and LimitRange, which are a platform's to set.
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
	AuthorizationPolicy: group:     "security.istio.io"
	RequestAuthentication: group:   "security.istio.io"
}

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
		Secret:      "a claim's manifests are in a public repository, so keep a secret in the platform's Secrets Manager"
		Role:        "the claim's RBAC is the platform's"
		RoleBinding: "the claim's RBAC is the platform's"
		Ingress:     "the platform renders a claim's route"
		for K in ["Namespace", "Node", "PersistentVolume", "StorageClass", "ClusterRole", "ClusterRoleBinding", "CustomResourceDefinition", "PriorityClass", "RuntimeClass", "IngressClass", "MutatingWebhookConfiguration", "ValidatingWebhookConfiguration", "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding", "APIService", "CSIDriver", "ClusterIssuer", "CertificateRequestPolicy", "ClusterSecretStore", "CiliumClusterwideNetworkPolicy", "GatewayClass"] {
			(K): "it is cluster-scoped, and a claim syncs into its own namespace alone"
		}
	}
	groups: {
		"gateway.networking.k8s.io": "the platform renders a claim's route"
		"networking.istio.io":       "the platform renders a claim's route, and Istio's networking kinds reach beyond the namespace"
		"extensions.istio.io":       "it runs code in the mesh's proxies"
		"telemetry.istio.io":        "it changes what the mesh's proxies record"
		"ate.dev":                   "Substrate's workers run privileged"
		"argoproj.io":               "Argo CD's kinds are the platform's"
		"keycloak.holos.run":        "holos-controller's kinds are the platform's"
		"quay.holos.run":            "holos-controller's kinds are the platform's"
		"security.holos.run":        "holos-controller's kinds are the platform's"
		"machines.holos.run":        "machines-api's kinds are the server's"
	}
}

// ProjectKindList is #ProjectKinds as the sentence the render's message ends
// with.
let ProjectKindList = strings.Join([for K, _ in #ProjectKinds {K}], ", ")

// projectManifests are each claim's own manifests, by claim name and then a
// key for each object, <kind>/<name>, read from the files of
// projects/<name>/ (proj.manifests): file is the file's path from projects/,
// and object the document. A claim with no directory has none. A document
// that is empty, such as one after a trailing ---, is skipped. A file that is
// not YAML fails here, in a call to yaml.UnmarshalStream under the file's
// path. The project component renders object into the claim's namespace;
// claimManifests is what checks it first.
projectManifests: {
	for NAME, _ in projects {
		(NAME): {
			let OK = [for D in projectManifestDocuments[NAME] if D.ok {D}]
			for I, DOC in OK
			if len([for J, E in OK if J < I && E.kind == DOC.kind && E.name == DOC.name {E}]) == 0 {
				("\(DOC.kind)/\(DOC.name)"): {
					file:   DOC.file
					object: DOC.object
				}
			}
		}
	}
}

// projectManifestFiles are every file of proj.manifests by path, .yaml and
// .yml together.
let projectManifestFiles = {
	for PATH, TEXT in proj.manifests.yaml {(PATH): TEXT}
	for PATH, TEXT in proj.manifests.yml {(PATH): TEXT}
}

// projectManifestDocuments are each claim's documents, by claim name, in the
// order of their files' paths and then within each file, each with what the
// check reads of it: ok is whether it may be rendered, and problems, where it
// may not, the sentences that say why, each naming the file and, in a file of
// several documents, the document by its place among them.
projectManifestDocuments: {
	for NAME, _ in projects {
		(NAME): list.FlattenN([
			for PATH in list.SortStrings([for P, _ in projectManifestFiles {P}])
			if strings.HasPrefix(PATH, "\(NAME)/") {
				let DOCS = [for D in yaml.UnmarshalStream(projectManifestFiles[PATH]) if D != null {D}]
				[for I, D in DOCS {
					let FILE = "projects/\(PATH)"
					let WHERE = [if len(DOCS) > 1 {"\(FILE), document \(I+1)"}, FILE][0]
					let IsObject = (D & {...}) != _|_
					let API = *(D.apiVersion & string) | ""
					let KIND = *(D.kind & string) | ""
					let OBJ = *(D.metadata.name & string) | ""
					let NS = *(D.metadata.namespace & string) | NAME
					let GROUP = (#ProjectKindGroup & {apiVersion: API}).out
					let LISTED = [if #ProjectKinds[KIND] != _|_ {#ProjectKinds[KIND].group == GROUP}, false][0]
					let REASON = [
						if #RefusedKindReasons.kinds[KIND] != _|_ {#RefusedKindReasons.kinds[KIND]},
						if #RefusedKindReasons.groups[GROUP] != _|_ {#RefusedKindReasons.groups[GROUP]},
						"it is not on the list",
					][0]
					let PROBLEMS = [
						if !IsObject {"\(WHERE) is not a Kubernetes object"},
						if IsObject && (API == "" || KIND == "") {"\(WHERE) has no apiVersion or no kind"},
						if IsObject && API != "" && KIND != "" && OBJ == "" {"\(WHERE): \(KIND) has no metadata.name; a claim's object is named, so Argo CD can track it"},
						if IsObject && API != "" && KIND != "" && !LISTED {"\(WHERE): \(KIND) (\(API)) is not a kind a claim may sync, since \(REASON)"},
						if IsObject && NS != NAME {"\(WHERE): \(KIND) \(OBJ) names the namespace \(NS), and a claim syncs into its own namespace, \(NAME), alone"},
						if IsObject && LISTED && KIND == "ConfigMap" && OBJ == "project" {"\(WHERE): the ConfigMap project is the platform's, which describes the claim"},
					]
					{
						file:     FILE
						where:    WHERE
						kind:     KIND
						name:     OBJ
						object:   D
						problems: PROBLEMS
						ok:       len(PROBLEMS) == 0
					}
				}]
			},
		], 1)
	}
}

// claimManifests checks each claim's own manifests, by claim name: the claim's
// name where every document may be rendered, and otherwise also a sentence
// naming each file and what is wrong with it, which conflicts with the name
// and fails cue vet, as claimSandboxClasses does. A document is refused when
// its kind is not on #ProjectKinds, which every cluster-scoped kind is not,
// when it names a namespace other than the claim's, when it is not an object
// with an apiVersion, a kind and a name, when it is the ConfigMap project,
// and when another document has its kind and name. The project component
// folds the entry into the claim's name (components/project), so the render
// fails on it too:
//
//	claimManifests.sample: conflicting values "claim sample's manifests
//	(projects/sample/) hold what a claim may not sync: projects/sample/secret.yaml:
//	Secret (v1) is not a kind a claim may sync, since a claim's manifests are in
//	a public repository, so keep a secret in the platform's Secrets Manager. A
//	claim may sync Deployment, ... (manifests.cue, #ProjectKinds)" and "sample"
//
// The claim's AppProject refuses the same kinds in the cluster, so a manifest
// that got past this, such as one written into deploy/ by hand, fails the
// claim's sync instead.
claimManifests: {
	for NAME, DOCS in projectManifestDocuments {
		let OK = [for D in DOCS if D.ok {D}]
		let DUPLICATES = [
			for I, D in OK
			let FIRST = [for J, E in OK if J < I && E.kind == D.kind && E.name == D.name {E}]
			if len(FIRST) > 0 {
				"\(D.where): \(D.kind) \(D.name) is also in \(FIRST[0].where)"
			},
		]
		let PROBLEMS = list.Concat([[for D in DOCS for P in D.problems {P}], DUPLICATES])
		(NAME): NAME
		if len(PROBLEMS) > 0 {
			(NAME): "claim \(NAME)'s manifests (projects/\(NAME)/) hold what a claim may not sync: \(strings.Join(PROBLEMS, "; ")). A claim may sync \(ProjectKindList) (manifests.cue, #ProjectKinds)"
		}
	}
}

// manifestDirectories checks projects/ itself: a directory whose name is no
// claim's, and a file in a directory below a claim's, which nothing would
// read, each fail cue vet with the path in the message, rather than being left
// out of every render without a word.
//
//	manifestDirectories."projects/smaple/": conflicting values "projects/smaple/
//	holds manifests, but there is no claim smaple (projects/smaple.cue)" and
//	"projects/smaple/"
manifestDirectories: {
	for PATH, _ in projectManifestFiles {
		let DIR = strings.SplitN(PATH, "/", 2)[0]
		if projects[DIR] == _|_ {
			("projects/\(DIR)/"): "projects/\(DIR)/"
			("projects/\(DIR)/"): "projects/\(DIR)/ holds manifests, but there is no claim \(DIR) (projects/\(DIR).cue)"
		}
	}
	for PATH, _ in proj.manifests.nested {
		("projects/\(PATH)"): "projects/\(PATH)"
		("projects/\(PATH)"): "projects/\(PATH) is in a directory below its claim's, which nothing reads: a claim's manifests are the files directly in projects/<claim>/"
	}
}
