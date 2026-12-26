package holos

import (
	"list"
	"strings"
)

// registry lists the platform's components in sync order: the levels of
// registryLevels, below, end to end. Each has a priority, its place in the
// stack (#Registration), and a cluster takes the stack up to
// standard, the optional entries it names (#Cluster.components, clusters.cue),
// and the claims that select it (collections.cue), but
// for an entry that requires an arm of a union the cluster is not on, such as
// ceph-csi-rbd on a cluster whose storage is localPath (requires).
// clusterRegistry, below, is that list for each cluster:
// platform/platform.cue renders it, and every entry in it gets an Argo CD
// Application (components/argocd-apps). The order is also the order to apply
// components by hand in.
registry: [...#Registration]
registry: list.Concat(registryLevels)

// registryLevels is the registry by sync level: a list of levels, each a list
// of the entries that sync together. An entry comes at a level after every
// entry it needs, and the comment on each says what those are. Entries at one
// level need nothing of each other, and their order within it means nothing.
//
// An Application's sync wave is its level's place among the levels its cluster
// takes an entry of (clusterWaves, below). The waves order the root
// Application's own syncs: when a cluster is bootstrapped it creates the
// Applications of one level, waits for all of them to be Synced and Healthy
// (argocd-cm's health check for Applications, components/argocd), then
// creates the next level's. Every later sync of the root walks the same waves,
// and on a cluster that promotes (Promotion, components/promotion.cue) every
// promotion is one, since it moves every Application to a new digest: a level
// costs it several seconds whether or not anything in it changed, and an entry
// more at a level costs next to nothing. So put a new entry at the first level
// after what it needs, and make a level of its own only where none fits. On a
// cluster that syncs from git each Application, once created, polls main and
// syncs on its own, so a later merge syncs the components it touches in
// parallel, and a component whose dependency is not ready yet relies on its
// sync retry.
//
// An entry that is not Healthy holds back the levels after its own, and none
// of the entries beside it.
//
// rendertest's sync level tests check the committed render of every cluster:
// a component that renders an object of a kind, or in a namespace, that
// another component makes comes at a later wave than that component. What a
// component needs that its manifests do not show, such as a running webhook,
// only the comments say.
//
// They are moduleLevels, below, the module's own, with the entries a site adds
// put in their places (site: registry). With no site they are moduleLevels.
registryLevels: [...[...#Registration]]
registryLevels: [
	for I, L in moduleLevels
	for D in list.Range(0, 1+list.Max([0, for _, P in _sitePlaces {P.depth}]), 1)
	let Site = [for N in list.SortStrings([for N, P in _sitePlaces if P.level == I && P.depth == D {N}]) {
		for K, V in site.registry[N] if K != "after" && K != "with" {(K): V}
	}]
	let In = list.Concat([[if D == 0 for C in L {C}], Site])
	if len(In) > 0 {In},
]

// #Registration is one component in the registry.
#Registration: {
	// name is the component's name in deploy/ and in Argo CD.
	name: string
	// component is its directory under components/: its name, unless one
	// directory renders several components, as components/project renders
	// one per ProjectClaim (collections.cue).
	component: string | *name
	// priority is the component's level in the stack, in Debian's Priority
	// vocabulary: required at the bottom, then important, then standard, and
	// optional at the top. A cluster takes the stack up to standard, plus the
	// optional entries it names (#Cluster.components), less the entries that
	// require an arm of a union it is not on (requires): the cluster picks its
	// components, as a Debian machine picks its packages, and a component
	// never names clusters; only a claim does, by label. Nothing may depend on
	// a component above it in the stack, further up toward optional: that is
	// a layering violation (docs/glossary.md). Stack order is not sync order:
	// the registry's levels are (registryLevels), so secrets-manager,
	// standard, syncs before kro, optional, and with toolhive-operator,
	// optional too.
	//
	// It has no default (Second_Cluster interview Q19): a forgotten field
	// that defaulted to optional would render nowhere with every check
	// passing. Left out, it fails cue vet, which says only that some
	// instances are incomplete; cue vet -c names the entry.
	priority!: "required" | "important" | "standard" | "optional"
	// requires are the arms of the cluster's unions the entry works on alone
	// (#Cluster.variant, clusters.cue), by union: ceph-csi-rbd's storage is
	// ceph, quay's registry is quay. A cluster on another arm does not take
	// the entry, whatever its priority, and one that states it takes the entry
	// as its priority says. It is not a level of the stack: an entry at
	// standard that requires an arm is still standard, the rule that nothing
	// depends on an entry further up the stack stands, and what depends on an
	// entry that requires an arm requires that arm too, or renders its part of
	// the dependence only where the cluster is on it, as the realm's
	// svc-quay-controller does (components/keycloak-realm). Most entries work
	// on every arm and require nothing.
	requires: {
		storage?:  #Variants.storage
		registry?: #Variants.registry
		ingress?:  #Variants.ingress
	}
	// parameters are the component's CUE tags, beside clusterName, which
	// every component gets (platform/platform.cue): project, for a
	// ProjectClaim's.
	parameters: [string]: string
	// syncOptions are added to the Application's sync options, after the
	// ones every Application has.
	syncOptions: [...string]
	// ignoreDifferences are the Application's: fields Argo CD neither
	// reports out of sync nor heals, such as one a Job writes after the
	// sync.
	ignoreDifferences: [...{...}]
	// siteOnly says the component's directory is a site's, not the
	// module's: its CUE, and every other file of it, are in the site
	// directory's cue/components/<component>/, which cmd/render --site-dir
	// adds to the module (docs/sites.md, A site's own component). Its entry
	// stays here, alone at its level, so a cluster names it and its sync wave
	// holds its place,
	// and what other components render for it reads only the module's
	// part, such as HolosAPI (components/holos-api.cue). The platform
	// renders it, and argocd-apps gives it an Application, only where the
	// site lists it in site: components (Rendered, below): a render with no
	// site renders neither, and leaves its wave unused: that hole in the
	// committed render's waves is how promote knows that the cluster takes
	// the entry, and at which wave (cmd/promote, A site's own components).
	siteOnly: *false | true
}

// site: components names the components whose directories a site directory
// adds to the module, each an entry of the registry that is siteOnly
// (#Registration.siteOnly). A render with no site directory lists none. A
// site lists them beside its clusters, in a file of package holos of its
// cue/, in this form, which promote reads from the site commit
// (cmd/promote, A site's own components):
//
//	site: components: ["holos-api"]
site: components: *[] | [...string]

// site: owns names the clusters a site owns, each one of its site: clusters: the
// site commits their pins and their whole render, the module holds neither, and
// promote compares their renders with the site's (cmd/promote, A cluster the
// site owns). A render with no site directory lists none. A site writes it in
// this form, which promote reads from the site commit:
//
//	site: owns: ["laptop"]
site: owns: *[] | [...string]

// site: registry are the entries a site directory adds to the registry, by
// name: components whose names no file of the module holds. Each is an entry as
// the module's are, with its priority, and says its place by another entry, one
// of the module's or of the site's own. after puts it at a level of its own,
// straight after the other's; with puts it at the other's level, beside it. Two
// entries after entries of one level share the level after it. So an entry
// moves no other to an earlier place, and a level that a cluster takes for a
// site's entry alone moves the waves after it by one on that cluster
// (clusterWaves, below).
//
// Its directory is the site's, cue/components/<component>/, or one of the
// module's, for one more instance of a component that takes parameters. A
// cluster takes the entry as it takes any: up to standard always, and an
// optional one where its components name it (#Cluster.components).
//
//	site: registry: {
//		reports: {priority: "optional", after: "kargo"}
//		"reports-ui": {priority: "optional", with: "hello"}
//	}
//
// Neither the name nor the place is in the distro commit, and promote compares a
// render with that commit's, so it refuses a cluster that takes such an entry
// (cmd/promote), unless the site owns the cluster (site: owns). A component a
// site brings to any other cluster that promotes is a siteOnly entry (site:
// components).
site: registry: [NAME=string]: #SiteRegistration & {name: NAME}

// #SiteRegistration is an entry a site adds: a #Registration and its place,
// one of after and with (_siteRegistry). It is not siteOnly, which marks the
// module's own entries.
#SiteRegistration: {
	#Registration
	name:     =~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$"
	siteOnly: false
	after?:   string
	with?:    string
}

// _sitePlaces is the place of each entry of site: registry: level, the level of
// moduleLevels it is at or after, and depth, how many levels after it, 0 for
// that level itself. An entry with no place, or whose place is an entry that is
// not there, has none, which _siteRegistry refuses.
_sitePlaces: {
	for N, E in site.registry
	let Near = [if E.after != _|_ {E.after}, if E.with != _|_ {E.with}, ""][0]
	let Step = [if E.after != _|_ {1}, 0][0] {
		if _moduleLevelOf[Near] != _|_ {
			(N): {level: _moduleLevelOf[Near], depth: Step}
		}
		if _moduleLevelOf[Near] == _|_ if site.registry[Near] != _|_ {
			(N): {level: _sitePlaces[Near].level, depth: _sitePlaces[Near].depth + Step}
		}
	}
}

// _moduleLevelOf is the level of each entry of the module, by name.
_moduleLevelOf: {
	for I, L in moduleLevels for C in L {(C.name): I}
}

// _siteRegistry checks each entry of site: registry: its name is no entry of
// the module's, nor a claim's (project-<name>, collections.cue), it says its
// priority and one place, its place is an entry, and it comes before
// argocd-apps, whose Application is the root's and is alone at the last wave.
// Entries placed by each other in a loop fail cue vet too, with no message of
// their own.
_siteRegistry: {
	for N, E in site.registry {
		"site: registry names \(N), which the module's registry has already or keeps for a claim (registry.cue)": (_moduleLevelOf[N] == _|_ && !strings.HasPrefix(N, "project-")) & true
		"site: registry: \(N) says its priority":                                                                 (E.priority != _|_) & true
		"site: registry: \(N) says its place with one of after and with": len([if E.after != _|_ {1}, if E.with != _|_ {1}]) == 1 & true
		for P in [if E.after != _|_ {E.after}, if E.with != _|_ {E.with}] {
			"site: registry: \(N) is placed by \(P), which is no entry of the registry": (_moduleLevelOf[P] != _|_ || site.registry[P] != _|_) & true
		}
		if _sitePlaces[N] != _|_ {
			"site: registry: \(N) must come before argocd-apps, which is alone at the last level": _sitePlaces[N].level < _moduleLevelOf["argocd-apps"] & true
		}
	}
}

// _siteComponents checks that each component a site lists is an entry of the
// registry that is siteOnly.
_siteComponents: {
	for N in site.components {
		"site: components names \(N), which is no siteOnly entry of the registry (registry.cue)": len([for C in registry if C.name == N && C.siteOnly {C}]) == 1 & true
	}
}

// _siteOnlyLevels checks that a siteOnly entry is alone at its level. Beside
// another entry it would leave no wave unused in the committed render, and
// promote would refuse the site's render of it.
_siteOnlyLevels: {
	for L in registryLevels for C in L if C.siteOnly {
		"registry.cue: \(C.name) is siteOnly, so it must be alone at its level": len(L) == 1 & true
	}
}

// Rendered is, for each entry of the registry, whether a render renders it:
// every entry the module has, and a siteOnly entry only where the site lists
// it in site: components. platform/platform.cue and components/argocd-apps
// read it, so a site's component has its Application exactly where it
// renders.
Rendered: {
	for C in registry {
		(C.name): !C.siteOnly || list.Contains(site.components, C.name)
	}
}

// #OptionalComponents are the names a cluster may list in
// #Cluster.components: the optional entries, but for the claims', which are
// the ones with a project parameter. A claim is optional too
// (#ProjectRegistrations), but it selects its clusters by label rather than
// being named by them (#Project.clusterSelector), so naming one fails cue vet. A
// claim's atespace and route render only on a cluster that names both substrate
// and substrate-shim (AteGateway.servesClaims, components/substrate-shim.cue);
// on any other cluster it selects, the claim renders the rest of what it stands
// for.
#OptionalComponents: [
	for C in registry if C.priority == "optional" && C.parameters.project == _|_ {C.name},
]

