package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// KRO is the Kube Resource Orchestrator (the Claim_Records_On_KRO planning
// project): a ResourceGraphDefinition names a kind and the objects one of
// its instances expands to, its children, and KRO generates the kind's CRD
// and writes each instance's children with server-side apply. The kro
// component runs it on a cluster that names kro and pins it
// (pins.machinesAPI.kro).
//
// KRO's Helm default gives its controller every verb on every resource. It
// runs here with the chart's aggregation mode instead: a ClusterRole for its
// own kinds, and the ClusterRoles labelled to aggregate into it, which the
// component renders for the kinds in children alone. An aggregated role is
// cluster-wide: KRO lists and watches every object of each kind there, every
// Secret in the cluster included, and may write any of them. The write guard
// (components/kro) holds the writes to the objects KRO's own instances own,
// in the namespaces they may write in; nothing holds the reads.
//
// To bump a cluster, set its pins.machinesAPI.kro to the new release's
// version and its image's index digest, re-read the chart's values.yaml
// against the component's and the write guard against the release's labels,
// and re-render: holos pulls the chart by version into the component's
// vendor/ cache, which is committed.
KRO: {
	// version is the release's, which is also its chart's version and, with
	// a v, its image's tag.
	version: Cluster.pins.machinesAPI.kro.version
	image: {
		repository: "registry.k8s.io/kro/kro"
		tag:        "v\(version)@\(Cluster.pins.machinesAPI.kro.digest)"
	}
	chart: "oci://registry.k8s.io/kro/charts/kro"

	// namespace holds the controller, release is its Helm release, which
	// the chart names the controller, its ServiceAccount and its roles
	// after, and username is the identity its writes reach the API server
	// as, which the write guard matches.
	namespace:      "kro"
	release:        "kro"
	serviceAccount: release
	username:       "system:serviceaccount:\(namespace):\(serviceAccount)"

	// aggregateLabel is the label the chart's ClusterRole aggregates.
	aggregateLabel: "rbac.kro.run/aggregate-to-controller"

	// applysetLabel is the label KRO 0.10 puts on every child it writes,
	// whose value is the ApplySet ID of the instance that owns it,
	// applyset-<base64(sha256(<name>.<namespace>.<kind>.<group>))>-v1, and
	// instanceNamespaceLabel the one it adds for an instance that is
	// namespaced, the instance's namespace. ownedLabel is the one on each
	// CRD it generates for a ResourceGraphDefinition.
	applysetLabel:          "applyset.kubernetes.io/part-of"
	instanceNamespaceLabel: "kro.run/instance-namespace"
	ownedLabel:             "kro.run/owned"

	// children are the kinds KRO may write as an instance's children, by
	// API group and resource: the kinds of the probe the
	// Claim_Records_On_KRO project proves KRO with, and nothing else. Each
	// gets the verbs a child needs, and the aggregated role and the write
	// guard both read this list, so no kind is writable that the guard
	// does not hold.
	children: [
		{group: "", resources: ["namespaces", "configmaps", "secrets"]},
		{group: "rbac.authorization.k8s.io", resources: ["roles", "rolebindings", "clusterroles"]},
		{group: "keycloak.holos.run", resources: ["groups"]},
		{group: "security.holos.run", resources: ["referencegrants"]},
	]

	// bindable are the ClusterRoles a child RoleBinding may bind, which KRO
	// holds bind on by name: admin, which a namespace's owners get. A
	// RoleBinding to any other role is refused unless KRO already holds
	// every permission the role grants.
	bindable: ["admin"]

	// platformNamespaces are the namespaces outside an instance's own that
	// its children may be written in, each with the resources a child may be
	// there: machines-api, where the Machines service reads what a claim
	// grants it, ConfigMaps alone for now; and keycloak, where a claim's
	// ReferenceGrant lets its Keycloak objects name the Instance,
	// ReferenceGrants alone. No Role, RoleBinding or Secret: a RoleBinding to
	// admin there would hand the platform's namespace to a claim.
	platformNamespaces: {
		(MachinesAPI.namespace): ["configmaps"]
		(Keycloak.namespace): ["referencegrants"]
	}

	// namespaceLabels are the label prefixes and keys of a Namespace that
	// KRO may not write: the Pod Security level, which the platform sets;
	// Substrate's API access, which admits a namespace's pods to the
	// Control API; and machines-api's app label, by which the server finds
	// its apps (MachinesAPI.claimObjects.appLabel), so that no
	// ResourceGraphDefinition can make a namespace an app.
	namespaceLabelPrefixes: ["pod-security.kubernetes.io/"]
	namespaceLabels: list.Concat([[for L, _ in Substrate.api.access {L}], [MachinesAPI.claimObjects.appLabel]])

	// instance labels are the labels KRO 0.10 puts on every child it writes,
	// beside the applyset label: the kind, the API group and the name of the
	// instance that owns it. A ResourceGraphDefinition cannot set a label
	// under kro.run/ (KRO refuses the definition), and KRO sets these after
	// the template, so a child carries its own instance's.
	instanceKindLabel:  "kro.run/instance-kind"
	instanceGroupLabel: "kro.run/instance-group"
	instanceNameLabel:  "kro.run/instance-name"

	// admission is what the admission policies of who writes KRO's inputs
	// (components/kro) and an App (components/project/app_admission.cue)
	// name.
	admission: {
		// users are the identities the policies name: KRO, Argo CD's
		// application controller, which syncs the render, and the
		// controllers of kube-controller-manager that write any object,
		// each as its own ServiceAccount.
		//
		// kube-storage-version-migrator, where a cluster runs one, rewrites
		// every object of a resource unchanged, as its own identity: it is
		// not here, so a migration of a ResourceGraphDefinition, a
		// GraphRevision, an App, an Atespace or a GroupGrant is refused
		// until it is added as a writer of finalizers alone (#FinalizersOnly
		// admits a write that changes nothing). No cluster runs one.
		users: {
			kro:                 username
			argoCD:              "system:serviceaccount:\(ArgoCD.namespace):argocd-application-controller"
			garbageCollector:    "system:serviceaccount:kube-system:generic-garbage-collector"
			namespaceController: "system:serviceaccount:kube-system:namespace-controller"
		}
		// instanceKeys are the label and annotation key prefixes KRO 0.10
		// stamps on an instance and on a ResourceGraphDefinition
		// (stampInstanceMetadata): its own labels, kro.run/, the ApplySet
		// parent's label and annotations, applyset.kubernetes.io/, and its
		// inventory hash, internal.kro.run/. managedBy is the one label it
		// stamps outside them.
		instanceKeys: ["kro.run/", "internal.kro.run/", "applyset.kubernetes.io/"]
		managedBy: "app.kubernetes.io/managed-by"
	}

	// app is the App kind, an app of the Machines service as a record, and
	// the two compositions it nests (the Preview_Environments planning
	// project, interview Q10 and Q14), whose ResourceGraphDefinitions the
	// app-definition component renders from the claim's own CUE
	// (components/project/app.cue), on a cluster that names it:
	//
	//   - claim, the Claim kind: the namespace, its quota and LimitRange,
	//     the Keycloak groups, the bindings, the atespace and the Istio
	//     AuthorizationPolicy every claim gets;
	//   - machinesAPI, the MachinesAPI kind, which depends on a Claim's
	//     status, the namespace it made: the sign-in, its Keycloak client,
	//     the route, the waypoint's policies and the Quay organization;
	//   - the App itself, whose children are one Claim and one MachinesAPI
	//     of the App's name, wired by the Claim's status.
	//
	// The children of all three are not this component's: the app-definition
	// component renders the aggregated roles for their kinds and the write
	// guard that holds them to exactly what each definition renders, and the
	// child guard leaves them to it (#AppChild, below). Everything else KRO
	// writes stays under the child guard as before.
	app: {
		enabled:    Takes["app-definition"]
		kind:       "App"
		plural:     "apps"
		group:      MachinesAPI.group
		version:    "v1alpha1"
		definition: "app"
		// guard is the app-definition component's write guard of the
		// compositions' children, and kindsGuard the one that refuses a child
		// of any other instance of the kinds only their children may be.
		guard:      "\(release)-app-guard"
		kindsGuard: "\(release)-app-kinds-guard"

		// claim and machinesAPI are the nested compositions. KRO writes an
		// instance of each as a child of a root, an App, named for the root,
		// and nothing else writes one (app-writers,
		// components/project/app_admission.cue).
		claim: {
			kind:       "Claim"
			plural:     "claims"
			definition: "claim"
			// rootKindLabel is the label of the Namespace a Claim makes that
			// names the kind of the root that nests the Claim, from the
			// instance kind label KRO stamps on the Claim
			// (rootKindExpression), which no definition can set, so that
			// kro-app-guard admits a root's own child in a namespace only a
			// Claim of a root of the same kind made: an App and an
			// OnyxStandalone of one name never write into each other's
			// namespace.
			rootKindLabel:      "machines.holos.run/root-kind"
			rootKindExpression: "${schema.metadata.labels['\(instanceKindLabel)']}"
		}
		machinesAPI: {
			kind:       "MachinesAPI"
			plural:     "machinesapis"
			definition: "machinesapi"
		}
		// roots are the kinds of a top-level record, which the Machines
		// service writes and which nest a Claim and a MachinesAPI of their own
		// name. A name is one root's alone: two roots of one name would nest
		// the same Claim, so a second root kind must take its names from the
		// same space as App's, nest only instances named for it, and add its
		// CRD to crds, as the namespace guard relies on all three
		// (#ClaimMade).
		roots: [kind, for R in others {R.kind}]
		// others are the root kinds beside App, each a kind of app with a
		// definition of its own that nests a Claim and a MachinesAPI of the
		// record's name beside resources of its own (AppKinds,
		// components/app-kinds.cue): onyx-standalone, where a cluster can
		// run it (OnyxStandalone, components/onyx-standalone.cue). Each
		// takes its names from App's space: app-record holds every root to
		// the same name rules, and machines-api makes one record a name.
		others: [...{kind: string, plural: string, definition: string}]
		others: list.Concat([[if OnyxStandalone.enabled {
			kind:       OnyxStandalone.kind
			plural:     OnyxStandalone.plural
			definition: OnyxStandalone.definition
		}], [if PersistenceLayer.enabled for K in [PersistenceLayer.layer, PersistenceLayer.layerApp, PersistenceLayer.preview] {
			kind:       K.kind
			plural:     K.plural
			definition: K.definition
		}]])
		// kinds are every composition's kind, and nested the ones KRO writes
		// as a root's children.
		nested: [claim.kind, machinesAPI.kind]
		kinds: list.Concat([roots, nested])
		// rootPlurals are the resources of the roots.
		rootPlurals: [plural, for R in others {R.plural}]
		// crds are the CRDs KRO generates for the definitions: App's and the
		// two it nests, then the other roots'. app-writers holds every one
		// of them: the roots', to the Machines service, and any other to
		// KRO's writes of a root's child of its own name, so a kind added
		// here is never one anyone else may write.
		crds: [for P in list.Concat([[plural, claim.plural, machinesAPI.plural], [for R in others {R.plural}]]) {"\(P).\(group)"}]
	}
}

