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
// is the platform's, not a provider's: a cluster takes it with or without
// machines-api, and its write guard keeps every enabled provider's own
// namespace and app namespace label (ProviderPlatforms,
// components/providers.cue), and holds each provider's compositions to what
// their definitions render (app.guard).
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
	//   - there, on a cluster with static sites, the Atespace, Certificate,
	//     ListenerSet and HTTPRoute of a ProjectRoot (ProjectRoot.sites).
	//
	// kro-child-guard matches them whatever instance labels the object
	// carries, an App's included, and refuses one whose instance is of any
	// other kind, or whose name is not one of names, so that no other
	// definition, the App's among them, writes a pod. A resource two
	// entries own is admitted for the instances of either.
	//
	// One exception: a provider's compositions may write children of an
	// owned resource of their own, under their own guard, which holds each
	// to exactly what its definition renders. The provider's guard entry
	// names those resources (app.guard, holds), and kro-child-guard leaves
	// its compositions' children of them, and of them alone, to it. The
	// App's compositions write ServiceAccounts on every cluster that takes
	// them, and StatefulSets where the Valkey data service runs; holos-api's
	// data service graphs write both. No composition writes a NetworkPolicy,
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
	}], [if ProjectRoot.sites.enabled for C in [
		{group: "substrate.holos.run", resources: ["atespaces"]},
		{group: "cert-manager.io", resources: ["certificates"]},
		{group: "gateway.networking.k8s.io", resources: ["listenersets", "httproutes"]},
	] {
		C & {instance: {kind: ProjectRoot.kind, group: ProjectRoot.group}}
	}]])

	// platformCRDs are the CRDs KRO generates for the platform's
	// definitions beside the App's (app.crds): the Coder workspace's, on a
	// cluster that names coder, the HolosAgent's, on a cluster that runs
	// KRO, and the ProjectRoot's, on a cluster that names console-project-root.
	// kro-crd-guard admits them with app.crds.
	platformCRDs: [if Coder.enabled {Coder.workspace.crd}, if HolosAgent.enabled {HolosAgent.crd}, if ProjectRoot.enabled {ProjectRoot.crd}]

	// bindable are the ClusterRoles a child RoleBinding may bind, which KRO
	// holds bind on by name: admin, which a namespace's owners get, and,
	// on a cluster that names console-project-root, edit, which a
	// ProjectRoot binds its editor group to, the writes
	// impersonator's action role, which a ProjectRoot binds in its own
	// namespace to that account alone (kro-child-guard), and, where the
	// cluster names holos-broker too, the broker's seeding role
	// (HolosBroker.seed), which a ProjectRoot binds in its own namespace to
	// the broker alone; and, where the cluster runs holos-api, the Holos
	// API's roles, which a ProjectRoot binds in its own namespace to its own
	// groups (ProjectRoot.apiBindings). A RoleBinding to
	// any other role is refused unless KRO already holds every permission
	// the role grants.
	bindable: ["admin", if ProjectRoot.enabled {ProjectRoot.editorRole}, if ProjectRoot.enabled {DelegatedWrites.roles.writesContracts}, if ProjectRoot.enabled && HolosBroker.enabled {HolosBroker.seed.role}, if ProjectRoot.enabled && HolosAPI.enabled for _, B in ProjectRoot.apiBindings {B.clusterRole}]

	// platformNamespaces are the namespaces outside an instance's own that
	// its children may be written in, each with the resources a child may be
	// there: each enabled provider's own namespace (#Platform.namespace), such
	// as machines-api, where the Machines service reads what a claim grants
	// it, ConfigMaps alone for now; and keycloak, where a claim's
	// ReferenceGrant lets its Keycloak objects name the Instance,
	// ReferenceGrants alone. No Role, RoleBinding or Secret: a RoleBinding to
	// admin there would hand the platform's namespace to a claim. A cluster
	// with no provider has keycloak alone. Only a provider whose
	// compositions KRO expands (app.guard), so no provider's compositions
	// reach another's namespace, and only with the resources its entry
	// names (platformResources): holos-api, whose data service graphs write
	// only in a project's namespace, names none, and is not here.
	platformNamespaces: {
		for N, P in ProviderPlatforms if P.namespace != _|_ if app.guard[N] != _|_ if len(app.guard[N].platformResources) > 0 {
			(P.namespace): app.guard[N].platformResources
		}
		(Keycloak.namespace): ["referencegrants"]
		// A ProjectRoot's GroupGrants, <name>.delegated-writes and
		// project-<name>, let the delegated writes' Backend and kubectl's
		// forward the root's owner group.
		if ProjectRoot.enabled {(PlatformAuthenticator.namespace): ["groupgrants"]}

		// A ProjectRoot's AppProject, project-<name> (ProjectRoot.git).
		if ProjectRoot.enabled {(ArgoCD.namespace): ["appprojects"]}

		// A ProjectRoot's atespace, and its part of the static sites' zone,
		// where the cluster has them (ProjectRoot.sites).
		if ProjectRoot.sites.enabled {
			(PlatformController.atespaces.namespace): ["atespaces"]
			(IngressGateway.namespace): ["certificates", "listenersets"]
			(HolosAPI.namespace): ["httproutes"]
		}
	}

	// namespaceLabels are the label prefixes and keys of a Namespace that
	// KRO may not write: the Pod Security level, which the platform sets;
	// Substrate's API access, which admits a namespace's pods to the
	// Control API; and each enabled provider's app namespace label
	// (#Platform.appNamespaces), by which the provider finds its apps, such
	// as machines-api's (MachinesAPI.claimObjects.appLabel), so that no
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
	// guard that holds them to exactly what each definition renders
	// (guard.machinesAPI), and the child guard leaves them to it, but for
	// the kinds of ownedChildren the entry does not hold, which stay the
	// child guard's (holds). Everything else KRO writes stays under the
	// child guard.
	app: {
		enabled:    Takes["app-definition"]
		kind:       "App"
		plural:     "apps"
		group:      MachinesAPI.group
		version:    "v1alpha1"
		definition: "app"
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
		// machines-api's is the App, the other roots and the two
		// compositions they nest, on a cluster that names app-definition,
		// which renders its policies.
		//
		// holds are the resources of ownedChildren, by API group, that the
		// provider's compositions write children of, exactly: the provider's
		// guard, policy, matches each of them, so kro-child-guard leaves its
		// compositions' children of these to it and refuses one of any other
		// owned resource. Exactly, because each order of a rollout then fails
		// closed: a resource held here was already in the guard's
		// matchConstraints before KRO's children gained it, and one the
		// compositions do not write stays kro-child-guard's. The
		// app-definition component fails the render where machines-api's
		// entry differs from what its definitions write.
		//
		// platformResources are the resources the provider's compositions'
		// children may be in its own namespace (platformNamespaces), and crds
		// the CRDs KRO generates for its compositions' definitions beside
		// App's (generatedCRDs).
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
		if enabled {
			guard: machinesAPI: {
				component:   "app-definition"
				policy:      "\(release)-app-guard"
				kindsPolicy: "\(release)-app-kinds-guard"
				group:       KRO.app.group
				kinds:       KRO.app.kinds
				// The claim's ServiceAccounts, the Valkey data service's
				// StatefulSet (DataServiceDefinitions,
				// components/project/data_services.cue), and, where a
				// ProjectRoot owns them too, the Claim's GroupMemberships.
				holds: {
					"": ["serviceaccounts"]
					if DataServices.kinds.valkey != _|_ {apps: ["statefulsets"]}
					if ProjectRoot.enabled {"keycloak.holos.run": ["groupmemberships"]}

					// And the atespace, the wildcards, the listeners and the
					// routes of the App's, where a ProjectRoot owns those
					// kinds too (ProjectRoot.sites).
					if ProjectRoot.sites.enabled {
						"substrate.holos.run": ["atespaces"]
						"cert-manager.io": ["certificates"]
						"gateway.networking.k8s.io": ["httproutes", "listenersets"]
					}
				}
			}
		}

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
			// OnyxStandaloneV2 of one name never write into each other's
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
		// components/app-kinds.cue): onyx-standalone-v2, where a cluster can
		// run it (OnyxStandalone, components/onyx-standalone.cue), and the
		// persistence layer's kinds (PersistenceLayer). Each
		// takes its names from App's space: app-record holds every root to
		// the same name rules, and machines-api makes one record a name.
		others: [...{kind: string, plural: string, definition: string}]
		others: list.Concat([[if PersistenceLayer.enabled for K in [PersistenceLayer.layerApp, PersistenceLayer.preview, PersistenceLayer.live] {
			kind:       K.kind
			plural:     K.plural
			definition: K.definition
		}], [if OnyxStandalone.enabled {
			kind:       OnyxStandalone.kind
			plural:     OnyxStandalone.plural
			definition: OnyxStandalone.definition
		}], [if PersistenceLayer.enabled {
			kind:       PersistenceLayer.layer.kind
			plural:     PersistenceLayer.layer.plural
			definition: PersistenceLayer.layer.definition
		}]])
		// services are the record kinds of the managed data services
		// (DataServices, components/data-services.cue): top-level records
		// the Machines service writes, as a root is, which nest no Claim and
		// no MachinesAPI. A service's definition makes the Namespace of the
		// record's name itself, and kro-app-guard admits a service's
		// children only in the Namespace a record of the same kind and name
		// made (#ServiceMade). A service takes its names from App's space
		// too: app-record holds every record to the same name rules, and
		// machines-api makes one record, app or service, a name.
		services: [...{kind: string, plural: string, definition: string}]
		services: [if DataServices.enabled for K in DataServices.kinds {
			kind:       K.record.kind
			plural:     K.record.plural
			definition: K.definition
		}]
		serviceKinds: [for S in services {S.kind}]
		// kinds are every composition's kind, and nested the ones KRO writes
		// as a root's children.
		nested: [claim.kind, machinesAPI.kind]
		kinds: list.Concat([roots, nested, serviceKinds])
		// rootPlurals are the resources of the roots, and recordPlurals
		// those of every record the Machines service writes: the roots' and
		// the services'.
		rootPlurals: [plural, for R in others {R.plural}]
		recordPlurals: list.Concat([rootPlurals, [for S in services {S.plural}]])
		// crds are the CRDs KRO generates for the definitions: App's and the
		// two it nests, then the other roots' and the services'. app-writers
		// holds every one of them: the records', to the Machines service,
		// and any other to KRO's writes of a root's child of its own name,
		// so a kind added here is never one anyone else may write.
		crds: [for P in list.Concat([[plural, claim.plural, machinesAPI.plural], [for R in others {R.plural}], [for S in services {S.plural}]]) {"\(P).\(group)"}]
	}

	// guarded are the names of the entries of app.guard this cluster reads: each
	// enabled provider's (ProviderPlatforms), and capabilities, the databases' and
	// the caches' (Capabilities.data), which is no deployment provider.
	guarded: {
		for N, _ in ProviderPlatforms {(N): true}
		if Capabilities.data.enabled {capabilities: true}
	}

	// guards are the entries of app.guard this cluster reads (guarded), by name. A site's own
	// component reads them too, such as holos-api's kinds guard, which
	// leaves the children of every other entry's compositions to that
	// entry's own guard (docs/sites.md, A site's own component).
	guards: {for N, _ in guarded if app.guard[N] != _|_ {(N): app.guard[N]}}

	// generatedCRDs are the CRDs KRO may generate on a cluster that takes
	// the app-definition component (kro-crd-guard, components/kro): App's
	// and its compositions' (app.crds), and those of each enabled provider's
	// own compositions beside them, such as holos-api's data service graphs
	// (HolosAPI.dataServices), from its guard entry.
	generatedCRDs: list.Concat([app.crds, providerCRDs])

	// providerCRDs are those of the enabled providers' own compositions
	// alone, which kro-crd-guard admits on every cluster.
	providerCRDs: list.Concat([for N, _ in guarded if app.guard[N] != _|_ {app.guard[N].crds}])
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
// of one of a provider's compositions (KRO.app.guard): the object, or before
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

// #ServiceMade is CEL that is true of a write in a namespace that the
// writer itself made, a record of a managed data service (KRO.app.services),
// which makes the Namespace of its own name: the Namespace carries KRO's
// applyset label and the instance labels of the writer's own kind and name,
// which KRO stamps after the template and no definition can set, and the
// writer is a cluster-scoped instance of the compositions' group. kind is
// CEL of the writer's kind, labels of its labels, as for #ClaimMade.
#ServiceMade: {
	kind:   string
	labels: string
	let NS = "namespaceObject.metadata.?labels"
	out: "(" + strings.Join([
		"\(NS)[?'\(KRO.applysetLabel)'].orValue('') != ''",
		"\(NS)[?'\(KRO.instanceKindLabel)'].orValue('') == \(kind)",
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
