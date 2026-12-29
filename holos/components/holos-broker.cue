package holos

// HolosBroker is the platform broker, the platform team's agent on a cluster
// (the Platform_Broker_Agent planning project, sections 2 and 8): a Machine Room
// site of its own, which reads the claims the Holos console writes for the
// cluster, checks them against the platform's claim policy, makes the project's
// root as the person who claimed, and handles release and adoption.
//
// Its objects are the package packages.holos.run/broker, which a site calls
// (docs/packages.md) with the values of Packages.broker (components/packages.cue).
// What is here is what the module's own components read of it, whose names are the
// package's. The cluster's check holds the broker to the components it needs
// (clusters.cue).
//
// Two of its rights are the root's, since they are on roots or in a root's
// namespace: the console-project-root component renders the broker's role on roots
// (DelegatedWrites.roles.brokerOwners), and each root binds the release role
// (seed) in its own namespace (ProjectRoot.names.seedBinding).
//
// The broker never impersonates (Delegated_Writes interview Q7): a write
// as a person goes through the authenticator's Backends of delegated
// writes, with a record the console signs.
HolosBroker: {
	enabled: Takes["holos-broker"]

	// The module has no component of it, so without this a site that takes the broker
	// and adds none would lose it, Application and all, and no render would say so.
	added: "a site adds the component holos-broker"
	if enabled && !Rendered["holos-broker"] {
		added: "\(Cluster.name) names holos-broker, which no site adds: add the package packages.holos.run/broker and name its component in site: components (docs/packages.md)"
	}

	// namespace and name are the ones the authenticator's Backends and the
	// root's policies name the broker by (DelegatedWrites.broker,
	// components/console-project-root.cue).
	namespace: DelegatedWrites.broker.namespace
	name:      DelegatedWrites.broker.name

	// image is the broker's image by digest (pins.holosBroker). The package names
	// the image that runs, so a site's component refuses a pin that differs. The
	// pin says to the module's components what the broker can do
	// (PlatformAuthenticator.formChanges).
	if Cluster.pins.holosBroker != _|_ {
		image: "ghcr.io/holos-run/holos-broker@\(Cluster.pins.holosBroker.digest)"
	}

	// projectObjects and usage are the broker's read of what the projects made
	// with the capabilities, and its count of it (the Capability_Catalog planning
	// project, the-broker-reports-what-a-project-made and
	// the-broker-counts-what-projects-made).
	//
	//   - label is that of a ClusterRole that gives the broker the read, or the
	//     list, of a kind. A component that brings a Capability brings such a role
	//     for its kinds. A kind without one is not reported, and the broker says so
	//     in its conditions ProjectObjectsReported and UsageReported.
	//   - kinds are those of the capabilities of clusters.cue
	//     (HolosAPI.capabilities), which the package makes a role for.
	projectObjects: {
		enabled: HolosBroker.enabled && HolosAPI.enabled
		label:   "console.holos.run/aggregate-to-holos-broker-project-objects"
		kinds: {
			if enabled {
				for _, C in HolosAPI.capabilities if C.lists != _|_ {
					for L in C.lists {(L.group): (L.resource): true}
				}
			}
		}
	}
	usage: {
		enabled: HolosBroker.enabled && HolosAPI.enabled
		label:   "console.holos.run/aggregate-to-holos-broker-usage"
		kinds: {
			if enabled {
				for _, C in HolosAPI.capabilities if C.resources != _|_ {
					// The broker counts no kind of Kubernetes itself: the right to
					// list one would also read the platform's own objects of it. A
					// group of Kubernetes itself has no dot, or ends in .k8s.io.
					for R in C.resources if R.group =~ "[.]" && R.group !~ "(^|[.])k8s[.]io$" {(R.group): (R.resource): true}
				}
			}
		}
	}

	// seed is the ClusterRole of what the broker may do in a root's namespace:
	// list and delete its RoleBindings, at a release. Each root binds it
	// to the broker in its own namespace (ProjectRoot.names.seedBinding),
	// and KRO holds bind on it by name (KRO.bindable). Its name is from
	// when the broker also seeded an agent in each project, which it no
	// longer does. The broker and its package know the role by that name.
	seed: role: "holos-broker-seed"

	// adoptLabel marks a namespace made by hand that a root may take over
	// (Platform_Broker_Agent, adopting-a-namespace-made-by-hand): kro-child-guard
	// lets KRO take it over by that label (components/kro). The package has the
	// policies that let the broker alone set it, and never on a namespace the
	// platform keeps.
	adoptLabel: "console.holos.run/adopt"

	// ignoreDifferences are those of the broker's Application, as argoCD of the
	// package's #Component has them: the data of the Secret holos-broker-provisioning,
	// which a Cluster Admin applies the enrollment token to by hand, so that a sync
	// neither shows nor empties it (Platform_Broker_Agent interview Q19); and what the
	// broker's emergency update owns of its StatefulSet, the image, unless the cluster
	// opts out (Cluster.broker.emergencyUpdate; interview Q2, Q10, Q15 and Q16).
	ignoreDifferences: [
		{
			group:     ""
			kind:      "Secret"
			name:      "holos-broker-provisioning"
			namespace: HolosBroker.namespace
			jsonPointers: ["/data", "/stringData"]
		},
		if Cluster.broker.emergencyUpdate {
			group:     "apps"
			kind:      "StatefulSet"
			name:      HolosBroker.name
			namespace: HolosBroker.namespace
			managedFieldsManagers: ["holos-broker-emergency-update"]
		},
	]
}