// #AppChild is CEL that is true of a write to a child of an App or of one of
// the compositions it nests: the object, or before a delete the object
// deleted, carries the instance labels of one of their kinds (KRO.app.kinds).
#AppChild: strings.Join([
	"(request.operation == 'DELETE' ? oldObject : object).metadata.?labels[?'\(KRO.instanceKindLabel)'].orValue('') in \(json.Marshal(KRO.app.kinds))",
	"(request.operation == 'DELETE' ? oldObject : object).metadata.?labels[?'\(KRO.instanceGroupLabel)'].orValue('') == '\(KRO.app.group)'",
], " && ")

// #ClaimMade is CEL that is true of a write in a namespace that the Claim of
// the writer's own composition made: the Namespace carries KRO's applyset
// label and the instance labels of a Claim, which KRO stamps after the
// template and no definition can set, and the Claim's name is the name of
// the instance that writes, a cluster-scoped instance of a kind in the
// compositions' group: a namespaced one, whose names are not unique across
// namespaces, never passes. labels is CEL of the writer's labels: the object's, or for a
// release the old object's.
//
// Why that is the namespace of the writer's ancestors and no other: a Claim
// is only ever the child of a root, a top-level record such as an App, of
// its own name (app-writers, components/project/app_admission.cue); every
// instance a root nests is named for the root, a MachinesAPI by the same
// rule; and the kinds of the group are only the ones the platform's
// definitions make (KRO.app.crds, which kro-crd-guard holds, and every one of
// which app-writers holds to KRO's writes of a root's child of its own name,
// but the roots'). So the Claim of
// the writer's name is the one its own root nests, or the writer's own
// child if the writer is the root. The name a person chose picks the root,
// never the namespace: the namespace is admitted for who made it, and no
// field can name another root's.
#ClaimMade: {
	labels: string
	let NS = "namespaceObject.metadata.?labels"
	out: "(" + strings.Join([
		"\(NS)[?'\(KRO.applysetLabel)'].orValue('') != ''",
		"\(NS)[?'\(KRO.instanceKindLabel)'].orValue('') == '\(KRO.app.claim.kind)'",
		"\(NS)[?'\(KRO.instanceGroupLabel)'].orValue('') == '\(KRO.app.group)'",
		"\(labels)[?'\(KRO.instanceGroupLabel)'].orValue('') == '\(KRO.app.group)'",
		"\(labels)[?'\(KRO.instanceNamespaceLabel)'].orValue('') == ''",
		"\(labels)[?'\(KRO.instanceNameLabel)'].orValue('') != ''",
		"\(NS)[?'\(KRO.instanceNameLabel)'].orValue('') == \(labels)[?'\(KRO.instanceNameLabel)'].orValue('')",
	], " && ") + ")"
}