// clusterRegistry is the registry as each cluster takes it, by cluster name,
// in the registry's order: every entry up to standard, and of the optional
// ones those the cluster names and the claims that select it (clusterProjects,
// collections.cue), less any
// entry that requires an arm of a union the cluster is not on
// (#Registration.requires).
//
// It is a map in the root, not a filter on Cluster, because the platform reads
// it too: Cluster is defined in components/component.cue, which the platform
// instance does not load, and the platform never gets the clusterName tag
// (tags.cue), so a filter on that would quietly read its default, marina,
// for every cluster.
clusterRegistry: {
	for NAME, CLUSTER in clusters {
		let Taken = list.Concat([
			CLUSTER.components,
			[for PROJECT, _ in clusterProjects[NAME] {"project-\(PROJECT)"}],
		])
		(NAME): [
			for C in registry
			if C.priority != "optional" || list.Contains(Taken, C.name)
			if len([for UNION, ARM in C.requires if CLUSTER.variant[UNION] != ARM {UNION}]) == 0 {C},
		]
	}
}

// clusterWaves is the sync wave of each entry a cluster takes, by cluster and
// entry name: the place of the entry's level among the levels the cluster takes
// an entry of, from 0. So the waves have no gap, but for a siteOnly entry's
// where no site renders it, and a level the cluster takes nothing of does not
// move them. components/argocd-apps writes them. last is the last wave.
clusterWaves: {
	for NAME, TAKEN in clusterRegistry {
		let Names = {for C in TAKEN {(C.name): true}}
		let Levels = [
			for L in registryLevels
			let In = [for C in L if Names[C.name] != _|_ {C.name}]
			if len(In) > 0 {In},
		]
		(NAME): {
			last: len(Levels) - 1
			waves: {
				for WAVE, L in Levels for N in L {(N): WAVE}
			}
		}
	}
}

