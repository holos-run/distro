package holos

// HolosAgent names the kind a product engineer installs the Machine Room
// agent with (the Machine_Room_Agent planning project): one HolosAgent in a
// claim's namespace, which KRO expands into the agent's ServiceAccount, its
// RoleBinding to admin, a single-replica StatefulSet whose claim template
// gives it a volume, an empty status ConfigMap the agent writes, and a
// NetworkPolicy for its pod. The ResourceGraphDefinition that generates the
// kind is the holos-agent component's (components/holos-agent), vendored
// from the release of holos-run/agent each cluster pins (pins.holosAgent),
// on every cluster that runs KRO (clusters.cue). This names the kind and its
// children so that KRO may write them there:
//
//   - kro-crd-guard admits the kind's CRD (KRO.platformCRDs);
//   - KRO holds its own access to the kind, and a claim's owners create,
//     read, change and delete one in their own namespace through admin
//     (components/kro);
//   - a claim's own manifests may hold one (#ProjectKinds, manifests.cue);
//   - kro-child-guard admits its ServiceAccount, StatefulSet and
//     NetworkPolicy by their fixed name, for a HolosAgent alone
//     (KRO.ownedChildren), and holds a HolosAgent's children to exactly
//     those, its RoleBinding of the same name, which binds admin
//     (KRO.bindable) to the agent's ServiceAccount in the instance's
//     namespace and to no other subject, and its status ConfigMap
//     (components/kro).
//
// The volume is not KRO's write: the StatefulSet controller makes the
// PersistentVolumeClaim from the claim template, and deletes it with the
// StatefulSet through persistentVolumeClaimRetentionPolicy, each as its own
// identity, which kro-child-guard does not match.
//
// It is namespaced, as every new kind of the platform's is: an agent is a
// team's object, in the claim's namespace, and goes away with it. One per
// namespace: the children have fixed names, so a second instance's children
// would be the first's, which kro-child-guard refuses as an adoption.
HolosAgent: {
	enabled: Takes["holos-agent"]

	group:      "console.holos.run"
	version:    "v1alpha1"
	kind:       "HolosAgent"
	plural:     "holosagents"
	definition: "holos-agent"
	crd:        "\(plural).\(group)"
	apiVersion: "\(group)/\(version)"

	// names are the fixed names of the children: name the agent's
	// ServiceAccount, StatefulSet, NetworkPolicy and RoleBinding, and
	// status its status ConfigMap.
	names: {
		agent:  "holos-agent"
		status: "holos-agent-status"
	}

	// adminRole is the ClusterRole that aggregates into admin and lets a
	// claim's owners write a HolosAgent in their namespace.
	adminRole: "\(definition)-admin"
}

// A HolosAgent is a contract kind (Contracts, components/console-project-root.cue):
// a project's owners install the agent in their namespace.
if HolosAgent.enabled {
	Contracts: (HolosAgent.kind): {
		group:     HolosAgent.group
		resource:  HolosAgent.plural
		adminRole: HolosAgent.adminRole
		// A HolosAgent sets how one agent of a fixed name runs, in its own
		// namespace, with the namespace's own admin.
		git: true
	}
}
