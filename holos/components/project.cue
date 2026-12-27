package holos

import (
	"list"
	"strings"
)

// Projects holds what the project component (components/project) renders
// every ProjectClaim with, beside the collection itself (collections.cue):
// the Quay teams a project's groups sync to, the realm's people a claim
// may name, and the names a claim may not take. It is here rather than in
// collections.cue because it reads Keycloak, Quay and the other definitions
// in components/, which the platform instance does not load. Every project
// component's render evaluates it, so a claim that breaks one of its checks
// fails `holos render platform`. It is the cluster's: each cluster has a
// realm and a Quay of its own, so it reads the claims the cluster takes
// (clusterProjects, collections.cue), and a claim's mistake fails only the
// renders of the clusters it selects, though one of those fails holos render
// platform as a whole. cue vet evaluates this for the default cluster,
// estuary, or the one -t clusterName names, and with no project named, so it
// reports a conflict over a person there; a check on one claim, such as
// Projects.#Person, only the render reports. The people collection
// (clusterPeople) takes part as members do, and keycloak-realm reads collected,
// below, so its checks fail the render of every cluster the person selects,
// whether or not a claim names them.
Projects: {
	// teams are the Quay teams of a project's organization, by role, each
	// synced from that role's group (#ProjectRoleGroupPath). Quay team names
	// take no dash, and none may be owners, which Quay makes in every new
	// organization with its creator in it (Quay.ownersTeam); so each is the
	// role's plural after project, as the platform owners' team is
	// platformowners.
	teams: {
		owner: {
			name: "projectowners"
			role: "admin"
		}
		editor: {
			name:                 "projecteditors"
			role:                 "creator"
			repositoryPermission: "write"
		}
		viewer: {
			name:                 "projectviewers"
			role:                 "member"
			repositoryPermission: "read"
		}
	}

	// people are the realm's users a claim may name, by username: the
	// platform's people, whose Users keycloak-realm renders (Keycloak.users,
	// the site's owners, and Quay's controller user where the cluster runs
	// Quay), the owners, editors
	// and viewers of every project the cluster takes, and the people of the
	// collection the cluster has by their own selector (clusterPeople). A username is one person on a
	// cluster, where one Keycloak holds it: two emails for one username conflict
	// here, and fail the render of each project on the cluster that names it,
	// rather than leave holos-controller to report a Keycloak conflict, or
	// holos-authenticator to impersonate the wrong person.
	people: [USERNAME=string]: {
		username: USERNAME
		email:    string
		// platform is whether they are one of the platform's people, for
		// whom a claim renders no User: Keycloak already has them, and a
		// second resource for the same user would only contend for it.
		platform: *false | true
		// service is whether they are a platform service user, not a
		// person, whom no claim may name as a member (#Person).
		service: *false | true
		// person is whether they are in the people collection on this
		// cluster, for whom a claim renders no User either: keycloak-realm
		// renders theirs, which a second resource would contend for.
		person: *false | true
	}
	people: {
		for U in Keycloak.users {
			(U.username): {email: U.email, platform: true}
		}
		if Quay.enabled {
			(Quay.controller.username): {email: Quay.controller.email, platform: true, service: true}
		}
		for P in clusterProjects[Cluster.name]
		for MEMBERS in [P.owners, P.editors, P.viewers]
		for O in MEMBERS {
			(O.username): email: O.email
		}
		for P in clusterPeople[Cluster.name] {
			(P.username): {email: P.email, person: true}
		}
	}

	// usernames are the same people by email: one email with two usernames
	// conflicts here, as a member who is one of the platform's people
	// under another username would, since Keycloak finds a user by email
	// and the token would carry the other username.
	usernames: {
		for U, P in people {(P.email): U}
	}

	// #Person is a username a project's member, or a person of the collection,
	// may have: anyone's but a platform service user's
	// (people.<username>.service), such as Quay's controller user, a Quay
	// superuser, or a Keycloak client's service account,
	// service-account-<client>. An owner's or an editor's username joins
	// holos-authenticator's allowlist and their group gets admin or edit in
	// the project's namespace, so naming one would let a claim make the
	// platform's own credential a kubectl user. A viewer gets neither and is
	// refused all the same: a service user is not a person, and no claim has
	// a reason to put the platform's credential in its groups.
	#Person: !~"^service-account-" & and([for U, P in people if P.service {!=U}])

	// collected are the people of the collection this cluster has, by email,
	// which keycloak-realm renders a User for. Each is checked as the project
	// component checks a member, the checks folded into username and email,
	// which that User always reads: a username that is someone else's, an
	// email someone else has under another username, or a service user's. Nor
	// may a person be one of the platform's people, however exactly they
	// match. Those are on every cluster and the import owns them, so the
	// collection's selector would mean nothing and its User would contend for
	// them, and a claim can name them without it. Nor may a person have the
	// name of one of Quay's organizations, on any cluster, since Quay's users
	// and organizations share a namespace and their first login there would
	// collide with it.
	collected: {
		for EMAIL, P in clusterPeople[Cluster.name] {
			(EMAIL): {
				let USERNAME = P.username & usernames[EMAIL] & #Person &
				and([for U, O in people if O.platform {!=U}]) &
				and([for NAME, _ in Quay.organizations {!=NAME}])
				username: USERNAME
				email:    EMAIL & people[USERNAME].email
			}
		}
	}

	// accounts are everyone who signs in to this cluster's realm as a person,
	// by username: the site's owners (Keycloak.users), the people of the
	// collection the cluster has by their own selector (clusterPeople), and
	// every member of every claim the cluster takes, who is one of either
	// (claimMembers, collections.cue). Each has the name their User sets, so
	// Keycloak's profile form never stops a first login, and either secret,
	// the Secret in keycloak their password is generated into, once per
	// cluster (keycloak-realm), or identityProvider, the upstream provider
	// they sign in through instead, which a person may name and an owner may
	// not. The site's owners and the people with a selector have their User
	// in keycloak, keycloak-realm's, beside the Secret; any other member has
	// theirs in the claim's namespace (components/project), whose
	// ReferenceGrant in keycloak names the Secret so that User may read it.
	// One person in two claims is one account and one Secret.
	accounts: [USERNAME=string]: {
		username:          USERNAME
		email:             string
		firstName:         string
		lastName:          string
		secret?:           string
		identityProvider?: _
	}
	accounts: {
		for U in Keycloak.users {
			(U.username): U & {secret: "\(Brand.slug)-user-\(U.username)"}
		}
		for EMAIL, P in PeopleOnCluster {
			(P.username): {
				email:     EMAIL
				firstName: P.firstName
				lastName:  P.lastName
				if P.identityProvider != _|_ {identityProvider: P.identityProvider}
				if P.identityProvider == _|_ {secret: "\(Brand.slug)-user-\(P.username)"}
			}
		}
	}

	// reserved are the names no project may take. A project's name is its
	// namespace, its AppProject and Application in argocd and its Quay
	// organization, and a claim named after one the platform uses would
	// unify with it rather than fail: it would make its owners admins of
	// that namespace. CUE drops a map key whose value is bottom rather than
	// failing, so nothing short of an explicit check refuses the name, and
	// #Unreserved is that check, which the project component applies to its
	// name. Beside these, #Unreserved refuses the prefixes kube- and
	// <slug>- (Brand.slug), which Kubernetes, the platform's controllers and
	// the Secrets Manager's organizations and projects
	// (SecretsManager.platform) use, and project-, which would let a
	// project's Application collide with another project's component.
	reserved: {
		// Every component's: most components' namespace is their name, and
		// each is an Application in argocd, as a project's is. The whole
		// registry, not a cluster's list (clusterRegistry), so a name is
		// reserved whether or not a cluster takes it.
		//
		// The Temporal instances for projects and the store of their data are the
		// exception, reserved only where a cluster takes them: this list is in the
		// admission policies of a cluster's claims, and a cluster that names none
		// of them keeps the policies it has.
		//
		// So are the components that a site's own registry adds (site.registry): a
		// component of a site changes nothing on a cluster that does not take it.
		let Taken = list.Concat([["temporal-test", "temporal-production", "data-store"], [for NAME, _ in site.registry {NAME}]])
		for C in registry if !list.Contains(Taken, C.name) || list.Contains(Cluster.components, C.name) {(C.name): true}

		// The platform's namespaces that are not a component's name, from
		// their definitions where one names them, and the rest, which a
		// component names alone, by hand. A component that adds a namespace
		// adds it here.
		for NS in [
			ArgoCD.namespace,
			Istio.namespace,
			IngressGateway.namespace,
			Keycloak.namespace,
			PlatformController.namespace,
			PlatformAuthenticator.namespace,
			SecretsManager.namespace,
			Quay.namespace,
			Clair.namespace,
			Substrate.namespace,
			Substrate.workerPool.namespace,
			AteGateway.namespace,
			Kagent.namespace,
			Coder.agentNamespace,
			Capabilities.repositories.namespace,
			Capabilities.hosts.namespace,
			Capabilities.projects.namespace,
			Capabilities.temporal.namespace,
			Capabilities.temporal.workers.namespace,
			Capabilities.access.namespace,
			Capabilities.backups.namespace,
			ToolHive.operator.namespace,
			Kargo.systemNamespace,
			Kargo.sharedNamespace,
			Monitoring.namespace,
			Monitoring.nodeExporter.namespace,
			Monitoring.logs.store.namespace,
			TelemetryReader.namespace,
			Perses.namespace,
			"cilium-secrets",
			"cnpg-system",
			"local-path-storage",
			"podcertificate-controller-system",
			"default",
		] {(NS): true}

		// Argo CD's AppProjects: the platform's, and default, which Argo CD
		// makes itself.
		(ArgoCD.project): true

		// Quay's organizations and users share one namespace, so a project's
		// organization may take neither the name of the platform's own
		// organizations nor of anyone who logs in to Quay: the platform's
		// people, the owners, editors and viewers of every project on the
		// cluster and the people of the collection it has. Only on that
		// cluster: a person is not reserved where they do not exist. On a
		// cluster that runs no Quay (Quay.enabled) the platform has no
		// organizations and no superusers, so these reserve nothing.
		for O in Quay.organizations {(O.name): true}
		for U in Quay.superUsers {(U): true}
		for U, _ in people {(U): true}

		// The atespaces the platform lists for the shim. A claim makes an
		// atespace of its own name (AteGateway.claimed), so one with the name
		// of a listed atespace would be handed that atespace and its actors,
		// and its listener would collide with the Gateway's.
		for A in AteGateway.atespaces {(A.name): true}
		for A in AteGateway.byHand {(A): true}

		// The shim's zone's label. A claim gets a zone of its
		// own on the ingress Gateway, *.<claim>.<ingressDomain>
		// (IngressGateway.#Claim), and one named ate would have the ate
		// listener's hostname, *.ate.<ingressDomain>, on the same port, an
		// HTTPS listener over the shim's passthrough. Istio keeps the
		// Gateway's own listener and marks the ListenerSet's Conflicted, so
		// the claim's zone would never be programmed and its route would have
		// no host.
		(AteGateway.label): true

		// Each deployment provider's zone's label, for the same reason: a
		// claim named for it would have the listener's hostname,
		// *.<zone>.<ingressDomain> (IngressGateway.providerZones), on the same
		// port. And each provider's own namespace, where its server runs,
		// which a claim's namespace of the name would be (apps.#Check,
		// reserved). Every provider the distro defines, from its #Platform
		// (AllProviderPlatforms, components/providers.cue), whether or not
		// the cluster enables it.
		for _, P in AllProviderPlatforms {
			if P.gateway != _|_ {(P.gateway.zone): true}
			if P.namespace != _|_ {(P.namespace): true}
		}

		// The static sites' zone's label, for the same reason, and their
		// sign-in host's, signin.sites.<ingressDomain>, whose zone a project
		// of the name would share. On every cluster, installed or not
		// (HolosAPI.staticSites).
		(HolosAPI.staticSites.zone.label):   true
		(HolosAPI.staticSites.signin.label): true

		// The zone's label of the workloads' URLs, in the same way
		// (Capabilities.urls), and their sign-in host's.
		(Capabilities.urls.zone.label):   true
		(Capabilities.urls.signin.label): true

		// The ingress Gateway's host labels, and the platform
		// authenticator's, which has a listener of its own and so is not
		// among them. They were reserved while a claim's app answered on a
		// name beside the platform's services, <claim>.<ingressDomain>
		// (the-request-path-wake-and-idle-suspend, Machines_Service_On_Marina),
		// where a claim named secrets or k8s would have taken the Secrets
		// Manager's host or the Kubernetes API's. That collision is gone; they stay reserved, so that no project's name
		// reads as a platform service's. The label is read from each
		// hostname, <label>.<ingressDomain>, not taken as the key: under CUE
		// v0.18.0 a loop over the keys alone, the first to evaluate hosts,
		// leaves a host its comprehension adds, such as temporal, as _ for
		// every later reader (cue-lang/cue#4595, fixed on master by 5828251231).
		for _, HOST in IngressGateway.hosts {(strings.TrimSuffix(HOST, ".\(IngressGateway.domain)")): true}
		(strings.TrimSuffix(PlatformAuthenticator.host, ".\(IngressGateway.domain)")): true

		// Temporal's system namespace. A claim that opts in to Temporal
		// gets <claim>:admin, and Temporal reads a permission on
		// temporal-system as a role over the whole server, so a claim of
		// that name would make its owners Temporal's admins. Reserved on
		// every cluster, whether or not it takes temporal or the claim opts
		// in.
		(Temporal.authorization.systemNamespace): true

		// The delegated writes' names (DelegatedWrites,
		// components/console-project-root.cue), on every cluster. The
		// broker's namespace: a project of that name would own the broker's
		// ServiceAccount and pods, and so the only pods the delegated
		// writes' Backends admit (PlatformAuthenticator.delegatedWrites).
		// And claimers, the project whose groups would read as the claimers
		// group's, /projects/claimers, which admits the first write of any
		// project.
		(DelegatedWrites.broker.namespace): true
		claimers:                           true

		// api, on every cluster. A cluster's named API endpoint is api.<cluster>.
		// <domain> (marina's is api.marina.bank.internal), and its router line
		// answers that name and every name under it with the control plane, so
		// a claim named api would get the zone
		// *.api.<ingressDomain> and its hostnames would resolve to the control
		// plane and not to the Gateway. The derived check below reserves the
		// label where the issuer is a name under the ingress domain; this one
		// reserves the spelling the README shows for the next cluster that
		// takes a named endpoint, so one list serves them all.
		api: true

		// The label of the cluster's API endpoint, where its issuer is a name
		// under the ingress domain, as marina's api.marina.bank.internal is: a
		// claim named api would answer on the API server's name. The label
		// next to the domain, should the name have more than one.
		let IssuerHost = strings.TrimSuffix(strings.ToLower(strings.Split(strings.Split(strings.TrimPrefix(Cluster.serviceAccountIssuer, "https://"), "/")[0], ":")[0]), ".")
		if strings.HasSuffix(IssuerHost, ".\(IngressGateway.domain)") {
			let Labels = strings.Split(strings.TrimSuffix(IssuerHost, ".\(IngressGateway.domain)"), ".")
			(Labels[len(Labels)-1]): true
		}
	}

	#Unreserved: !~"^(kube|\(Brand.slug)|project)-" & and([for NAME, _ in reserved {!=NAME}]) & and([for P in _providerPrefixes {!~"^\(P)"}])

	// _providerPrefixes are every provider's app namespace prefix but the
	// empty one (#Platform.appNamespaces, apps.#Check.prefixes): a claim
	// whose name starts with one could have the namespace of one of that
	// provider's apps. No provider has one yet.
	_providerPrefixes: [for _, P in AllProviderPlatforms if P.appNamespaces != _|_ if P.appNamespaces.prefix != "" {P.appNamespaces.prefix}]
}

