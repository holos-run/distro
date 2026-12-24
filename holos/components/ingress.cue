package holos

// IngressGateway is the cluster's one ingress Gateway, which the
// ingress-gateway component renders: every platform service with a hostname
// is an HTTPRoute on its HTTPS listener. A component that adds a route names
// its host in hosts and attaches with parentRef.
IngressGateway: {
	let Self = IngressGateway

	// namespace holds the Gateway, its listener certificate and the
	// Deployment istiod creates for it. It is not in ambient: the gateway is
	// its own mesh proxy and speaks HBONE to ambient workloads itself.
	namespace: "istio-ingress"
	// name is the Gateway's. istiod names the Deployment and the
	// Service it creates <name>-istio, which is service, the
	// Service CoreDNS answers the cluster's hostnames with where the site's
	// DNS is a rewrite (components/coredns).
	name:    "ingress"
	service: "\(name)-istio"
	// serviceAccount is the gateway Deployment's ServiceAccount, which istiod
	// creates under the name the Gateway's gateway.istio.io/service-account
	// annotation gives, and the gateway's mesh identity is named after. The
	// Substrate router does not admit it: only the shim's gateway
	// (AteGateway), behind the ate listener, reaches the router.
	serviceAccount: "ingress-gateway"
	// principal is that mesh identity as an Istio AuthorizationPolicy names
	// it, which an ambient workload behind the gateway admits.
	principal: "\(Istio.trustDomain)/ns/\(Self.namespace)/sa/\(serviceAccount)"
	// parameters is the ConfigMap the Gateway's infrastructure.parametersRef
	// names: istiod merges its deployment key into the Deployment it
	// generates.
	parameters: "ingress-gateway"

	// address is the gateway's LoadBalancer address, reserved in the cluster's
	// block (clusters.cue), where the private zone's *.<domain> record points,
	// on a cluster whose ingress is loadBalancer. On one whose ingress is
	// hostPort the gateway has no address of its own: its Service is a
	// NodePort on nodePorts, which the provider publishes on the host (the
	// Docker Compute provider, from its cluster's publishedPorts).
	if Cluster.ingress.loadBalancer != _|_ {
		address: Cluster.ingress.loadBalancer.gateway
	}
	if Cluster.ingress.hostPort != _|_ {
		nodePorts: Cluster.ingress.hostPort.nodePorts
	}

	// keepsClientAddress is whether the gateway sees the address of the client
	// that called, and not a node's (ingress.loadBalancer.keepsClientAddress,
	// clusters.cue). addressRules is whether the cluster has a rule on that
	// address at this Gateway: a component that writes one sets it, and the
	// render fails where the rule would read a node's address.
	keepsClientAddress: [if Cluster.ingress.loadBalancer != _|_ {Cluster.ingress.loadBalancer.keepsClientAddress}, false][0]
	addressRules: bool | *false

	// passedThrough is the condition that a DENY on this Gateway needs. ate and
	// k8s pass TLS through, so Istio cannot read a host or a path there, drops
	// both from the rule, and a rule left with no more than an address refuses
	// the whole listener, the Kubernetes API's name among them. TestGatewayDenies
	// fails a render without it.
	passedThrough: {
		key: "connection.sni"
		notValues: [if Takes["substrate-shim"] {AteGateway.wildcard}, PlatformAuthenticator.host]
	}

	_addressRulesNeedClientAddress: true & (!addressRules || keepsClientAddress)

	// domain is the cluster's ingress domain, Cluster.ingressDomain:
	// <cluster>.<privateDomain> unless the cluster sets it (clusters.cue).
	// Every gateway hostname is <service>.<domain>,
	// <service>.<cluster>.<privateDomain> (the Cluster_Qualified_Hostnames
	// planning project), one label under the domain, so the listener's one
	// wildcard certificate covers them all. Email addresses are not
	// hostnames: they are in the site's emailDomain, Cluster.site.emailDomain.
	domain:   Cluster.ingressDomain
	wildcard: "*.\(domain)"

	// hosts maps each service the gateway routes to its hostname. Each key is
	// a label beside the claims' own names, so every key is a reserved claim
	// name (Projects.reserved, components/project.cue).
	hosts: [NAME=string]: "\(NAME).\(domain)"

	// urls are the hosts a person or a client is given for the services that
	// can have a public name (PublicNames): the public one once the cluster
	// moves to it, and the host above until then.
	urls: {
		for S in PublicNames.services {
			(S): [
				if PublicNames.issuer {"https://\(PublicNames.hosts[S])"},
				"https://\(S).\(domain)",
			][0]
		}
	}
	hosts: {
		argocd:   _
		headlamp: _
		hello:    _
		kagent:   _
		// Kargo's web UI (Kargo.api), where the cluster names kargo.
		if Takes.kargo {kargo: _}
		keycloak: _
		// Coder, where the cluster names coder (Coder,
		// components/coder.cue).
		if Takes.coder {coder: _}

		// The Holos API (HolosAPI.host), where its pin enables it.
		if HolosAPI.enabled {"holos-api": _}
		if Quay.enabled {quay: _}
		secrets: _
		// The cluster's start page, a link to each of the others
		// (components/start).
		start: _
		// Temporal's web UI and its frontend's gRPC, where the cluster
		// names temporal, under the names of the instance it runs
		// (Temporals, components/temporal.cue).
		if Takes.temporal {
			if Cluster.temporal.instance == "shared" {
				temporal:        _
				"temporal-grpc": _
			}
			if Cluster.temporal.instance == "system" {
				"temporal-system":      _
				"temporal-system-grpc": _
			}
		}
		if Takes["temporal-test"] {
			"temporal-test":      _
			"temporal-test-grpc": _
		}
		if Takes["temporal-production"] {
			"temporal-production":      _
			"temporal-production-grpc": _
		}
		toolhive: _
		// The page where the owner of a project signs in to GitHub to connect a
		// repository (Capabilities.repositories).
		if Capabilities.repositories.enabled {repositories: _}

		// The render worker's push webhook (RenderWorker.hook), where the
		// cluster names render-worker.
		if Takes["render-worker"] {"render-worker": _}
	}

	// listeners are the Gateway's listener names. https terminates TLS for
	// every host; http answers every request with a redirect to https; ate
	// passes TLS through to the Substrate shim's Gateway (AteGateway), and the
	// Gateway has it only on a cluster that names substrate-shim; k8s passes
	// TLS through to holos-authenticator's Gateway (PlatformAuthenticator);
	// stacks terminates TLS for the Holos
	// API's stacks' zone, holos-api's listener (HolosAPI.zone), and the
	// Gateway has it only where holos-api's pin enables it; sites terminates
	// TLS for the static sites' sign-in host alone (HolosAPI.staticSites),
	// each project's own names being on a ListenerSet of the project's;
	// workloads does so for the workloads' URLs (Capabilities.urls).
	listeners: {
		https:     "https"
		http:      "http"
		ate:       "ate"
		k8s:       "k8s"
		stacks:    "stacks"
		sites:     "sites"
		workloads: "workloads"
	}

	// providerZones are the listeners of the deployment providers' zones
	// (#Platform.gateway, providers/apps; interview Q8), one for each
	// provider the distro defines with a gateway, by the provider's name:
	// the listener's name and its hostname, the wildcard of the zone,
	// *.<zone>.<domain>, with a wildcard certificate of its own, named
	// <listener>-wildcard, since the https listener's wildcard covers one
	// label alone; and namespace, the provider's own, the only namespace
	// whose routes the listener admits, so no claim takes an app's name.
	// rendered is whether the cluster enables the provider: the
	// ingress-gateway component renders the listener and its certificate
	// for each provider rendered here, and the private CA's requesters hold
	// an entry for every one (components/private-ca.cue).
	providerZones: {
		for N, P in AllProviderPlatforms if P.gateway != _|_ {
			(N): {
				rendered:    ProviderEnabled[N]
				listener:    P.gateway.listener
				wildcard:    "*.\(P.gateway.zone).\(domain)"
				certificate: "\(P.gateway.listener)-wildcard"
				namespace:   P.namespace
			}
		}
	}

	// routes is the label of the namespaces whose routes the https
	// listener admits: the platform's, each of which carries it on its
	// Namespace, in the component that renders the namespace. A claim's
	// namespace never does, so a route of a claim's on the shared listener,
	// which could take a path on Keycloak's or Argo CD's host, is not
	// accepted: a claim's route is on its own zone (#Claim). A provider's
	// apps' names are on a listener of its own, which admits the provider's
	// namespace alone (providerZones). Only the platform writes a
	// Namespace: a claim's owner, admin in the namespace, may not change
	// it, and a claim's AppProject syncs no cluster-scoped kind.
	// holos/rendertest's TestSharedListenerNamespaces fails a render in
	// which a route on the listener is in a namespace without it.
	routes: "holos.run/ingress": "platform"

	// parentRef attaches an HTTPRoute to the HTTPS listener.
	parentRef: {
		group:       "gateway.networking.k8s.io"
		kind:        "Gateway"
		namespace:   Self.namespace
		name:        Self.name
		sectionName: Self.listeners.https
	}

	// listenerSets is whether the Gateway admits ListenerSets, from its own
	// namespace alone, which only git writes: on a cluster with a claim,
	// each of which adds its listener that way (claimed, below), or where a
	// console project's root adds one (ProjectRoot.sites). Elsewhere there is
	// none to admit.
	listenerSets: len(claimed) > 0 || ProjectRoot.sites.enabled

	// #Claim is a claim's own zone on the gateway, <claim>.<domain>, where the
	// claim's route has its hostname, <host>.<claim>.<domain> (#Project.route).
	//
	// The https listener's hostname would take such a name already: a Gateway
	// API wildcard is a suffix match over any number of labels, so *.<domain>
	// matches <host>.<claim>.<domain>, as the ate listener's
	// *.ate.<domain> matches a two-label actor's host. Its certificate would
	// not. An X.509 wildcard covers exactly one label (RFC 6125, 6.4.3), so the
	// wildcard *.<domain> is no good for <host>.<claim>.<domain>, and a
	// browser refuses it. Hence a certificate of the claim's own, and a
	// listener to serve it on, whose *.<claim>.<domain> is more specific than
	// https's *.<domain> and so wins for these hosts, as ate's does for its
	// own.
	//
	// The listener is in a ListenerSet rather than on the Gateway, so a claim
	// stays inside its own Application (components/project), as its atespace's
	// listener on the shim does (AteGateway.claimed). http's *.<domain> already
	// matches the zone's hosts on port 80 and redirects them to https.
	#Claim: {
		name:     string
		domain:   "\(name).\(Self.domain)"
		hostname: "*.\(domain)"

		// resource names the zone's objects: its ListenerSet and Certificate
		// in the Gateway's namespace, and its CertificateRequestPolicy, with
		// approver-policy: before it for the ClusterRole and ClusterRoleBinding
		// that let cert-manager use the policy (components/project).
		//
		// Not the names the claim's atespace has on the shim, project-<claim>
		// and <claim>-wildcard: the project component renders both in one map
		// keyed by kind and name, where the same name in two namespaces is one
		// object and the render fails. Nor project-<claim>-ingress: the policy
		// and its RBAC are cluster-scoped, and the atespace's of a claim named
		// a-ingress is project-a-ingress too, so claims a and a-ingress would
		// fight over one policy. An atespace's policy is project-<claim> and a
		// zone's ingress-project-<claim>, so the two never meet.
		resource: "ingress-project-\(name)"

		// certificate is the wildcard's spec, but for its dnsNames, which the
		// claim's own CertificateRequestPolicy lists (components/project).
		certificate: {
			secretName: "\(resource)-tls"
			privateKey: {
				algorithm: "ECDSA"
				size:      256
			}
			issuerRef: {
				group: "cert-manager.io"
				kind:  "ClusterIssuer"
				name:  PrivateCA.issuer
			}
		}

		// listener is the zone's HTTPS listener, named after the claim, which
		// admits only HTTPRoutes, and only from the claim's namespace, the
		// one place the claim's route renders. The selector is
		// by the namespace's name, as the ate and k8s listeners' are, which
		// the API server sets and no one can change.
		listener: {
			"name":     name
			"hostname": hostname
			port:       443
			protocol:   "HTTPS"
			tls: {
				mode: "Terminate"
				certificateRefs: [{kind: "Secret", name: certificate.secretName}]
			}
			allowedRoutes: {
				kinds: [{group: "gateway.networking.k8s.io", kind: "HTTPRoute"}]
				namespaces: {
					from: "Selector"
					selector: matchExpressions: [{
						key:      "kubernetes.io/metadata.name"
						operator: "In"
						values: [name]
					}]
				}
			}
		}

		// parentRef attaches an HTTPRoute in the claim's namespace to the
		// listener.
		parentRef: {
			group:       "gateway.networking.k8s.io"
			kind:        "ListenerSet"
			namespace:   Self.namespace
			name:        resource
			sectionName: listener.name
		}
	}

	// #RoutesOf is the allowedRoutes of a listener that takes HTTPRoutes from one
	// of the platform's namespaces alone, so no claim takes a name on it.
	#RoutesOf: {
		namespace: string
		out: {
			kinds: [{group: "gateway.networking.k8s.io", kind: "HTTPRoute"}]
			namespaces: {
				from: "Selector"
				selector: matchExpressions: [{
					key:      "kubernetes.io/metadata.name"
					operator: "In"
					values: [namespace]
				}]
			}
		}
	}

	// #ProjectZone is a project's part of a zone that a service of the platform
	// answers, *.<project>.<zone>: the static sites' (HolosAPI.staticSites) and
	// the workloads' URLs' (Capabilities.urls). It is a listener on the Gateway, a
	// wildcard certificate and a route to the service, which the claim's own
	// Application renders (components/project, claim.cue). A project has a DNS
	// level of its own, so two projects never get one name.
	//
	// resource names its objects: the ListenerSet and the Certificate in the
	// Gateway's namespace, the cluster-scoped CertificateRequestPolicy, and,
	// after approver-policy:, its ClusterRole and ClusterRoleBinding. It starts
	// with the listener's name, which is neither project nor ingress-project
	// (#Claim.resource), so no two claims' objects meet. route names the
	// HTTPRoute in the service's namespace.
	#ProjectZone: {
		name:      string
		domain:    string
		namespace: string
		service:   string
		hostname:  "*.\(name).\(domain)"
		resource:  "\(listener.name)-project-\(name)"
		route: {
			"name": "\(listener.name)-\(name)"
			labels: [string]: string
		}
		certificate: {
			secretName: "\(resource)-tls"
			privateKey: {
				algorithm: "ECDSA"
				size:      256
			}
			issuerRef: {
				group: "cert-manager.io"
				kind:  "ClusterIssuer"
				name:  PrivateCA.issuer
			}
		}
		let Routes = (Self.#RoutesOf & {"namespace": namespace}).out
		listener: {
			"name":     string
			"hostname": hostname
			port:       443
			protocol:   "HTTPS"
			tls: {
				mode: "Terminate"
				certificateRefs: [{kind: "Secret", name: certificate.secretName}]
			}
			allowedRoutes: Routes
		}
		parentRef: {
			group:       "gateway.networking.k8s.io"
			kind:        "ListenerSet"
			"namespace": Self.namespace
			"name":      resource
			sectionName: listener.name
		}
	}

	// claimed are the zones of the claims on this cluster (clusterProjects,
	// collections.cue), one per claim. Every claim has one, with a route or
	// without, so a claim that adds a route later changes nothing on the
	// Gateway.
	claimed: [NAME=string]: #Claim & {name: NAME}
	claimed: {
		for NAME, _ in clusterProjects[Cluster.name] {(NAME): {}}
	}
}
