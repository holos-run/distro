package holos

import "list"

// Coder names Coder and its workspace kind (the AI_Native_Lifecycle_With_Coder
// planning project, holos-coder-with-the-heavy-onyx-workspace): the release
// the coder component runs, its namespace, URL and Keycloak client, and the
// namespaced kind OnyxWorkspace, which a Coder template writes and KRO
// expands into the workspace's pod, volume and network policy. Anything that
// couples to Coder elsewhere reads it here: the ingress Gateway's host
// (components/ingress.cue), the start page (components/start), and KRO's
// children and CRDs (components/kro.cue).
//
// Holos installs Coder from Coder's own Community edition image, by digest,
// and does not build, change or redistribute it: Coder is AGPL-3.0, its
// source and images are Coder's, and support for it is Coder's, not Holos's.
// The component writes Coder's Deployment itself, in CUE, rather than
// vendoring Coder's Helm chart, which is part of the AGPL source tree: every
// chart the distro uses is committed under components/<name>/vendor/, and
// Coder's would put AGPL source in this repository (docs/coder.md).
//
// Demo scaffolding, not part of the Holos product: it stands up the AI-native
// lifecycle demo on marina, and the product neither installs nor names it. In
// the product the platform team installs nothing for a product feature; a
// product engineer installs into the claimed namespace (Jeff, 2026-12-17).
Coder: {
	// enabled is whether the cluster takes the coder component.
	enabled: Takes.coder

	// version is Coder's release, without its v, and image its Community
	// edition image, the tag kept for the reader and the index digest
	// pulled (pins.coder).
	if enabled {
		version: Cluster.pins.coder.version
		image:   "ghcr.io/coder/coder:v\(version)@\(Cluster.pins.coder.digest)"
	}

	// namespace holds coderd and its database, in the mesh; name is the
	// Deployment, its Service, its ServiceAccount and the Keycloak client.
	namespace: "coder"
	name:      "coder"
	// port is coderd's plain HTTP port, behind the ingress Gateway, which
	// terminates TLS.
	port: 8080
	// uid is the coder image's user and group.
	uid: 1000

	// host and url are Coder's access URL, CODER_ACCESS_URL, which a
	// workspace's agent dials through the ingress Gateway too. No wildcard
	// access URL: apps are reached by port forwarding (docs/coder.md).
	if enabled {
		host: IngressGateway.hosts.coder
		url:  "https://\(host)"
	}

	// clientId is the confidential client Coder signs in through, which a
	// platform controller Client in Coder's namespace creates in the realm,
	// and oidcSecret the Secret there the controller delivers its secret to.
	clientId: name
	oidcSecret: {
		name: "coder-oidc"
		key:  "client-secret"
	}

	// allowedGroups are the groups whose members may sign in to Coder, as
	// full paths, the form the ID token's groups claim carries
	// (#ProjectRoleGroupPath): the platform's owners, the site's owners
	// among them, and the owner, editor and viewer groups of the workspace
	// claim. Coder's CODER_OIDC_ALLOWED_GROUPS enforces it in the Community
	// edition: the allow list is in the AGPL sync (coderd/idpsync), and only
	// group sync itself is a paid feature. Any other user of the realm is
	// refused at the sign-in.
	allowedGroups: list.SortStrings([
		Keycloak.groups.owners.path,
		for ROLE in ["owner", "editor", "viewer"] {
			(#ProjectRoleGroupPath & {project: workspace.namespace, role: ROLE}).claim
		},
	])

	// provisioner is the identity coderd's built-in provisioner daemons run
	// Terraform as: coderd's own ServiceAccount, whose token the Kubernetes
	// provider reads in the pod. Its rights are the Role role in the
	// workspace namespace, on the workspace kind alone; the Role agentRole in
	// agentNamespace, on Secrets there; and the ClusterRole crdRole, which
	// reads CRDs, as kubernetes_manifest does at plan time to learn the
	// workspace kind's schema.
	provisioner: {
		serviceAccount: name
		username:       "system:serviceaccount:\(namespace):\(serviceAccount)"
		role:           "coder-provisioner"
		agentRole:      "coder-provisioner-agent-tokens"
		crdRole:        "coder-provisioner-crds"
	}

	// agentNamespace holds the agent token of each workspace's build, a
	// Secret the template writes and nothing else is in, so the
	// provisioner's rights on Secrets reach no other Secret: not the
	// claim's, and not coderd's own. KRO copies the token into the
	// workspace's namespace as a child Secret (components/coder), so the
	// OnyxWorkspace names the Secret and carries no token.
	agentNamespace: "coder-agents"

	// workspace is the kind a Coder workspace is: one instance of it per
	// workspace, which the template writes, and KRO expands into the
	// workspace's pod, its home volume and its NetworkPolicy. It is
	// namespaced, as every new kind of the platform's is: a workspace is a team's
	// object, in the claim's namespace, and goes away with it. Its group is
	// its own, workspaces.holos.run, not api.holos.run, which only holos-api
	// and KRO write.
	workspace: {
		group:      "workspaces.holos.run"
		version:    "v1alpha1"
		kind:       "OnyxWorkspace"
		plural:     "onyxworkspaces"
		definition: "onyx-workspace"
		crd:        "\(plural).\(group)"
		apiVersion: "\(group)/\(version)"

		// namespace is the claim whose namespace the workspaces run in:
		// tax-assistant, the product of the AI-native lifecycle demo, whose
		// editors are its developers. The claim must land on the cluster.
		namespace: "tax-assistant"

		// The workspace pool's taint and label, which the pod tolerates and
		// selects (marina's workspace pool, clusters.cue).
		toleration: {
			key:      "holos.run/workload"
			operator: "Equal"
			value:    "workspace"
			effect:   "NoSchedule"
		}
		nodeSelector: "holos.run/nodepool": "workspace"

		// agentSecret is the pattern of an agent token Secret's name in
		// agentNamespace, coder-<workspace id>-agent, which the template
		// writes and the instance names, and agentKey its key.
		agentSecret: "^coder-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}-agent$"
		agentKey:    "token"

		// storage is the home volume's size when the template names none.
		storage: "50Gi"

		// repository and branch are what the workspace clones into the
		// developer's home on its first start.
		repository: "https://github.com/holos-run/onyx-foss.git"
		branch:     "holos"

		// user is the dev image's user, dev, and home its home, where the
		// volume is mounted. The image adds dev as uid 1001, after Ubuntu's
		// own ubuntu at 1000.
		user: {
			name: "dev"
			uid:  1001
			home: "/home/\(name)"
		}
	}

	// Each workspace image, from the cluster's pins (pins.coder.workspace).
	if enabled {
		let W = Cluster.pins.coder.workspace
		images: {
			dev:        "docker.io/onyxdotapp/onyx-devcontainer@\(W.dev.digest)"
			postgres:   "docker.io/library/postgres:\(W.postgres.version)@\(W.postgres.digest)"
			valkey:     "docker.io/valkey/valkey:\(W.valkey.version)@\(W.valkey.digest)"
			opensearch: "docker.io/opensearchproject/opensearch:\(W.opensearch.version)@\(W.opensearch.digest)"
			model:      "ghcr.io/holos-run/onyx-model-server:\(W.model.version)@\(W.model.digest)"
		}
	}

	// The workspace claim must be on the cluster: the provisioner's Role and
	// the workspaces are in its namespace.
	_claimed: "the workspace claim lands on the cluster"
	if enabled && !list.Contains([for N, _ in clusterProjects[Cluster.name] {N}], workspace.namespace) {
		_claimed: "cluster \(Cluster.name) names coder, but its workspace claim \(workspace.namespace) does not select it (components/coder.cue)"
	}
}