// #ProjectDirectory is the one spelling of a project's own directory in deploy/,
// which its Application syncs: what the project component's project- tasks write
// (components/project). It is outside
// deploy/clusters/<cluster>/components, where only the platform's Applications
// look, and inside deploy/clusters, so the render's manifest lists its files
// and a render prunes those it no longer writes.
#ProjectDirectory: {
	project: string
	path:    "clusters/\(Cluster.name)/projects/\(project)"
}

// PeopleOnCluster are the people of the collection on this cluster, by email:
// the ones whose selector selects it (clusterPeople), and the ones a claim the
// cluster takes names, but for the site's owners, who are Keycloak.users and
// whose name is the site's (Projects.accounts).
let PeopleOnCluster = {
	for EMAIL, P in clusterPeople[Cluster.name] {(EMAIL): P}
	for C in clusterProjects[Cluster.name]
	for MEMBERS in [C.owners, C.editors, C.viewers]
	for EMAIL, _ in MEMBERS
	if people[EMAIL] != _|_
	if Cluster.site.owners[EMAIL] == _|_ {
		(EMAIL): people[EMAIL]
	}
}

// ClaimRoute is what the platform renders for a claim's route
// (#Project.route), in the claim's namespace and in its platform Application,
// project-<claim> (components/project): the route on the claim's zone, an
// oauth2-proxy and its Service, the proxy's Keycloak client, and two Istio
// AuthorizationPolicies. A request takes this path:
//
//	browser
//	  -> the ingress Gateway, the claim's ListenerSet ingress-project-<claim>,
//	     the HTTPRoute signin, which removes a client's identity headers
//	  -> the claim's sign-in proxy, signin, which ztunnel admits from the
//	     gateway's mesh identity alone (AuthorizationPolicy signin); a request
//	     with no session goes to Keycloak, through the public client
//	     project-<claim>, and a person in none of the claim's three groups is
//	     refused with a 403
//	  -> the claim's Service, with the person's identity in the
//	     X-Forwarded-User, -Email, -Preferred-Username and -Groups headers,
//	     whose pods ztunnel admits from the proxy's mesh identity alone
//	     (AuthorizationPolicy signin-upstream)
//
// The names are fixed, the same in every claim's namespace, so a claim's own
// manifests may use none of them (#ManifestImpersonation, manifests.cue).
ClaimRoute: {
	// proxy is the sign-in proxy: its Deployment, ServiceAccount and Service
	// are all name, on port; pods are its pods' labels, which its Service and
	// its AuthorizationPolicy select, and cookie the generated Secret of its
	// cookie secret.
	proxy: {
		name: "signin"
		port: 4180
		pods: {
			"app.kubernetes.io/name":     "oauth2-proxy"
			"app.kubernetes.io/instance": name
		}
		cookie: "\(name)-cookie"
		// cookieName is the session cookie's. The __Host- prefix makes a
		// browser take it only Secure, from the route's host itself, with
		// no Domain and the path /, as oauth2-proxy sets it here, so a page
		// on another host of the claim's zone or of the cluster's domain,
		// such as another claim's app, cannot set one in its place.
		cookieName: "__Host-\(name)"
	}

	// signOut is the proxy's sign-out path, and fetchSite the values of
	// Sec-Fetch-Site the route lets reach it: same-origin, a link or a form
	// on the route's own pages, and none, a URL the person typed or
	// bookmarked. A browser sends the header on every request; one too old
	// to send it cannot sign out through the route. The route redirects
	// every other request for the path to / (components/project).
	signOut: {
		path:      "/oauth2/sign_out"
		fetchSite: "^(same-origin|none)$"
	}

	// upstreamPolicy is the AuthorizationPolicy that admits the proxy alone to
	// the claim's workload, selecting its pods by the claim's Service's
	// selector. It is the one object of the claim's platform Application
	// that selects the claim's own pods, on purpose, so the check that a
	// claim's pods pass for nothing of the platform's leaves it out
	// (components/project).
	upstreamPolicy: "\(proxy.name)-upstream"

	// #For is one claim's route: route is the claim's, project its name.
	#For: {
		project: string
		route: {
			host:    string
			service: string
			port:    int
		}
		let Zone = IngressGateway.#Claim & {name: project}

		// hostname is <host>.<claim>.<domain>, in the claim's zone, and
		// callback oauth2-proxy's on it, the client's one redirect URI.
		hostname: "\(route.host).\(Zone.domain)"
		callback: "https://\(hostname)/oauth2/callback"
		// parentRef is the claim's zone's listener.
		parentRef: Zone.parentRef
		// client is the proxy's public Keycloak client. The realm's client
		// IDs are one namespace: the prefix project- is reserved, so no
		// claim's name is one.
		client: "project-\(project)"
		// principal is the proxy's mesh identity, which the workload's
		// policy admits.
		principal: "\(Istio.trustDomain)/ns/\(project)/sa/\(proxy.name)"
		// upstream is the claim's Service, by its name in the cluster.
		upstream: "http://\(route.service).\(project).svc.\(Cluster.network.dnsDomain):\(route.port)"
		// groups are the claim's three role groups as the groups claim
		// carries them, full paths: the only people the proxy admits.
		groups: [for ROLE in #ProjectRoles {(#ProjectRoleGroupPath & {"project": project, role: ROLE}).claim}]
	}

	// check is each claim's route on this cluster checked against its own
	// manifests, by claim name: the claim's name where the
	// route is right or the claim has none, and otherwise also a sentence
	// naming the claim and what is wrong, which conflicts with the name and
	// fails the render of the claim's component, which folds it into its name
	// (components/project), as claimManifests does. Its Service must be one of the claim's own manifests, since the workload's
	// policy selects the Service's pods by its selector, which must name at
	// least one label and must not select the proxy's own pods, and its port
	// must be one of the Service's.
	check: {
		for NAME, P in clusterProjects[Cluster.name] {
			(NAME): NAME
			if P.route != _|_ {
				let R = P.route
				let SVC = *projectManifests[NAME]["Service/\(R.service)"].object | {}
				let FOUND = projectManifests[NAME]["Service/\(R.service)"] != _|_
				let SELECTOR = *(SVC.spec.selector & {[string]: string}) | {}
				let PORTS = [for X in *(SVC.spec.ports & [...]) | [] if X.port != _|_ {X.port}]
				let POD = proxy.pods & {"holos.run/project": NAME}
				let PROXY = len(SELECTOR) > 0 && len([for K, V in SELECTOR if [if POD[K] != _|_ {POD[K]}, ""][0] != V {K}]) == 0
				let PROBLEMS = [
					if !FOUND {"its Service \(R.service) is not among the claim's own manifests (projects/\(NAME)/); the route's Service is one of them, whose selector the policy in front of the workload reads"},
					if FOUND && len(SELECTOR) == 0 {"its Service \(R.service) selects no pods by label; the policy in front of the workload selects the pods the Service's selector names"},
					if FOUND && !list.Contains(PORTS, R.port) {"its port \(R.port) is not a port of its Service \(R.service)"},
					if PROXY {"its Service \(R.service) selects the sign-in proxy's own pods; give the workload labels of its own"},
				]
				if len(PROBLEMS) > 0 {
					(NAME): "claim \(NAME)'s route (its file in projects/) is wrong: \(strings.Join(PROBLEMS, "; ")) (components/project.cue, ClaimRoute)"
				}
			}
		}
	}
}

