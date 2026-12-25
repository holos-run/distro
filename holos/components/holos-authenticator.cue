package holos

import (
	"list"
	"regexp"
	"strconv"
	"strings"
)

// PlatformAuthenticator names the platform authenticator, the software
// holos-authenticator, which the holos-authenticator component installs, as
// the Argo CD Application <slug>-authenticator, in front of the Kubernetes
// API server at
// https://k8s.<domain> (overview §4): an Envoy external authorization server
// that verifies a person's Keycloak ID token and answers with the headers that
// make the request an impersonation of them, so Kubernetes RBAC does the rest.
// It runs behind a Gateway of its own (gateway, below), reached through the
// ingress Gateway's k8s listener, as the Substrate shim is (interview Q60).
// istiod reads provider for its mesh configuration, and ingress-gateway reads
// host and namespace for the listener. The identifier is brand-neutral, as a
// CUE identifier cannot follow Brand; the names it holds are built from
// Brand.slug.
PlatformAuthenticator: {
	let Self = PlatformAuthenticator

	// version is the holos-run/authenticator release, and image its image,
	// the tag kept for the reader and the index digest the tag pointed to.
	// Releases are tagged v<version>, from 0.22.0 on, by the repository's
	// release workflow, with a build-provenance attestation.
	version: Cluster.pins.holosAuthenticator.version
	image:   "ghcr.io/holos-run/holos-authenticator:v\(version)@\(Cluster.pins.holosAuthenticator.digest)"

	// namespace holds the manager, its Backend and its ServiceAccounts, and
	// the Gateway and the Deployment istiod creates for it. It is in the
	// mesh: ztunnel enforces who may call the manager's gRPC port. The
	// gateway's pods opt out of ambient by themselves, as every gateway
	// istiod deploys does (istio.io/dataplane-mode: none).
	namespace: name
	// name is the distribution's name for it, <slug>-authenticator: its
	// namespace, its Argo CD Application (registry.cue, which builds the
	// same name, since the platform does not load this file), the manager's
	// Deployment, ServiceAccount and Service, and the extension provider's
	// name in istiod's mesh configuration, which the CUSTOM
	// AuthorizationPolicy names.
	name: "\(Brand.slug)-authenticator"
	// grpcPort is the manager's plaintext ext_authz gRPC port, its
	// --grpc-bind-address default.
	grpcPort: 9000

	// provider is the extension provider istiod's mesh configuration lists
	// (components/istiod): ext_authz over gRPC to the manager's Service.
	provider: {
		name:    Self.name
		service: "\(Self.name).\(Self.namespace).svc.\(Cluster.network.dnsDomain)"
		port:    grpcPort
	}

	// impersonator is the ServiceAccount whose token the manager mints with
	// the TokenRequest API and puts in the forwarded request's
	// Authorization header, the Backend's serviceAccountRef default. It may
	// impersonate users and groups by name, and nothing else.
	impersonator: "\(name)-impersonator"

	// host is the API server's public name, the Backend's spec.host, matched
	// exactly against :authority, and the gateway's listener hostname:
	// k8s.<ingressDomain>, so k8s.<cluster>.<privateDomain> by default
	// (the Cluster_Qualified_Hostnames planning project). The private zone's
	// *.<ingressDomain> record resolves it to the ingress Gateway.
	host: "k8s.\(IngressGateway.domain)"

	// gateway is the Gateway that terminates TLS for host and holds the
	// ext_authz policy, the Lua and the TLS to the API server. Like the
	// Substrate shim's, it has no address: the ingress Gateway's k8s
	// listener passes the connection through to its ClusterIP Service on
	// SNI, so none of its policy runs on the ingress Gateway.
	gateway: {
		// name is the Gateway's. istiod names the Deployment and the
		// ClusterIP Service it creates <name>-istio.
		name:    "k8s"
		service: "\(name)-istio"
		// serviceAccount is the one the Gateway's
		// gateway.istio.io/service-account annotation names and istiod
		// creates, and principal its mesh identity, the only one the
		// manager's gRPC port admits.
		serviceAccount: "k8s-gateway"
		principal:      "\(Istio.trustDomain)/ns/\(Self.namespace)/sa/\(serviceAccount)"
		// parameters is the ConfigMap the Gateway's
		// infrastructure.parametersRef names.
		parameters: "k8s-gateway"
	}

	// The names a Backend makes of a token, which Kubernetes RBAC compares
	// with every binding's subjects character for character, as the API
	// server's own --oidc-username-prefix and --oidc-groups-prefix do:
	//
	//   - a person is oidc:<email>, lowercased, from the token's email,
	//     which the Backend takes only with email_verified true;
	//   - a group is oidc:<group>, lowercased, from the groups claim's full
	//     path (Keycloak.groupsClaim): oidc:/platform/owners.
	//
	// The prefixes keep a token's names out of the API server's own, such
	// as system:masters, and requirePrefix makes the Backend refuse any
	// name without them. That is oidcNames, from 0.25.0. Before it a person
	// is oidc:<preferred_username> and a group its full path, unprefixed
	// (interview Q62). #User and #Group are the one spelling of each, which
	// every binding of a person or a group on the cluster, the allowlists
	// below and each claim's GroupGrant and impersonator role are written
	// with.
	usernamePrefix: "oidc:"
	groupsPrefix:   "oidc:"
	usernameClaim: [if oidcNames.released {"email"}, "preferred_username"][0]

	// oidcNames is the pin gate for those names. released is whether the
	// pinned release has oidc.requireEmailVerified, oidc.lowercaseUsername,
	// oidc.lowercaseGroups and requirePrefix, 0.25.0 and later. Where it is
	// on, the Backends set all four with both prefixes, and every name below
	// is the new one. The move renames every kubectl user once, from
	// oidc:<username> to oidc:<email>, and every group, from its path to
	// oidc:<path>, in one render but not in one sync: the names are in
	// several Argo CD Applications, which sync each on its own, the
	// authenticator's, and each claim's project-<name>. Until each has synced, a
	// person whose binding is in one not yet synced is refused, and the old
	// kro-groupgrants policy refuses a claim's new GroupGrant until
	// kro has synced (README.md, holos-authenticator, Bumping to
	// 0.25.0, which gives the order to sync them in). Everywhere else the
	// names are as before.
	oidcNames: {
		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, version)
		released: strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 25
		// group is what a group's name starts with: groupsPrefix, or
		// nothing before the gate.
		group: [if released {groupsPrefix}, ""][0]
	}

	// #User is the Kubernetes user a person signs in as: username and email
	// are their realm user's.
	#User: {
		username: string
		email:    string
		out: [if oidcNames.released {usernamePrefix + strings.ToLower(email)}, usernamePrefix + username][0]
	}

	// #Group is the Kubernetes group a realm group is forwarded as: claim
	// is its full path, as the groups claim carries it.
	#Group: {
		claim: string
		out: [if oidcNames.released {groupsPrefix + strings.ToLower(claim)}, claim][0]
	}

	// users are the users (#User) the kubectl Backend's impersonator may
	// impersonate, so the people who may use kubectl at all: a token for
	// anyone else is verified, and the API server refuses the impersonation
	// with 403. They are the resourceNames of the impersonator's users rule.
	// Each is one of the platform's people, the site's owners
	// (Keycloak.users), whose Users keycloak-realm renders, or is an owner or
	// editor of a project on this cluster, whose claim creates or adopts
	// them (#ProjectBoundMembers, collections.cue), each once. Where the
	// claims' own ClusterRoles alone name their owners and editors
	// (groupGrants.only), the site's owners alone.
	users: [...string]
	users: [for U, E in {
		for U, P in Keycloak.users {(U): P.email}
		if !groupGrants.only
		let M = #ProjectBoundMembers[Cluster.name]
		for U in list.SortStrings([for U, _ in M {U}]) {(U): M[U]}
	} {(#User & {username: U, email: E}).out}]

	// groups are the groups (#Group) that the kubectl Backend forwards and
	// its impersonator may impersonate: one list, the Backend's
	// groupMapping.anyOf and the resourceNames of the impersonator's groups
	// rule, so the two cannot drift apart. A group in a token but not here
	// is dropped, and logged, rather than refused: the API server refuses a
	// whole request whose groups include one the impersonator may not
	// impersonate. Granting a group something is a binding of its own, such
	// as the cluster-admin binding of owners in the holos-authenticator
	// component, or the RoleBindings of the owner and editor groups of each
	// project on this cluster in its namespace (components/project), whose
	// claims the ProjectClaim collection adds here (#ProjectBoundGroupClaims,
	// collections.cue) from the definition the RoleBindings' subjects are
	// made from. Where the claims' GroupGrants alone add them
	// (groupGrants.only), the site's owner group alone.
	groups: [...string]
	groups: [for G in list.Concat([[Keycloak.groups.owners.path], if !groupGrants.only {#ProjectBoundGroupClaims[Cluster.name]}]) {(#Group & {claim: G}).out}]

	// backend is the name of the one Backend (components/holos-authenticator),
	// which a claim's GroupGrant names.
	backend: "kubernetes"

	// defaultPort is the pin gate for routing a Host with its scheme's
	// default port, k8s.<domain>:443, to the Backend for k8s.<domain>, as
	// client-go's in-cluster configuration sends it. released is whether the
	// pinned release does, 0.24.4 and later; before it such a request is
	// denied as an unknown host. Headlamp's in-cluster mode needs it
	// (Headlamp.inCluster).
	defaultPort: {
		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\.([0-9]+)"#, version)
		let Minor = strconv.Atoi(V[2])
		released: strconv.Atoi(V[1]) > 0 || Minor > 24 || (Minor == 24 && strconv.Atoi(V[3]) >= 4)
	}

	// groupGrants is the pin gate for authenticator.holos.run's GroupGrant,
	// the kind that adds a group to the Backend's groupMapping.anyOf with an
	// object of its own, in place of an entry in groups, above (the
	// Claim_Records_On_KRO planning project).
	//
	// released is whether the pinned release has the kind, 0.23.0 and later.
	// enabled is released: every cluster runs the authenticator. Where it is
	// on, the component vendors the kind's CRD and the manager's Role reads
	// GroupGrants and writes their status, Argo CD checks a GroupGrant's
	// health from its Ready condition (components/argocd), each claim's
	// Application skips the dry run of a kind whose CRD is not established
	// yet (components/argocd-apps), and each claim
	// renders, in its platform Application (components/project), a GroupGrant
	// in this namespace naming its owner and editor groups, and a ClusterRole
	// and ClusterRoleBinding of its own that let the impersonator impersonate
	// those groups and its owners and editors, by name. Everywhere else the pin is all that
	// moves, and nothing renders differently.
	//
	// The step is additive: groups and users, above, keep each claim's
	// entries beside the claim's own objects, so no owner loses kubectl
	// between two syncs. only is the second step, the cluster's pin
	// holosAuthenticator.groupGrantsOnly, set in a change of its own once the
	// claims' objects are verified there
	// (the-shared-entries-and-the-hook-job-removed): groups and users then
	// keep the platform's own names alone, /platform/owners and the site's
	// owners, so the shared rules' resourceNames, which must never be empty,
	// stay non-empty, and the Backend's anyOf with them.
	groupGrants: {
		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, version)
		released: strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 23
		enabled:  released
		let P = Cluster.pins.holosAuthenticator
		only: enabled && [if P.groupGrantsOnly != _|_ {P.groupGrantsOnly}, false][0]
	}

	// secretsManager is the Backend of the Secrets Manager console
	// (SecretsManager), whose server is to call the Kubernetes API as the
	// person signed in to it, with their ID token, so that Kubernetes RBAC
	// authorizes and the API server's audit log names them. It is the second
	// Backend, on the same Gateway as kubectl's, at a host of its own that
	// only pods resolve, and it renders where oidcNames is on: with it the
	// person and their groups are the names kubectl's Backend makes, and
	// requirePrefix holds every name to its prefix, which is what lets its
	// impersonator impersonate any user and any group.
	//
	//   - backend is the Backend's name.
	//   - service is a ClusterIP Service of the gateway's pods, and host its
	//     name, <service>.<namespace>.svc, the Backend's spec.host and the
	//     Gateway's second listener's hostname. Not under ingressDomain: the
	//     ingress Gateway's k8s listener passes k8s.<domain> alone, so the
	//     host is reached from inside the cluster alone.
	//   - port is the second listener's port, which the Service's 443 targets.
	//     A port of its own, not kubectl's 443, so that a NetworkPolicy can
	//     admit the console's pods (SecretsManager.labels) to it and no other
	//     pod: the gateway terminates plain TLS and is not in the mesh, so it
	//     sees no caller's identity to refuse others by. An
	//     AuthorizationPolicy on the Gateway keeps the host on this port
	//     alone, and this port to the host.
	//   - url is the API server's URL as the console calls it, its
	//     --kubernetes-backend-url from secrets-manager 0.22.0
	//     (SecretsManager.rbac), which only the shadow and kubernetes modes
	//     call.
	//   - impersonator is the ServiceAccount the manager mints the Backend's
	//     credential for, with a ClusterRole of its own.
	//   - certificate is the host's Certificate, from the private CA, whose
	//     root the console trusts already (--ca-cert).
	secretsManager: {
		enabled:      oidcNames.released
		backend:      SecretsManager.name
		service:      "k8s-\(SecretsManager.name)"
		host:         "\(service).\(Self.namespace).svc"
		url:          "https://\(host)"
		impersonator: "\(Self.name)-\(SecretsManager.name)-impersonator"
		listener:     SecretsManager.name
		port:         8443
		certificate:  service
	}

	// delegatedWrites are the two Backends of delegated writes (the
	// Delegated_Writes planning project, sections 4 and 5): the platform
	// broker presents a delegation record, a JWT the Holos Console signs, as
	// its bearer token, and the Backend verifies it against the console's
	// keys, found by OIDC discovery, and impersonates the person it names.
	// writes is for a contract write or delete as an owner of a project,
	// and firstWrite for the first write of a project, the creation of its
	// ProjectRoot, as a person in the claimers group. Each has its own
	// impersonator, host, listener, port, Certificate, NetworkPolicy and
	// deny rule, as secretsManager has, since a Backend is chosen by host
	// alone and only the broker's pods may reach either.
	//
	// released is whether the pinned release has oidc.requiredClaims and
	// extra keys with a '/', 0.26.0 and later: without the first a record
	// for one Backend would be accepted by the other, and without the second
	// the Backend refuses DelegatedWrites.extras. enabled is the cluster's
	// own switch, Cluster.delegatedWrites.enabled, which cue vet refuses on
	// an older release (clusters.cue). Neither Backend grants anything by
	// itself: their impersonators hold only the constrained grants the
	// console-project-root component binds to them
	// (DelegatedWrites.roles), on a cluster that names it.
	//
	//   - backend is each Backend's name, which is also its impersonator's,
	//     the names DelegatedWrites gives the accounts
	//     (components/console-project-root.cue).
	//   - service, host, url, listener, port and certificate are as
	//     secretsManager's, each a port of its own on the same Gateway.
	//   - purposes are the record's holos_purpose values the Backend takes
	//     (oidc.requiredClaims), so a record for one is refused at the other,
	//     and an owner-change record at both.
	delegatedWrites: {
		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, version)
		released: strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 26
		enabled:  released && Cluster.delegatedWrites.enabled

		writes: #DelegatedBackend & {
			backend: "delegated-writes"
			port:    8444
			purposes: ["contract-write", "contract-delete"]
		}
		firstWrite: #DelegatedBackend & {
			backend: "delegated-first-write"
			port:    8445
			purposes: ["first-write"]
		}
	}

	// formChanges are the two Backends of the changes that people make in the
	// Holos Console with the forms of a capability (the Capability_Catalog
	// planning project, a-form-writes-to-the-cluster-as-the-person). A form's
	// record is a delegation record of the purpose form-write. It names one
	// object, and the owner or the editor group of its project, where a record
	// of delegatedWrites names the owner group alone, so each Backend is a new
	// one with an impersonator of its own, and delegatedWrites is as it was.
	//
	//   - writes takes the record from the broker, for a kind that the broker
	//     writes itself: create, get and patch of the kinds that a form names
	//     (kinds), and of no other.
	//   - sites takes it from the Holos API, which alone writes StaticSite: the
	//     broker presents the record to the Holos API, which makes its checks
	//     and writes the site as the person: update of staticsites alone. It
	//     stamps the user extra that the writers' policy of api.holos.run asks
	//     for, as holosAPI does.
	//
	// Each impersonator may name any person and any group with the prefix. What
	// holds them to a project is policy, two admission policies: the person must
	// be an owner or an editor in the ConfigMap project of the namespace, and
	// the object must be the one the record names. So a person that the project
	// no longer lists is refused, though their record is still good.
	//
	// enabled is where the cluster has delegated writes, constrained
	// impersonation and the Holos API's Backend, a broker that takes forms, from
	// 0.26.0, and a Holos API whose pin says that it takes a form's record
	// (holosAPI.forms, pins/pins.cue). That Holos API reads the console's keys
	// over HTTPS, so its CA file must hold the root of the console's certificate:
	// the private CA's bundle holds a public one where PublicNames is enabled.
	//
	// kinds are the kinds that the forms of the cluster's capabilities name, by
	// group and resource: those of HolosAPI.capabilities, but the ones of
	// api.holos.run, which the Holos API alone writes, and the contract kinds
	// (Contracts), which only a project's owners write; and those of
	// Capabilities.forms.
	formChanges: {
		let V = strings.Split(Cluster.pins.holosBroker.version, ".")
		enabled: [if delegatedWrites.enabled if Cluster.constrainedImpersonation if holosAPI.enabled if HolosBroker.enabled
			if strconv.Atoi(V[0]) > 0 || strconv.Atoi(V[1]) >= 26
			if Cluster.pins.holosAPI.forms != _|_ {Cluster.pins.holosAPI.forms}, false][0]

		writes: #DelegatedBackend & {
			backend: "delegated-form-writes"
			port:    8447
			purposes: ["form-write", if deletes.enabled {deletes.purpose}]
		}
		sites: #DelegatedBackend & {
			backend: "delegated-site-writes"
			port:    8448
			purposes: ["form-write", if deletes.sites {deletes.purpose}]
		}

		policy: {
			object: "delegated-form-writes"
			member: "delegated-form-writers"
		}
		site: {group: "api.holos.run", resource: "staticsites"}
		kinds: {
			for _, C in HolosAPI.capabilities if C.forms != _|_ {
				for F in C.forms if F.group != site.group
				if !list.Contains([for K in Contracts {"\(K.group)/\(K.resource)"}], "\(F.group)/\(F.resource)") {
					(F.group): (F.resource): true
				}
			}
			for _, R in Capabilities.forms {(Capabilities.group): (R): true}
		}

		// deletes are the kinds whose objects a person deletes in the console,
		// one at a time, by name (the Tools_And_Outside_Services planning
		// project, turning-a-capability-off-lists-what-still-runs). The record
		// has a purpose of its own, object-delete, and each of the two Backends
		// takes it: writes, whose impersonator then has delete of kinds, and
		// sites, whose impersonator then has delete of staticsites.
		//
		//   - enabled is where the broker takes such a record, from 0.31.0.
		//   - extra is the user extra with the record's purpose, which these two
		//     Backends alone stamp. The policies hold a delete to object-delete
		//     and a change to form-write, so a record for one does not do the
		//     other.
		//   - kinds are the kinds that the lists of the cluster's capabilities
		//     name, since the console shows no other object: those of
		//     HolosAPI.capabilities and of Capabilities.deletes. A kind of
		//     withheld is not here. ownerOnly is a kind that an owner alone
		//     deletes: a contract kind (Contracts), which the pairing policy says,
		//     and one whose rights an editor does not have. A static site is here
		//     where the pinned Holos API takes the record (pins.holosAPI.deletes).
		//   - withheld are the kinds with a list that nobody can delete with
		//     their own rights: a project's people may not write a tool server
		//     yet, until mcpserver-as-a-capability is live.
		deletes: {
			enabled: [if formChanges.enabled if strconv.Atoi(V[0]) > 0 || strconv.Atoi(V[1]) >= 31 {true}, false][0]
			purpose: "object-delete"
			extra:   "delegated.holos.run/purpose"
			withheld: ["toolhive.stacklok.dev/mcpservers"]
			sites: [if enabled if Cluster.pins.holosAPI.deletes != _|_ {Cluster.pins.holosAPI.deletes}, false][0]
			let Owned = [for K in Contracts {"\(K.group)/\(K.resource)"}]
			kinds: {
				if enabled {
					for _, C in HolosAPI.capabilities if C.lists != _|_ {
						for L in C.lists if L.group != site.group && !list.Contains(withheld, "\(L.group)/\(L.resource)") {
							(L.group): (L.resource): ownerOnly: list.Contains(Owned, "\(L.group)/\(L.resource)")
						}
					}
					for _, KS in Capabilities.deletes for K in KS {
						(K.group): (K.resource): ownerOnly: K.ownerOnly || list.Contains(Owned, "\(K.group)/\(K.resource)")
					}
				}
			}
			// all are kinds and the static site, as the broker's file has them
			// (HolosBroker.deletes).
			all: list.Sort([
				for G, RS in kinds for R, K in RS {group: G, resource: R, ownerOnly: K.ownerOnly},
				if sites {{group: site.group, resource: site.resource, ownerOnly: false}},
			], {x: _, y: _, less: "\(x.group)/\(x.resource)" < "\(y.group)/\(y.resource)"})
		}
	}

	// holosAPI is the Backend of the Holos API (HolosAPI, the
	// Delegated_Writes planning project, moving the Holos API to
	// impersonation), whose server writes the records a request names as
	// the request's caller: it presents the caller's own access token, whose
	// aud is the API's (HolosAPI.audience), and the Backend names the
	// person as kubectl's Backend does, oidc:<email> and their groups, and
	// impersonates them. It also stamps the user extra extra.key from the
	// token's azp, the client the person called the API with, which the
	// API's writers' policy (config/admission/writers.yaml of
	// holos-run/holos-api) requires of a person's write: kubectl's Backend
	// stamps no such extra, so the same person with kubectl is refused.
	// Only this Backend's impersonator may set the extra.
	//
	// released is whether the pinned release takes extra keys with a '/',
	// 0.26.0 and later. enabled is where the cluster enables holos-api and
	// its pin sets impersonation (pins/pins.cue), with the names of
	// oidcNames. The server then gets url as --kubernetes-backend-url
	// (components/holos-api of the site). service, host, url, listener,
	// port and certificate are as secretsManager's, a port of its own on
	// the same Gateway, which only the API's pods may reach.
	holosAPI: {
		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, version)
		released: strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 26
		let Pin = [if Cluster.pins.holosAPI.impersonation != _|_ {Cluster.pins.holosAPI.impersonation}, false][0]
		enabled:      released && oidcNames.released && HolosAPI.enabled && Pin
		backend:      HolosAPI.server
		service:      "k8s-\(HolosAPI.server)"
		host:         "\(service).\(Self.namespace).svc"
		url:          "https://\(host)"
		impersonator: "\(Self.name)-\(HolosAPI.server)-impersonator"
		listener:     HolosAPI.server
		port:         8446
		certificate:  service
		extra: {
			key:        "api.holos.run/client"
			valueClaim: "azp"
		}
	}

	#DelegatedBackend: {
		backend:      string
		impersonator: backend
		service:      "k8s-\(backend)"
		host:         "\(service).\(Self.namespace).svc"
		url:          "https://\(host)"
		listener:     backend
		port:         int
		certificate:  service
		purposes: [...string] & [_, ...]
	}
}
