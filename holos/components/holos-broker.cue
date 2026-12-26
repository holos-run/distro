package holos

import (
	"list"
	"strconv"
	"strings"
)

// HolosBroker is the platform broker, the platform team's agent on a cluster
// (the Platform_Broker_Agent planning project, sections 2 and 8): the second
// binary of holos-run/agent, holos-broker, a Machine Room site of its own,
// which reads the claims the Holos console writes for the cluster, checks
// them against the platform's claim policy, makes the project's root as the
// person who claimed, and handles release and
// adoption. The platform team installs it from the distro through GitOps,
// as everything else (Platform_Broker interview Q2), on a cluster that names
// holos-broker; the cluster's check holds it to the components it needs
// (clusters.cue).
//
// The holos-broker component (components/holos-broker) renders its
// namespace, ServiceAccount, StatefulSet, status ConfigMap, the empty
// Secret its enrollment token is applied to by hand (interview Q19), its
// egress policy, the ClaimPolicy kind and the cluster's claim policy, and
// its rights. Two of its rights are the root's, since they are on roots or
// in a root's namespace: the console-project-root component renders the
// broker's role on roots (DelegatedWrites.roles.brokerOwners), and each
// root binds the seeding role (seed) in its own namespace
// (ProjectRoot.names.seedBinding).
//
// The broker never impersonates (Delegated_Writes interview Q7): a write
// as a person goes through the authenticator's Backends of delegated
// writes, with a record the console signs. What it holds itself is the
// rights of section 8, and no more, which rendertest's
// TestHolosBrokerRBAC holds to a golden list:
//
//   - its ClaimPolicy, read;
//   - on project roots, read, patch of the owners, the editors, the viewers
//     and the release fields
//     (project-root-writers holds the fields), and delete; and create,
//     where the cluster has no constrained impersonation alone
//     (ProjectRoot.fallback);
//   - on Namespaces, patch, which namespaceLabel holds to the one label key
//     adoptLabel, and refuses on the namespaces the platform keeps, and to
//     the annotations of what the owners of a project claimed in Git
//     enabled and approved (ProjectRoot.enabledCapabilities,
//     approvedHosts, approvedPaths and approvedAccess), of what is stopped in it (Stops) and of the shares of
//     its model budget (ModelShares), on that project's namespace;
//   - on the ResourceQuotas of the platform's name, which each project has,
//     read (limits);
//   - the one Secret holos-agent-provisioning in each root's namespace,
//     written by server-side apply, through seed, which each root binds
//     there; no Secret right on the whole cluster. Brokers before 0.19.0
//     seeded a project agent with it, and later ones do not use it;
//   - in its own namespace, its provisioning Secret, read and deleted once
//     it enrolled, its status ConfigMap and the ConfigMap of its
//     placements (placements), read and patched; and the
//     Namespace kube-system, read, whose UID names the cluster to the
//     console.
//
//   - in a released root's namespace, the list of the RoleBindings, and the
//     delete of the people's, also the ones made by hand, and of the seeded
//     agent (release);
//   - unless the platform opts out, the image of its own StatefulSet, for
//     the emergency update (emergencyUpdate).
//
//   - where the cluster runs the Holos API, its Capability objects, read,
//     in the Holos API's namespace and in no other (capabilities); and the
//     kinds that those capabilities list, read in every namespace, to report
//     what a project made (projectObjects); and the kinds that they offer,
//     listed in every namespace, to count them (usage).
//
//   - on a cluster with static sites, in the ingress Gateway's namespace, the
//     delete of Secrets, which a policy holds to the ones of console projects'
//     certificates (sites).
//
// A change of its rights is one here and one of the golden list.
HolosBroker: {
	enabled: Takes["holos-broker"]

	// namespace, name and labels are the ones the authenticator's Backends
	// and the root's policies name the broker by (DelegatedWrites.broker,
	// components/console-project-root.cue): its namespace, its
	// ServiceAccount, and the labels of its pods, which the Backends'
	// NetworkPolicies admit alone.
	namespace: DelegatedWrites.broker.namespace
	name:      DelegatedWrites.broker.name
	username:  DelegatedWrites.broker.username
	labels: DelegatedWrites.broker.labels & {"app.kubernetes.io/part-of": "holos"}

	// version is the holos-run/agent release, and image the broker's image
	// that release built, by digest (pins.holosBroker).
	version: Cluster.pins.holosBroker.version
	image:   "ghcr.io/holos-run/holos-broker@\(Cluster.pins.holosBroker.digest)"

	// secret is the Secret the broker enrolls from, which a Cluster Admin
	// applies with the one kubectl command the console's Cluster page
	// shows, and which the broker deletes once it enrolled; status is the
	// ConfigMap it writes its conditions to. Both names are the binary's.
	secret: "holos-broker-provisioning"
	status: "holos-broker-status"
	// placements is the ConfigMap the broker keeps what it holds of each
	// placement in: the counter and purpose of the last claim or release it
	// acted on, the person who claimed and any refusal, which the contract
	// asks it to keep in its own state, not on the root alone. A name of the
	// binary's too.
	placements: "holos-broker-placements"

	// configDir is Machine Room's configuration directory, and dataDir its
	// data directory, which Machine Room fixes: both on the one volume, which
	// holds the site's identity.
	configDir: "/var/lib/holos-broker"
	dataDir:   "/var/lib/choria/machine-room"

	// ca is where the pod reads the cluster's private root, which signs the
	// certificates of the authenticator's Backends, beside the system's
	// roots.
	ca: "/etc/holos-broker/ca"

	// site are the cluster's values the broker reads from its environment:
	// the identifier the console issued for the cluster and the console's
	// URL, the issuer of the records it presents and the host it calls, as
	// the authenticator's Backends take them (Cluster.delegatedWrites); the
	// base URLs of the two Backends of delegated writes, which the broker
	// presents a person's records at; whether the cluster's API server has
	// constrained impersonation, without which the broker creates a root as
	// itself, for the person it records on it (ProjectRoot.fallback); where
	// the cluster trusts another key than Holos's release key to sign an
	// emergency update, that key (Cluster.broker.releaseKey); and, where the
	// platform has a rule of its own of what the broker sends to the console,
	// that rule (Cluster.broker.publishRule); and, where the cluster runs the
	// Holos API, the namespace and the connector of it (capabilities), and the
	// two addresses at which it makes a form's change (forms). The broker
	// acts on claims and owner changes from 0.7.0, where the first four are
	// set. That the platform opts out of the emergency update is no value the
	// broker reads: it then holds no right to take one (emergencyUpdate).
	site: {
		HOLOS_BROKER_CLUSTER:                   Cluster.delegatedWrites.audience
		HOLOS_BROKER_CONSOLE_ISSUER:            Cluster.delegatedWrites.issuer
		HOLOS_BROKER_WRITES_BACKEND:            PlatformAuthenticator.delegatedWrites.writes.url
		HOLOS_BROKER_FIRST_WRITE_BACKEND:       PlatformAuthenticator.delegatedWrites.firstWrite.url
		HOLOS_BROKER_CONSTRAINED_IMPERSONATION: "\(Cluster.constrainedImpersonation)"
		if Cluster.broker.releaseKey != _|_ {
			HOLOS_BROKER_RELEASE_KEY: Cluster.broker.releaseKey
		}
		if Cluster.broker.publishRule != _|_ {
			HOLOS_BROKER_PUBLISH_RULE: Cluster.broker.publishRule
		}
		if gitProjects.enabled {
			HOLOS_BROKER_GIT_PROJECTS_FILE: gitProjects.file
		}
		if hostLists.enabled {
			HOLOS_BROKER_HOST_LISTS_FILE: hostLists.file
		}
		if pathLists.enabled {
			HOLOS_BROKER_PATH_LISTS_FILE: pathLists.file
		}
		if accessApprovals.enabled {
			HOLOS_BROKER_ACCESS_APPROVALS: "true"
		}
		if limits.enabled {
			HOLOS_BROKER_LIMITS_FILE: limits.file
		}
		if Stops.enabled {
			HOLOS_BROKER_STOPS_FILE: Stops.list.file
			HOLOS_BROKER_STOP_KINDS: strings.Join(list.SortStrings([for K, _ in Stops.kinds {K}]), ",")
		}
		ModelShares.env
		if modelBudgets.enabled {
			HOLOS_BROKER_MODEL_BUDGETS_FILE: modelBudgets.file
		}
		if deletes.enabled {
			HOLOS_BROKER_DELETES_FILE:     deletes.file
			HOLOS_BROKER_ARGOCD_NAMESPACE: ArgoCD.namespace
		}
		if sites.enabled {
			HOLOS_BROKER_SITES_NAMESPACE: sites.namespace
		}
		if capabilities.enabled {
			HOLOS_BROKER_HOLOS_API_NAMESPACE:       capabilities.namespace
			HOLOS_BROKER_CONNECTOR_URL:             capabilities.connector.url
			HOLOS_BROKER_CONNECTOR_CLOUD_REACHABLE: "\(capabilities.connector.cloudReachable)"
		}
		if forms.enabled {
			HOLOS_BROKER_FORMS_BACKEND: forms.backend
			HOLOS_BROKER_HOLOS_API_URL: forms.holosAPI
		}
	}

	// capabilities is what the cluster offers its projects, the Capability
	// objects of the Holos API, which the platform team commits
	// (providers.holosAPI.capabilities, clusters.cue) and the broker, from
	// 0.20.0, reports to the console (the Capability_Catalog planning
	// project, section 7). It reads them in the Holos API's namespace alone,
	// through the Role name there, which renders only where the cluster runs
	// the Holos API: on any other, the broker finds no such kind and reports
	// a cluster with no catalog.
	capabilities: {
		let V = strings.Split(version, ".")
		enabled:   HolosAPI.enabled && (strconv.Atoi(V[0]) > 0 || strconv.Atoi(V[1]) >= 20)
		name:      "holos-broker-capabilities"
		namespace: HolosAPI.namespace
		group:     "api.holos.run"
		resource:  "capabilities"
		// connector is the cluster's own connector (Cluster.broker.connector).
		connector: {
			url: [if Cluster.broker.connector.url != _|_ {Cluster.broker.connector.url}, "\(HolosAPI.url)/mcp"][0]
			cloudReachable: Cluster.broker.connector.cloudReachable
		}
	}

	// projectObjects is the broker's read of what the projects made with the
	// capabilities (the Capability_Catalog planning project,
	// the-broker-reports-what-a-project-made). A Capability can list a kind
	// (#Capability.lists, clusters.cue), and the broker, from 0.25.0, reports
	// each project's objects of it: the names, and the values of the fields
	// that the list and the forms name. It reads the kinds in full, and its
	// rule and its own tests hold what leaves the cluster to those fields.
	//
	//   - aggregate is the ClusterRole that is bound to the broker. It has no
	//     rule of its own: it is every ClusterRole with label. A package that
	//     brings a Capability with a list brings such a role for the kinds. A
	//     kind without one is not reported, and the broker says so in its
	//     condition ProjectObjectsReported.
	//   - role is the one of the kinds that the capabilities of clusters.cue
	//     list (HolosAPI.capabilities), kinds, so a list there needs no more
	//     than itself.
	//
	// rendertest's TestHolosBrokerObjectRoles holds every role with the label
	// to the read of a kind that a Capability can name, which no kind of
	// Kubernetes is, and to no Secret.
	projectObjects: {
		let V = strings.Split(version, ".")
		enabled:   capabilities.enabled && (strconv.Atoi(V[0]) > 0 || strconv.Atoi(V[1]) >= 25)
		aggregate: "holos-broker-project-objects"
		role:      "holos-broker-project-objects-capabilities"
		label:     "console.holos.run/aggregate-to-holos-broker-project-objects"
		kinds: {
			if enabled {
				for _, C in HolosAPI.capabilities if C.lists != _|_ {
					for L in C.lists {(L.group): (L.resource): true}
				}
			}
		}
	}

	// usage is the broker's count of what the projects made with the
	// capabilities (the Capability_Catalog planning project,
	// the-broker-counts-what-projects-made). From 0.27.0 it reports, for each
	// day, how many objects each project had of each kind that a Capability
	// offers (#Capability.resources, clusters.cue): the numbers, and no name and
	// no field of an object. It asks the API server for the metadata alone, but
	// Kubernetes has no right for that: the right to list reaches whole objects.
	//
	// aggregate, role, label and kinds are as projectObjects' are, with one
	// difference: the only verb is list. A kind without a role is reported as not
	// counted, never as zero, and the broker says so in its condition
	// UsageReported. TestHolosBrokerObjectRoles holds these roles too.
	usage: {
		let V = strings.Split(version, ".")
		enabled:   capabilities.enabled && (strconv.Atoi(V[0]) > 0 || strconv.Atoi(V[1]) >= 27)
		aggregate: "holos-broker-usage"
		role:      "holos-broker-usage-capabilities"
		label:     "console.holos.run/aggregate-to-holos-broker-usage"
		kinds: {
			if enabled {
				for _, C in HolosAPI.capabilities if C.resources != _|_ {
					// The broker counts no kind of Kubernetes itself: the right to
					// list one would also read the platform's own objects of it. Of Istio's
					// policies it leaves the platform's out, from 0.35.0.
					for R in C.resources if R.group != "batch" {(R.group): (R.resource): true}
				}
			}
		}
	}

	// forms is how the broker, from 0.26.0, makes a change that a person filled
	// in in a form of the console, as that person
	// (PlatformAuthenticator.formChanges, which says where it is on): at
	// backend, with the console's record, or for a StaticSite at the Holos API,
	// holosAPI, whose host is host. It needs no right on the cluster for it:
	// what a form can change is what the person can.
	forms: {
		enabled:  PlatformAuthenticator.formChanges.enabled
		backend:  PlatformAuthenticator.formChanges.writes.url
		holosAPI: HolosAPI.url
		host:     strings.TrimPrefix(HolosAPI.url, "https://")
	}

	// gitProjects are the projects claimed in git on the cluster
	// (clusterProjects, collections.cue), which the broker, from 0.22.0,
	// reports to the console with their members, so that the console shows
	// them and knows their owners (the Capability_Catalog planning project,
	// show-projects-claimed-in-git-with-their-owners). The render writes them to
	// the ConfigMap name, which the broker's pod mounts, so the broker reads
	// what git says and needs no right on the cluster for it. A platform that
	// withholds them (Cluster.broker.reportGitProjects) renders that word and
	// none of them. A claim made as an App object is not in git's collection,
	// so not here.
	gitProjects: {
		let V = strings.Split(version, ".")
		enabled: strconv.Atoi(V[0]) > 0 || strconv.Atoi(V[1]) >= 22
		name:    "holos-broker-git-projects"
		key:     "projects.json"
		dir:     "/etc/holos-broker/git-projects"
		file:    "\(dir)/\(key)"
		report: {
			if !Cluster.broker.reportGitProjects {withheld: true}
			if Cluster.broker.reportGitProjects {
				let P = clusterProjects[Cluster.name]
				projects: [for NAME in list.SortStrings([for NAME, _ in P {NAME}]) {
					id: NAME
					if P[NAME].displayName != _|_ {displayName: P[NAME].displayName}
					if P[NAME].description != _|_ {description: P[NAME].description}
					owners: list.SortStrings([for EMAIL, _ in P[NAME].owners {EMAIL}])
					editors: list.SortStrings([for EMAIL, _ in P[NAME].editors {EMAIL}])
					viewers: list.SortStrings([for EMAIL, _ in P[NAME].viewers {EMAIL}])
				}]
			}
		}
	}

	// hostLists are the hosts outside the cluster that no owner of a project can
	// approve (OutsideHosts.owners), which the broker, from 0.29.0, reads before
	// it takes an owner's approval of a host (the Tools_And_Outside_Services
	// planning project, the-cluster-holds-an-owners-approval). They are the
	// patterns of the policy outside-hosts itself, so the two agree on each host.
	// The render writes them to the ConfigMap name, which the broker's pod mounts
	// as it does gitProjects.
	hostLists: {
		let V = strings.Split(version, ".")
		enabled: strconv.Atoi(V[0]) > 0 || strconv.Atoi(V[1]) >= 29
		name:    "holos-broker-host-lists"
		key:     "hosts.json"
		dir:     "/etc/holos-broker/host-lists"
		file:    "\(dir)/\(key)"
		lists:   OutsideHosts.owners
	}

	// pathLists are the paths of the apps that no owner of a project can open to
	// programs, and the issuers whose tokens a path may take
	// (Capabilities.programPaths), which the broker, from 0.34.0, reads before it
	// takes an owner's approval of a path (the Temporal_And_Events planning project,
	// an-owner-opens-an-app-to-programs). The gate of the workloads reads the same
	// lists. The render writes them to the ConfigMap name, as it does hostLists.
	pathLists: {
		let V = strings.Split(version, ".")
		enabled: Capabilities.enabled && (strconv.Atoi(V[0]) > 0 || strconv.Atoi(V[1]) >= 34)
		name:    "holos-broker-path-lists"
		key:     "paths.json"
		dir:     "/etc/holos-broker/path-lists"
		file:    "\(dir)/\(key)"
		if enabled {
			lists: Capabilities.programPaths
		}
	}

	// accessApprovals is whether the broker, from 0.35.0, takes who a project's owners let
	// in (ProjectRoot.approvedAccess): where capabilities-access runs, which writes the
	// policies and says what came of each approval (Capabilities.access).
	accessApprovals: {
		let V = strings.Split(version, ".")
		enabled: ProjectRoot.approvedAccess.enabled && (strconv.Atoi(V[0]) > 0 || strconv.Atoi(V[1]) >= 35)
	}

	// limits are the default of each limit of a project and the maximum that its
	// owners may raise it to (Cluster.claimQuota), which the broker, from
	// 0.30.0, reads before it takes an owner's raise (the Open_The_First_Set
	// planning project, an-owner-raises-a-limit), and reports to the console
	// with what each project uses. The render writes them to the ConfigMap
	// name, as it does hostLists. role lets the broker read the ResourceQuotas
	// of the one name quota, which each project has.
	limits: {
		let V = strings.Split(version, ".")
		let Q = Cluster.claimQuota
		enabled: strconv.Atoi(V[0]) > 0 || strconv.Atoi(V[1]) >= 30
		name:    "holos-broker-limits"
		key:     "limits.json"
		dir:     "/etc/holos-broker/limits"
		file:    "\(dir)/\(key)"
		quota:   ProjectRoot.names.quota
		role:    "holos-broker-project-quotas"
		lists: {
			"quota": quota
			figures: {
				for K, D in Q.default {
					(K): {
						default: (#QuotaQuantity & {figure: K, in: D}).canonical
						maximum: (#QuotaQuantity & {figure: K, in: Q.max[K]}).canonical
						// restore is all that is on top of a project's limit, the
						// room for its waypoint too.
						if Q.restore[K] != _|_ {restore: (#QuotaCanonical & {figure: K, in: (#QuotaRoom & {figure: K, rooms: [Q.restore, Capabilities.access.waypoint.room]}).out}).out}
					}
				}
			}
		}
	}

	// modelBudgets are what each project may spend on models in a day (ModelBudgets),
	// which the broker, from 0.36.0, reports to the console with what each project
	// made, so that an owner who splits the budget sees how much it is (the
	// Model_Use_Within_Bounds planning project,
	// split-a-budget-in-the-console-and-over-mcp). A project that is not among them
	// may use no model. dashboard is the address of a project's dashboard, which
	// shows what was spent: the broker puts the project in the place of the word
	// {project}, and sends no number of use. The render writes them to the ConfigMap
	// name, as it does hostLists.
	modelBudgets: {
		let V = strings.Split(version, ".")
		enabled: ModelBudgets.enabled && (strconv.Atoi(V[0]) > 0 || strconv.Atoi(V[1]) >= 36)
		name:    "holos-broker-model-budgets"
		key:     "budgets.json"
		dir:     "/etc/holos-broker/model-budgets"
		file:    "\(dir)/\(key)"
		lists: {
			projects: ModelBudgets.projects
			if Perses.enabled {dashboard: "\(Perses.url)/projects/{project}/dashboards/project"}
		}
	}

	// deletes are the kinds whose objects the broker, from 0.31.0, deletes for a
	// person who asks for it in the console, one at a time, by name and as that
	// person (PlatformAuthenticator.formChanges.deletes). The broker reports them
	// to the console, which offers a delete for no other. The render writes them
	// to the ConfigMap name, as it does hostLists, from the same list as the
	// rights of the authenticator's Backend, so the two agree. The broker has no
	// right to delete one itself.
	//
	// role lets it read Argo CD's Applications, a project's own among them, for
	// one thing: to say which Git repository holds an object, since Argo CD makes
	// such an object again. The report has the Application's name and the address
	// of its repository, and no more of it.
	deletes: {
		let D = PlatformAuthenticator.formChanges.deletes
		enabled: D.enabled
		name:    "holos-broker-deletes"
		key:     "kinds.json"
		dir:     "/etc/holos-broker/deletes"
		file:    "\(dir)/\(key)"
		role:    "holos-broker-applications"
		lists: kinds: D.all
	}

	// sites is the broker's delete of a deleted project's certificate Secret
	// (Static_Sites, a-deleted-project-takes-its-certificate-secret-with-it),
	// where a root has a part of the sites' zone (ProjectRoot.sites):
	// cert-manager keeps the Secret of a Certificate KRO deleted, with its
	// private key, and the broker, from 0.21.0, deletes it once the project's
	// namespace is gone. name is the Role that lets it delete Secrets in the
	// ingress Gateway's namespace, and read none, and the admission policy
	// that holds that to the Secret of a root's certificate: by the name a
	// root's has and by the Certificate cert-manager made it for, and never
	// one of a project claimed in git, which has the same form (claims).
	// Without it, the broker could delete the platform's own wildcard.
	sites: {
		let V = strings.Split(version, ".")
		enabled:   ProjectRoot.sites.enabled && (strconv.Atoi(V[0]) > 0 || strconv.Atoi(V[1]) >= 21)
		name:      "holos-broker-sites-secrets"
		namespace: IngressGateway.namespace
		// secret is the name of a root's Secret, for a root of name %s, and
		// claims are the names of the claims' own.
		secret: (HolosAPI.staticSites.#Project & {name: "%s"}).certificate.secretName
		claims: list.SortStrings([for NAME, _ in HolosAPI.staticSites.projects {(HolosAPI.staticSites.#Project & {name: NAME}).certificate.secretName}])
	}

	// consoleHost is the console's host, from its issuer.
	consoleHost: strings.TrimPrefix(Cluster.delegatedWrites.issuer, "https://")

	// role names the broker's ClusterRole and its binding, of the rights
	// on the whole cluster it holds itself; ownRole its Role in its own
	// namespace.
	role:    name
	ownRole: name

	// seed is the ClusterRole of the one Secret the broker writes in a
	// root's namespace, the project agent's provisioning Secret
	// (Platform_Broker_Agent interview Q6), by server-side apply: create and
	// patch, on that name alone. It binds nobody here: each root binds it
	// to the broker in its own namespace (ProjectRoot.names.seedBinding),
	// and KRO holds bind on it by name (KRO.bindable). A ClusterRole, not a
	// Role of the root's, since a RoleBinding KRO writes binds one of
	// KRO.bindable alone (kro-child-guard).
	seed: {
		role:   "holos-broker-seed"
		secret: "holos-agent-provisioning"
		// status is the agent's status ConfigMap, which the broker reads to
		// tell whether the agent enrolled, so it never seeds an enrolled
		// agent again (HolosAgent.names.status).
		status: HolosAgent.names.status
	}

	// emergencyUpdate is the reserved path outside GitOps, for a serious flaw
	// in the broker alone (Platform_Broker_Agent interview Q2, Q10, Q15 and
	// Q16): Holos's offline release key signs a directive that names an image
	// digest and the versions it replaces, the console carries it, and the
	// broker, from 0.11.0, verifies it and sets the image of its own
	// StatefulSet. A cluster takes it unless it sets
	// broker.emergencyUpdate false, and then renders none of what follows,
	// so the broker declines each one:
	//
	//   - name is the Role that lets the broker read and patch its own
	//     StatefulSet and record events on it, and the admission policy that
	//     holds its patch to the image of its one container, from its own
	//     repository, by digest;
	//   - manager is the field manager the broker sets an emergency image as,
	//     and nothing else. Argo CD ignores what it owns of the StatefulSet
	//     (ignore, which components/argocd-apps adds to the broker's
	//     Application), so it leaves the image alone while an update is in
	//     effect, and sets it as always at any other time.
	//
	// annotations are what git pins, which the package stamps on the
	// StatefulSet whether the cluster takes the update or not. The broker
	// moves itself back to them once git pins a version the update does not
	// replace, and the field is git's again.
	emergencyUpdate: {
		enabled:    Cluster.broker.emergencyUpdate
		name:       "holos-broker-emergency-update"
		manager:    "holos-broker-emergency-update"
		container:  "broker"
		repository: strings.Split(image, "@")[0]
		annotations: {
			"console.holos.run/broker-version": "v\(version)"
			"console.holos.run/broker-image":   image
		}
		ignore: [if enabled {
			group:     "apps"
			kind:      "StatefulSet"
			name:      HolosBroker.name
			namespace: HolosBroker.namespace
			managedFieldsManagers: [manager]
		}]
	}

	// adoptLabel is the one label key the broker may set, change or remove
	// on a Namespace, to mark a namespace made by hand for adoption
	// (Platform_Broker_Agent, adopting-a-namespace-made-by-hand), and
	// namespaceLabel the admission policy that holds it to that key, and
	// refuses the mark on a namespace the platform keeps: a reserved name or
	// prefix (ProjectRoot.reserved, ProjectRoot.prefixes), a namespace Argo
	// CD tracks (argocdTracking), one a KRO instance owns (KRO.applysetLabel),
	// a root's (ProjectRoot.namespaceLabel), or one that carries a label KRO
	// may not write on a Namespace (KRO.namespaceLabelPrefixes and
	// namespaceLabels), such as a Pod Security level, which a root's
	// Namespace never has.
	// release is the admission policy that holds the broker's deletes at a
	// project's release (Platform_Broker_Agent, release-and-the-hold) to
	// what gives people access to a released root's namespace: the
	// RoleBindings there (ProjectRoot.cut) and the writes impersonator's identity grant of the
	// project (ProjectRoot.names). Its other delete, of the project agent,
	// the seeding role holds by name.
	release: "holos-broker-release-deletes"

	// adoptGuard is the admission policy that lets the broker alone set,
	// change or take away adoptLabel, on any Namespace: kro-child-guard lets
	// KRO take over a namespace and what is in it by that label
	// (components/kro). adoptMarker is the ConfigMap a namespace made by hand
	// proves by that the placement's owners control it, which the broker
	// reads by its name in any namespace (AdoptionConfigMap of holos-run/api's
	// delegation package).
	//
	// choicesGuard is the admission policy that holds who sets, changes or
	// takes away what a project's owners enabled on its namespace
	// (ProjectRoot.enabledCapabilities), what is stopped in it (Stops), and the
	// shares of its model budget (ModelShares): KRO on a root's, and the broker on one of a project claimed in Git. Whoever else could would enable a
	// capability for a project, without its owners and without the platform
	// owner's Capability in Git.
	choicesGuard:   "holos-broker-enabled-capabilities"
	adoptLabel:     "console.holos.run/adopt"
	adoptGuard:     "holos-broker-adopt-label"
	adoptMarker:    "holos-project-adoption"
	namespaceLabel: "holos-broker-namespace-label"
	argocdTracking: "argocd.argoproj.io/tracking-id"

	// claimPolicy is the ClaimPolicy kind, the platform's rule of who may
	// claim a project on the cluster and how many (Platform_Broker_Agent
	// interview Q3, Q9 and Q12), which the broker reads, enforces and
	// reports to the console, and the console shows read-only. One per
	// cluster: the one named name, in the broker's namespace, which the
	// CRD refuses any other name for. Namespaced, as every new kind of the
	// platform's is (library practices/custom-resources.md).
	claimPolicy: {
		group:      "console.holos.run"
		version:    "v1alpha1"
		kind:       "ClaimPolicy"
		plural:     "claimpolicies"
		singular:   "claimpolicy"
		crd:        "\(plural).\(group)"
		apiVersion: "\(group)/\(version)"
		name:       "default"
		spec:       Cluster.broker.claimPolicy
	}
}