// #ClaimRouteProxyArgs are a claim's route's sign-in proxy's arguments
// (ClaimRoute), every one stated, with no configuration file:
//
//   - The claim's own client, project-<claim>, public, with PKCE, so there
//     is no client secret; a secret file of /dev/null gets past
//     oauth2-proxy's check for one (its issue 1714), and Keycloak skips the
//     secret for a public client. The scopes are the realm's defaults,
//     groups among them, so the ID token carries the full group paths. The
//     callback is the route's own.
//   - allowed-group, once for each of the claim's three groups: a person
//     who signs in and is in none of them is refused by the proxy with a
//     403, and never reaches the workload. A board's proxy admits any realm
//     user and leaves the decision to the shim; this one has nothing behind
//     it that would decide.
//   - The upstream is the claim's Service, with the browser's Host kept.
//     pass-user-headers sends the person's identity, X-Forwarded-User (the
//     token's subject), -Email, -Preferred-Username and -Groups, which
//     oauth2-proxy sets itself, replacing a client's, and the route removes
//     a client's copies first (OAuth2Proxy.identityHeaders). No token goes
//     upstream: not the ID token, not the access token, no Authorization
//     header of the proxy's, and no basic auth.
//   - Not skip-jwt-bearer-tokens: a bearer token in a request is not a
//     sign-in here. Not reverse-proxy: with it oauth2-proxy would read
//     X-Forwarded-Uri and X-Forwarded-Host, which the ingress Gateway passes
//     through from the client.
//   - The session cookie is __Host-signin (ClaimRoute.proxy.cookieName),
//     Secure, host-only and on the path /, as the prefix requires.
//   - cookie-refresh: Keycloak's ID token lives five minutes, so the proxy
//     redeems the session's refresh token for a new one, and the person's
//     groups again, once the session is a minute old. The provider button
//     is skipped, so a request with no session goes straight to Keycloak.
//     The metrics port stays off, since nothing scrapes it.
//   - Signing out, /oauth2/sign_out, ends the Keycloak session as well as
//     the proxy's: backend-logout-url has the proxy itself call the realm's
//     end-session endpoint with the session's ID token as id_token_hint,
//     before it clears its cookie. Keycloak finds the client from the
//     token, so it asks for no confirmation, and ends the session the
//     token's sid names, so the next visit shows Keycloak's password form
//     rather than signing the same person straight back in. The browser
//     never goes to Keycloak for it, so the client needs no post-logout
//     redirect. The proxy then sends the browser to rd, or /, and
//     whitelist-domain allows an absolute rd on the route's own hostname
//     and nowhere else, so the sign-out is no open redirect; a relative rd
//     is the route's already. The route lets only a same-origin or typed
//     request reach the path (ClaimRoute.signOut), so another site, another
//     claim's app among them, cannot sign a visitor out of the realm.
#ClaimRouteProxyArgs: {
	R: _
	out: [
		"--http-address=0.0.0.0:\(ClaimRoute.proxy.port)",
		"--provider=oidc",
		"--oidc-issuer-url=\(Keycloak.issuer)",
		"--client-id=\(R.client)",
		"--client-secret-file=/dev/null",
		"--code-challenge-method=S256",
		"--scope=openid profile email groups",
		"--oidc-groups-claim=\(Keycloak.groupsClaim)",
		for G in R.groups {"--allowed-group=\(G)"},
		"--redirect-url=\(R.callback)",
		"--upstream=\(R.upstream)",
		"--pass-host-header=true",
		"--pass-user-headers=true",
		"--pass-authorization-header=false",
		"--set-authorization-header=false",
		"--pass-access-token=false",
		"--pass-basic-auth=false",
		"--cookie-refresh=1m",
		"--cookie-name=\(ClaimRoute.proxy.cookieName)",
		"--cookie-secure=true",
		"--cookie-samesite=lax",
		"--email-domain=*",
		"--skip-provider-button=true",
		"--backend-logout-url=\(Keycloak.issuer)/protocol/openid-connect/logout?id_token_hint={id_token}",
		"--whitelist-domain=\(R.hostname)",
	]
}
