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
// component runs it on a cluster that names kro and pins it (pins.kro). KRO
// is the platform's, not a provider's: a cluster takes it with or without a
// provider, and its write guard keeps every enabled provider's own
// namespace and app namespace label (ProviderPlatforms,
// components/providers.cue), and holds each provider's compositions to what
// their definitions render (guard).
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
// To bump a cluster, set its pins.kro to the new release's
// version and its image's index digest, re-read the chart's values.yaml
// against the component's and the write guard against the release's labels,
// and re-render: holos pulls the chart by version into the component's
// vendor/ cache, which is committed.
KRO: {
	// version is the release's, which is also its chart's version and, with
	// a v, its image's tag.
	version: Cluster.pins.kro.version
	image: {
		repository: "registry.k8s.io/kro/kro"
		tag:        "v\(version)@\(Cluster.pins.kro.digest)"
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
	// Claim_Records_On_KRO project proves KRO with, and the kinds of
	// ownedChildren. Each gets the verbs a child needs, and the aggregated
	// role and the write guard both read this list, so no kind is writable
	// that the guard does not hold.
	children: list.Concat([genericChildren, [for G, RS in ownedGroups {group: G, resources: [for R, _ in RS {R}]}]])

	// genericChildren are the kinds of children any instance may write,
	// under kro-child-guard: children but the kinds of ownedChildren. A
	// provider's kinds guard, which refuses the kinds only its compositions'
	// children may be to every other instance, leaves these out, and keeps
	// an owned kind its compositions write, beside the owner's own children
	// of it (#OwnedChild), so that what it refuses does not depend on the
	// kro component's render.
	genericChildren: [
		{group: "", resources: ["namespaces", "configmaps", "secrets"]},
		{group: "rbac.authorization.k8s.io", resources: ["roles", "rolebindings", "clusterroles"]},
		{group: "keycloak.holos.run", resources: ["groups"]},
		{group: "security.holos.run", resources: ["referencegrants"]},
		// A ProjectRoot's GroupGrants for the delegated writes' Backend and
		// for kubectl's, in the authenticator's namespace, on a cluster that
		// names console-project-root; kro-child-guard refuses one of any
		// other instance, or of any other name.
		if ProjectRoot.enabled {group: "authenticator.holos.run", resources: ["groupgrants"]},
		// A ProjectRoot's ResourceQuota and LimitRange, in its own
		// namespace, on a cluster that names console-project-root;
		// kro-child-guard refuses one of a root of any other name.
		if ProjectRoot.enabled {group: "", resources: ["resourcequotas", "limitranges"]},
	]

	// ownedGroups are the resources of ownedChildren by API group, each
	// once, though two kinds of instance may own one, as an OnyxWorkspace
	// and a HolosAgent both own a NetworkPolicy.
	ownedGroups: {for C in ownedChildren for R in C.resources {(C.group): (R): true}}

	// ownedChildren are kinds of children that KRO may write for the
	// instances of one kind alone, instance, and, where names is not empty,
	// by those names alone:
	//
	//   - on a cluster that names coder, a Coder workspace's pod, home volume
	//     and NetworkPolicy, for an OnyxWorkspace (Coder.workspace,
	//     components/coder.cue);
	//   - on a cluster that runs KRO, the Machine Room agent's
	//     ServiceAccount, StatefulSet and NetworkPolicy, for a HolosAgent, by
	//     the agent's fixed name (HolosAgent, components/holos-agent.cue);
	//   - on a cluster that names console-project-root, the owner group's
	//     GroupMembership, for a ProjectRoot (ProjectRoot,
	//     components/console-project-root.cue): a membership makes a person a member
	//     of a Keycloak group, so no other platform definition writes one;
	//   - there, the AppProject of a ProjectRoot, in Argo CD's namespace
	//     (ProjectRoot.git): an AppProject says what an Application may
	//     sync, so no other platform definition writes one;
	//   - there, the AuthorizationPolicies of a ProjectRoot, which close it to
	//     every other namespace (ProjectCallers.others) and let the platform's
	//     services in at its databases (ProjectCallers.databases):
	//     one says who may reach a pod, so no other platform definition
	//     writes one;
	//   - there, on a cluster with static sites, or one that turned them off,
	//     the Atespace, Certificate, ListenerSet and HTTPRoute of a
	//     ProjectRoot (ProjectRoot.sites);
	//   - the children of the platform team's own kinds (teamChildren).
	//
	// kro-child-guard matches them whatever instance labels the object
	// carries, and refuses one whose instance is of any other kind, or whose
	// name is not one of names, so that no other definition writes a pod. A resource two
	// entries own is admitted for the instances of either.
	//
	// One exception: a provider's compositions may write children of an
	// owned resource of their own, under their own guard, which holds each
	// to exactly what its definition renders. The provider's guard entry
	// names those resources (guard, holds), and kro-child-guard leaves its
	// compositions' children of them, and of them alone, to it. The
	// capabilities' databases and caches write ServiceAccounts and StatefulSets
	// (Capabilities.data). No
	// composition writes a NetworkPolicy,
	// a pod or a PersistentVolumeClaim, so kro-child-guard refuses those for
	// every composition.
	ownedChildren: [...{
		group: string
		resources: [...string]
		instance: {
			kind:  string
			group: string
		}
		names: [...string] | *[]
	}]
	ownedChildren: list.Concat([[if Coder.enabled for C in [
		{group: "", resources: ["pods", "persistentvolumeclaims"]},
		{group: "networking.k8s.io", resources: ["networkpolicies"]},
	] {
		C & {instance: {kind: Coder.workspace.kind, group: Coder.workspace.group}}
	}], [if HolosAgent.enabled for C in [
		{group: "", resources: ["serviceaccounts"]},
		{group: "apps", resources: ["statefulsets"]},
		{group: "networking.k8s.io", resources: ["networkpolicies"]},
	] {
		C & {
			instance: {kind: HolosAgent.kind, group: HolosAgent.group}
			names: [HolosAgent.names.agent]
		}
	}], [if ProjectRoot.enabled {
		group: "keycloak.holos.run"
		resources: ["groupmemberships"]
		instance: {kind: ProjectRoot.kind, group: ProjectRoot.group}
	}], [if ProjectRoot.enabled {
		group: "argoproj.io"
		resources: ["appprojects"]
		instance: {kind: ProjectRoot.kind, group: ProjectRoot.group}
	}], [if ProjectRoot.enabled {
		group: "security.istio.io"
		resources: ["authorizationpolicies"]
		instance: {kind: ProjectRoot.kind, group: ProjectRoot.group}
	}], [if ProjectRoot.sites.owned for C in [
		{group: "substrate.holos.run", resources: ["atespaces"]},
		{group: "cert-manager.io", resources: ["certificates"]},
		{group: "gateway.networking.k8s.io", resources: ["listenersets", "httproutes"]},
	] {
		C & {instance: {kind: ProjectRoot.kind, group: ProjectRoot.group}}
	}], [for _, C in teamChildren {C}]])

	// teamChildren are the kinds of children that KRO may write for the platform
	// team's own kinds, beside genericChildren, by a name of the entry. The file
	// that adds a kind's CRD to teamCRDs adds an entry here for each API group that
	// its definition makes objects of, such as a StatefulSet's. An entry gives KRO
	// the right to write its resources anywhere in the cluster; kro-child-guard then
	// holds each write to a child of that one kind's instances, in the instance's own
	// namespace.
	teamChildren: [string]: {
		group: string
		resources: [string, ...string]
		instance: {kind: string, group: string}
		names: [...string] | *[]
	}

	// platformCRDs are the CRDs KRO generates for the platform's
	// definitions, beside the providers' (providerCRDs): the Coder workspace's,
	// on a cluster that names coder, the HolosAgent's, on a cluster that names
	// holos-agent, the ProjectRoot's, on a cluster that names console-project-root, and
	// the platform team's own (teamCRDs).
	// kro-crd-guard admits them with providerCRDs.
	platformCRDs: list.Concat([
		[if Coder.enabled {Coder.workspace.crd}, if HolosAgent.enabled {HolosAgent.crd}, if ProjectRoot.enabled {ProjectRoot.crd}],
		[for CRD, _ in teamCRDs {CRD}],
	])

	// teamCRDs are the CRDs KRO generates for the definitions of the platform
	// team's own capabilities, <plural>.<group>, which platformCRDs adds
	// (docs/your-own-capability.md). The file that names a capability's kind
	// adds its CRD here where the cluster takes the component, as
	// components/maintenance-windows.cue does. Without it KRO cannot make the
	// kind, and the definition says that it is refused.
	teamCRDs: [=~"^[a-z][a-z0-9]*([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)+$"]: true

	// bindable are the ClusterRoles a child RoleBinding may bind, which KRO
	// holds bind on by name: admin, which a namespace's owners get, and,
	// on a cluster that names console-project-root, edit, which a
	// ProjectRoot binds its editor group to, where the cluster has it
	// view, which it binds its viewer group to (ProjectViewer), the writes
	// impersonator's action role, which a ProjectRoot binds in its own
	// namespace to that account alone (kro-child-guard), and, where the
	// cluster names holos-broker too, the broker's seeding role
	// (HolosBroker.seed), which a ProjectRoot binds in its own namespace to
	// the broker alone; and, where the cluster runs holos-api, the Holos
	// API's roles, which a ProjectRoot binds in its own namespace to its own
	// groups (ProjectRoot.apiBindings); and, where projects read their
	// telemetry, its two roles, in the same way (TelemetryReader). A RoleBinding to
	// any other role is refused unless KRO already holds every permission
	// the role grants.
	bindable: ["admin", if ProjectRoot.enabled {ProjectRoot.editorRole}, if ProjectRoot.enabled && ProjectViewer.enabled {ProjectViewer.role}, if ProjectRoot.enabled {DelegatedWrites.roles.writesContracts}, if ProjectRoot.enabled && HolosBroker.enabled {HolosBroker.seed.role}, if ProjectRoot.enabled && HolosAPI.enabled for _, B in ProjectRoot.apiBindings {B.clusterRole}, if ProjectRoot.enabled && TelemetryReader.enabled for _, ROLE in TelemetryReader.roles {ROLE.name}]

	// platformNamespaces are the namespaces outside an instance's own that
	// its children may be written in, each with the resources a child may be
	// there: each enabled provider's own namespace (#Platform.namespace),
	// with the resources its guard entry names there (platformResources);
	// and keycloak, where a claim's ReferenceGrant lets its Keycloak objects
	// name the Instance, ReferenceGrants alone. No Role, RoleBinding or
	// Secret: a RoleBinding to admin there would hand the platform's
	// namespace to a claim. holos-api has no compositions, and is not here.
	platformNamespaces: {
		for N, P in ProviderPlatforms if P.namespace != _|_ if guard[N] != _|_ if len(guard[N].platformResources) > 0 {
			(P.namespace): guard[N].platformResources
		}
		(Keycloak.namespace): ["referencegrants"]
		// A ProjectRoot's GroupGrants, <name>.delegated-writes and
		// project-<name>, let the delegated writes' Backend and kubectl's
		// forward the root's owner group.
		if ProjectRoot.enabled {(PlatformAuthenticator.namespace): ["groupgrants"]}

		// A ProjectRoot's AppProject, project-<name> (ProjectRoot.git).
		if ProjectRoot.enabled {(ArgoCD.namespace): ["appprojects"]}

		// A ProjectRoot's atespace, and its part of the static sites' zone,
		// where the cluster has them or had them (ProjectRoot.sites).
		if ProjectRoot.sites.owned {
			(PlatformController.atespaces.namespace): ["atespaces"]
			(IngressGateway.namespace): ["certificates", "listenersets"]
			(HolosAPI.staticSites.by.namespace): ["httproutes"]
		}
	}

	// namespaceLabels are the label prefixes and keys of a Namespace that
	// KRO may not write: the Pod Security level, which the platform sets;
	// Substrate's API access, which admits a namespace's pods to the
	// Control API; and each enabled provider's app namespace label
	// (#Platform.appNamespaces), by which the provider finds its apps, so that no
	// ResourceGraphDefinition can make a namespace any provider's app.
	namespaceLabelPrefixes: ["pod-security.kubernetes.io/"]
	namespaceLabels: list.Concat([
		[for L, _ in Substrate.api.access {L}],
		[for _, P in ProviderPlatforms if P.appNamespaces != _|_ {P.appNamespaces.label}],
	])

	// instance labels are the labels KRO 0.10 puts on every child it writes,
	// beside the applyset label: the kind, the API group and the name of the
	// instance that owns it. A ResourceGraphDefinition cannot set a label
	// under kro.run/ (KRO refuses the definition), and KRO sets these after
	// the template, so a child carries its own instance's.
	instanceKindLabel:  "kro.run/instance-kind"
	instanceGroupLabel: "kro.run/instance-group"
	instanceNameLabel:  "kro.run/instance-name"

	// admission is what the admission policies of who writes KRO's inputs
	// (components/kro) name.
	admission: {
		// users are the identities the policies name: KRO, Argo CD's
		// application controller, which syncs the render, and the
		// controllers of kube-controller-manager that write any object,
		// each as its own ServiceAccount.
		//
		// kube-storage-version-migrator, where a cluster runs one, rewrites
		// every object of a resource unchanged, as its own identity: it is
		// not here, so a migration of a ResourceGraphDefinition, a
		// GraphRevision, an Atespace or a GroupGrant is refused
		// until it is added as a writer of finalizers alone (#FinalizersOnly
		// admits a write that changes nothing). No cluster runs one.
		users: {
			kro:                 username
			argoCD:              ArgoCD.applicationController.user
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

	// guard holds, for each enabled provider whose compositions KRO
	// expands, keyed by the provider's name (#Providers), the write guard
	// of its compositions' children: policy holds each child to exactly
	// what its definition renders, and kindsPolicy refuses a child of any
	// other instance of the kinds only its compositions' children may be.
	// group and kinds are the API group and the kinds of the provider's
	// compositions, and child is CEL true of a write to one of their
	// children (#CompositionChild), which the kro component's child guard
	// leaves to the provider's own (components/kro). The kro component
	// reads an entry for each enabled provider, and the capabilities'
	// (guarded).
	//
	// component is the component that renders policy and kindsPolicy,
	// from this entry, so their names are the entry's. The kro component
	// renders nothing but a sentence that fails the render where an
	// enabled provider has an entry and the cluster does not name its
	// component: the child guard would leave the provider's children to
	// a guard that is not there.
	//
	// holds are the resources of ownedChildren, by API group, that the
	// provider's compositions write children of, exactly: the provider's
	// guard, policy, matches each of them, so kro-child-guard leaves its
	// compositions' children of these to it and refuses one of any other
	// owned resource. Exactly, because each order of a rollout then fails
	// closed: a resource held here was already in the guard's
	// matchConstraints before KRO's children gained it, and one the
	// compositions do not write stays kro-child-guard's.
	//
	// platformResources are the resources the provider's compositions'
	// children may be in its own namespace (platformNamespaces), and crds
	// the CRDs KRO generates for its compositions' definitions
	// (providerCRDs).
	guard: [string]: {
		component:   string
		policy:      string
		kindsPolicy: string
		group:       string
		kinds: [...string]
		platformResources: [...string] | *["configmaps"]
		crds: [...string] | *[]
		holds: {[string]: [...string]} | *{}
		let Kinds = kinds
		let Group = group
		child: (#CompositionChild & {kinds: Kinds, group: Group}).out
	}

	// guarded are the names of the entries of guard this cluster reads: each
	// enabled provider's (ProviderPlatforms), and capabilities, the databases' and
	// the caches' (Capabilities.data), which is no deployment provider.
	guarded: {
		for N, _ in ProviderPlatforms {(N): true}
		if Capabilities.data.enabled {capabilities: true}
	}

	// guards are the entries of guard this cluster reads (guarded), by name. A
	// site's own component reads them too, such as the capabilities' kinds guard, which
	// leaves the children of every other entry's compositions to that
	// entry's own guard (docs/sites.md, A site's own component).
	guards: {for N, _ in guarded if guard[N] != _|_ {(N): guard[N]}}

	// providerCRDs are the CRDs KRO generates for the enabled providers' own
	// compositions, and for the capabilities' databases and caches
	// (Capabilities.data), from their guard entries. kro-crd-guard
	// (components/kro) admits them.
	providerCRDs: list.Concat([for N, _ in guarded if guard[N] != _|_ {guard[N].crds}])
}

// #OwnedChild is CEL that is true of a write of a child of a resource of
// KRO.ownedChildren by an instance of a kind that owns it, by the instance
// labels KRO stamps, which no definition can set. kro-child-guard holds
// those; a provider's kinds guard leaves them to it. False where nothing is
// owned.
#OwnedChild: {
	let Labels = "(request.operation == 'DELETE' ? oldObject : object).metadata.?labels"
	out: [
		if len(KRO.ownedChildren) > 0 {"(" + strings.Join([for C in KRO.ownedChildren {
			"(request.resource.group == '\(C.group)' && request.resource.resource in \(json.Marshal(C.resources)) && \(Labels)[?'\(KRO.instanceKindLabel)'].orValue('') == '\(C.instance.kind)' && \(Labels)[?'\(KRO.instanceGroupLabel)'].orValue('') == '\(C.instance.group)')"
		}], " || ") + ")"
		},
		"false",
	][0]
}

// #CompositionChild is CEL that is true of a write to a child of an instance
// of one of a provider's compositions (KRO.guard): the object, or before
// a delete the object deleted, carries the instance labels of one of kinds in
// group.
#CompositionChild: {
	kinds: [...string]
	group: string
	out: strings.Join([
		"(request.operation == 'DELETE' ? oldObject : object).metadata.?labels[?'\(KRO.instanceKindLabel)'].orValue('') in \(json.Marshal(kinds))",
		"(request.operation == 'DELETE' ? oldObject : object).metadata.?labels[?'\(KRO.instanceGroupLabel)'].orValue('') == '\(group)'",
	], " && ")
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
