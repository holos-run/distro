package holos

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/yaml"
	"list"
	"strings"
)

// holos-agent is the ResourceGraphDefinition of the Machine Room agent's
// kind, HolosAgent (HolosAgent, components/holos-agent.cue), from which KRO
// generates the kind's CRD and expands each instance into the agent in the
// instance's namespace. The platform installs the kind once, as a cluster
// service; a claim's owner installs the agent, with one HolosAgent in the
// claim's namespace.
//
// This component renders the definition alone. KRO's access to the kind, the
// role that lets a claim's owners write one, kro-crd-guard's admission of its
// CRD and kro-child-guard's hold on its children are the kro component's,
// where the cluster names it (HolosAgent.enabled, components/kro).
//
// The definition is vendored, unmodified, in vendor/<release>/ by vendor.sh,
// for the release each cluster pins (pins.holosAgent), with the sha256 that
// vendor.sh printed for it in _holosAgentChecksums, below. The render refuses
// a file whose sha256 is not that one, and rendertest's
// TestHolosAgentVendorChecksums checks every vendored file against it.
//
// The release renders it from holos-run/agent's deploy/holos-agent-rgd.yaml,
// with the image the release built, pinned by digest, and the component
// renders what the vendored file says, with the one annotation that keeps Argo
// CD from pruning it. v0.5.0 runs
// ghcr.io/holos-run/agent@sha256:fbcea5ae6fdf0ef5dc16aa71fdd8e8bbb88f63bc267974d96f689c559545d251,
// whose signature the release's notes say how to verify. Its other assets,
// holos-agent.yaml, the agent as plain YAML, and
// holos-agent-stacks-rbac.yaml, are applied by hand and not vendored.

// _holosAgentChecksums are the sha256 of each vendored holos-agent-rgd.yaml,
// by release, as vendor.sh prints them.
_holosAgentChecksums: {
	"0.5.0": "sha256:8ce28245d0f56307f2a17f4ebc988e1b4a8c9bc7afb4966548ef1fb36e32fbc9"
	"0.18.0": "sha256:713752898d9732ce8b5a89b8c1a5715fb088cb309f2dbb58b42bba1bd76ca06a"
}

// Release is the pinned release of holos-run/agent, without its v.
let Release = Cluster.pins.holosAgent.version

// File is the vendored definition, relative to this directory.
let File = "vendor/\(Release)/holos-agent-rgd.yaml"
let Text = _holosAgentRGDs[File]
let Sum = "sha256:" + hex.Encode(sha256.Sum256(Text))

// Documents are the file's documents after its header: one, the definition.
// The checks below hold, and the render has the whole file, only while there is
// exactly one.
let Documents = [for D in yaml.UnmarshalStream(Text) if D != null {D}]
let Vendored = *(Documents[0] & {...}) | {}
let Schema = *(Vendored.spec.schema & {...}) | {}
let Resources = *(Vendored.spec.resources & [...{...}]) | []

// Templates are the definition's templates by resource id.
let Templates = {for R in Resources {(*(R.id & string) | ""): *(R.template & {...}) | {}}}

// Children are the kind and fixed name of each child, by resource id: what
// kro-child-guard admits for a HolosAgent (components/kro).
let Children = {
	serviceAccount: {kind: "ServiceAccount", name: HolosAgent.names.agent}
	roleBinding: {kind: "RoleBinding", name: HolosAgent.names.agent}
	statusConfigMap: {kind: "ConfigMap", name: HolosAgent.names.status}
	networkPolicy: {kind: "NetworkPolicy", name: HolosAgent.names.agent}
	statefulSet: {kind: "StatefulSet", name: HolosAgent.names.agent}
}

// Binding is the RoleBinding's template, and Subjects its subjects.
let Binding = *Templates.roleBinding | {}
let RoleRef = *(Binding.roleRef & {...}) | {}
let Subjects = *(Binding.subjects & [...{...}]) | []

// Pod is the spec of the StatefulSet's pod template, each level a struct, not
// an expression, so that its containers can be read.
let STS = *Templates.statefulSet | {}
let PodOK = [if (STS.spec.template.spec & {...}) != _|_ {true}, false][0]
let Pod = *(STS.spec.template.spec & {...}) | {}
let Containers = *(Pod.containers & [...{...}]) | []
let InitOK = [if Pod.initContainers == _|_ {true}, if (Pod.initContainers & [...{...}]) != _|_ {true}, false][0]
let InitContainers = *(Pod.initContainers & [...{...}]) | []

// Image is the agent's image, pinned by digest.
let Image = "^ghcr\\.io/holos-run/agent@sha256:[0-9a-f]{64}$"

// SubjectNamespace is the RoleBinding's subject's namespace: the instance's.
let SubjectNamespace = "${schema.metadata.namespace}"

