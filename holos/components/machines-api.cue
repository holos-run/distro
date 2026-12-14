package holos

import (
	"list"
	"regexp"
	"strconv"

	providerapps "go.holos.run/distro/holos/providers/apps"
)

// MachinesAPI names machines-api (the Machines_Service_On_Marina planning
// project), a Go server from holos-run/machines-api that answers a stock fly
// CLI on the cluster: the release the machines-api component runs, its
// namespace and host, the issuer and audience of the tokens it accepts, and
// the ServiceAccount an app's token must be for. Only marina and shipyard
// take the component (clusters.cue).
//
// MachinesAPI is the machinesAPI provider (components/providers.cue, the
// Deployment_Provider_Interface planning project): the closed definition
// #MachinesAPI, which embeds the provider core (providers/apps), so a
// misspelled key fails cue vet. Its name is the provider's, machinesAPI
// (components/providers.cue); server is the name of the server's own
// objects, machines-api. Beside the server's facts it holds what the core
// asks of a provider, its platform and its labels, from those facts, and
// #Kind, the part each of its app kinds holds (components/app-kinds.cue).
//
// The core is imported as providerapps, since apps is a field here.
MachinesAPI: #MachinesAPI

#MachinesAPI: {
	providerapps.#Provider

	// version is the machines-api release, and image its distroless nonroot
	// image, the tag kept for the reader and the index digest the tag pointed
	// to. From v0.24.0 holos-run/machines-api-release publishes it, with the
	// digest in its GPG-signed `digests`; a person commits the digest to the
	// cluster's pins (pins/<cluster>.cue, machinesAPI).
	version: Cluster.pins.machinesAPI.version
	image:   "ghcr.io/holos-run/machines-api:v\(version)@\(Cluster.pins.machinesAPI.digest)"

	// namespace holds the server. It is in the mesh, as the Secrets
	// Manager's is: the ingress gateway reaches it over HBONE. It carries
	// Substrate.api.access, which Substrate's API server admits a namespace's
	// pods by, for the item that makes each Machine an actor
	// (machines-onto-substrate-actors).
	namespace: "machines-api"
	server:    "machines-api"
	// port is the server's plain HTTP port, behind the ingress gateway, which
	// terminates TLS.
	port: 8080

	// host is the one name the CLI's every plane points at, the Machines API,
	// uiex, GraphQL and the registry paths: machines-api.<ingressDomain>
	// (interview Q24), on the shared HTTPS listener.
	host: IngressGateway.hosts."machines-api"
	url:  "https://\(host)"

	// domain is the apps' zone under the cluster's ingress domain,
	// app.<ingressDomain>, as the Substrate shim's is ate.<ingressDomain>
	// (AteGateway): each app answers at <app>.app.<ingressDomain>, on a
	// listener of the ingress Gateway's own, apps (IngressGateway.listeners),
	// with a wildcard certificate of its own, never beside the platform's
	// services on the shared HTTPS listener. label is reserved
	// (Projects.reserved), since a claim named app would have the same zone.
	label:    "app"
	domain:   "\(label).\(IngressGateway.domain)"
	wildcard: "*.\(domain)"

	// appDomain is the domain each app answers in, the apps' zone (interview
	// Q15, amended for a zone of the apps' own). The server reports
	// <app>.<appDomain> as the app's hostname, which fly status prints.
	appDomain: domain

	// parentRef attaches an HTTPRoute in the server's namespace to the apps'
	// listener, the provider's own (platform.gateway), which admits the
	// routes of the provider's namespace alone (components/ingress-gateway).
	parentRef: {
		group:       "gateway.networking.k8s.io"
		kind:        "Gateway"
		namespace:   IngressGateway.namespace
		name:        IngressGateway.name
		sectionName: platform.gateway.listener
	}

	// platform is what the platform gives machines-api on the cluster, as
	// the provider interface names it (#Platform, providers/apps). The
	// platform reads these, not the fields above, where it serves every
	// enabled provider (ProviderPlatforms, components/providers.cue):
	//
	//   - gateway: the apps' listener on the ingress Gateway, apps, and the
	//     apps' zone, app.<ingress domain> (label, domain), which the
	//     ingress-gateway component renders with its wildcard certificate,
	//     and whose label no claim may take (Projects.reserved);
	//   - namespace: the server's own, machines-api, the only namespace
	//     whose routes the listener admits;
	//   - appNamespaces: the label the server finds its apps' Namespaces by,
	//     machines.holos.run/app (claimObjects.appLabel), with no prefix,
	//     since an app's namespace is the claim's name;
	//   - login: the server's own audience, which every token it accepts
	//     carries, and which the login client emits as its own (login);
	//   - substrate: its principal, editor of each opted-in claim's
	//     atespace, and, where it is on the apps' request path
	//     (requestPath), its pod certificate's SPIFFE ID (spiffeID), which
	//     the Substrate router's allowed list takes;
	//   - appKindType: the AppKind its kinds render as (AppKinds,
	//     components/app-kinds.cue).
	let Namespace = namespace
	let Audience = audience
	let Principal = principal
	let SpiffeID = spiffeID
	let RequestPath = requestPath
	let Group = group
	platform: {
		gateway: {
			listener: IngressGateway.listeners.apps
			zone:     label
		}
		namespace: Namespace
		appNamespaces: {
			label:  claimObjects.appLabel
			prefix: ""
		}
		login: audience: Audience
		substrate: {
			principal: Principal
			if RequestPath {
				identity: SpiffeID
			}
		}
		appKindType: {
			apiVersion: "\(Group)/v1alpha1"
			kind:       "AppKind"
			plural:     "appkinds"
		}
	}

	// labels are the provider's capability labels (interview Q10, Q10a),
	// each where the pinned release serves it on the cluster: sets of
	// related claims (sets), a Machine woken on a request and suspended
	// when idle (requestPath), a named platform client as a creator
	// (creatorClient), compose containers with their images copied into
	// the app's organization (imageCopy), and credentials the egress
	// gateway puts into a Machine's requests (credentials). A consumer
	// selects providers on a key existing (apps.#Select). They are read in
	// CUE alone: a provider has no object of its own to carry them, and
	// each of its app kinds carries its own (AppKinds).
	labels: {
		if sets.enabled {"capability.holos.run/sets": "true"}
		if requestPath {"capability.holos.run/sleep-wake": "true"}
		if creatorClient.enabled {"capability.holos.run/creator-clients": "true"}
		if imageCopy.enabled {"capability.holos.run/compose-containers": "true"}
		if credentials.enabled {"capability.holos.run/egress-credentials": "true"}
	}

	// issuer is the iss of the tokens the server accepts: the cluster's
	// ServiceAccount issuer, which on marina is the control plane endpoint,
	// https://api.marina.bank.internal:6443 (interview Q23, Q25). The server
	// verifies a token against the issuer's discovery document and JWKS, as
	// Substrate's API server does (components/substrate): with the pod's own
	// ServiceAccount mount, ca.crt to trust the API server's certificate and
	// the token as the bearer of calls to the issuer's own host, and no
	// other, since Talos has anonymous auth off and discovery answers 401
	// without one.
	issuer: Cluster.serviceAccountIssuer

	// audience is the server's own, the aud every token must carry, which
	// `kubectl machines token` asks the TokenRequest API for.
	audience: server

	// appServiceAccount is the one ServiceAccount name the server accepts a
	// token for (interview Q26). A claim that opts in renders a
	// ServiceAccount of this name in its namespace
	// (a-claim-opts-in-to-the-machines-api); the token's namespace is the app
	// it may act on.
	appServiceAccount: "\(server)-app"

	// principal is the server's own ServiceAccount as Substrate's access
	// policies write a member, with the user: prefix. A claim that opts in
	// makes it editor of the claim's atespace and of no other
	// (components/project, interview Q6).
	principal: "user:system:serviceaccount:\(namespace):\(server)"

	// group is the API group of the server's own kinds, Release and Machine,
	// which its repository ships as CRDs (the project's section 5), and
	// resources their plural names, which the Role an opted-in claim grants
	// the server names. Neither kind is on a claim's list (#ProjectKinds,
	// manifests.cue), which its AppProject allows, so only the server writes
	// them.
	group: "machines.holos.run"
	kinds: ["Release", "Machine"]
	resources: ["releases", "machines"]

	// appSecret is the one Secret in an opted-in claim's namespace that holds
	// the app's secrets (the project's section 8).
	// The project component renders it, Opaque and with no data, so it
	// exists before the server writes to it, and the server may only get,
	// update and patch it by name: a Secret's type is immutable, so it can
	// never become a ServiceAccount token Secret. Its name is in the root
	// (#MachinesAPISecret, collections.cue), since the claim's registry entry
	// names it too.
	appSecret: #MachinesAPISecret

	// organization is the slug of the one organization the server answers
	// flyctl's organization calls with: the cluster's name.
	organization: Cluster.name

	// region is the cluster's one region (#Cluster.region), its code and its
	// name, which the server lists for fly platform regions, answers every
	// placement fly launch asks for with, and reports on each Machine:
	// MACHINES_API_REGION and MACHINES_API_REGION_NAME. Absent on a cluster
	// with none, and then the server names no region.
	if Cluster.region != _|_ {
		region: Cluster.region
	}

	// initImage is the init helper's image of the same release,
	// machines-init, by its own index digest (pins/<cluster>.cue,
	// machinesAPI.initDigest), which every actor mounts as a read-only image
	// volume and runs as its command (machines-onto-substrate-actors). A
	// release from before the helper execs an entrypoint has no digest to
	// pin, and until a cluster pins one the server is not pointed at
	// Substrate and answers no Machine call (substrate, below).
	if Cluster.pins.machinesAPI.initDigest != _|_ {
		initImage: "ghcr.io/holos-run/machines-init:v\(version)@\(Cluster.pins.machinesAPI.initDigest)"
	}

	// substrate is how the server reaches Substrate's Control API, where each
	// Machine is an actor in its app's atespace, as the atespace hook Job does
	// (#AteAPIJob, components/ate-api-job.cue): the API's Service, with the
	// pod's own ServiceAccount token projected for the API's audience, and the
	// trust bundle of the servicedns signer, which signed the API server's
	// certificate, both in dir. The server's principal is editor of each
	// opted-in claim's atespace and of no other (principal, above).
	substrate: {
		address:   "\(Substrate.api.host):\(Substrate.api.port)"
		dir:       "/var/run/ate/api"
		tokenFile: "token"
		caFile:    "ca.pem"
		token:     "\(dir)/\(tokenFile)"
		ca:        "\(dir)/\(caFile)"
	}

	// requestPath is whether the server is on each app's request path
	// (the-request-path-wake-and-idle-suspend, interview Q9, Q15, Q21): it
	// answers <app>.<appDomain> on the apps' listener, checks the app's
	// token, picks or wakes a Machine and forwards the request to
	// Substrate's router under its own identity, and suspends a Machine
	// left idle. Only with the Substrate wiring (initImage) and on a cluster
	// whose pins set machinesAPI.requestPath, from the release that serves
	// it; until then nothing below renders and the route, the router's
	// allowed list and the pod are as they were.
	requestPath: bool | *false
	if Cluster.pins.machinesAPI.requestPath != _|_ && Cluster.pins.machinesAPI.initDigest != _|_ {
		requestPath: Cluster.pins.machinesAPI.requestPath
	}

	// workerLogs is where the server reads the Machines' output for fly logs
	// (fly-logs-from-the-worker-log-stream): Substrate has no call that
	// returns an actor's output, and its worker writes each line an actor
	// prints to the worker pod's own stdout, labelled with the actor. The
	// server follows the logs of the platform gVisor pool's worker pods,
	// which every Machine runs on (workerSelector, below), by the label
	// ate-controller puts on each pod of a pool, ate.dev/worker-pool, and
	// their one container, worker (cmd/atecontroller,
	// internal/controllers/workerpool_apply.go, at the fork's pin), and keeps
	// the lines of the Machines it made.
	//
	// grant is whether the service holds the grant to read the worker
	// pods' logs in the pool's namespace, which lets it read every pod's log
	// there, every tenant's actors' output among them: with the Substrate
	// wiring (initImage, from initDigest). A release that does not read them ignores the
	// grant. enabled is whether the server is pointed at them, on a cluster
	// whose pins set machinesAPI.workerLogs, from the release that reads
	// them; until then the Deployment is as it was.
	//
	// byPool is whether the server picks the pools itself, on a cluster
	// whose pins set machinesAPI.workerPools, from the release that does
	// (security-the-service-reads-every-tenants-worker-logs): it follows
	// the pods of the WorkerPools in namespace whose labels match
	// workerSelector, as Substrate's scheduler matches it, so selector is
	// not rendered, and the grant is list on pods, get on pods/log and list
	// on workerpools.ate.dev. Before it the server follows selector, and
	// the grant is get and list on pods and get on pods/log. Neither can be
	// narrowed to the gVisor pool's pods: RBAC has no label selector, and
	// resourceNames would need the pods' names, which the pool's
	// ReplicaSet generates.
	workerLogs: {
		namespace: Substrate.workerPool.namespace
		selector:  "ate.dev/worker-pool=\(Substrate.workerPool.name)"
		container: "worker"
		role:      "\(server)-worker-logs"
		grant:     Cluster.pins.machinesAPI.initDigest != _|_
		enabled:   bool | *false
		if Cluster.pins.machinesAPI.workerLogs != _|_ && grant {
			enabled: Cluster.pins.machinesAPI.workerLogs
		}
		byPool: bool | *false
		if Cluster.pins.machinesAPI.workerPools != _|_ {
			byPool: Cluster.pins.machinesAPI.workerPools
		}
		rules: [...]
		if !byPool {
			rules: [
				{apiGroups: [""], resources: ["pods"], verbs: ["get", "list"]},
				{apiGroups: [""], resources: ["pods/log"], verbs: ["get"]},
			]
		}
		if byPool {
			rules: [
				{apiGroups: [""], resources: ["pods"], verbs: ["list"]},
				{apiGroups: [""], resources: ["pods/log"], verbs: ["get"]},
				{apiGroups: ["ate.dev"], resources: ["workerpools"], verbs: ["list"]},
			]
		}
	}

	// secrets is how an app's secrets reach its Machines
	// (secrets-and-the-init-helper, the project's section 8). The values rest
	// in the app's one Secret (appSecret). At each cold boot the init helper
	// calls the server's secrets listener, a port of its own on the
	// Service, at url, the Service's in-cluster name, through Substrate's
	// egress gateway: the server writes an http rule for host and port into
	// every actor's egress policy, whose effect replaces the helper's
	// Authorization header with a JWT Substrate mints for the actor, for
	// audience. The server verifies it against Substrate's actor JWT issuer
	// (Substrate.issuer, ate-idp-server), whose certificate is the servicedns
	// signer's, with the live bundle it already mounts for the API
	// (substrate.ca), and answers the actor's own app's secrets alone.
	//
	// The name is the Service's full name, so the gateway's resolver need
	// not apply a search domain.
	//
	// The gateway, atenet-egress in ate-system, is outside the mesh, and
	// the egress rule is plain http (an https rule would need the fork to
	// trust a private CA upstream), so the leg from the gateway to the
	// server would cross the node network in cleartext, with the values and
	// the actor's JWT, since the cluster's CNI does not encrypt. So with
	// secrets on the substrate component enrolls the gateway's pods, and
	// only those, in ambient (egressInMesh): ztunnel carries that leg over
	// HBONE with mutual TLS under the gateway's mesh identity,
	// egressPrincipal. The machines-api component then denies port 8081 to
	// every caller but that identity, plaintext ones included, as Istio's
	// own STRICT mode is a deny of every connection with no identity.
	//
	// The gateway keeps working enrolled: it is no hostNetwork pod; its
	// inbound from the workers is its own mutual TLS on 443, which ztunnel
	// passes through as it comes from outside the mesh, and which the
	// NetworkPolicies still see on 443; its outbound to the internet and to
	// ate-api-server, outside the mesh, passes through ztunnel with the
	// pod's own address, which those NetworkPolicies admit by its label;
	// and its listeners, 443, 15090 and the loopback admin on 15000, are
	// none of the ports ztunnel takes in the pod (15001, 15006, 15008,
	// 15053). Nothing in the mesh calls the gateway, so ate-system's
	// default deny of ingress, which also refuses HBONE on 15008, breaks
	// nothing. What changes: every actor's egress to a workload in the mesh
	// now arrives over HBONE as the gateway's identity rather than as
	// plaintext, so a policy that admits that identity admits every
	// actor's egress, and the one here names port 8081 alone.
	//
	// enabled on a cluster whose pins set machinesAPI.secrets, from the
	// release that serves them, with its initDigest; until then nothing
	// below renders and the Service and the pod are as they were.
	secrets: {
		enabled: bool | *false
		if Cluster.pins.machinesAPI.secrets != _|_ && Cluster.pins.machinesAPI.initDigest != _|_ {
			enabled: Cluster.pins.machinesAPI.secrets
		}
		port:     8081
		host:     "\(server).\(namespace).svc.cluster.local"
		url:      "http://\(host):\(port)"
		issuer:   Substrate.issuer
		audience: "\(server)-secrets"

		egressInMesh:    enabled
		egressPrincipal: "\(Istio.trustDomain)/ns/\(Substrate.namespace)/sa/atenet-egress"
	}

	// registryFront is the server's front of the registry
	// (the-registry-front-with-a-robot, the project's section 8, interview
	// Q10, Q19): fly deploy --local-only has the laptop's Docker daemon push
	// <host>/<app>:deployment-<ULID> as user x with the app's token, the one
	// credential flyctl offers a registry, and the server passes the push to
	// the app's repository in its claim's Quay organization with a robot of
	// that organization. The robot is holos-controller's: an opted-in
	// claim's Organization declares it (spec.robot, components/project),
	// with role write, and the controller makes it in Quay, grants it write
	// on every repository of the organization, and writes its credential to
	// the Secret secret names in the server's namespace,
	// kubernetes.io/dockerconfigjson with the keys registry, username and
	// token, which the server reads. The controller writes there only where
	// a security.holos.run ReferenceGrant in this namespace names that
	// Secret, from Organization in the claim's namespace (components/project
	// renders it with the claim), and the server may get those Secrets by
	// name and no other (role, components/machines-api). Each claim's robot
	// reaches only its own organization, so a token for one app pushes to
	// no other's.
	//
	// enabled on a cluster whose pins set machinesAPI.registryFront, from
	// the release that fronts the registry, with its initDigest and a
	// holos-controller that makes robots (pins.cue); until then nothing below
	// renders, and the Organizations, the namespace and the pod are as they
	// were.
	registryFront: {
		enabled: bool | *false
		if Cluster.pins.machinesAPI.registryFront != _|_ && Cluster.pins.machinesAPI.initDigest != _|_ {
			enabled: Cluster.pins.machinesAPI.registryFront
		}

		// robot is the robot's short name in each claim's organization;
		// Quay names it <claim>+machines_api.
		robot: "machines_api"
		role:  "write"
		// secretPrefix and the claim's name are the robot Secret's name,
		// robot-<claim>; secretPattern is that name as the server reads it
		// (-robot-secret), {app} the claim.
		secretPrefix:  "robot-"
		secretPattern: "\(secretPrefix){app}"
		// rbac is the Role that lets the server get the robot Secrets.
		rbac: "\(server)-robots"
	}

	// appRoles is who reaches each app's name, <app>.<appDomain>, and what
	// they may do there (people-reach-the-app-by-their-project-role, the
	// project's sections 3 and 7): a person signs in, and their role in the
	// app's project claim decides. The roles are the claim's Keycloak groups
	// as full paths in the ID token's groups claim, which the claim's owners,
	// editors and viewers render: all three read, with reads, and owners and
	// editors also change, with every other method. A realm user with none
	// of the three is refused with 403 RBAC: access denied and a request ID;
	// a request with no session is sent to Keycloak. The groups of one claim
	// open that claim's app and no other, and /platform/owners opens none
	// unless the person has a role in the claim too: least privilege, the
	// pattern Planboard_On_Holos interview Q17 set with Morgan.
	//
	// The pieces, all in the server's namespace, where every app's name
	// already goes, and so out of reach of a claim's owner:
	//
	//   - For each opted-in claim (claims), a route for its app's host alone
	//     to a sign-in proxy of its own, an oauth2-proxy, which signs a person
	//     in with a public Keycloak client of its own, with PKCE, whose one
	//     redirect URI is the app's callback. A client per app, not one for
	//     every app: an app's owner runs script on the app's name, can start a
	//     sign-in with the app's callback and its own PKCE, read the code a
	//     person's single sign-on session returns there, and redeem it, since
	//     a public client needs no secret. The ID token that gets is for that
	//     app's client, which opens no other app: the waypoint takes a token
	//     on an app's host only for that app's client or for kubectl, and
	//     only from that app's proxy. The proxy admits any realm user and
	//     leaves the decision to the waypoint.
	//   - service, the server's app plane, a second Service on port, every
	//     proxy's upstream, with the waypoint. The API's Service is left
	//     without one, since flyctl's ServiceAccount tokens would fail the
	//     realm's RequestAuthentication. The server refuses an app's name on
	//     the API's port, so the app plane has no way around the waypoint.
	//   - waypoint, which checks the person's ID token against the realm and
	//     admits each claim's roles to its own app's host, from that app's
	//     proxy's mesh identity alone, with a token for that app's client or
	//     kubectl's, the token a person signs in to kubectl with and curl
	//     sends as a bearer.
	//   - The mesh policy: ztunnel admits the app plane's port from the
	//     waypoint alone, and the proxies' port from the ingress gateway
	//     alone, so a pod in another claim's namespace cannot go past sign-in.
	//
	// enabled on a cluster whose pins set machinesAPI.appRoles, with
	// requestPath, from the release that serves the app plane (0.11.0); until
	// then nothing below renders and the route, the Service and the pod are
	// as they were.
	appRoles: {
		// N is the server's name, which the names below build on.
		let N = server

		enabled: bool | *false
		if Cluster.pins.machinesAPI.appRoles != _|_ && requestPath {
			enabled: Cluster.pins.machinesAPI.appRoles
		}

		// port is the app plane's, on the pod and on service.
		port:    8082
		service: "\(N)-apps"
		// upstream is service as every proxy dials it: ztunnel sends what is
		// dialed there to the waypoint.
		upstream: "http://\(service).\(namespace).svc.\(Cluster.network.dnsDomain):\(port)"

		// proxyPort is every sign-in proxy's, and proxyPods the labels all
		// their pods carry, which ztunnel's policy for them selects.
		proxyPort: 4180
		proxyPods: {
			"app.kubernetes.io/name":    "oauth2-proxy"
			"app.kubernetes.io/part-of": N
		}

		waypoint: {
			name:      "\(N)-waypoint"
			class:     "istio-waypoint"
			principal: "\(Istio.trustDomain)/ns/\(namespace)/sa/\(N)-waypoint"
			ref: {
				group: "gateway.networking.k8s.io"
				kind:  "Gateway"
				name:  "\(N)-waypoint"
			}
		}

		// reads are the methods a viewer may use.
		reads: ["GET", "HEAD", "OPTIONS"]

		// claims are the opted-in claims on the cluster, each with its app's
		// host as the policy matches it, bare and with the HTTPS port, as
		// the shim's rules do; its callback; its own client, and the
		// audiences the waypoint takes on its host; its sign-in proxy,
		// signin-<claim>, whose name fits a Service's 63 since a claim's
		// is at most 54; and its role groups as the groups claim carries
		// them.
		claims: {
			for APP in apps {(APP): #AppClaim & {app: APP}}
		}

		// #AppClaim is one opted-in claim's entry in claims from the app's
		// name alone, so that the claim's render (#ClaimRender,
		// components/project/claim.cue) builds it for a claim outside the
		// collection too, such as the placeholder (#ClaimPlaceholder,
		// collections.cue).
		#AppClaim: {
			app: string
			let APP = app
			host: "\(APP).\(appDomain)"
			hosts: [host, "\(host):443"]
			callback: "https://\(host)/oauth2/callback"
			client:   "\(N)-\(APP)"
			audiences: [client, Keycloak.clients.kubectl]
			// policy is the name of the claim's own
			// AuthorizationPolicy and RequestAuthentication on the
			// waypoint (claimObjects), which no name of the shared
			// objects here can take.
			policy: "app-\(APP)"
			proxy: {
				name:      "signin-\(APP)"
				cookie:    "signin-\(APP)-cookie"
				principal: "\(Istio.trustDomain)/ns/\(namespace)/sa/signin-\(APP)"
				pods: proxyPods & {"app.kubernetes.io/instance": "signin-\(APP)"}
			}
			owner: (#ProjectRoleGroupPath & {project: APP, role: "owner"}).claim
			editor: (#ProjectRoleGroupPath & {project: APP, role: "editor"}).claim
			viewer: (#ProjectRoleGroupPath & {project: APP, role: "viewer"}).claim
		}

		// audiences are every client's and kubectl's, the audiences the
		// waypoint's RequestAuthentication takes; the policy narrows them to
		// one app's on each host.
		audiences: list.SortStrings(list.Concat([[for _, C in claims {C.client}], [Keycloak.clients.kubectl]]))
	}

	// login is a person's sign-in to the service, for a member of the
	// organization who has no app yet (kubectl-machines-login-for-a-person-with-no-app,
	// the Claim_Records_On_KRO project's section 3): `kubectl machines login
	// --server <url>` reads the server's discovery document, runs the device
	// flow against the realm for client, and caches the access token, which
	// the server accepts beside an app's ServiceAccount token, told apart by
	// its iss.
	//
	//   - client is the realm's public client machines-api, the service's own,
	//     so the service never receives a token the Kubernetes API accepts
	//     (kubectl's). The device grant, and the standard flow with one
	//     redirect, the web view's callback, only where webView is set.
	//     PKCE S256, as on every public client the controller makes,
	//     which Keycloak applies to the device grant too, and the plugin
	//     sends. Full scope off, so the realm's roles scope adds no other
	//     client, account among them, to aud, and the audience mapper puts
	//     machines-api there: the access token's aud is machines-api alone,
	//     which the server checks exactly, with its azp the client. No other
	//     client may emit that audience, and none does: no person holds a
	//     role of this client. Its access token lives lifespan, an hour,
	//     enough for a fly launch: flyctl reads FLY_API_TOKEN once and never
	//     refreshes it. The realm's groups scope puts the person's groups in
	//     it, by full path.
	//   - group is /platform/members (Keycloak.groups.members), whose members
	//     are the cluster's providers.machinesAPI.organizationMembers, and
	//     member is the server's CEL expression that tests for it.
	//
	// enabled on a cluster whose pins set machinesAPI.login, which pins.cue
	// checks against the two releases.
	login: {
		enabled: bool | *false
		if Cluster.pins.machinesAPI.login != _|_ {
			enabled: Cluster.pins.machinesAPI.login
		}

		// client is the login client's ID, the provider's login audience
		// (platform.login): the Client sets ownAudience, whose audience
		// mapper puts its own ID in aud (components/machines-api).
		client:   platform.login.audience
		issuer:   Keycloak.issuer
		lifespan: "1h"
		// caFile is the private root, which the realm's certificate chains
		// to, mounted with the Substrate wiring (OnSubstrate).
		caFile: registryCAFile
		group:  Keycloak.groups.members
		member: "has(claims.groups) && \"\(group.path)\" in claims.groups"
		// webView is whether the server serves a person's apps and
		// Machines in a browser at /ui/, behind the realm's sign-in with
		// client by the authorization code grant with PKCE: the client then
		// takes the standard flow, with callback its one redirect URI, and
		// the server -web-redirect-url. A browser that opens the service's
		// root with no token is sent there.
		webView: bool | *false
		if Cluster.pins.machinesAPI.webView != _|_ {
			webView: Cluster.pins.machinesAPI.webView
		}
		callback: "\(url)/ui/callback"
		// members are the group's members, by email, each a person with a
		// login on the cluster: an email that is not one fails here.
		let ByEmail = {for _, A in Projects.accounts {(A.email): A}}
		members: [for EMAIL, _ in Cluster.providers.machinesAPI.organizationMembers {ByEmail[EMAIL].email}]
	}

	// creatorClient is the named platform client machines-api takes as a
	// creator (the Preview_Environments planning project, interview Q25,
	// the previews-worker creator; ADR 0002, Amendment 2026-12-05): the
	// confidential Keycloak client previews-worker, with a service account
	// and the client credentials grant, whose access token's aud is the
	// login client's, machines-api, alone, and whose azp is its own. It
	// creates the records of the kinds whose AppKind names it in creators
	// (AppKinds, components/app-kinds.cue), and those alone, and owns them:
	// it deploys to them, sets their secrets and destroys them, and a
	// person is refused each, "<app> is deployed by <title>". The owners
	// and editors of project join the roots it makes, and its people see
	// their members.
	//
	//   - claim is the workflows' static claim (the item
	//     workflows-build-and-retire-a-persistence-layer), on cluster, the
	//     one cluster that runs Temporal. The project component renders the
	//     Client in that claim's namespace on that cluster, where
	//     holos-controller delivers its secret, and nowhere else
	//     (components/project/claim.cue), so the claim's workers alone
	//     mint its token. Until a claim of that name lands there nothing is
	//     rendered.
	//   - issuer is the realm of cluster, which issues the token. Where it
	//     is another cluster's, the server trusts that cluster's private
	//     root for its discovery and keys (ClusterRoots, cluster-roots.cue),
	//     and the server's app-record admission takes the client's records
	//     with that issuer (components/project/app_admission.cue).
	//
	// enabled on a cluster whose pins set machinesAPI.creatorClient, which
	// pins.cue checks against the release, 0.34.0, and login, whose client
	// tells a person's token from the client's by azp.
	creatorClient: {
		enabled: bool | *false
		if Cluster.pins.machinesAPI.creatorClient != _|_ {
			enabled: Cluster.pins.machinesAPI.creatorClient
		}
		name:    "previews-worker"
		claim:   "previews"
		cluster: "shipyard"
		// project is the claim on marina whose owners and editors join the
		// roots the client makes, and whose people see their members:
		// machines-api reads its role groups from marina's realm, where the
		// claim claim, on shipyard alone since it opts in to Temporal,
		// has none (projects/previews-team.cue).
		project:  "previews-team"
		title:    "the layer workflow"
		audience: login.client
		let RealmCluster = cluster
		issuer: (Keycloak.#IssuerOf & {cluster: RealmCluster}).out
		// peer is whether the realm is another cluster's, whose root the
		// server mounts from caConfigMap at caDir.
		peer:        cluster != Cluster.name
		caConfigMap: "machines-api-creator-client-ca"
		caDir:       "/etc/creator-client-ca"
		caFile: [if peer {"\(caDir)/ca.crt"}, registryCAFile][0]
		// kinds are the record plurals of the kinds whose creators name the
		// client, the only records app-record takes with its issuer
		// (components/project/app_admission.cue).
		// The kinds of managed data service whose creators name it
		// (DataServices, components/data-services.cue) are among them.
		kinds: list.Concat([
			[for _, K in AppKinds if K.provider == "machinesAPI" if list.Contains(K.creators, name) {K.record.plural}],
			[for _, K in DataServices.kinds if list.Contains(K.creators, name) {K.record.plural}],
		])
		// username is the client's service account user in the realm,
		// whom the client's records name as their creator.
		username: "service-account-\(name)"
		// lifespan is the client's access token's: 15 minutes, as a
		// Temporal worker's, which the worker mints again for each fly run.
		lifespan: "15m"

		// worker is the layer workflows' Temporal worker (the item
		// workflows-build-and-retire-a-persistence-layer; holos-run/previews),
		// which the project component renders as a WorkerDeployment in the
		// claim's namespace on cluster, beside the Client
		// (components/project/claim.cue). The claim's ownerAccess is view, so
		// its people cannot write one, and a claim's own manifests may not
		// hold one: the platform renders it.
		//
		//   - target is the cluster whose machines-api takes the client,
		//     treasury, where the demo's layer and previews are. The worker calls its
		//     machines-api at host over the LAN, through its ingress, and
		//     trusts its private root, which ClusterRoots holds and the
		//     ConfigMap caConfigMap carries into the claim's namespace.
		//   - image is ghcr.io/holos-run/previews-worker, pinned by digest:
		//     a release of holos-run/previews moves it.
		//   - The worker mounts the client's Secret <name>-oidc as a
		//     directory, so the kubelet keeps it current, and mints its own
		//     machines-api token from it. It reads no layer's database
		//     password: a layer's background runs the migrations and Onyx's
		//     setup itself, as a member holding the layer's credentials.
		worker: {
			name:        "previews-worker"
			taskQueue:   "previews"
			target:      "treasury"
			host:        "machines-api.\(clusters[target].ingressDomain)"
			appDomain:   "app.\(clusters[target].ingressDomain)"
			org:         target
			caConfigMap: "\(target)-root-ca"
			// The previews-worker image of holos-run/previews at 84b4423, which
			// deploys the live app with the fork's slim onyx-app image, and
			// names a layer onyx-<first four hex digits of its schema> and
			// deploys each layer's live Onyx app, <layer>-live, of kind
			// onyx-live (PersistenceLayer.live). It deploys a commit of the
			// Onyx fork's default branch holos, or of a holos-* branch. It
			// makes a new layer's Postgres and Valkey as managed services
			// through the Fly API, <layer>-postgres with the user member of
			// role writer and <layer>-valkey, and the layer as onyx-root-v2
			// (PersistenceLayer.layer); it would still find and retire a
			// layer of onyx-root, of which none is left. It names the
			// layer's kinds as PersistenceLayer does: a kind's name changes
			// in both together, since a worker with other names finds no
			// layer and creates none.
			image: "ghcr.io/holos-run/previews-worker:sha-84b4423299b2721321848a579d5c19a73564417d@sha256:e663436040ca374b8b7d56f44cb57b4ca1d1bbf2a00405504509b1a273e71161"
		}
	}

	// spiffeID is the SPIFFE ID of the server's pod certificate from
	// Substrate's pod identity signer, which the substrate component puts on
	// the router's allowed list when requestPath is set. The router admits
	// it to every actor on the cluster, since it checks no atespace; the
	// server takes the actor from the Host and the Machine object alone.
	spiffeID: "spiffe://\(Substrate.trustDomain)/ns/\(namespace)/sa/\(server)"

	// router is how the server reaches Substrate's router on the request
	// path: mutual TLS to the router's Service, with the server's pod
	// certificate (a podCertificate projection's credential bundle, the
	// chain and the key in one file) and the servicedns signer's live trust
	// bundle, which the router's certificate chains to, both in dir, which
	// the server reads again as they rotate.
	router: {
		address:        "\(Substrate.router.host):\(Substrate.router.port)"
		dir:            "/var/run/ate/router"
		credentialFile: "credential-bundle.pem"
		caFile:         "router-ca.pem"
		credential:     "\(dir)/\(credentialFile)"
		ca:             "\(dir)/\(caFile)"
	}

	// registries are the registries a Machine's image may come from, which
	// the server resolves a tag against to the digest a template names: the
	// cluster's Quay, whose certificate is from the private root
	// (registryCAFile, the private-ca bundle trust-manager writes to every
	// namespace).
	registries: [Quay.host]
	registryCADir:  "/etc/private-ca"
	registryCAFile: "\(registryCADir)/\(PrivateCA.bundleKey)"

	// workerSelector is every template's worker selector: the platform's
	// gVisor pool, by the two labels Substrate copies from the pool to its
	// workers, which only that pool carries. On a cluster that also runs the
	// microVM class an actor with no selector may land on a pool of either
	// class, and keeps that class for good. Every Machine is on gVisor; a
	// claim's runtime class (#Project.runtime) is not read yet.
	workerSelector: {
		"kagent.dev/worker-pool-namespace": Kagent.namespace
		"kagent.dev/worker-pool-name":      Substrate.workerPool.name
	}

	// rules are the guard rails every deploy is held to (the project's
	// section 9, interview Q2, Q3 and Q13), rendered as JSON to the
	// ConfigMap rulesConfigMap, which the server reads at startup from
	// rulesFile (-rules-file, MACHINES_API_RULES_FILE; server.Rules at the
	// release). The controls contract (Holos_Distro, controls contract and
	// evidence schema) replaces this source later. Nothing in the cluster
	// admits or denies behind the service.
	rules: {
		// production is the landing zone's switch: every rule refuses on a
		// production landing zone, and admit is read only on one that is
		// not.
		production: Cluster.production
		// maxCPUs and maxMemoryMB cap one Machine's guest, and maxMachines an
		// app's Machine count, at least two, since a first deploy launches
		// two Machines: the default kind's caps (AppKinds,
		// components/app-kinds.cue). A release that reads the kinds
		// (appKinds) holds an app made from a kind to that kind's caps in
		// their place; these hold for a CUE claim's app, and for every app
		// under an older release.
		let K = MachinesAPIKinds[AppKindDefault].machines
		maxCPUs:     int & >=1 & K.cpus
		maxMemoryMB: int & >=256 & K.memoryMB
		maxMachines: int & >=2 & K.count
		// appRepositories are the repositories an app's image may come from:
		// the public repository a claim that opts in renders in the cluster's
		// Quay, <registry>/<app>/<app> (components/project), {app} the app's
		// name.
		appRepositories: ["\(Quay.host)/{app}/{app}"]
		// admit names the guard rails a landing zone that is not production
		// lets through, writing what each found on the Release:
		// machine-size, machine-count or image-repository. By default the
		// two caps, and never the image rule, which keeps one app from
		// running another's image. The unsupported config is never admitted.
		admit: [...#MachinesAPIRule] | *[if !production for R in ["machine-size", "machine-count"] {R}]
		// maxAppsPerMember and maxApps cap the apps a person may have
		// created with fly apps create or fly launch, and the apps of the
		// organization (appRecords), each App counting until it is gone;
		// from the release that reads the kinds (appKinds), the records of
		// every kind count, toward a member's cap those of a kind that says
		// so.
		// Only a release that reads them, since an older one refuses a field
		// it does not know and does not start.
		if appRecords.released {
			maxAppsPerMember: appRecords.maxAppsPerMember
			maxApps:          appRecords.maxApps
		}

		// copyFrom, copyMaxMB and copyTimeoutSeconds are the image copy's
		// (imageCopy), only where the release reads them.
		if imageCopy.enabled {
			copyFrom:           imageCopy.from
			copyMaxMB:          imageCopy.maxMB
			copyTimeoutSeconds: imageCopy.timeoutSeconds
		}
	}
	// The ConfigMap's name folds in the kinds' checks (AppKindsOK,
	// components/app-kinds.cue): a kind that fails one fails the render.
	rulesConfigMap: [if AppKindsOK {"\(server)-rules"}][0]

	// appRecords are the apps a person creates through the service, each an
	// App record that KRO expands (components/project/app.cue), from the
	// release that writes them, 0.18.0: fly apps create and the create step
	// of fly launch, the name check, and fly apps list of the caller's own
	// apps (holos-run/machines-api, internal/server/appcreate.go).
	//
	// released is whether the pinned release writes them. enabled is that,
	// on a cluster whose KRO serves the App kind (app-definition): this
	// component then renders the ClusterRole clusterRole, bound to the
	// server, with create, get and list on Apps, delete where the release
	// destroys them (destroys), and get on
	// the registry Organizations, by which the server names a registry
	// organization of the app's name that the platform did not make when it
	// refuses a create. The server checks a Namespace of the name with the
	// list on Namespaces the watch of the app namespaces holds, reads the
	// rest of an App's deploy path under the Roles the App's children grant
	// it, and its atespace through Substrate as its editor.
	//
	// destroys is whether the pinned release serves fly apps destroy,
	// 0.20.0 and later: the creator's destroy deletes the App, whose
	// children KRO then removes (holos-run/machines-api,
	// internal/server/appdestroy.go). Where it does, the ClusterRole also
	// grants delete on Apps; the platform's admission lets the server
	// delete one (app-writers, components/project/app_admission.cue).
	//
	// maxAppsPerMember and maxApps are the caps the rules carry.
	appRecords: {
		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, version)
		released:    strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 18
		destroys:    strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 20
		enabled:     released && list.Contains(Cluster.components, "app-definition")
		clusterRole: "\(server)-apps"

		maxAppsPerMember: int & >=0 & Cluster.providers.machinesAPI.apps.perMember
		maxApps:          int & >=0 & Cluster.providers.machinesAPI.apps.total
	}

	// appKinds are the kinds of app the platform registers (AppKinds,
	// components/app-kinds.cue), from the release that reads them, 0.24.0:
	// the AppKind CRD among the release's CRDs, which the server lists, holds
	// an app made from a kind to its Machine caps, counts the records of
	// every kind toward the app caps, and writes each kind's Ready condition
	// from the KRO definition it names (holos-run/machines-api,
	// internal/server/appkinds.go).
	//
	// released is whether the pinned release reads them: this component
	// then renders the ClusterRole clusterRole, bound to the server, with
	// get, list and watch on the AppKinds, the write of their status alone,
	// get on the KRO definitions they name, and get and list on the records
	// of every kind but App. The server fails closed where it may not list
	// the AppKinds, so the grant goes with the release, App records or not.
	// enabled is released with the App records (appRecords.enabled): this
	// component then renders an AppKind for each kind, beside the CRD,
	// which Argo CD applies first in the same sync. Only Argo CD writes an
	// AppKind, and only the server its status (app-kind-writers,
	// components/project/app_admission.cue, which renders whatever the
	// release, since it matches no object until the CRD exists).
	//
	// namespaced is whether the AppKinds are in the server's own namespace,
	// from 0.44.0, whose AppKind CRD is namespaced, and cluster-scoped before
	// it. Each AppKind then names the namespace, the server reads that one
	// alone (MACHINES_API_KINDS_NAMESPACE), and its grant of the AppKinds and
	// their status is the Role role there, not the ClusterRole, which keeps
	// the definitions and the records, both cluster-scoped. With the variable
	// set the server takes a cluster with no AppKinds for a fault and refuses
	// its calls, so a cluster that renders none, without the App records,
	// leaves it unset and keeps the grant in the ClusterRole.
	//
	// The scope of a CRD never changes in place: Kubernetes refuses the new
	// one over the old. A cluster that moves its pin past 0.44.0, in either
	// direction, deletes the CRD, and every AppKind with it, while the server
	// is stopped (holos/README.md, The AppKinds' namespace).
	appKinds: {
		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, version)
		released:    strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 24
		enabled:     released && appRecords.enabled
		namespaced:  enabled && (strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 44)
		clusterRole: "\(server)-app-kinds"
		role:        clusterRole
		// writesRecords is whether the pinned release creates a record of
		// the kind fly names with --kind, and destroys it, 0.25.0 (the
		// Preview_Environments planning project, fly-chooses-a-kind): it then
		// also needs create and delete on the records of every kind but App,
		// whose grant is appRecords'.
		writesRecords: released && (strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 25)
		// marksReady is whether the pinned release marks a client-made root
		// ready (PUT /v1/apps/<app>/set/ready, 0.37.0; the item
		// workflows-build-and-retire-a-persistence-layer): it writes the
		// annotation machines.holos.run/ready-at on the root's record with a
		// merge patch, so it needs patch on the records. From that release a
		// person joins a client-made root only once it is marked.
		marksReady: released && (strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 37)
		// recordPlurals are the resources of every kind's records, which
		// the server counts, and, from writesRecords, creates and deletes.
		recordPlurals: list.SortStrings([for P, _ in {for _, K in AppKinds if K.provider == "machinesAPI" {(K.record.plural): true}} {P}])
	}
	// dataServiceKinds are the kinds of managed data service the platform
	// registers (DataServices, components/data-services.cue), from the
	// release that reads them, 0.45.0: the DataServiceKind CRD among the
	// release's CRDs, namespaced, which the server lists from the kinds'
	// namespace, beside the AppKinds, and whose status it writes
	// (holos-run/machines-api, internal/server/servicekinds.go).
	//
	// released is whether the pinned release reads them: the server then
	// gets get, list and watch on dataservicekinds and the write of their
	// status, beside the AppKinds' in the same Role or ClusterRole
	// (appKinds), in the same change that installs the CRD. The server
	// takes a cluster whose grant refuses the list for one with no managed
	// services, and any other failed read for a fault. enabled is released
	// with the AppKinds in the server's namespace, where the
	// DataServiceKinds are rendered: this component then renders one for
	// each kind beside the AppKinds, and clusterRole, which lets the server
	// create, read and delete the records of every kind (recordPlurals).
	// Only Argo CD writes a DataServiceKind and only the server its status
	// (app-kind-writers), and only the server writes a record (app-writers,
	// components/project/app_admission.cue).
	dataServiceKinds: {
		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, version)
		released:    strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 45
		enabled:     released && appKinds.namespaced
		clusterRole: "\(server)-data-services"
		recordPlurals: list.SortStrings([for _, K in DataServices.kinds {K.record.plural}])
	}
	// imageCopy is the copy of a compose container's image into the app's
	// own Quay organization, from the release that copies, 0.27.0 (the
	// Preview_Environments planning project,
	// images-from-the-apps-quay-org-and-allowed-registries; interview Q5,
	// Q12 and Q26). At Launch and Update the server takes any repository in
	// the app's organization, <quay>/<app>/<anything>, as the app's own,
	// and copies an image a container names from a registry on from, or the
	// app's AppKind's registries, into <quay>/<app>/<name>, pinned by
	// digest, with the robot the registry front pushes with. It makes the
	// repository first, public, as a quay.holos.run Repository in the app's
	// namespace like the claim's own (components/project), since Quay makes
	// a repository a push creates private.
	//
	// released is whether the pinned release copies. enabled is that, with
	// the registry front, whose robot the copy pushes with: the rules then
	// carry from and the caps, and each opted-in claim's Role grants the
	// server get and create on Repositories in its namespace
	// (components/project). The server reads the sources anonymously over
	// the pod's network, which no policy here restricts: ghcr.io and its
	// blob host pkg-containers.githubusercontent.com, and for Docker Hub
	// registry-1.docker.io, auth.docker.io and its blob CDN.
	imageCopy: {
		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, version)
		released:       strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 27
		enabled:        released && registryFront.enabled
		from:           Cluster.providers.machinesAPI.apps.imageCopy.from
		maxMB:          Cluster.providers.machinesAPI.apps.imageCopy.maxMB
		timeoutSeconds: Cluster.providers.machinesAPI.apps.imageCopy.timeoutSeconds
		// policy is the admission policy that holds the server's creates
		// of Repositories to a copy's (components/machines-api), and label
		// the label the server marks each with.
		policy: "\(server)-copied-repositories"
		label:  "machines.holos.run/copied-image"
	}
	// dataServices are an app's own PostgreSQL and Valkey, which its
	// Machines reach through Substrate's egress gateway, from the release
	// that writes the rules, 0.28.0 (the Preview_Environments planning
	// project, actors-reach-postgresql-and-valkey-through-tls-passthrough).
	// The gateway carries no plain TCP, but it relays TLS whose SNI matches
	// a tls_passthrough rule, unread, to that name resolved in the cluster,
	// on the port the actor dialed. At each deploy the server writes one
	// such rule into the app's actors' egress policies for each Service in
	// the app's namespace labelled label "true": its full name,
	// <service>.<app>.svc.cluster.local, and the Service ports whose target
	// port is one of ports, the data ports, which it gets as
	// MACHINES_API_DATA_SERVICE_PORTS. It passes over an ExternalName
	// Service, one with externalIPs, one with no selector, and one with an
	// EndpointSlice the endpointslice controller did not write.
	//
	// A data service therefore serves TLS from its first byte, with a
	// certificate for that name, on a data port: PostgreSQL 17 or later
	// behind a CNPG Cluster, whose server certificate names its -rw, -ro and
	// -r Services' full names already, with the client's
	// sslnegotiation=direct and the ALPN protocol postgresql; PgBouncer on
	// 6432; and Valkey with TLS on and plaintext off (--tls-port, --port 0),
	// its certificate from the kind.
	//
	// With secrets on the gateway is in the mesh (secrets.egressInMesh), so
	// its leg to a data service in an app's namespace, which is ambient,
	// arrives over HBONE as egressPrincipal. policy is a DENY in each
	// opted-in claim's namespace (components/project) on the data ports of
	// every caller that is neither that identity nor a workload of the
	// namespace itself, a plaintext one among them. It stops the pods of
	// other namespaces. It cannot stop actors: egressPrincipal carries the
	// egress of every actor of every atespace on the cluster, and an
	// atespace's owner writes its own actors' egress policies through
	// Substrate's API (ate-client; product-buildkit and product-planboard
	// make policies so), so an actor of any atespace whose policy names an
	// app's data service passes the gateway and this DENY, and only the
	// data service's own TLS and credentials stand in its way. Confining a
	// data service to its app's actors needs Substrate to give each
	// atespace an identity of its own toward the mesh.
	//
	// released is whether the pinned release writes the rules. enabled is
	// that, with the gateway in the mesh: the server then gets
	// MACHINES_API_DATA_SERVICES and the ports, and each opted-in claim's
	// Role grants it get and list of Services and list of EndpointSlices in
	// its namespace.
	dataServices: {
		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, version)
		released: strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 28
		enabled:  released && secrets.egressInMesh
		label:    "machines.holos.run/tls-passthrough"
		ports: [...int & >=1 & <=65535] | *[5432, 6379, 6432]
		policy:          "data-services"
		egressPrincipal: secrets.egressPrincipal
	}
	// credentials are what Substrate's egress gateway puts into the
	// requests of an app's Machines for the app's kind, such as the
	// Anthropic key of a kind whose app talks to Claude, so that neither a
	// Machine nor the app's database holds it (the Preview_Environments
	// planning project, egress-injects-the-anthropic-key), from the
	// release that writes and resolves them, 0.29.0. An AppKind lists its
	// credentials (spec.credentials: a name, the one host, the header, the
	// Secret and its key); the server writes an https rule for each host
	// into the app's actors' egress policies, naming each credential by
	// ate-secret://<provider>/<kind>/<name>, and is itself the credential
	// provider those URIs name: the gateway calls it on address, gRPC over
	// mutual TLS, presenting its pod identity certificate (gatewayID), and
	// trusting the server's certificate from the servicedns signer, the
	// bundle it trusts for every provider (components/substrate).
	//
	// Substrate's own Kubernetes Secrets provider cannot serve this: it
	// grants an atespace the Secrets of a namespace from a list it reads
	// once at its start (the substrate component's namespace policy), and
	// an app's atespace is made when a person creates the app. Nor does a
	// credential URI say where its value may go, and the owner of an app's
	// atespace, a ServiceAccount its creator may mint a token for, writes
	// the atespace's egress policies. So the server gives a value only for
	// an actor of an app of the URI's kind whose policy names the
	// provider's URIs in exactly the server's rules, once that policy has
	// held one version for settleSeconds, measured from its update_time
	// (machines-api's README, Credentials an app's kind is given).
	//
	// settleSeconds must exceed the longest the gateway may act on a
	// policy it has read: its policy cache's TTL, gatewayPolicyCacheTTL,
	// upstream's default, which the substrate component never overrides
	// with --egress-policy-cache-ttl, and the timeout of its fetch of a
	// policy, gatewayPolicyFetchTimeout, with margin to spare. The render
	// fails otherwise, and the render test fails if the gateway ever sets
	// the TTL. Each deploy writes a new version of each Machine's policy,
	// so it gives up to settleSeconds of retryable 503s to that Machine's
	// requests that carry a credential's header.
	//
	// The values are Secrets of this namespace, which no claim's owner can
	// read: each of platformSecrets is copied from the platform secret of the same
	// name in the Secrets Manager's namespace, written by hand there, by
	// an ExternalSecret through a store that may read those Secrets alone,
	// and the server may get those Secrets by name and no other (role).
	// Nothing here holds a value; until the platform secret is written,
	// the ExternalSecret reports an error and the gateway answers a
	// Machine's request to the host with 403.
	//
	// released is whether the pinned release has them. enabled is that,
	// with secrets on, since the gateway is then in the mesh, and its leg
	// to the provider's port is admitted by its mesh identity alone
	// (policy), as the secrets listener's is. That DENY keeps the pods of
	// other namespaces out, not actors: an actor whose egress policy names
	// the provider's Service reaches its port through the gateway, as the
	// gateway's mesh identity. The server's check of the caller's pod
	// certificate, chained to the pod identity signer and carrying
	// gatewayID, is the only gate against an actor.
	credentials: {
		enabled: bool | *false
		if Cluster.pins.machinesAPI.version != _|_ {
			let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, version)
			released: strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 29
			enabled:  released && secrets.enabled
		}
		provider:                  "machines.holos.run"
		settleSeconds:             int | *30
		_settleBound:              (settleSeconds > gatewayPolicyCacheTTL+gatewayPolicyFetchTimeout+settleMargin) & true
		gatewayPolicyCacheTTL:     10
		gatewayPolicyFetchTimeout: 4
		settleMargin:              5
		port:                      8083
		service:                   "\(server)-credentials"
		host:                      "\(service).\(namespace).svc"
		address:                   "\(host):\(port)"
		gatewayID:                 "spiffe://\(Substrate.trustDomain)/ns/\(Substrate.namespace)/sa/atenet-egress"
		egressPrincipal:           secrets.egressPrincipal
		policy:                    "\(server)-credentials"
		role:                      "\(server)-credentials"
		store:                     "platform"
		// dir holds the server's serving certificate and the pod identity
		// signer's bundle, which the gateway's certificate chains to.
		dir:            "/var/run/ate/credentials"
		credentialFile: "credential-bundle.pem"
		clientCAFile:   "client-ca.pem"
		// platformSecrets are the platform secrets the kinds' credentials
		// name, by name, each with the key of its value. An AppKind names a
		// Secret listed here (components/app-kinds.cue).
		platformSecrets: [string]: key:            string
		platformSecrets: "anthropic-api-key": key: "ANTHROPIC_API_KEY"
	}
	// sets are the sets of related claims (the Preview_Environments planning
	// project, sets-of-related-claims), from the release that admits a
	// member, 0.33.0, on a cluster whose pins set machinesAPI.sets. A member
	// is a record whose spec.root names its root, another app's record; the
	// set is that relation, with no record of its own, so it cannot outlive
	// its root (app-record-root keeps spec.root as it was created). When
	// the server admits a member it writes, in its own namespace and only
	// there:
	//
	//   - the root's Service, servicePrefix<root>, once for each root with a
	//     member: the app plane's Service again under the root's own name,
	//     with the waypoint, owned by the root's record, so it goes with it;
	//   - the member's AuthorizationPolicy, policyPrefix<member>, on the
	//     waypoint, owned by the member's record, so it goes with it, which
	//     the server also deletes at the member's destroy: one rule admits
	//     the egress gateway's identity to the root's Service's host with an
	//     actor JWT in X-Holos-Actor, and the others are the member's own
	//     rules of app-<member> with the root's project groups in place of
	//     the member's, so a person with a role on the root opens every
	//     member of its set.
	//
	// A member's actor reaches its root through its egress policy: an http
	// rule for <servicePrefix><root>.<namespace>.svc.<cluster domain> on the
	// app plane's port, whose effect has the egress gateway set the actor's
	// JWT in X-Holos-Actor for the audience https://<that host>. The gateway
	// is in the mesh (secrets.egressInMesh), so it arrives at the waypoint
	// over HBONE as egressPrincipal, which carries every actor's egress:
	// the policy cannot tell one actor from another, and the server's app
	// plane checks the JWT itself, its issuer, signature, audience, short
	// lifetime and an actor/<member>/... subject of a current member of
	// that root, never a worker-for-actor token, and takes the header off
	// before the root's Machine sees the request, whose own Authorization
	// passes as it came. No RequestAuthentication takes Substrate's issuer
	// on the waypoint: istiod fetches a JWKS trusting the system roots and
	// /cacerts/extra.pem, which holds the private root alone, and Substrate's
	// IdP serves with a certificate of its servicedns signer.
	//
	// A person sees a member of a root on whose project they hold a role,
	// by groups, the login token's groups claim, each roleGroup with the
	// root's name for {app} and the role after it. It never reaches the
	// member's secrets, logs, console or deploys.
	//
	// role grants the server Services and AuthorizationPolicies in its own
	// namespace, and policy, an admission policy, holds what it writes there
	// to exactly the two shapes above.
	sets: {
		enabled: bool | *false
		if Cluster.pins.machinesAPI.sets != _|_ {
			enabled: Cluster.pins.machinesAPI.sets
		}
		servicePrefix: "set-"
		policyPrefix:  "member-"
		rootLabel:     "machines.holos.run/set-root"
		// appLabel names a serving member's own Service, set-<member>
		// (setApps).
		appLabel:    "machines.holos.run/set-app"
		memberLabel: "machines.holos.run/set-member"
		header:      "x-holos-actor"
		// rootUIDAnnotation holds, on a member's record, the UID of the
		// root it joined, which machines-api writes at the create and
		// app-record-root keeps (components/project/app_admission.cue).
		rootUIDAnnotation: "machines.holos.run/root-uid"
		egressPrincipal:   secrets.egressPrincipal
		groups:            "has(claims.groups) ? claims.groups : []"
		roleGroup: (#ProjectRoleGroupPath & {project: "{app}", role: ""}).claim
		role:   "\(server)-sets"
		policy: "\(server)-sets"
	}

	// setApps, from 0.35.0 (pins.cue), widens sets: a member of a kind
	// whose AppKind sets serves, named <root>-<suffix>, answers its root's
	// other members on a set name of its own, set-<member>, as the root
	// answers on set-<root>, with the same check of the actor JWT
	// (#MachinesAPISetsPolicy, servingMembers); the server gives a live
	// member's Machines, at boot, the keys of its root's setSecret, a
	// Secret in the root's namespace that the root's kind writes, beside
	// the member's own; and a kind's AppKind egress gives its Machines a
	// TLS passthrough rule on 443 to each host it lists.
	//
	// setSecret is that Secret's name. The server reads it with get on
	// that one name, which the root's kind's definition grants in the
	// root's namespace alone (PersistenceLayer,
	// components/persistence-layer.cue); a root kind that grants none
	// gives its members nothing, and the server logs that.
	setApps: {
		enabled: bool | *false
		if Cluster.pins.machinesAPI.setApps != _|_ {
			enabled: Cluster.pins.machinesAPI.setApps && sets.enabled
		}
		setSecret: "machines-api-set-secrets"
	}

	// memberWorkers, from 0.36.0 (pins.cue), widens setApps: a serving
	// member named <root>-<suffix> for a suffix its AppKind lists in
	// sets.runsWithMembers runs exactly while its root has members of a
	// kind that does not serve, a suspended one among them. The server
	// starts its Machines again while there are any, when they are
	// stopped, suspended or crashed, keeps them out of idle suspend, and
	// suspends them once there are none and they have run for the idle
	// window (the Preview_Environments planning project, the item
	// a-layers-background-wakes-with-its-members).
	memberWorkers: {
		enabled: bool | *false
		if Cluster.pins.machinesAPI.memberWorkers != _|_ {
			enabled: Cluster.pins.machinesAPI.memberWorkers && setApps.enabled
		}
	}
	// ownerSetSecrets, from 0.42.0 (pins.cue), splits setApps' set
	// secrets in two: the server gives a member of a kind whose AppKind
	// says sets.secrets owner its root's ownerSecret in place of
	// setApps.setSecret, and every other member setApps.setSecret alone,
	// so a root kind writes its owner-level credentials into ownerSecret
	// for its own apps and credentials scoped to its data into setSecret
	// for the rest (the Preview_Environments planning project, the item
	// previews-get-scoped-credentials-to-their-layer). The server reads
	// each with get on its one name, which the root's kind grants.
	ownerSetSecrets: {
		enabled: bool | *false
		if Cluster.pins.machinesAPI.ownerSetSecrets != _|_ {
			enabled: Cluster.pins.machinesAPI.ownerSetSecrets && setApps.enabled
		}
		ownerSecret: "machines-api-set-owner-secrets"
	}
	rulesDir:  "/etc/machines-api"
	rulesKey:  "rules.json"
	rulesFile: "\(rulesDir)/\(rulesKey)"

	// apps are the claims on the cluster that opt in, each with its own
	// sign-in and waypoint rules (appRoles.claims). Before the release that
	// watches the app namespaces (claimObjects) they are also the server's
	// MACHINES_API_APPS, whose Machines it reconciles at startup, since it
	// cannot list them itself; from it, the list is the server's fallback
	// until claimObjects.only takes it out
	// (the-shared-entries-and-the-hook-job-removed).
	apps: list.SortStrings([for NAME, P in clusterProjects[Cluster.name] if P.machinesAPI {NAME}])

	// claimObjects is the pin gate for the objects each opted-in claim
	// renders of its own in the server's namespace, in place of an entry in
	// a shared object (the Claim_Records_On_KRO planning project,
	// per-claim-objects-in-the-machines-api-namespace).
	//
	// released is whether the pinned release finds its apps by watching the
	// Namespaces labelled appLabel: "true", 0.12.0 and later, in place of
	// reading MACHINES_API_APPS alone. Where it is, this component renders
	// the ClusterRole namespaceWatch, list and watch on namespaces, bound to
	// the server, and each opted-in claim labels its Namespace and renders,
	// in its own Application, project-<claim> (components/project):
	//
	//   - with appRoles, its sign-in, moved from this component unchanged in
	//     name and content: the Keycloak Client machines-api-<claim>, and the
	//     oauth2-proxy's ServiceAccount, Deployment, Service and HTTPRoute
	//     signin-<claim> with its cookie's ExternalSecret and Password
	//     (MachinesAPIClaims.signin); and an AuthorizationPolicy with that
	//     host's two rules and a RequestAuthentication with that app's
	//     audiences on the waypoint, app-<claim> (MachinesAPIClaims.policy);
	//   - with registryFront, a Role and RoleBinding,
	//     machines-api-robots-<claim>, for that claim's robot Secret alone
	//     (MachinesAPIClaims.robot).
	//
	// The step is additive beside the move: the shared Role
	// machines-api-robots, the waypoint's shared AuthorizationPolicy rules
	// and the RequestAuthentication's shared audiences keep each claim's
	// entries, and the server keeps MACHINES_API_APPS, so no request is
	// refused between two syncs. ALLOW policies on one target add up, so the
	// claim's rules repeat the shared policy's and change no answer.
	//
	// only is the second step, the cluster's pin
	// machinesAPI.claimObjectsOnly, set in a change of its own once the
	// claims' objects are verified there
	// (the-shared-entries-and-the-hook-job-removed). The shared entries go:
	// the Role machines-api-robots and its binding, since a Role with no
	// resourceNames would reach every Secret; the shared policy's rules,
	// leaving the policy with none, so that with no claim's policy beside it
	// the waypoint still refuses every request (an ALLOW policy with no
	// rules matches nothing, and one with no ALLOW policy at all admits
	// everything); the claims' audiences, leaving kubectl's; and
	// MACHINES_API_APPS, so the server finds its apps by the watch alone.
	// Envoy takes a token that any one RequestAuthentication on the waypoint
	// verifies, so the claim's own, with its client's audience, still admits
	// its token (requires_any, marina's waypoint, 2026-11-30).
	claimObjects: {
		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, version)
		released: strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 12
		enabled:  released
		let P = Cluster.pins.machinesAPI
		only: enabled && [if P.claimObjectsOnly != _|_ {P.claimObjectsOnly}, false][0]
		// readsAppsList is whether the release reads MACHINES_API_APPS at
		// all: before 0.13.0. From 0.13.0 the server finds its apps by the
		// watch alone, and reads neither MACHINES_API_APPS nor
		// MACHINES_API_WATCH_APPS, so neither is rendered; a cluster that
		// runs it sets claimObjectsOnly (clusters.cue), so the labels and
		// the watch's grant are verified there before the list goes.
		readsAppsList: !(strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 13)
		// appLabel marks an app's Namespace (server.AppLabel at the
		// release). An owner with admin in the namespace cannot edit the
		// Namespace, and a claim's AppProject holds no cluster kinds, so
		// only the platform's render puts it there.
		appLabel: "machines.holos.run/app"
		// namespaceWatch is the ClusterRole, and its binding, that lets the
		// server list and watch the Namespaces.
		namespaceWatch: "\(server)-app-namespaces"
	}
}

// #MachinesAPIRule is a guard rail a landing zone that is not production may
// mark to admit (server.AdmittableRules at the release).
#MachinesAPIRule: "machine-size" | "machine-count" | "image-repository"

// The creator client's two claims (MachinesAPI.creatorClient): the
// workflows' claim, which holds the client's secret, gives its owners and
// editors ownerAccess view, so that no person reads that Secret, or any
// other of the workers', or runs a command in a worker: its workloads come
// from its own manifests, which Argo CD syncs. Its people still read what
// view reads; the platform and the claim's workloads alone read Secrets.
// The project of the client's people lands on marina, where machines-api
// reads its role groups. Each fails the render with a sentence otherwise.
_creatorClientClaim: "the creator client's claim gives ownerAccess view"
let CCC = MachinesAPI.creatorClient
if projects[CCC.claim] != _|_ if projects[CCC.claim].ownerAccess != "view" {
	_creatorClientClaim: "claim \(CCC.claim) holds the secret of the creator client \(CCC.name), so its ownerAccess must be view, not \(projects[CCC.claim].ownerAccess): its workers come from its own manifests, and no person may read their Secrets or run a command in them (MachinesAPI.creatorClient, components/machines-api.cue; projects/)"
}
