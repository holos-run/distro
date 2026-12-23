// Package pins is every cluster's versions: one file per cluster, which holds
// the version and digest of everything the platform renders into it. A cluster's
// file is the only place its versions are, so a bump edits the file of the
// cluster it names and moves no other (README.md, Versions).
//
//	// holos/pins/my-cluster.cue
//	package pins
//
//	pins: "my-cluster": {
//		cilium: version: "1.20.4"
//		...
//	}
//
// A component reads its own cluster's as Cluster.pins. Only versions are here:
// the names, ports, policies and values of a component are its own and shared
// by every cluster, and so is why it pins what it does, where that holds on any
// cluster. A file says what holds on its cluster alone.
//
// No pin has a default, and none is shared, though the files repeat each other:
// a default or a shared value is one edit that moves every cluster, which is
// what these files are for not doing.
//
// It is a package of its own, beside projects/, for the reason that one is: CUE
// loads only the root-level holos/*.cue files of package holos as ancestors of
// a component, so clusters.cue imports this package and gives each cluster its
// entry.
package pins

import (
	"regexp"
	"strconv"
	"strings"
)

// #Digest is an image or chart digest, the index digest where there is one.
#Digest: =~"^sha256:[0-9a-f]{64}$"

// #Commit is a full commit, never a branch or a tag (docs/forks.md).
#Commit: =~"^[0-9a-f]{40}$"

// #Version is a version as the thing it pins writes it, with its v or without.
// No @ gets past, so a digest has its own field.
#Version: =~"^[0-9A-Za-z][0-9A-Za-z._-]*$"

// #Image is an image's tag, kept for the reader, and the digest that is pulled.
// Its repository is the component's.
#Image: {
	version: #Version
	digest:  #Digest
}