// moduleLevels are the module's own entries, by level (registryLevels, above).
moduleLevels: [...[...#Registration]]
moduleLevels: [
	[
		// cilium is the CNI and kube-proxy replacement. Nothing else gets a pod
		// address until it is up.
		{name: "cilium", priority: "required"},
	],
	[
		// cilium-resources holds the Cilium custom resources: the LB IPAM pools,
		// the L2 announcement policy and the ambient kubelet probe policy. The
		// operator registers their CRDs when it starts, after cilium is synced,
		// so the dry run Argo CD makes before applying skips kinds it cannot
		// find yet.
		{
			name:     "cilium-resources"
			priority: "required"
			syncOptions: ["SkipDryRunOnMissingResource=true"]
		},
		// coredns replaces the CoreDNS Talos deploys, to own the Corefile.
		{name: "coredns", priority: "required"},
	],
	[
		// argocd syncs everything from git, itself included. It needs pod
		// networking and DNS to reach GitHub, and nothing else, so it comes
		// straight after them.
		{name: "argocd", priority: "required"},
	],
	[
		// gateway-api is the Gateway API CRDs, standard channel, at the release
		// Istio supports, installed ahead of Istio.
		{name: "gateway-api", priority: "important"},
		// cert-manager, its CRDs and its webhook.
		{name: "cert-manager", priority: "important"},
		// prometheus-operator-crds is the Prometheus Operator's CRDs, from a
		// chart of their own, which Argo CD neither prunes nor deletes. It
		// needs nothing, and comes this early because the components from
		// cloudnative-pg on render a ServiceMonitor or a PodMonitor of their own
		// on a cluster that takes kube-prometheus-stack.
		{name: "prometheus-operator-crds", priority: "optional"},
	],
	[
		// approver-policy approves cert-manager's CertificateRequests by policy,
		// in place of cert-manager's own approver: its CertificateRequestPolicy
		// CRD, its controller and its webhook. It needs only cert-manager's
		// CRDs, whose requests it watches.
		{name: "approver-policy", priority: "important"},
	],
	[
		// private-ca is the bootstrap Issuer, the root, the ClusterIssuer and the
		// CertificateRequestPolicies that let them sign. It needs cert-manager's
		// CRDs established and its controller running, and approver-policy's
		// CRD, so it comes after both.
		{name: "private-ca", priority: "important"},
	],
	[
		// trust-manager, its Bundle CRD and its webhook. Its webhook certificate
		// is a cert-manager Certificate, so it comes after cert-manager.
		{name: "trust-manager", priority: "important"},
	],
	[
		// private-ca-bundle is the Bundle that copies the root into every
		// namespace. It needs trust-manager's CRD and the root's Secret.
		{name: "private-ca-bundle", priority: "important"},
		// istio-base is Istio's CRDs and the istio-system namespace, ahead of
		// everything else of Istio's.
		{name: "istio-base", priority: "important"},
	],
	[
		// istiod is the mesh's control plane. It mounts the private-ca
		// ConfigMap, so it comes after private-ca-bundle.
		{name: "istiod", priority: "important"},
	],
	[
		// istio-cni and ztunnel are the ambient node agents. Both wait on istiod
		// for their configuration and certificates.
		{name: "istio-cni", priority: "important"},
	],
	[
		{name: "ztunnel", priority: "important"},
	],
	[
		// cloudnative-pg is the CloudNativePG operator, its CRDs and its
		// webhooks; each consumer writes its own Cluster. Its webhook
		// certificate is a cert-manager Certificate from the private-ca
		// ClusterIssuer, so it comes after private-ca.
		{name: "cloudnative-pg", priority: "important"},
		// external-secrets is the External Secrets operator, its CRDs and its
		// webhook; components generate their own secrets with it
		// (#GeneratedSecret). Its webhook certificate is a cert-manager
		// Certificate from the private-ca ClusterIssuer, so it comes after
		// private-ca.
		{name: "external-secrets", priority: "important"},
		// management-namespaces is the Secrets Manager's management organization
		// and project, seabank-org-platform and seabank-prj-platform
		// (<slug>-org-platform and <slug>-prj-platform, Brand), and the
		// RoleBinding that grants the server's secrets verbs in the project. A
		// consumer of a platform secret renders its per-namespace store's Role
		// and RoleBinding into the project, so every consumer comes after
		// this component, which needs nothing before it. It comes straight after
		// external-secrets, whose CRDs every store needs, so any component after
		// that can write one; it is not part of external-secrets, a chart whose
		// artifact drops invalid resources silently, nor of secrets-manager,
		// which comes too late.
		{name: "management-namespaces", priority: "important"},
		// provides-labels is the admission policies that label what a project
		// makes with what it provides (Provides, components/provides.cue). It
		// needs nothing before it: a policy of a kind that is not there yet waits
		// for it. It comes ahead of every project, so that the first object of
		// one gets its label.
		{name: "provides-labels", priority: "important"},
		// outside-hosts is the admission policies that hold the hosts outside the
		// cluster that a project's objects name to the lists in Git (OutsideHosts,
		// components/outside-hosts.cue). It is here for the same reasons.
		{name: "outside-hosts", priority: "important"},
		// restore-room is the admission policies that keep the room in each
		// project's quota that is for one restore of a database
		// (components/restore-room.cue). It needs nothing before it. A quota
		// without the annotation that names the room has none, so neither the
		// policies nor the quotas have to come first.
		{name: "restore-room", priority: "important"},
	],
	[
		// ingress-gateway is the ingress Gateway, its wildcard certificate and
		// the routes of components that come before it. It needs the Gateway API
		// CRDs, the private-ca ClusterIssuer and istiod's istio GatewayClass.
		{name: "ingress-gateway", priority: "important"},
	],
	[
		// hello is the ambient echo service behind the gateway. It needs the node
		// agents and the Gateway.
		{name: "hello", priority: "standard"},
		// start is the cluster's start page behind the gateway, a link to each
		// host of the gateway's (components/start). It needs what hello needs,
		// the node agents and the Gateway, and nothing of the services it links
		// to, whose hosts it reads from the CUE alone.
		{name: "start", priority: "standard"},
		// ceph-csi-rbd is the Ceph RBD driver and the default StorageClass,
		// ceph-rbd, on a cluster whose storage is ceph. It needs pod networking,
		// the CRDs of external-secrets and the management namespace, where
		// bootstrap writes its key by hand and from which its ExternalSecret
		// copies it; it comes ahead of every component that claims a volume.
		{name: "ceph-csi-rbd", priority: "important", requires: storage: "ceph"},
		// local-path is the node-local StorageClass, on every cluster: the
		// fallback, not the default, where storage is ceph, and the default where
		// it is localPath (Storage, components/storage.cue). It too comes ahead of
		// every component that claims a volume.
		{name: "local-path", priority: "important"},
		// barman-cloud is CloudNativePG's plugin for backups: its ObjectStore
		// kind and its server, whose two certificates the private-ca
		// ClusterIssuer signs. It runs in cloudnative-pg's namespace, and comes
		// ahead of every Cluster that names it. Only a cluster that names it,
		// with its pin, takes it.
		{name: "barman-cloud", priority: "optional"},
		// perses-operator is the operator of Perses and its kinds
		// (components/perses.cue). It needs the mesh alone, and its kinds are there
		// long before a project's dashboards. Only a cluster that names it takes it.
		{name: "perses-operator", priority: "optional"},
		{name: "metrics-server", priority: "important"},
	],
	[
		// rustfs is the S3 store, RustFS standalone. It claims a volume of the
		// default class and generates its keys with ExternalSecrets, so it comes
		// after the storage entries and external-secrets; its Job registers the
		// consumers' buckets and users once RustFS is up.
		{name: "rustfs", priority: "standard"},
		// data-store is a second RustFS, for the buckets of projects' data and the
		// backups of databases (ObjectStorage, components/object-storage.cue). It
		// needs what rustfs needs, and comes ahead of every database that is backed
		// up to it. Only a cluster that names it, with its pin, takes it.
		{name: "data-store", priority: "optional"},
		// keycloak-operator is the Keycloak Operator, its CRDs and the keycloak
		// namespace. It needs only the mesh's node agents.
		{name: "keycloak-operator", priority: "standard"},
	],
	[
		// keycloak is the identity provider: its CloudNativePG cluster, its
		// generated Secrets, the Keycloak resource and its route. It needs the
		// CRDs of cloudnative-pg, external-secrets and keycloak-operator, a
		// ceph-rbd volume and the Gateway, so it comes after all of them.
		{name: "keycloak", priority: "standard"},
	],
	[
		// <slug>-controller is the platform controller, the software
		// holos-controller, from the holos-controller component
		// (PlatformController, components/keycloak.cue, which builds the same
		// name). It reconciles the realm's groups, memberships, users and
		// clients from keycloak.holos.run resources: its CRDs, its RBAC and its
		// manager. It needs only the mesh; its credential and resources are
		// keycloak-realm's, after it, so its CRDs are established first.
		{
			name:      "\(Brand.slug)-controller"
			priority:  "standard"
			component: "holos-controller"
		},
	],
	[
		// keycloak-realm is the realm default: the KeycloakRealmImport and its
		// generated Secrets, the platform controller's credential, the Instance, the
		// platform's groups and memberships, the Users of the people collection, and
		// the PostSync Job that writes
		// the private root into the Instance's caBundle (interview Q52). Argo CD
		// ignores the field it writes, which no render carries. The names are
		// PlatformController.instance's (components/keycloak.cue), which the
		// platform, rendering from here, does not load.
		{
			name:     "keycloak-realm"
			priority: "standard"
			ignoreDifferences: [{
				group:     "keycloak.holos.run"
				kind:      "Instance"
				name:      "default"
				namespace: "keycloak"
				jsonPointers: ["/spec/caBundle"]
			}]
		},
	],
	[
		// <slug>-authenticator is the platform authenticator, the software
		// holos-authenticator, from the holos-authenticator component
		// (PlatformAuthenticator, components/holos-authenticator.cue, which
		// builds the same name): the Kubernetes API at k8s.<domain> behind a
		// Keycloak login: its Backend CRD, the manager and its RBAC, the
		// impersonator and its grants, the Backend, and its own Gateway behind
		// the ingress Gateway's k8s listener, with the ext_authz policy, the
		// Lua and the TLS to the API server (components/holos-authenticator).
		// It needs istiod's extension provider, the k8s listener of
		// ingress-gateway, the private-ca ClusterIssuer and ConfigMap, and
		// Keycloak's issuer, so it comes after them. It comes straight after
		// keycloak-realm, whose users and groups it impersonates; its Backend
		// is a kind it installs, so the dry run skips it until the CRD is
		// established.
		{
			name:      "\(Brand.slug)-authenticator"
			priority:  "standard"
			component: "holos-authenticator"
			syncOptions: ["SkipDryRunOnMissingResource=true"]
		},
		// toolhive-crds is ToolHive's CRDs, from its toolhive-operator-crds
		// chart, which Argo CD neither prunes nor deletes; toolhive-operator is
		// its operator, which watches them, in toolhive-system; and toolhive is
		// the one MCP server, in its own namespace, with its OIDC and Cedar
		// configs, NetworkPolicies and route (components/toolhive.cue). The MCP
		// server needs Keycloak's realm, whose ID tokens it checks, the ingress
		// Gateway and trust-manager's private-ca bundle, and nothing after
		// them needs it. Each comes a level after the one it needs, and
		// toolhive no later than substrate, so a bootstrap holding at the hand
		// steps of substrate, quay or kagent has ToolHive up already.
		{name: "toolhive-crds", priority: "optional"},
	],
	[
		// secrets-manager is the Bank of the Salish Sea Secrets Manager
		// (Brand.name): its Deployment, RBAC and route, and the platform
		// controller Client it logs in through, with the ReferenceGrant that
		// lets the Client name the Instance in keycloak. It needs the Client
		// CRD from the platform controller and the Instance from
		// keycloak-realm, so it comes after both. Its HTTPRoute is in its own
		// namespace, on the HTTPS listener, which takes routes from every
		// namespace, so it need not come before ingress-gateway. A consumer of a
		// platform secret need not come after it, only after
		// management-namespaces; but the secret must exist before the
		// consumer's ExternalSecret syncs, and it is made through this
		// component's UI, so on a new cluster a component earlier than this one
		// cannot get a platform secret by itself. The Ceph key is the exception:
		// bootstrap writes it with kubectl, before Argo CD.
		{name: "secrets-manager", priority: "standard"},
		// headlamp is Headlamp, the cluster's web UI (components/headlamp.cue):
		// its Deployment, kubeconfig and route, and the platform controller
		// Client it logs in through, with the ReferenceGrant that lets the
		// Client name the Instance in keycloak. It needs the Client CRD from the
		// platform controller and the Instance from keycloak-realm, and sends
		// every request through the authenticator, so it comes after all three.
		// Nothing needs it.
		{name: "headlamp", priority: "standard"},
		{name: "toolhive-operator", priority: "optional"},
	],
	[
		{name: "toolhive", priority: "optional"},
		// kube-prometheus-stack is the platform's monitoring
		// (components/monitoring.cue): the Prometheus Operator, Prometheus,
		// Alertmanager, node-exporter, kube-state-metrics and the default
		// rules. It needs prometheus-operator-crds, a volume of the default
		// class and the private-ca ClusterIssuer for its webhook. Where the
		// cluster names a receiver of its alerts, it needs the platform secret
		// with the receiver's key too, and is Degraded without it, so it comes
		// after secrets-manager, through whose UI a person makes the secret on
		// a new cluster. Only a cluster that names it, with its CRDs and its
		// pin, takes it.
		{name: "kube-prometheus-stack", priority: "optional"},
		// victoria-logs keeps the cluster's logs, and opentelemetry-collector
		// reads them on every node and sends them there (Monitoring.logs,
		// components/monitoring.cue). The first needs a volume of the default
		// class and the private-ca ClusterIssuer for its certificate, the second
		// the private-ca ConfigMap. The collector waits for the store and loses
		// nothing meanwhile, so the two need no order between them. Only a cluster
		// that names both, with their pins, takes them.
		{name: "victoria-logs", priority: "optional"},
		{name: "opentelemetry-collector", priority: "optional"},
		// substrate is Agent Substrate's control plane, rendered from the fork's
		// install tree in vendor/substrate/<commit> (components/substrate.cue):
		// its CRDs, the pod
		// certificate controller, the API server, the IdP, the controller, the
		// router, the egress gateway, the credential provider, atelet, its
		// CloudNativePG cluster and role Job, its generated passwords, the copy
		// of the RustFS keys, and the gVisor WorkerPool. It needs the CRDs of
		// cloudnative-pg, external-secrets and cert-manager, the private-ca
		// ClusterIssuer and the private-ca ConfigMap, a ceph-rbd volume, and the
		// bucket and keys from rustfs, so it comes after all of them; it reads
		// no platform secret, so it needs nothing of management-namespaces or
		// secrets-manager. Its WorkerPool and SandboxConfig are kinds whose CRDs
		// it installs, so the dry run skips them until they are established.
		//
		// It cannot be Healthy on a new cluster by itself: until the key pools
		// are created by hand with ate-setup (README.md, Substrate), the pods
		// that project them wait in ContainerCreating. It comes a level
		// before quay, which waits on a step by hand too, because its step needs only the
		// namespaces this sync creates and takes a minute, where quay's needs
		// Quay up and Keycloak; neither needs the other, and the demo actor's
		// image, which needs both, is pushed by hand afterwards.
		{
			name:     "substrate"
			priority: "optional"
			syncOptions: ["SkipDryRunOnMissingResource=true"]
		},
	],
	[
		// substrate-shim is the Istio shim in front of Substrate's router: its
		// own Gateway with a listener and certificate per atespace, behind the
		// ingress Gateway's ate listener, the Keycloak token and group policy,
		// the Lua that sets the actor from the host, and the mutual TLS to the
		// router. It needs the Gateway API CRDs, istiod, the private-ca
		// ClusterIssuer, ingress-gateway's ate listener, and substrate: its
		// gateway's pods project a certificate from Substrate's pod identity
		// signer, which waits on substrate's key pools, and its HTTPRoutes are
		// in substrate's namespace. So it comes straight after substrate.
		{name: "substrate-shim", priority: "optional"},
		// quay is the registry, on a cluster whose registry is quay: its
		// CloudNativePG cluster, Redis, the Quay
		// Deployment and route, its Keycloak Client, the copies of the RustFS
		// keys and of holos-controller's Quay credential, and on a cluster that
		// names substrate, the demo Organization and Repository holos-controller
		// makes in it. It needs the CRDs of
		// cloudnative-pg, external-secrets and holos-controller, the Instance
		// from keycloak-realm, the bucket and keys from rustfs and the
		// management namespace. It cannot be Healthy on a new
		// cluster by itself: the credential's ExternalSecret reports Degraded
		// until cmd/quay-bootstrap is run against the running Quay and writes
		// the platform secret it copies (README.md, Quay). The levels after
		// its own wait on that by hand at a bootstrap: the projects, whose Quay
		// organizations need that credential anyway, and kagent, which waits on
		// a step of its own, and comes after them for that reason.
		{name: "quay", priority: "standard", requires: registry: "quay"},
		// kro is KRO (components/kro): its CRDs, its controller with aggregated
		// roles for the kinds of its children alone, and the admission policy
		// that holds its writes to the objects its instances own and the
		// namespaces they may write in. It needs nothing but the API server, and
		// comes before the claims, whose records are to be its instances (the
		// Claim_Records_On_KRO planning project). Only a cluster that names it,
		// with its pin, takes it.
		{name: "kro", priority: "optional"},
	],
	[
		// temporal is the Temporal server (components/temporal): temporalio's
		// chart with its server's services, the internal frontend and the admin
		// tools, its own CloudNativePG cluster with the default and visibility
		// databases, the schema Job, the mesh policy that holds the internal
		// frontend to the server and its admin Jobs, and the GroupAttribute
		// that grants the platform's owners its system role. It needs
		// CloudNativePG, External Secrets, the mesh, trust-manager's private-ca
		// bundle, Keycloak's realm, whose keys it checks every token against,
		// and holos-controller's GroupAttribute. It comes
		// before the claims, which are to opt in to a
		// Temporal namespace of their own. Only a cluster that names it, with
		// its pin, takes it.
		{name: "temporal", priority: "optional"},
		// temporal-test and temporal-production are the same component for the
		// two instances for projects (Temporals): a server each, beside
		// temporal's or without it. They need what temporal needs. Only a
		// cluster that names one, with its pin, takes it.
		{name: "temporal-test", component: "temporal", priority: "optional", parameters: temporalInstance: "test"},
		{name: "temporal-production", component: "temporal", priority: "optional", parameters: temporalInstance: "production"},
		// temporal-worker-controller-crds is temporal-worker-controller's CRDs,
		// from its own OCI chart, which Argo CD neither prunes nor deletes. It
		// needs nothing, and comes before the controller and the
		// claims, each of which, where it opts in to Temporal, renders a
		// Connection of its kinds.
		{name: "temporal-worker-controller-crds", priority: "optional"},
		// kyverno is Kyverno's admission controller (components/kyverno): its
		// CRDs, which Argo CD neither prunes nor deletes, and the webhook it
		// registers itself; on a cluster that promotes, also the check before
		// the sync (Promotion.policy): the ValidatingAdmissionPolicy on every
		// Application's source, at a wave before the chart, so the shape rules
		// hold before the webhook exists, and the ImageValidatingPolicy on its
		// digest, at a wave after it, with trusted+sync's credential in its
		// namespace under its own ReferenceGrant. It needs quay, whose
		// Organization writes that credential, and trust-manager's private-ca
		// bundle, through which it trusts the cluster's Quay. It comes before
		// kargo, whose Stage's promotions the policies check, and before the
		// claims, whose Applications they check too. Only a cluster that names
		// it, with its pin, takes it; a cluster that promotes must
		// (clusters.cue).
		{name: "kyverno", priority: "optional"},
		// clair scans the images in Quay (Clair, components/clair.cue), on a
		// cluster that names it with its pin. It needs CloudNativePG, External
		// Secrets, the mesh, trust-manager's private-ca bundle and quay, whose
		// images it fetches. Quay does not wait for it.
		{name: "clair", priority: "optional", requires: registry: "quay"},
		// holos-agent is the ResourceGraphDefinition of the namespaced kind
		// HolosAgent (components/holos-agent), vendored from a release of
		// holos-run/agent, which KRO expands into the Machine Room agent in the
		// instance's namespace. KRO's roles for the kind and the guard of its
		// children are the kro component's (components/holos-agent.cue). It needs
		// kro, and comes before the claims, whose own manifests may hold a
		// HolosAgent. A cluster names it where it names kro, with its pin.
		{name: "holos-agent", priority: "optional"},
		// console-project-root is the ResourceGraphDefinition of the cluster-scoped
		// kind ProjectRoot, the root of a console project (components/console-project-root),
		// which KRO expands into the project's namespace, its owner group and
		// binding, its ConfigMap project and the writes impersonator's identity
		// grant, and the policies of who writes a root and which names it takes.
		// KRO's roles for the kind and the guard of its children are the kro
		// component's (components/console-project-root.cue). It needs kro, and
		// holos-controller's CRDs and the realm's Instance for its Keycloak
		// group.
		// Not project-root: project-<name> is a ProjectClaim's component.
		{name: "console-project-root", priority: "optional"},
	],
	[
		// temporal-worker-controller is temporalio's worker controller
		// (components/temporal-worker-controller): its controller, which rolls
		// out a claim's WorkerDeployments as versioned Deployments and drives
		// Temporal's worker deployment versioning, its webhook with a serving
		// certificate from the private CA, and the aggregated roles that let a
		// claim's owners and editors write its tenant kinds. It needs the CRDs,
		// cert-manager, the private-ca ClusterIssuer and its policy, and the
		// temporal server, whose public gRPC address its Connections dial, so it
		// comes straight after them and before the claims. Only a cluster that
		// names it, with temporal, its CRDs and its pin, takes it.
		{name: "temporal-worker-controller", priority: "optional"},
		// agentgateway is the model gateway (components/agentgateway): its
		// Deployment and configuration, and the keys of the model providers. It
		// serves the capability model-access. It needs External Secrets, the mesh,
		// and substrate, whose issuer and egress gateway it trusts. Only a cluster
		// that names it, with its pin, takes it.
		{name: "agentgateway", priority: "optional"},
		// render-worker is the render worker on the build cluster
		// (components/render-worker.cue): its namespace, its Temporal identity
		// and token, and its two Deployments, which render and promote the
		// target clusters' artifacts (the Attested_Promotion planning project).
		// It needs temporal, whose namespace Job makes its Temporal namespace,
		// holos-controller's Client and its Instance, External Secrets and
		// trust-manager's bundle, so it comes straight after the Temporal
		// components. Only a cluster that names it, with temporal and its pin,
		// takes it.
		{name: "render-worker", priority: "optional"},
		// kargo is Akuity's Kargo (components/kargo): its CRDs, which Argo CD
		// neither prunes nor deletes, its controllers, its webhook server with a
		// serving certificate from the private CA, its API server, which serves
		// the web UI, with its route and Keycloak client, and the Role that lets
		// its controller patch Argo CD's Applications. It needs the ingress
		// gateway, holos-controller's Client and the Instance from
		// keycloak-realm, cert-manager, the
		// private-ca ClusterIssuer and its policy, trust-manager's private-ca
		// bundle, through which it trusts the cluster's Quay, and Argo CD, whose
		// Applications it promotes into. Nothing the platform renders needs it
		// yet (the Attested_Promotion planning project). Only a cluster that names
		// it, with its pin, takes it. On a cluster that promotes, it also holds
		// the cluster's own Kargo Project (Promotion.kargo), whose
		// ProjectConfig's autoPromotionEnabled the rollback's freeze turns off
		// by hand (docs/bootstrap-and-break-glass.md, Rollback): self-heal
		// leaves that field alone, and so does any sync of kargo, so a freeze
		// holds until it is lifted by hand. The expression names one field of
		// each entry, but with RespectIgnoreDifferences Argo CD keeps the live
		// value of the whole promotionPolicies array, so a rendered change to
		// any entry of it is not applied to a ProjectConfig that exists: apply
		// it by hand, or delete the array live and let kargo sync it. The rest
		// of the ProjectConfig is the render's.
		{
			name:     "kargo"
			priority: "optional"
			ignoreDifferences: [{
				group: "kargo.akuity.io"
				kind:  "ProjectConfig"
				jqPathExpressions: [".spec.promotionPolicies[].autoPromotionEnabled"]
			}]
			syncOptions: ["RespectIgnoreDifferences=true"]
		},
	],
	[
		// holos-api is the Holos API server (the site's components/holos-api): its
		// namespace, Deployment, Service, ServiceAccount and route, the
		// api.holos.run CRDs and their writers' admission policy, its RBAC and
		// the API's viewer, editor and admin ClusterRoles, its Keycloak clients
		// and the pull robot's ReferenceGrant. It needs holos-controller's
		// Client and the Instance from keycloak-realm, quay, whose Organization
		// delivers its pull credential, trust-manager's private-ca bundle, the
		// ingress gateway, and it comes before the claims,
		// whose RoleBindings name its ClusterRoles and whose atespaces may make
		// it an editor. Only a cluster whose pin enables it names it
		// (clusters.cue). It is alone at its level, as a siteOnly entry must be
		// (_siteOnlyLevels). Its directory is the garage site's, private
		// (siteOnly): the module keeps only the provider's shape, HolosAPI
		// (components/holos-api.cue), which the other components read, so the
		// committed render holds no file of it, and the site's render adds them.
		{name: "holos-api", priority: "optional", siteOnly: true},
	],
	[
		// capabilities is what a project asks the cluster for with an object of
		// its own (the site's components/capabilities, Capabilities_And_Controls):
		// the CRDs of capabilities.holos.run, the project roles that may write
		// them, the admission rules of who may use each and of the cluster's
		// limits, and the Capability of each that the cluster offers. A
		// Capability is a kind of holos-api's, so it comes after it. Its
		// directory is the garage site's, private, and the module keeps its shape
		// (components/capabilities.cue). Only a cluster whose pin enables it names
		// it (clusters.cue). It is alone at its level, as a siteOnly entry must be
		// (_siteOnlyLevels).
		//
		// The entry stays on one line, with no ignoreDifferences: cmd/promote takes a
		// site's own component only so (cmd/promote/sitecomponents.go).
		{name: "capabilities", priority: "optional", siteOnly: true},
	],
	[
		// holos-broker is the platform broker, the platform team's agent on the
		// cluster (components/holos-broker): its namespace, StatefulSet,
		// ServiceAccount, its rights, its egress policy, the ClaimPolicy kind and
		// the cluster's claim policy, and the empty Secret its enrollment token
		// is applied to by hand. Argo CD owns that Secret and ignores its data,
		// so the token a Cluster Admin applies is neither shown as a difference
		// nor emptied by a sync (Platform_Broker_Agent interview Q19). It needs
		// kro, the root's definition, console-project-root, whose roots it
		// changes and whose children bind its seeding role, the authenticator's
		// Backends of delegated writes and app-definition, which the cluster's
		// check holds it to (clusters.cue), so it comes after them. Its
		// Application also ignores what the broker's emergency update owns of its
		// StatefulSet, the image, unless the cluster opts out
		// (HolosBroker.emergencyUpdate, components/argocd-apps).
		{
			name:     "holos-broker"
			priority: "optional"
			ignoreDifferences: [{
				group:     ""
				kind:      "Secret"
				name:      "holos-broker-provisioning"
				namespace: "holos-broker"
				jsonPointers: ["/data", "/stringData"]
			}]
			syncOptions: ["RespectIgnoreDifferences=true"]
		},
		// maintenance-windows is the example of a capability that a platform
		// team builds (components/maintenance-windows, docs/your-own-capability.md):
		// the ResourceGraphDefinition of the namespaced kind MaintenanceWindow,
		// KRO's role for it, the roles of a project's people, and its admission
		// rule. It needs kro, and holos-api, whose Capability the rule reads, and
		// comes before the claims, whose own manifests may hold such a kind. Only
		// a cluster that names it takes it.
		{name: "maintenance-windows", priority: "optional"},
		// telemetry-reader is how a project reads its own logs, metrics and traces
		// (components/telemetry-reader.cue): the API telemetry.holos.run, its
		// certificate, its rights and the two ClusterRoles of the projects' people.
		// It writes rights in the namespaces of holos-api and of
		// opentelemetry-collector, and its image is in quay, so it comes after all
		// three, and before the claims, whose RoleBindings name its ClusterRoles.
		// Only a cluster that names it, with its pin, takes it.
		{name: "telemetry-reader", priority: "optional"},
		// prometheus-projects is the Prometheus of the projects
		// (Monitoring.projects, components/monitoring.cue), and the rules of what a
		// project may write in a ServiceMonitor, a PodMonitor and a PrometheusRule. With
		// it come the projects' Alertmanager, the operator that runs that one, the
		// alerts that every project has, and the rules of an AlertmanagerConfig.
		// It needs kube-prometheus-stack, whose operator runs it and which has its
		// namespace, private-ca and the volumes' class. The rules read a Capability,
		// a kind of holos-api's. It comes before the claims, whose own manifests may
		// hold these kinds. Only a cluster that names it takes it.
		{name: "prometheus-projects", priority: "optional"},
		// perses is the dashboards of the projects (components/perses.cue): the
		// server that perses-operator runs, its sign-in and its route, and the
		// dashboard of the platform, in kube-prometheus-stack's namespace. Its client
		// needs the Instance from keycloak-realm. It asks telemetry-reader who a
		// person is, and shows nothing until that answers. Only a cluster that
		// names it takes it.
		{name: "perses", priority: "optional"},
		// caller-lookup says which app or agent is behind an actor's token
		// (components/caller-lookup.cue), for the records of agentgateway. That one works without it, so it comes later, after quay,
		// which has its image, and capabilities, whose Workloads it lists. Only a
		// cluster that names it, with its pin, takes it.
		{name: "caller-lookup", priority: "optional"},
		// model-budgets counts what each project spends on models
		// (components/modelbudgets.cue). agentgateway works without it, so it comes later,
		// after quay, which has an image of it. Only a cluster that names it, with its
		// pin, takes it.
		{name: "model-budgets", priority: "optional"},
	],
	[
		// The ProjectClaim collection's components, project-<name>, one per
		// claim in projects/ (collections.cue), on the clusters the claim
		// selects, each the project's namespace,
		// Keycloak groups, users and memberships, Quay organization, RBAC,
		// Argo CD AppProject and Application, and on a cluster that names
		// substrate and substrate-shim, Substrate atespace with its route through
		// the shim (components/project). They need
		// holos-controller's CRDs, the Instance from keycloak-realm, Quay's
		// credential from quay, and holos-authenticator, whose allowlist names
		// their owners. Where they render, their atespace Jobs need substrate's
		// API server and the NetworkPolicy that admits them, their ListenerSets
		// the shim's Gateway from substrate-shim, and their wildcards the
		// ClusterIssuer from private-ca and approver-policy to approve their own
		// policies. So they come after all of them.
		for R in #ProjectRegistrations {R},
		// opentelemetry-gateway is the door by which the projects' apps and agents
		// send their metrics and traces (Monitoring.gateway,
		// components/monitoring.cue). It is in opentelemetry-collector's namespace,
		// and its pods start once telemetry-reader has written the keys that it
		// checks the tokens with, so it comes after both. Only a cluster that names
		// it takes it.
		{name: "opentelemetry-gateway", priority: "optional"},
	],
	[
		// coder is upstream Coder's Community edition (components/coder): coderd,
		// its one-instance CloudNativePG cluster, its Keycloak Client and route,
		// the ResourceGraphDefinition of the namespaced OnyxWorkspace kind, which
		// KRO expands into a workspace's pod, volume and NetworkPolicy, KRO's
		// role for that kind, the kind's writers' admission policy and its
		// viewers' role, and the provisioner's Role in the workspace claim's
		// namespace. It needs CloudNativePG, External Secrets, the mesh, the
		// ingress Gateway, trust-manager's private-ca bundle, holos-controller's
		// Client and the Instance from keycloak-realm, kro, and the workspace
		// claim's namespace, so it comes straight after the claims. Only a
		// cluster that names it, with kro and its pin, takes it.
		{name: "coder", priority: "optional"},
		// kagent-crds is kagent's CRDs, from the fork's kagent-crds chart, which
		// Argo CD neither prunes nor deletes. It needs nothing, and comes
		// a level before kagent, whose chart writes objects of its kinds.
		{name: "kagent-crds", priority: "optional"},
	],
	[
		// kagent is kagent on Substrate (components/kagent): the fork's chart,
		// with its controller, UI, tool server and oauth2-proxy, and beside it
		// the namespace, the Keycloak Client, the role Job and its passwords in
		// Substrate's namespace, the connection strings, the copy of the
		// Anthropic key, the placeholder WorkerPool, the NetworkPolicies and the
		// route. It needs substrate's database, router, API server and worker
		// pool, which already trust its controller and carry its labels,
		// substrate-shim, which serves the kagent atespace, the Client CRD from
		// holos-controller and the Instance from keycloak-realm, the management
		// namespace, and kagent-crds.
		//
		// It cannot be Healthy on a new cluster by itself: the Anthropic key's
		// ExternalSecret reports Degraded until the key is written by hand,
		// through the Secrets Manager, as the platform secret anthropic-api-key
		// (README.md, kagent). So it comes after everything it needs and after
		// quay and the projects, which need nothing of it: at a bootstrap only
		// the root Application's own sync waits on the key, as it already waits
		// on quay's step.
		{name: "kagent", priority: "optional"},
	],
	[
		// argocd-apps is the platform AppProject and the Application of every
		// component the cluster takes, its own included: its Application is the
		// root Application. It is last, so the root syncs every other Application
		// before it waits on itself.
		{name: "argocd-apps", priority: "required"},
	],
]
