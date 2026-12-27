package holos

// The private CA's permitted subtrees and its requesters
// (PrivateCA.permittedDNSDomains and PrivateCA.requesters, private-ca.cue):
// the domains the root may sign names in, and every Certificate in the
// cluster that the private-ca ClusterIssuer signs, but for a ProjectClaim's
// wildcards, each with a policy of its own (components/project), by namespace
// and name, with what it asks for. The private-ca component puts the subtrees
// in the root's name constraints and turns each namespace into a
// CertificateRequestPolicy, and each Certificate below takes its fields
// from its entry. A component that adds a Certificate
// from the ClusterIssuer adds its entry here; without one its first request
// is denied, by deny-all, the first time it syncs. An entry for an optional
// component says whether the cluster names it (_rendered, Takes), so its names
// are in no policy elsewhere. The entry itself stays: its component reads it,
// and cue vet evaluates that component for every cluster.
//
// The names are made from each component's shared names, so they follow
// the components' own. A field the Certificate sets that its entry does not
// list, such as a subject, makes the request carry something its policy
// does not allow, and it is denied.

let DB = Substrate.database

// CNPG and ESO are the webhook Services of CloudNativePG and External
// Secrets, whose serving certificates are the private CA's.
let CNPG = {name: "cnpg-webhook-service", namespace: "cnpg-system"}
let ESO = {name: "external-secrets-webhook", namespace: "external-secrets"}
let TWC = TemporalWorkerController
let KG = Kargo

// The root's permitted DNS subtrees (PrivateCA.permittedDNSDomains), which
// every name below must be within:
//
//   - the cluster's ingressDomain, which every published name is under:
//     the Gateways' wildcards and the Kubernetes API's host.
//   - svc, the Service names <service>.<namespace>.svc, which the API
//     server dials a webhook by (ADR 0003) and clients the database by.
//   - svc.<dnsDomain>, the same names fully qualified.
//
// Not the bare dnsDomain: only Services are named by the private CA, never
// a pod's name under it. A short name, <service> or <service>.<namespace>,
// is in none of them, so no certificate carries one.
PrivateCA: permittedDNSDomains: [
	Cluster.ingressDomain,
	"svc",
	"svc.\(Cluster.network.dnsDomain)",
]