// #InstanceMetadataOnly are CEL variables, the last named name, that are true
// of an update that changes no spec, no owner reference and no label or
// annotation but those whose keys begin with one of keys or are one of exact:
// what a reconciler may change beside finalizers and status. Before a create
// or a delete it is false.
#InstanceMetadataOnly: {
	name: *"metadataOnly" | string
	keys: [...string]
	exact: [...string]
	// ownerReferences is whether the owner references must stay as they
	// were too.
	ownerReferences: *true | false
	// omitEmpty are the spec fields, with their zero values, that the
	// writer's typed client drops when it sends the object back: a Go field
	// tagged omitempty that holds its zero value is left out of the update,
	// so a spec of adopt: false comes back with no adopt. Such a field
	// counts as unchanged when the old spec held its zero value and the new
	// one does not hold it at all. Any other change of it, such as true to
	// absent, which omitempty never makes, is a change of the spec.
	omitEmpty: {[string]: _}
	let OldSpec = "dyn(oldObject.spec)"
	let NewSpec = "dyn(object.spec)"
	// Dropped is true of a key k of the old spec that the typed client may
	// have dropped: one of omitEmpty that held its zero value. One clause a
	// key, since CEL refuses a map literal of values of more than one type.
	let Dropped = "(" + strings.Join([for K, V in omitEmpty {"(k == '\(K)' && \(OldSpec)[k] == \(json.Marshal(V)))"}], " || ") + ")"
	let Spec = [
		if len(omitEmpty) == 0 {"object.spec == oldObject.spec"},
		"(object.spec == oldObject.spec || (\(NewSpec).all(k, k in \(OldSpec) && \(OldSpec)[k] == \(NewSpec)[k]) && \(OldSpec).all(k, k in \(NewSpec) || \(Dropped))))",
	][0]
	let Allowed = "(\(json.Marshal(keys)).exists(p, k.startsWith(p)) || k in \(json.Marshal(exact)))"
	let Same = {
		m: string
		let New = "object.metadata.?\(m).orValue({})"
		let Old = "oldObject.metadata.?\(m).orValue({})"
		out: "\(New).all(k, \(Allowed) || (k in \(Old) && \(Old)[k] == \(New)[k])) && \(Old).all(k, \(Allowed) || k in \(New))"
	}
	variables: [{
		"name": name
		expression: strings.Join(list.Concat([[
			"request.operation == 'UPDATE'",
			"has(object.spec) == has(oldObject.spec)",
			"(!has(object.spec) || \(Spec))",
		], [if ownerReferences {"object.metadata.?ownerReferences.orValue([]) == oldObject.metadata.?ownerReferences.orValue([])"}], [
			"(\((Same & {m: "labels"}).out))",
			"(\((Same & {m: "annotations"}).out))",
		]]), " && ")
	}]
}

// #FinalizersOnly is the variable finalizersOnly, true of an update that
// changes nothing but finalizers and owner references: what the garbage
// collector does to an object deleted in the foreground, and to a dependent
// it orphans. A policy whose reconciler writes with a typed client sets
// omitEmpty, so the reconciler's update of the finalizers is not refused for
// the zero values its client drops.
#FinalizersOnly: #InstanceMetadataOnly & {
	name: "finalizersOnly"
	keys: []
	exact: []
	ownerReferences: false
}