// Problems are what the vendored definition says that the kro component's
// guard of a HolosAgent's children is not written for, or that it is not the
// file vendor.sh vendored: a sha256 other than the one listed; other than one
// document; a definition of another name, or of another kind, group,
// version, plural or scope; a child that is not one of Children, by id, kind
// and name, a child missing, or a resource field other than id and template;
// a template that names a namespace; a RoleBinding of a role other than the
// ClusterRole admin, or to a subject other than the ServiceAccount
// holos-agent in the instance's namespace alone; a pod that is not a struct,
// or has no containers, or ephemeral containers; and a container or init
// container whose image is not the agent's pinned by digest. The
// definition's other expressions, in the templates and the status, read the
// instance and the children, and the guard holds what they write. The tasks
// are refused while there is one.
let What = "the definition of holos-run/agent v\(Release) (\(File))"
let Problems = list.Concat([
	[if _holosAgentChecksums[Release] == _|_ {"\(What) has no sha256 in _holosAgentChecksums"}],
	[if _holosAgentChecksums[Release] != _|_ if _holosAgentChecksums[Release] != Sum {"\(What) has \(Sum), not the \(_holosAgentChecksums[Release]) vendor.sh vendored"}],
	[if len(Documents) != 1 {"\(What) has \(len(Documents)) documents, not one"}],
	[if (*Vendored.apiVersion | "") != "kro.run/v1alpha1" || (*Vendored.kind | "") != "ResourceGraphDefinition" || (*Vendored.metadata.name | "") != HolosAgent.definition {"\(What) is \(*Vendored.apiVersion | "no apiVersion") \(*Vendored.kind | "no kind") \(*Vendored.metadata.name | "no name"), not kro.run/v1alpha1 ResourceGraphDefinition \(HolosAgent.definition)"}],
	[for F, V in {group: HolosAgent.group, kind: HolosAgent.kind, apiVersion: HolosAgent.version, plural: HolosAgent.plural, scope: "Namespaced"} if (*Schema[F] | "") != V {"\(What) has schema.\(F) \(*Schema[F] | "unset"), not \(V)"}],
	[if len(Resources) != len(Children) {"\(What) has \(len(Resources)) resources, not \(len(Children))"}],
	[for R in Resources for F, _ in R if F != "id" && F != "template" {"\(What) gives \(*R.id | "a resource") the field \(F); a child's fields are id and template alone"}],
	[for ID, _ in Templates if Children[ID] == _|_ {"\(What) has a child \(ID), which the guard does not admit"}],
	[for ID, _ in Children if Templates[ID] == _|_ {"\(What) has no child \(ID)"}],
	[for ID, T in Templates if Children[ID] != _|_ if (*T.kind | "") != Children[ID].kind || (*T.metadata.name | "") != Children[ID].name {"\(What) renders \(ID) as \(*T.kind | "no kind") \(*T.metadata.name | "no name"), not \(Children[ID].kind) \(Children[ID].name)"}],
	[for ID, T in Templates if T.metadata.namespace != _|_ {"\(What) names a namespace for \(ID); a HolosAgent's children are in its own"}],
	[if Templates.roleBinding != _|_ if (*RoleRef.apiGroup | "") != "rbac.authorization.k8s.io" || (*RoleRef.kind | "") != "ClusterRole" || (*RoleRef.name | "") != "admin" {"\(What) binds \(*RoleRef.kind | "no kind") \(*RoleRef.name | "no name"), not the ClusterRole admin"}],
	[if Templates.roleBinding != _|_ if len(Subjects) != 1 {"\(What) binds \(len(Subjects)) subjects, not the ServiceAccount \(HolosAgent.names.agent) alone"}],
	[for S in Subjects if (*S.kind | "") != "ServiceAccount" || (*S.name | "") != HolosAgent.names.agent || (*S.namespace | "") != SubjectNamespace {"\(What) binds \(*S.kind | "no kind") \(*S.name | "no name") in \(*S.namespace | "no namespace"), not the ServiceAccount \(HolosAgent.names.agent) in \(SubjectNamespace)"}],
	[if Templates.statefulSet != _|_ if !PodOK {"\(What) has no pod spec at statefulSet spec.template.spec that is not an expression"}],
	[if Templates.statefulSet != _|_ if PodOK if len(Containers) == 0 {"\(What) has no list of containers in the StatefulSet's pod"}],
	[if Templates.statefulSet != _|_ if !InitOK {"\(What) has initContainers that are not a list in the StatefulSet's pod"}],
	[if Pod.ephemeralContainers != _|_ {"\(What) has ephemeral containers"}],
	[for F, CS in {containers: Containers, initContainers: InitContainers} for C in CS if (*(C.image & string) | "") !~ Image {"\(What) runs \(*(C.image & string) | "no image") in \(F), not ghcr.io/holos-run/agent pinned by digest"}],
])

// Only a cluster that names it renders it, so that cue vet, which evaluates it
// for the example cluster, passes there (tags.cue).
holos: spec: tasks: {if HolosAgent.enabled {
	if len(Problems) > 0 {"definition-check": strings.Join(Problems, "; ") + " (components/holos-agent)"}

	// As data, not with #FileTasks and a Kustomize patch: Kustomize adds a line
	// to each folded string, which would change the definition's spec.
	// #Resources adds the annotation that keeps Argo CD from pruning it.
	if len(Problems) == 0 {(#ResourcesTasks & {
		resources: ResourceGraphDefinition: (HolosAgent.definition): Vendored
	}).tasks
	}
}}