PrivateCA: requesters: {
	// The Substrate database's server certificate (components/substrate),
	// for the -rw Service's cluster name, which every client dials
	// (Substrate.database.host), and that name fully qualified. Not the
	// short names, which are outside the root's permitted subtrees and
	// which no client uses; CloudNativePG's operator dials the pods by IP
	// and checks no name. It asks for server auth alone.
	(Substrate.namespace): "\(DB.cluster)-server": {
		_rendered: Takes.substrate
		dnsNames: [
			DB.host,
			"\(DB.host).\(Cluster.network.dnsDomain)",
		]
		usages: ["server auth"]
	}

	// The webhooks' serving certificates (components/cloudnative-pg,
	// components/external-secrets): the Service's cluster name, which the
	// API server dials by the configurations' service: reference (ADR 0003).
	(CNPG.namespace): "cnpg-webhook": dnsNames: ["\(CNPG.name).\(CNPG.namespace).svc"]
	// The Barman Cloud plugin's two, on a cluster that names it
	// (components/barman-cloud): its Service's cluster name, and the name that the
	// operator shows it, which is no Service's.
	(CNPG.namespace): "barman-cloud-server": {
		_rendered: Takes["barman-cloud"]
		dnsNames: ["barman-cloud.\(CNPG.namespace).svc"]
		usages: ["server auth"]
	}
	(CNPG.namespace): "barman-cloud-client": {
		_rendered: Takes["barman-cloud"]
		dnsNames: ["barman-cloud-client.\(CNPG.namespace).svc"]
		usages: ["client auth"]
	}
	(ESO.namespace): "external-secrets-webhook": dnsNames: ["\(ESO.name).\(ESO.namespace).svc"]
	// temporal-worker-controller's webhook, on a cluster that names it
	// (components/temporal-worker-controller).
	(TWC.namespace): (TWC.webhook.certificate): {
		_rendered: Takes["temporal-worker-controller"]
		dnsNames: ["\(TWC.webhook.service).\(TWC.namespace).svc"]
	}
	// The Prometheus Operator's webhook, on a cluster that names it
	// (components/kube-prometheus-stack).
	(Monitoring.namespace): (Monitoring.operator.certificate): {
		_rendered: Monitoring.enabled
		dnsNames: ["\(Monitoring.operator.name).\(Monitoring.namespace).svc"]
	}
	// The store of the logs, on a cluster that keeps them
	// (components/victoria-logs).
	(Monitoring.logs.store.namespace): (Monitoring.logs.store.certificate): {
		_rendered: Monitoring.logs.enabled
		dnsNames: [Monitoring.logs.store.host]
	}
	// The Prometheus of the projects, on a cluster that names it
	// (components/prometheus-projects).
	(Monitoring.projects.namespace): (Monitoring.projects.certificate): {
		_rendered: Monitoring.projects.enabled
		dnsNames: [Monitoring.projects.host]
	}
	(Monitoring.projects.namespace): (Monitoring.projects.alerts.certificate): {
		_rendered: Monitoring.projects.enabled
		dnsNames: [Monitoring.projects.alerts.host]
	}
	// The API by which a project reads its telemetry, which the API server passes
	// on to the reader (components/telemetry-reader).
	(TelemetryReader.namespace): (TelemetryReader.certificate): {
		_rendered: TelemetryReader.enabled
		dnsNames:  TelemetryReader.dnsNames
	}
	// Kargo's webhook server, on a cluster that names it (components/kargo).
	(KG.namespace): (KG.webhook.certificate): {
		_rendered: Takes.kargo
		dnsNames: ["\(KG.webhook.service).\(KG.namespace).svc"]
	}
	// Kargo's receiver of Quay's webhook, on a cluster that promotes
	// (Kargo.externalWebhooks).
	(KG.namespace): (KG.externalWebhooks.certificate): {
		_rendered: Promotion.enabled
		dnsNames: [KG.externalWebhooks.host]
	}
	// The workloads' logs, an API that the API server passes on to
	// capabilities-controller (Capabilities.controller.logs).
	(Capabilities.controller.namespace): (Capabilities.controller.logs.certificate): {
		_rendered: Capabilities.controller.enabled
		dnsNames:  Capabilities.controller.logs.dnsNames
	}
	// The Kubernetes API's host on holos-authenticator's Gateway
	// (components/holos-authenticator).
	(PlatformAuthenticator.namespace): (PlatformAuthenticator.gateway.name): dnsNames: [PlatformAuthenticator.host]
	// The Secrets Manager console's host on the same Gateway, a Service name,
	// where the authenticator's release has its Backend
	// (PlatformAuthenticator.secretsManager).
	(PlatformAuthenticator.namespace): (PlatformAuthenticator.secretsManager.certificate): {
		_rendered: PlatformAuthenticator.secretsManager.enabled
		dnsNames: [PlatformAuthenticator.secretsManager.host]
	}
	// The delegated writes' two hosts on the same Gateway, Service names,
	// where the cluster turns them on (PlatformAuthenticator.delegatedWrites).
	(PlatformAuthenticator.namespace): {
		for B in [PlatformAuthenticator.delegatedWrites.writes, PlatformAuthenticator.delegatedWrites.firstWrite] {
			(B.certificate): {
				_rendered: PlatformAuthenticator.delegatedWrites.enabled
				dnsNames: [B.host]
			}
		}
	}
	// The hosts of the two Backends of the console's forms on the same Gateway,
	// Service names, where the cluster takes forms, and those for a static site
	// (PlatformAuthenticator.formChanges).
	(PlatformAuthenticator.namespace): {
		let FC = PlatformAuthenticator.formChanges
		(FC.writes.certificate): {
			_rendered: FC.enabled
			dnsNames: [FC.writes.host]
		}
		(FC.sites.certificate): {
			_rendered: FC.sites.enabled
			dnsNames: [FC.sites.host]
		}
	}
	// The Holos API's host on the same Gateway, a Service name, where the
	// cluster turns on its impersonated writes (PlatformAuthenticator.holosAPI).
	(PlatformAuthenticator.namespace): (PlatformAuthenticator.holosAPI.certificate): {
		_rendered: PlatformAuthenticator.holosAPI.enabled
		dnsNames: [PlatformAuthenticator.holosAPI.host]
	}
	// The ingress Gateway's wildcard (components/ingress-gateway).
	(IngressGateway.namespace): wildcard: dnsNames: [IngressGateway.wildcard]
	// Each deployment provider's zone's wildcard on its listener of the
	// ingress Gateway, such as the fly apps' on the apps listener, on a
	// cluster that enables the provider (IngressGateway.providerZones,
	// components/ingress-gateway).
	(IngressGateway.namespace): {
		for _, Z in IngressGateway.providerZones {
			(Z.certificate): {
				_rendered: Z.rendered
				dnsNames: [Z.wildcard]
			}
		}
	}
	// The static sites' sign-in host, on the listener sites of the ingress
	// Gateway, where they are installed (HolosAPI.staticSites). Each project's
	// wildcard has a policy of its own (components/project).
	(IngressGateway.namespace): (HolosAPI.staticSites.signin.certificate): {
		_rendered: HolosAPI.staticSites.installed
		dnsNames: [HolosAPI.staticSites.signin.host]
	}
	// The sign-in host of the workloads' URLs, on the listener workloads
	// (Capabilities.urls), in the same way.
	(IngressGateway.namespace): (Capabilities.urls.signin.certificate): {
		_rendered: Capabilities.urls.enabled
		dnsNames: [Capabilities.urls.signin.host]
	}
	// One wildcard per atespace of the platform's on the Substrate shim's
	// Gateway (components/substrate-shim).
	(AteGateway.namespace): {
		for A in AteGateway.atespaces {
			"\(A.name)-wildcard": {
				_rendered: Takes["substrate-shim"] && A.rendered
				dnsNames: [A.hostname]
			}
		}
	}
}
