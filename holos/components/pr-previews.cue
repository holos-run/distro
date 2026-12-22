package holos

import (
	"list"
	"strings"
)

// PRPreviews names the PR previews controller (images/pr-previews,
// docs/pr-previews.md; the AI_Native_Lifecycle_With_Coder planning project,
// run-the-preview-controller-on-marina): one Deployment that turns each
// eligible open pull request on the Onyx fork into a preview stack through
// the Holos API, comments its URL on the pull request, and deletes the stack
// when the pull request closes. The pr-previews component renders it.
//
// A cluster names pr-previews exactly where its pin, prPreviews, is set
// (clusters.cue, pins/<cluster>.cue), as a cluster names holos-api where its
// pin enables it: the pin is the one switch, so until the image is published
// and pinned nothing of the component renders, its GitHub token generator
// and its Keycloak client included, and nothing fails.
//
// It runs in poll mode: the clusters it runs on take no requests from GitHub,
// so it has no route and no webhook secret, and lists the fork's open pull
// requests every pollInterval.
PRPreviews: {
	// enabled is whether the cluster takes the component, which it names
	// only where the pin is set.
	enabled: Takes["pr-previews"]

	// namespace holds the controller, its ServiceAccount, its Keycloak
	// client and the copy of its GitHub token; name is the Deployment, the
	// ServiceAccount, the client and its identity group.
	namespace: "pr-previews"
	name:      "pr-previews"
	let Name = name

	// version and image are the controller's, from the cluster's pin
	// (pins.prPreviews), built by the Publish images workflow
	// (docs/forks.md, Images).
	version?: string
	image?:   string
	let P = Cluster.pins.prPreviews
	if P != _|_ {
		version: P.version
		image:   "ghcr.io/holos-run/pr-previews:\(P.version)@\(P.digest)"
	}

	// port is the controller's /healthz and /readyz, which the kubelet
	// probes. Nothing else calls it: in poll mode it serves no /webhook.
	port:         8080
	pollInterval: "1m"

	// github is the fork whose pull requests are previewed, the branch they
	// go to, and who gets a preview without a maintainer's label: the item
	// agent's GitHub App bot, whose pull requests the agent opens. The
	// controller acts on GitHub as the same App, holos-lifecycle-demo, so
	// its comments are that bot's too (bot).
	github: {
		repository: "holos-run/onyx-foss"
		baseBranch: "holos"
		app:        "holos-lifecycle-demo"
		bot:        "\(app)[bot]"
		authors: [bot]
		label: "preview"
	}

	// token is the App's installation token, which the controller reads
	// from a file for every request (-github-token-file). It is minted in
	// the platform's management namespace (SecretsManager.platform) from the
	// App's Secret, appSecret, which the platform's owner makes by hand with
	// the keys appId, installationId and privateKey. It is the item agent's
	// App and the item agent's Secret, by the same name, so one Secret
	// serves both. A GithubAccessToken generator there mints a token of the
	// fork alone, with the permissions the controller needs and no more,
	// every refresh, into minted; a scoped store copies it into namespace as
	// secret, every copyRefresh. A token lives an hour, so the copy is never
	// more than refresh plus copyRefresh old, well inside it. The private
	// key never leaves the management namespace.
	token: {
		appSecret:   "item-agent-github-app"
		minted:      "\(name)-github-token"
		secret:      "\(name)-github"
		key:         "token"
		store:       "\(name)-github"
		refresh:     "30m"
		copyRefresh: "5m"
		permissions: {
			pull_requests: "write"
			issues:        "write"
			metadata:      "read"
		}
	}

	// stacks are where the previews are made in the Holos API: its URL,
	// the project, a claim that opts in to the API's stacks
	// (#Project.holosAPI) and lands on the cluster, the stack kind of a
	// preview and its layers, lowest first, the images a preview runs by
	// container, each of which needs a sha-<head sha> tag, the container
	// whose image is the stack's own, and the most open previews.
	//
	// kind is the Holos API's stack kind of an Onyx preview, the platform
	// kind onyx-app (components/holos-api, onyx.cue), and layers the
	// project's layers it runs on, lowest first: data-r1, of the kind
	// onyx-data, and workers-r1, of the kind onyx-workers, which are made in
	// the project through the Holos API for one schema revision of the fork.
	// The controller takes IDs in the project: it names
	// projects/<project>/kinds/<kind> and projects/<project>/layers/<layer>
	// itself. A new schema revision gets new layers, and a pull request moves
	// layers to them. Neither may be empty (checked, below).
	stacks: {
		if enabled {
			apiURL: HolosAPI.url
		}
		project: "tax-assistant"
		kind:    "onyx-app"
		layers: ["data-r1", "workers-r1"]
		images: {
			api: "ghcr.io/holos-run/onyx-app"
			web: "ghcr.io/holos-run/onyx-web"
		}
		stackImage: "api"
		max:        3
	}

	// client is the controller's Keycloak client: confidential, with a
	// service account, which signs in with the client credentials grant,
	// and no standard flow. Its access tokens carry the Holos API's
	// audience, and the API's username claim (HolosAPI.oidc.usernameClaim).
	// A service account user has no email, so where the API reads email,
	// the client writes the claim from the user attribute usernameAttribute,
	// which the service account user takes from its identity group,
	// /identityGroup, as the GroupAttribute there sets it: username, an
	// address in the site's email domain that names no person. Where the
	// API reads preferred_username, the service account user's own,
	// service-account-<client>, is the name, and no mapper is written.
	//
	// Its rights in the Holos API are an editor's in the previews' project:
	// the client's service account user is a member of the project's
	// editor group (#ProjectRoleGroupPath), by a GroupMembership beside the
	// claim's own, so its token's groups claim carries the group, which the
	// API keeps (HolosAPI.oidc.projectGroups), and the claim's RoleBinding
	// of that group to the API's editor role (components/project) passes
	// the API's access review for stacks. That is how a claim's editor gets
	// the API's rights; no RoleBinding names the controller.
	client: {
		id: name
		secret: {
			name: "\(Name)-oidc"
			key:  "client-secret"
		}
		tokenURL:          "\(Keycloak.issuer)/protocol/openid-connect/token"
		usernameClaim:     HolosAPI.oidc.usernameClaim
		usernameAttribute: "holos-api-username"
		username:          "\(name)@\(Cluster.site.emailDomain)"
		identityGroup:     "platform/\(name)"
		editorGroup: #ProjectRoleGroupPath & {project: stacks.project, role: "editor"}
		// editorResource is the claim's Group of its editors
		// (components/project), which the membership names.
		editorResource: "\(stacks.project)-roles-editor"
	}

	// checked is the namespace, on a cluster that takes the component and
	// passes its checks, and otherwise also a sentence that says what is
	// wrong, which conflicts with it, so the render fails with the sentence:
	// the component names its namespace through checked. The checks: the
	// previews' project is a claim on the cluster that opts in to the Holos
	// API's stacks, the cluster runs holos-api, and the stack kind and its
	// layers are set.
	checked: namespace
	if enabled {
		let Claims = clusterProjects[Cluster.name]
		if Claims[stacks.project] == _|_ {
			checked: "cluster \(Cluster.name) names pr-previews, but its project \(stacks.project) does not select it (components/pr-previews.cue)"
		}
		if Claims[stacks.project] != _|_ if !Claims[stacks.project].holosAPI {
			checked: "cluster \(Cluster.name) names pr-previews, but its project \(stacks.project) does not opt in to the Holos API: set holosAPI: true (projects/\(stacks.project).cue)"
		}
		if !Takes["holos-api"] {
			checked: "cluster \(Cluster.name) names pr-previews, which makes its previews through the Holos API, but not holos-api (clusters.cue)"
		}
		if stacks.kind == "" || len(stacks.layers) == 0 {
			checked: "cluster \(Cluster.name) pins pr-previews, but PRPreviews.stacks.kind or PRPreviews.stacks.layers is empty: name the Holos API stack kind of an Onyx preview and its layers (components/pr-previews.cue)"
		}
	}

	// flags are the controller's command line (docs/pr-previews.md,
	// Configuration), with mounts the directories its secrets are mounted
	// at, each a Secret of namespace.
	mounts: {
		oidc:   "/etc/pr-previews/oidc"
		github: "/etc/pr-previews/github"
	}
	if enabled {
		flags: [
			"-mode=poll",
			"-listen=:\(port)",
			"-poll-interval=\(pollInterval)",
			"-repository=\(github.repository)",
			"-base-branch=\(github.baseBranch)",
			"-authors=\(strings.Join(github.authors, ","))",
			"-label=\(github.label)",
			"-max-previews=\(stacks.max)",
			"-images=\(strings.Join([for C, R in stacks.images {"\(C)=\(R)"}], ","))",
			"-stack-image=\(stacks.stackImage)",
			"-api-url=\(stacks.apiURL)",
			"-project=\(stacks.project)",
			"-kind=\(stacks.kind)",
			"-layers=\(strings.Join(stacks.layers, ","))",
			"-token-url=\(client.tokenURL)",
			"-client-id=\(client.id)",
			"-client-secret-file=\(mounts.oidc)/\(client.secret.key)",
			"-github-token-file=\(mounts.github)/\(token.key)",
			"-bot-login=\(github.bot)",
		]
	}

	// The image of every container a preview runs is in stacks.images, and
	// the stack's own is one of them.
	_images: list.Contains([for C, _ in stacks.images {C}], stacks.stackImage) & true
}
