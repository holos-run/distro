package holos

// ConsoleAgent names the Holos Console agent's kind (the Holos_Console_Agent
// planning project, interview Q12): ConsoleAgent, namespaced, in
// console.holos.run, whose ResourceGraphDefinition a release of
// holos-run/console-agent attaches as console-agent-rgd.yaml, and the
// console-agent component installs, vendored for the release the cluster
// pins (pins.consoleAgent). KRO generates the kind's CRD and expands each
// instance into the objects of the same release's console-agent.yaml, in the
// instance's namespace: the agent's ServiceAccount, Role and RoleBinding,
// its empty key Secret and its Deployment, with the image pinned by digest
// in the definition. An instance has no spec.
//
// So a product engineer installs the agent through their project's GitOps
// by adding one ConsoleAgent to the claim's own manifests (#ProjectKinds,
// manifests.cue), as any other object, and the claim needs no field and may
// hold no Secret, Role or RoleBinding: KRO writes those, under the write
// guard the component renders, which holds each to exactly what the
// definition renders (guard). The platform installs the kind once, as a
// cluster service; the product engineer installs the agent.
ConsoleAgent: {
	// enabled is whether the cluster takes the console-agent component.
	enabled: Takes["console-agent"]

	// release is the pinned release of holos-run/console-agent, without
	// its v, whose definition is vendored in
	// components/console-agent/vendor/<release>/.
	if enabled {
		release: Cluster.pins.consoleAgent.version
	}

	group:      "console.holos.run" & #ProjectKinds.ConsoleAgent.group
	version:    "v1alpha1"
	apiVersion: "\(group)/\(version)"
	kind:       "ConsoleAgent"
	plural:     "consoleagents"
	definition: "console-agent"
	crd:        "\(plural).\(group)"

	// name is the name of every child, but the key Secret's, keySecret. The
	// names are fixed, so a namespace holds one agent, and the guard holds
	// each child to its kind and name.
	name:      "holos-console-agent"
	keySecret: "holos-console-agent-key"

	// children are the objects an instance expands into, by the
	// definition's resource id: each one's API group, resource, kind and
	// name. The component fails its render when the vendored definition
	// renders any other (components/console-agent), so a release that adds
	// a child needs the guard read again before the pin moves.
	let Name = name
	let Key = keySecret
	children: {
		serviceAccount: {group: "", resource: "serviceaccounts", kind: "ServiceAccount", name: Name}
		role: {group: "rbac.authorization.k8s.io", resource: "roles", kind: "Role", name: Name}
		roleBinding: {group: "rbac.authorization.k8s.io", resource: "rolebindings", kind: "RoleBinding", name: Name}
		keySecret: {group: "", resource: "secrets", kind: "Secret", name: Key}
		deployment: {group: "apps", resource: "deployments", kind: "Deployment", name: Name}
	}

	// guard and kindsGuard are the names of the write guard of the
	// children (KRO.app.guard.consoleAgent).
	guard:      "\(KRO.release)-console-agent-guard"
	kindsGuard: "\(KRO.release)-console-agent-kinds-guard"
}

// The ConsoleAgent kind's entry in KRO's guard, where the cluster takes the
// component, which renders the guard of its children, so KRO's child guard
// leaves them to it (components/kro). Its children are in the instance's
// own namespace, a claim's, and in no platform namespace.
if ConsoleAgent.enabled {
	KRO: app: guard: consoleAgent: {
		platform:    true
		component:   "console-agent"
		policy:      ConsoleAgent.guard
		kindsPolicy: ConsoleAgent.kindsGuard
		group:       ConsoleAgent.group
		kinds: [ConsoleAgent.kind]
		platformResources: []
		crds: [ConsoleAgent.crd]
	}
}