// #Pins is one cluster's versions. It is closed and every pin is required, on a
// cluster that does not take the component too, so one that is missing or
// misspelt fails cue vet with the cluster and the pin in the message:
// pinned."marina.cilium.version". A pin only some clusters have, such as the digest
// of an image a newer Substrate commit adds, is an optional field until every
// cluster has it, and the component reads it only where it is set.
#Pins: {
	// approverPolicy is the chart's version and its image's.
	approverPolicy: #Image

	// argocd is Argo CD's: chart is argo-helm's, version and digest the image
	// the chart runs, and redis the chart's Redis.
	argocd: {
		#Image
		chart: #Version
		redis: #Image
	}

	// cephCSI is the chart's version, the driver's, and its image's digest.
	cephCSI: #Image

	// certManager is the chart's version, the images', and their digests.
	certManager: {
		version: #Version
		digests: {
			controller: #Digest
			cainjector: #Digest
			webhook:    #Digest
		}
	}

	// cilium is the chart's version, the agent's.
	cilium: version: #Version

	// cloudNativePG is the chart's version, which is not the operator's.
	cloudNativePG: chart: #Version

	// coder is upstream Coder's Community edition, which the coder component
	// runs (components/coder.cue) and Holos neither builds nor redistributes:
	// version is Coder's release, without its v, and digest the index digest
	// of ghcr.io/coder/coder:v<version>; postgresql is the tag of its
	// database's image. workspace are the images of an OnyxWorkspace's pod:
	// dev is Onyx's own dev container, onyxdotapp/onyx-devcontainer, by the
	// index digest the fork's .devcontainer/devcontainer.json pins, which
	// names no tag; the rest are its sidecars, each a tag kept for the reader
	// and its index digest. Optional, as only a cluster that names coder pins
	// it, and cue vet refuses one that names it without this pin
	// (clusters.cue).
	coder?: {
		#Image
		postgresql: #Version
		workspace: {
			dev: digest: #Digest
			postgres:   #Image
			valkey:     #Image
			opensearch: #Image
			model:      #Image
		}
	}

	// coredns is CoreDNS: chart is its chart, and version and digest the image.
	coredns: {
		#Image
		chart: #Version
	}

	// externalSecrets is the chart's version, the operator's.
	externalSecrets: version: #Version

	// gatewayAPI is the release whose CRDs components/gateway-api vendors.
	gatewayAPI: version: #Version

	// hello is the whoami image's.
	hello: #Image

	// holosAgent is the release of holos-run/agent, without its v, whose
	// ResourceGraphDefinition of the HolosAgent kind the holos-agent
	// component installs (components/holos-agent.cue), vendored from the
	// release's holos-agent-rgd.yaml in
	// components/holos-agent/vendor/<version>/. The definition pins the
	// agent's image by digest, so the version is the whole pin. Optional, as
	// only a cluster that names the component pins it, and cue vet refuses
	// one that names it without this pin (clusters.cue).
	holosAgent?: version: #Version

	// holosBroker is the release of holos-run/agent, without its v, whose
	// broker image the holos-broker component runs (components/holos-broker.cue),
	// and that image's digest, as the release's holos-broker.yaml and its notes
	// give it. Optional, as only a cluster that names the component pins it,
	// and cue vet refuses one that names it without this pin (clusters.cue).
	holosBroker?: #Image

	// holosAuthenticator and holosController are the releases the platform
	// authenticator and the platform controller run, and whose CRDs their
	// components vendor: holosController holos-run/controller's, at tag
	// v<version>, and holosAuthenticator the release
	// components/holos-authenticator.cue describes.
	//
	// groupGrantsOnly and atespacesOnly are the second of the two releases of
	// a move to objects of each claim's own (the Claim_Records_On_KRO
	// planning project, the-shared-entries-and-the-hook-job-removed). The
	// first is the version: from holosAuthenticator 0.23.0 each claim renders
	// a GroupGrant and an impersonator ClusterRole of its own, and from
	// holosController 0.25.0 an Atespace, beside the entries in the shared
	// objects and the hook Job, which stay. Once those are verified on the
	// cluster, the second takes the claims' entries out of the Backend's
	// groupMapping.anyOf and the impersonator's resourceNames
	// (groupGrantsOnly), and the atespace hook Job out of each claim's render
	// (atespacesOnly). Set each in a change of its own after its version has
	// synced: in one change with the version the shared entry could leave
	// before the claim's own object arrives, as the two are in different
	// Applications. cue vet refuses either on an older release.
	//
	// From holosAuthenticator 0.25.0 a person is oidc:<email>, which the
	// Backends take only from a token whose email_verified is true, and a
	// group oidc:<group> (PlatformAuthenticator.oidcNames). Nothing in the
	// platform sets a realm user's emailVerified: holos-controller's User has
	// no field for it, and every User adopts the realm's user as it is. So
	// before the bump, list each cluster's realm users whose email is not
	// verified, and fix the people among them, or they lose kubectl, Headlamp
	// and the console (README.md, holos-authenticator, Bumping to 0.25.0).
	HA=holosAuthenticator: {
		#Image
		groupGrantsOnly?: bool

		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, HA.version)
		let Only = [if HA.groupGrantsOnly != _|_ {HA.groupGrantsOnly}, false][0]
		_groupGrantsOnly: "agrees with the version"
		if Only && !(strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 23) {
			_groupGrantsOnly: "holosAuthenticator.groupGrantsOnly is set, but holos-authenticator \(HA.version) is before 0.23.0, whose claims grant their owners kubectl with a GroupGrant of their own: unset it, or set it once 0.23.0 has synced (pins.cue)"
		}
	}
	HC=holosController: {
		#Image
		atespacesOnly?: bool

		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, HC.version)
		let Only = [if HC.atespacesOnly != _|_ {HC.atespacesOnly}, false][0]
		_atespacesOnly: "agrees with the version"
		if Only && !(strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 25) {
			_atespacesOnly: "holosController.atespacesOnly is set, but holos-controller \(HC.version) is before 0.25.0, which makes a claim's atespace from an Atespace: unset it, or set it once 0.25.0 has synced (pins.cue)"
		}
	}

	// istio is the release of the four charts and of the images.
	istio: {
		version: #Version
		digests: {
			pilot:         #Digest
			proxyv2:       #Digest
			"install-cni": #Digest
			ztunnel:       #Digest
		}
	}

	// kagent is the holos-run fork's commit, the version its charts and images
	// are published under, and their digests, which components read as Kagent.
	// The fork builds against Substrate e54c359a, the newest commit it builds
	// against, so it does not move with substrate's commit (docs/forks.md).
	kagent: {
		commit:  #Commit
		version: #Version
		charts: {
			crds:   #Digest
			kagent: #Digest
		}
		digests: {
			controller: #Digest
			ui:         #Digest
		}
		// upstream is the kagent-dev release the agents' images are from.
		upstream: {
			release: #Version
			harnesses: {
				kagent: #Digest
				claude: #Digest
				codex:  #Digest
			}
			guest: #Digest
		}
		// tools is the tool server's image.
		tools: #Image
		// authorizer, from the fork's b5cc6d46 (holos-2026-12-16 at
		// 92142503 and later, docs/forks.md), turns on the controller's
		// group-to-namespace authorizer and its verification of the ID
		// token oauth2-proxy forwards (Kagent.authorization,
		// components/kagent.cue). A commit before it has no such flags, and
		// the chart before it ignores the values, so the pin and the commit
		// move together.
		authorizer?: bool
	}

	// keycloak is the operator's release and the server's, and postgresql the
	// tag of its database's image.
	keycloak: {
		version: #Version
		digests: {
			operator: #Digest
			server:   #Digest
		}
		postgresql: #Version
	}

	// kro is KRO's release, written without its v: the version of its chart
	// and, with a v, its image's tag, and the image's index digest, which the
	// kro component runs (components/kro.cue, the Claim_Records_On_KRO
	// planning project). It is the platform's, not a provider's: KRO expands
	// the compositions of every provider that has them, and a cluster takes
	// it without machines-api (the Deployment_Provider_Interface planning
	// project, kro-pinned-and-guarded-per-provider). KRO is never in the
	// platform base: a cluster takes the component when it names kro in its
	// components, and cue vet refuses one that names it without this pin
	// (clusters.cue), so the pin is optional. Its minor version is 0.10: the
	// write guard reads the applyset label 0.10 puts on each child it writes,
	// and another minor needs the guard read again before the version moves.
	KR=kro?: {
		#Image

		_kro: "agrees with the write guard"
		if KR.version !~ #"^0\.10\.[0-9]+$"# {
			_kro: "kro is \(KR.version), but the kro component's write guard is written for KRO 0.10's applyset labels: read the guard against the new release, then widen this check (pins.cue)"
		}
	}

	// kargo is Akuity's Kargo release, written without its v: the version of
	// its chart, which numbers with the release, and with a v its image's
	// tag; digest is the image's index digest, and chart the chart's digest,
	// for the reader, since holos pulls a chart by version
	// (components/kargo.cue). Optional, as only a cluster that names the
	// component pins it, and cue vet refuses one that names it without this
	// pin (clusters.cue).
	kargo?: {
		#Image
		chart: #Digest
	}

	// kyverno is Kyverno's release, written without its v: with a v the tag
	// of both its images, the admission controller's, whose index digest is
	// digest, and its init container's, kyvernopre, whose index digest is
	// pre; and its chart, which numbers apart from the release, by version
	// and digest, the digest for the reader, since holos pulls a chart by
	// version (components/kyverno.cue). Optional, as only a cluster that
	// names the component pins it, and cue vet refuses one that names it
	// without this pin (clusters.cue).
	kyverno?: {
		#Image
		pre: #Digest
		chart: {
			version: #Version
			digest:  #Digest
		}
	}

	// kubectl is alpine/kubectl's, which keycloak-realm's Job runs.
	kubectl: #Image

	// localPath is the release whose manifest components/local-path vendors.
	localPath: version: #Version

	// metricsServer is metrics-server: chart is its chart, and version and
	// digest the image.
	metricsServer: {
		#Image
		chart: #Version
	}

	// machinesAPI is the machines-api release (holos-run/machines-api-release
	// from v0.24.0), its server's image, which the machines-api component
	// runs (components/machines-api.cue),
	// and, from the release whose init helper execs an entrypoint, initDigest,
	// the index digest of that release's machines-init image, which every
	// actor mounts. With it the server answers the Machine calls on
	// Substrate; without it, it does not. requestPath, from the release that
	// answers each app's own name (the-request-path-wake-and-idle-suspend),
	// puts the server on the apps' request path: the route for every app
	// host, the server's identity on Substrate's router's allowed list, and
	// its pod certificate. Set it with the version that serves it: an older
	// release would answer the apps' hosts as the API. workerLogs, from the
	// release that answers fly logs (fly-logs-from-the-worker-log-stream),
	// points the server at the worker pods' logs; the grant to read them
	// renders with initDigest alone, and an older release ignores both.
	// workerPools, from the release that follows only the worker pools the
	// Machines' worker selector matches
	// (security-the-service-reads-every-tenants-worker-logs), narrows the
	// grant to list on pods, get on pods/log and list on the WorkerPools,
	// and drops the hand-set pod selector. Set it with the version that
	// reads it: an older release needs get on pods and the selector.
	// secrets, from the release that stores and delivers an app's secrets
	// (secrets-and-the-init-helper, 0.9.0), points the server at
	// Substrate's actor JWT issuer, opens its secrets listener on the
	// Service and names it in every actor's egress rule. Set it with that
	// version and its initDigest: an older server ignores the settings and an
	// older helper refuses the secrets URL it would be started with.
	// registryFront, from the release that fronts the registry
	// (the-registry-front-with-a-robot, 0.10.0), renders spec.robot on each
	// opted-in claim's Organization, the grant that lets holos-controller
	// write the robot's Secret into the server's namespace, the server's get
	// on those Secrets, and points the server at them, so fly deploy
	// --local-only pushes through it. Set it with that version, its
	// initDigest, and a holos-controller that makes robots (0.24.1, which
	// reads Quay 3.17's answer for a missing robot): an older server ignores
	// the setting, and an older controller rejects spec.robot.
	// appRoles, from the release that serves each app's name on an app
	// plane of its own and checks no token there
	// (people-reach-the-app-by-their-project-role, 0.11.0), puts sign-in and
	// a role check in front of the app plane: an oauth2-proxy as the backend
	// of the apps' route, a second Service with a waypoint whose policy
	// admits each opted-in claim's roles to its own app's name, and the
	// mesh policy that keeps the app plane to that path. It needs
	// requestPath. From 0.11.0 the pin is required with requestPath, since
	// that release refuses an app's name on the API's port and the route
	// would answer every app with 421; before 0.11.0 it is refused, since an
	// older release answers an app's name only with the app's token, which
	// the sign-in does not send.
	//
	// The pin and the version move together, and cue vet refuses either
	// mismatch, since both fail quietly: workerPools on a release before
	// 0.8.0 gives it no selector, so it follows every pod in the namespace,
	// and takes away the get on pods it reads; a release from 0.8.0 that
	// reads the worker logs without workerPools has no grant to list the
	// WorkerPools, so fly logs shows nothing.
	MA=machinesAPI: {
		#Image
		initDigest?:    #Digest
		requestPath?:   bool
		workerLogs?:    bool
		workerPools?:   bool
		secrets?:       bool
		registryFront?: bool
		appRoles?:      bool
		// claimObjectsOnly is the second of the two releases of the move to
		// objects of each opted-in claim's own in the server's namespace
		// (the-shared-entries-and-the-hook-job-removed), as groupGrantsOnly
		// is for the authenticator: from 0.12.0 each claim renders its own
		// labelled Namespace, sign-in, waypoint policy and robot Role beside
		// the shared entries; with this, once those are verified, the shared
		// Role machines-api-robots goes, the waypoint's shared
		// AuthorizationPolicy keeps no rule and its RequestAuthentication
		// kubectl's audience alone, and the server's MACHINES_API_APPS goes,
		// so it finds its apps by the watch of the labelled Namespaces alone.
		// Set it in a change of its own after 0.12.0 has synced.
		claimObjectsOnly?: bool
		// login, from the release that serves the discovery document and
		// `kubectl machines login` (kubectl-machines-login-for-a-person-with-no-app,
		// 0.16.0), with a holosController whose Client has the device grant
		// (0.26.0), lets a person with no app sign in to the service: the
		// realm's public client machines-api, the members group and the
		// server's -oidc- flags (MachinesAPI.login). It needs initDigest,
		// whose private root the server trusts the realm with.
		login?: bool
		// webView, from the release that serves a person's apps and
		// Machines in a browser at /ui/ (0.50.0), behind the realm's
		// sign-in with the login client, lets the login client take the
		// authorization code grant with the page's callback as its one
		// redirect URI and sets the server's -web-redirect-url
		// (MachinesAPI.login.webView). It needs login.
		webView?: bool
		// postgresql is the tag of ghcr.io/cloudnative-pg/postgresql that
		// a managed Postgres runs (DataServices, components/data-services.cue),
		// pinned so an operator upgrade does not move it to a new major
		// version by itself. A cluster that sets none registers no managed
		// data service kind.
		postgresql?: string
		// valkey is docker.io/valkey/valkey, the Valkey a managed Valkey
		// runs (DataServices, components/data-services.cue): its tag and its
		// index digest. A cluster that sets none registers no managed data
		// service kind.
		valkey?: #Image
		// sets, from the release that admits members of a set of related
		// claims (Preview_Environments, sets-of-related-claims, 0.33.0),
		// lets the server write each member's AuthorizationPolicy on its
		// waypoint and each root's Service in its own namespace, and reach a
		// root from its members' actors with their actor JWT
		// (MachinesAPI.sets). It needs secrets, whose gateway is then in the
		// mesh, appRoles with requestPath, the waypoint the policies are on,
		// and login, whose token carries the person's groups.
		sets?: bool
		// creatorClient, from the release that takes a named platform
		// client as a creator (Preview_Environments, the-previews-worker-creator,
		// 0.34.0), lets the server take the token of the client
		// previews-worker for the kinds whose AppKind names it in creators
		// (MachinesAPI.creatorClient). It needs login, whose client tells a
		// person's token from the client's by azp.
		creatorClient?: bool
		// setApps, from the release whose sets have members that serve
		// their root's other members on a set name of their own (AppKind
		// sets.serves), deliver the root's machines-api-set-secrets to its
		// members' Machines at boot, and give a kind's Machines the egress
		// its AppKind lists (Preview_Environments,
		// the-persistence-layer-and-onyx-preview-kinds, 0.35.0), lets the
		// platform register the onyx-root-v2, onyx-data and
		// onyx-app kinds (PersistenceLayer, components/persistence-layer.cue).
		// It needs sets.
		setApps?: bool
		// memberWorkers, from the release that keeps a serving member
		// named <root>-<suffix> for a suffix its AppKind lists in
		// sets.runsWithMembers running exactly while its root has members
		// of a kind that does not serve, and suspends it while it has none
		// (Preview_Environments, a-layers-background-wakes-with-its-members,
		// 0.36.0), lets the platform mark the persistence layer's
		// background so (PersistenceLayer, components/persistence-layer.cue).
		// It needs setApps.
		memberWorkers?: bool
		// ownerSetSecrets, from the release that gives a member of a kind
		// whose AppKind says sets.secrets owner its root's
		// machines-api-set-owner-secrets in place of its
		// machines-api-set-secrets (Preview_Environments,
		// previews-get-scoped-credentials-to-their-layer, 0.42.0), lets the
		// persistence layer give its own apps the owner-level credentials
		// and its previews credentials scoped to its data
		// (MachinesAPI.ownerSetSecrets, components/persistence-layer.cue).
		// It needs setApps.
		ownerSetSecrets?: bool

		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, MA.version)
		let FollowsPools = strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 8
		let Pools = [if MA.workerPools != _|_ {MA.workerPools}, false][0]
		let Logs = [if MA.workerLogs != _|_ {MA.workerLogs}, false][0]
		_workerPools: "agrees with the version"
		if Pools && !FollowsPools {
			_workerPools: "machinesAPI.workerPools is set, but machines-api \(MA.version) is before 0.8.0, which follows the worker pools: unset it, or set it with version 0.8.0 or later (pins.cue)"
		}
		if FollowsPools && Logs && !Pools {
			_workerPools: "machines-api \(MA.version) follows the worker pools the worker selector matches and needs machinesAPI.workerPools with workerLogs, for its grant to list them (pins.cue)"
		}
		let ServesSecrets = strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 9
		let Secrets = [if MA.secrets != _|_ {MA.secrets}, false][0]
		_secrets: "agrees with the version"
		if Secrets && !ServesSecrets {
			_secrets: "machinesAPI.secrets is set, but machines-api \(MA.version) is before 0.9.0, which stores and delivers secrets: unset it, or set it with version 0.9.0 or later and that release's initDigest (pins.cue)"
		}
		if Secrets && MA.initDigest == _|_ {
			_secrets: "machinesAPI.secrets needs initDigest: the secrets go to the Machines' actors, through the init helper (pins.cue)"
		}
		let FrontsRegistry = strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 10
		let Front = [if MA.registryFront != _|_ {MA.registryFront}, false][0]
		let C = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\.([0-9]+)"#, holosController.version)
		let MakesRobots = strconv.Atoi(C[1]) > 0 || strconv.Atoi(C[2]) > 24 || (strconv.Atoi(C[2]) == 24 && strconv.Atoi(C[3]) >= 1)
		_registryFront: "agrees with the version"
		if Front && !FrontsRegistry {
			_registryFront: "machinesAPI.registryFront is set, but machines-api \(MA.version) is before 0.10.0, which fronts the registry: unset it, or set it with version 0.10.0 or later (pins.cue)"
		}
		if Front && MA.initDigest == _|_ {
			_registryFront: "machinesAPI.registryFront needs initDigest: the front resolves what it pushes for the Machines (pins.cue)"
		}
		if Front && !MakesRobots {
			_registryFront: "machinesAPI.registryFront needs holosController 0.24.1 or later, which makes the claims' robots (pins.cue)"
		}
		let ServesAppPlane = strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 11
		let Roles = [if MA.appRoles != _|_ {MA.appRoles}, false][0]
		let Path = [if MA.requestPath != _|_ {MA.requestPath}, false][0]
		_appRoles: "agrees with the version"
		if Roles && !ServesAppPlane {
			_appRoles: "machinesAPI.appRoles is set, but machines-api \(MA.version) is before 0.11.0, which serves each app's name behind sign-in: unset it, or set it with version 0.11.0 or later (pins.cue)"
		}
		if Roles && !Path {
			_appRoles: "machinesAPI.appRoles needs requestPath: the sign-in and the role check stand in front of the request path (pins.cue)"
		}
		if ServesAppPlane && Path && !Roles {
			_appRoles: "machines-api \(MA.version) serves each app's name only on its app plane, behind sign-in, and needs machinesAPI.appRoles with requestPath (pins.cue)"
		}
		let Login = [if MA.login != _|_ {MA.login}, false][0]
		let ServesLogin = strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 16
		let DeviceClients = strconv.Atoi(C[1]) > 0 || strconv.Atoi(C[2]) >= 26
		_login: "agrees with the version"
		if Login && !ServesLogin {
			_login: "machinesAPI.login is set, but machines-api \(MA.version) is before 0.16.0, which serves the discovery document kubectl machines login reads: unset it, or set it with version 0.16.0 or later (pins.cue)"
		}
		if Login && !DeviceClients {
			_login: "machinesAPI.login needs holosController 0.26.0 or later, whose Client has the device grant, the token lifespan and the audience mapper (pins.cue)"
		}
		if Login && MA.initDigest == _|_ {
			_login: "machinesAPI.login needs initDigest: the server trusts the realm with the private root it mounts with it (pins.cue)"
		}
		let Web = [if MA.webView != _|_ {MA.webView}, false][0]
		_webView: "agrees with the version"
		if Web && !(strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 50) {
			_webView: "machinesAPI.webView is set, but machines-api \(MA.version) is before 0.50.0, which serves the web view: unset it, or set it with version 0.50.0 or later (pins.cue)"
		}
		if Web && !Login {
			_webView: "machinesAPI.webView needs login: the page signs a person in with the login client (pins.cue)"
		}
		let Sets = [if MA.sets != _|_ {MA.sets}, false][0]
		let AdmitsMembers = strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 33
		_sets: "agrees with the version"
		if Sets && !AdmitsMembers {
			_sets: "machinesAPI.sets is set, but machines-api \(MA.version) is before 0.33.0, which admits the members of a set: unset it, or set it with version 0.33.0 or later (pins.cue)"
		}
		if Sets && !(Secrets && Roles && Path && Login) {
			_sets: "machinesAPI.sets needs secrets, appRoles, requestPath and login: a member reaches its root through the egress gateway in the mesh and the app plane's waypoint, and a person's groups come from the login token (pins.cue)"
		}
		let Creator = [if MA.creatorClient != _|_ {MA.creatorClient}, false][0]
		_creatorClient: "agrees with the version"
		if Creator && !(strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 34) {
			_creatorClient: "machinesAPI.creatorClient is set, but machines-api \(MA.version) is before 0.34.0, which takes a named client as a creator: unset it, or set it with version 0.34.0 or later (pins.cue)"
		}
		if Creator && !Login {
			_creatorClient: "machinesAPI.creatorClient needs login: the server tells a person's token from the client's by the login client's azp (pins.cue)"
		}
		let SetApps = [if MA.setApps != _|_ {MA.setApps}, false][0]
		_setApps: "agrees with the version"
		if SetApps && !(strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 35) {
			_setApps: "machinesAPI.setApps is set, but machines-api \(MA.version) is before 0.35.0, whose set members serve their root's other members and get its set secrets: unset it, or set it with version 0.35.0 or later (pins.cue)"
		}
		if SetApps && !Sets {
			_setApps: "machinesAPI.setApps needs sets: a member that serves is a member of a set (pins.cue)"
		}
		let Workers = [if MA.memberWorkers != _|_ {MA.memberWorkers}, false][0]
		_memberWorkers: "agrees with the version"
		if Workers && !(strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 36) {
			_memberWorkers: "machinesAPI.memberWorkers is set, but machines-api \(MA.version) is before 0.36.0, which runs a set's workers with its members: unset it, or set it with version 0.36.0 or later (pins.cue)"
		}
		if Workers && !SetApps {
			_memberWorkers: "machinesAPI.memberWorkers needs setApps: a worker is a serving member (pins.cue)"
		}
		let Owner = [if MA.ownerSetSecrets != _|_ {MA.ownerSetSecrets}, false][0]
		_ownerSetSecrets: "agrees with the version"
		if Owner && !(strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 42) {
			_ownerSetSecrets: "machinesAPI.ownerSetSecrets is set, but machines-api \(MA.version) is before 0.42.0, which gives a kind's members its root's owner set secrets only when its AppKind says so: unset it, or set it with version 0.42.0 or later (pins.cue)"
		}
		if Owner && !SetApps {
			_ownerSetSecrets: "machinesAPI.ownerSetSecrets needs setApps: the set secrets are setApps' (pins.cue)"
		}
		let Only = [if MA.claimObjectsOnly != _|_ {MA.claimObjectsOnly}, false][0]
		_claimObjectsOnly: "agrees with the version"
		if Only && !(strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 12) {
			_claimObjectsOnly: "machinesAPI.claimObjectsOnly is set, but machines-api \(MA.version) is before 0.12.0, whose claims render their own objects and which finds its apps by the labelled Namespaces: unset it, or set it once 0.12.0 has synced (pins.cue)"
		}
	}

	// oauth2Proxy is the login's in front of kagent's UI.
	oauth2Proxy: #Image

	// quay is Quay's release, its Redis, and the tag of its database's image.
	quay: {
		#Image
		postgresql: #Version
		redis:      #Image
	}

	// rustfs is the chart's version, the server's, the init container's busybox
	// tag, and the tag of rc, the client the register Job runs.
	rustfs: {
		version: #Version
		busybox: #Version
		rc:      #Version
	}

	// headlamp is ghcr.io/headlamp-k8s/headlamp's, a release of
	// kubernetes-sigs/headlamp (components/headlamp.cue). Its version keeps
	// the tag's v.
	headlamp: #Image

	// secretsManager is the holos-run/secrets-manager release.
	//
	// authorizationMode is the install's authorization mode from 0.22.0
	// (SecretsManager.rbac, components/secrets-manager.cue): annotations,
	// shadow or kubernetes, annotations where it is unset. It moves one step
	// at a time, in a change of its own (README.md, Secrets Manager RBAC,
	// Moving the mode). cue vet refuses any but annotations on a release
	// before 0.22.0, which has no modes, and shadow or kubernetes on a
	// holos-authenticator before 0.25.0, which has no Backend for the
	// console (PlatformAuthenticator.secretsManager).
	//
	// consoleRights is whose rights the console's ServiceAccount holds, the
	// release's console overlay of that mode (config/deploy/console/<mode>),
	// authorizationMode where it is unset. It is set only for a move between
	// shadow and kubernetes, to shadow while the mode is kubernetes, so the
	// ServiceAccount keeps or gets its rights on Namespaces and Secrets while
	// the mode moves without them (README.md, Secrets Manager RBAC, Moving
	// the mode). cue vet refuses any other value but the mode's.
	SM=secretsManager: {
		#Image
		authorizationMode?: "annotations" | "shadow" | "kubernetes"
		consoleRights?:     "annotations" | "shadow" | "kubernetes"

		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, SM.version)
		let A = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, HA.version)
		let Mode = [if SM.authorizationMode != _|_ {SM.authorizationMode}, "annotations"][0]
		_authorizationMode: "agrees with the versions"
		if Mode != "annotations" && !(strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 22) {
			_authorizationMode: "secretsManager.authorizationMode is \(Mode), but secrets-manager \(SM.version) is before 0.22.0, which has no authorization modes: unset it (pins.cue)"
		}
		if Mode != "annotations" && !(strconv.Atoi(A[1]) > 0 || strconv.Atoi(A[2]) >= 25) {
			_authorizationMode: "secretsManager.authorizationMode is \(Mode), but holos-authenticator \(HA.version) is before 0.25.0, which has no Backend for the console to call the Kubernetes API through as the person: unset it, or set it once 0.25.0 has synced (pins.cue)"
		}

		let Rights = [if SM.consoleRights != _|_ {SM.consoleRights}, Mode][0]
		_consoleRights: "agrees with the mode"
		if Rights != Mode && !(Mode == "kubernetes" && Rights == "shadow") {
			_consoleRights: "secretsManager.consoleRights is \(Rights), but the mode is \(Mode): the console's rights are the mode's, or shadow's while the mode is kubernetes, for a move between the two (README.md, Secrets Manager RBAC, Moving the mode): unset it (pins.cue)"
		}
	}

	// start is ghcr.io/holos-run/start's, the start page's server
	// (components/start), a release of holos-run/container-builder. Its
	// release is not a GitHub attestation, so cmd/verify-pins does not check
	// it: a bump checks the release's digests and their signature by the
	// Holos project co-signing key, digests.asc, and the image's cosign
	// signature at the digest, as that repository's README.md, Verify, says.
	start: #Image

	// substrate is the holos-run fork's commit, whose files
	// vendor/substrate/<commit> holds (go generate ./...,
	// cmd/vendor-substrate) and the substrate component renders from, the
	// version its images are published under, and their digests, which
	// components read as Substrate.
	substrate: {
		commit:  #Commit
		version: #Version
		digests: {
			"ate-idp-server":     #Digest
			ateapi:               #Digest
			atecontroller:        #Digest
			atelet:               #Digest
			atenet:               #Digest
			"ateworker-gvisor":   #Digest
			"ateworker-microvm":  #Digest
			"envoy-dataplane":    #Digest
			"kubernetes-secrets": #Digest
			"objectstore-plugin": #Digest
			podcertcontroller:    #Digest
		}
		// grpcurl is the image of every Job that calls the API.
		grpcurl: #Image
		// postgresql is the tag of substrate-db's image.
		postgresql: #Version
	}

	// toolhive is the release of the two charts and of three images, and the
	// registry API and the MCP server everything, with versions of their own.
	toolhive: {
		version: #Version
		charts: {
			crds:     #Digest
			operator: #Digest
		}
		digests: {
			operator:    #Digest
			proxyrunner: #Digest
			vmcp:        #Digest
		}
		registryAPI: #Image
		everything:  #Image
	}

	// temporal is the Temporal server the temporal component runs
	// (components/temporal.cue): the version of temporalio's temporal chart,
	// the server's release, which the chart's appVersion names and which is
	// also the admin tools' tag, the web UI's release, the tag the chart's
	// web.image names, the tag of the distro's server image,
	// ghcr.io/holos-run/temporal-server, <version>-holos.<n> (docs/forks.md,
	// Images), the index digests of the server's, the admin tools' and the
	// UI's images, and the tag of its database's image. Optional, as
	// only a cluster that names temporal pins it, and cue vet refuses one that
	// names it without this pin (clusters.cue).
	temporal?: {
		chart:   #Version
		version: #Version
		server:  =~"^[0-9]+\\.[0-9]+\\.[0-9]+-holos\\.[1-9][0-9]*$"
		ui:      #Version
		digests: {
			server:     #Digest
			adminTools: #Digest
			ui:         #Digest
		}
		postgresql: #Version
	}

	// temporalWorkerController is temporalio's temporal-worker-controller
	// the temporal-worker-controller and temporal-worker-controller-crds
	// components run (components/temporal-worker-controller.cue): version is
	// the release, without its v, the chart's appVersion and, with a v, the
	// image's tag; chart is the version of its two OCI charts, which have a
	// numbering of their own; digest is the image's index digest, and charts
	// the two charts' digests, for the reader, since holos pulls a chart by
	// version. Optional, as only a cluster that names the components pins
	// it, and cue vet refuses one that names them without this pin
	// (clusters.cue).
	temporalWorkerController?: {
		version: #Version
		chart:   #Version
		digest:  #Digest
		charts: {
			crds:       #Digest
			controller: #Digest
		}
	}

	// renderWorker is the render worker's image, ghcr.io/holos-run/render-worker
	// (components/render-worker.cue): version is images/render-worker/VERSION
	// as the Publish images workflow built it, the image's tag, and digest
	// its index digest from the run's summary (docs/forks.md, Images).
	// Optional, as only a cluster that names render-worker pins it, and cue
	// vet refuses one that names it without this pin (clusters.cue).
	renderWorker?: {
		version: #Version
		digest:  #Digest
	}

	// prPreviews is the PR previews controller's image,
	// ghcr.io/holos-run/pr-previews (components/pr-previews.cue): version is
	// images/pr-previews/VERSION as the Publish images workflow built it, the
	// image's tag, and digest its index digest from the run's summary
	// (docs/forks.md, Images). Optional, and the one switch of the
	// component: a cluster names pr-previews exactly where it sets this pin
	// (clusters.cue).
	prPreviews?: {
		version: #Version
		digest:  #Digest
	}

	// holosAPI is the Holos API server (components/holos-api.cue), from the
	// private holos-run/holos-api. config is the commit whose config/, the
	// api.holos.run CRDs, the writers' admission policy and the server's
	// RBAC, the component vendors in vendor/<config>/ (vendor.sh there).
	// enabled turns the component on: the cluster then names holos-api
	// (clusters.cue), and needs version and digest, the image's tag and its
	// index digest in the cluster's own Quay, holos-api/holos-api, which is
	// private and which the pin's presence alone makes (HolosAPI.registry).
	// So a pin with enabled false makes the organization to push the first
	// image to, and nothing else. Optional, as only a cluster that runs it
	// pins it.
	//
	// postgresql and valkey are the images of the API's own data services
	// (HolosAPI.dataServices, components/holos-api.cue): the tag of
	// ghcr.io/cloudnative-pg/postgresql a Postgres instance runs, and
	// docker.io/valkey/valkey's tag and index digest. Their major versions
	// are the only ones the API's instances take. A cluster that enables
	// holos-api and sets neither renders no data service graph.
	//
	// rustfs is docker.io/rustfs/rustfs's tag and index digest, the image of
	// each project's RustFS actor that holds the project's buckets
	// (HolosAPI.buckets). A cluster that enables holos-api, runs Substrate
	// and sets it serves buckets; without it CreateBucket is UNIMPLEMENTED.
	// Its version is the platform's own RustFS release (rustfs, above),
	// pinned here by digest, since Substrate takes an image only by digest.
	//
	// actorPlane says the pinned image serves the actors' plumbing
	// (HolosAPI.actors, components/holos-api.cue): the actor plane, which
	// answers each actor's in-project name and the bucket endpoint, the
	// actors' egress policies and the credential provider the egress
	// gateway calls. It needs buckets (rustfs), since it forwards through
	// the same router. False or unset renders none of it.
	//
	// layers says the pinned image serves layers that stacks share
	// (HolosAPI.layers, components/holos-api.cue): --serve-layers, the
	// registries a layer's images may come from, the grant to read the
	// worker pods' logs and the platform's layer kinds. It needs the actor
	// plane, which the layers' in-project names and egress go through.
	// False or unset renders none of it.
	//
	// stacks says the pinned image serves stacks (HolosAPI.stacks,
	// components/holos-api.cue): --serve-stacks, --stack-domain, the
	// platform's stack kinds and the route of the stacks zone to the actor
	// plane. It needs layers, which the stacks are made on. False or unset
	// renders none of it.
	//
	// gate says the pinned image serves the stacks' request path
	// (HolosAPI.gate, components/holos-api.cue): the sign-in gate on the
	// stacks' hosts with its own confidential Keycloak client, and sleep
	// and wake. It needs stacks. False or unset renders none of it, and the
	// actor plane answers a stack's host 404.
	//
	// claude says the pinned image serves graph-backed kinds (the Kind's
	// graph, holos-run/holos-api e42ce5c), and the cluster takes kagent: the
	// platform's Claude kinds, claude-tools, claude-workspace and
	// claude-agent, and their KRO graphs (HolosAPI.claude,
	// components/holos-api.cue). It needs stacks. False or unset renders none
	// of it.
	holosAPI?: {
		config:      #Commit
		enabled:     bool
		version?:    #Version
		digest?:     #Digest
		postgresql?: #Version
		valkey?:     #Image
		rustfs?:     #Image
		actorPlane?: bool
		layers?:     bool
		stacks?:     bool
		gate?:       bool
		claude?:     bool
		// staticSites is the static site server's image, tag and index
		// digest, in the cluster's own Quay (HolosAPI.staticSites). Setting
		// it installs what static sites need on the cluster: the pinned
		// holos-api must serve them, with gate true.
		staticSites?: #Image
		// impersonation says the pinned image writes a request's records
		// as the request's caller (--kubernetes-backend-url), through the
		// authenticator's Backend of the Holos API
		// (PlatformAuthenticator.holosAPI), which then renders, and that
		// the vendored config's writers' policy admits such a write.
		// False or unset writes them as the server's ServiceAccount.
		impersonation?: bool
	}

	// capabilities is the commit of the private holos-run/capabilities whose
	// config/ the component capabilities vendors (components/capabilities.cue):
	// the kinds of capabilities.holos.run, their roles, their rules and the
	// definition of each capability. enabled turns the component on: the
	// cluster then names capabilities, and needs holos-api. Optional, as only a
	// cluster that runs it pins it.
	capabilities?: {
		config:  #Commit
		enabled: bool
		// worker is the image of the Temporal worker, capabilities-worker,
		// in the cluster's own Quay (Capabilities.registry). Unset, no worker
		// runs. It needs the system Temporal instance (clusters.cue).
		worker?: #Image
		// controller is the image of capabilities-controller, which makes the
		// workloads real on Agent Substrate, in the same Quay. Unset, nothing
		// does. It needs Substrate and its shim (clusters.cue).
		controller?: #Image
		// postgresql and valkey are the images of the databases' and the caches'
		// servers (Capabilities.data): the tag of
		// ghcr.io/cloudnative-pg/postgresql, whose major version is the one that a
		// Database may ask for, and docker.io/valkey/valkey's tag and index digest.
		// Each is set exactly where in-cluster is the provider (clusters.cue). A
		// new major version of PostgreSQL does not move the databases that are
		// there, so do not change it while there is one.
		postgresql?: #Version
		valkey?:     #Image
	}

	// trustManager is the chart's version, its image's, and the public CA
	// package its Bundles can include.
	trustManager: {
		#Image
		packages: #Image
	}
}

// pins is the collection, keyed by cluster.
pins: [string]: #Pins

// pinned has no entry, since every cluster sets every pin: an entry for one
// left unset conflicts here, which is what names the cluster and the pin. CUE's
// own required fields do not, since cue vet reports a field left unset as an
// incomplete instance, unnamed. A pin is unset when it still takes a value of
// its shape that no pin has.
pinned: [string]: "set in the cluster's file"

let Unset = "unset" | "sha256:\(strings.Repeat("0", 64))" | strings.Repeat("0", 40)

for C, P in pins for A, PA in P {
	if (PA & Unset) != _|_ {
		pinned: "\(C).\(A)": "unset"
	}
	if (PA & {...}) != _|_ for B, PB in PA {
		if (PB & Unset) != _|_ {
			pinned: "\(C).\(A).\(B)": "unset"
		}
		if (PB & {...}) != _|_ for D, PD in PB {
			if (PD & Unset) != _|_ {
				pinned: "\(C).\(A).\(B).\(D)": "unset"
			}
			if (PD & {...}) != _|_ for E, PE in PD {
				if (PE & Unset) != _|_ {
					pinned: "\(C).\(A).\(B).\(D).\(E)": "unset"
				}
			}
		}
	}
}
