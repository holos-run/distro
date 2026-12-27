package holos

import "encoding/yaml"

// The ingress Gateway (IngressGateway, components/ingress.cue): one Gateway
// of class istio on the private domain, for every platform service, each an
// HTTPRoute on its HTTPS listener. istiod deploys the gateway for it, a
// Deployment, a Service and a ServiceAccount, and owns them; none is rendered
// here. The Service is a LoadBalancer at the reserved address where the
// cluster's ingress is loadBalancer, and a NodePort on the pinned node ports
// where it is hostPort (#Cluster.ingress, clusters.cue).
//
// Also the HTTPRoutes of components installed before the Gateway API CRDs,
// so that each of those can still be applied by hand at bootstrap: Argo CD's.
// And two TLS passthrough listeners: the one the Substrate shim's hosts pass
// through to its own Gateway (AteGateway), whose TLSRoute substrate-shim
// renders, on a cluster that names it, and the one the Kubernetes API's host
// passes through to holos-authenticator's Gateway (PlatformAuthenticator),
// whose TLSRoute holos-authenticator renders. And, for each deployment
// provider the cluster enables with a zone of its own
// (IngressGateway.providerZones, from each provider's #Platform.gateway), an
// HTTPS listener for the zone with a wildcard certificate of its own, whose
// routes the provider renders.
// Each claim adds a listener for its own zone as a ListenerSet, which
// components/project renders.
//
// Applied once istiod is running (it owns the istio GatewayClass) and the
// private CA issues.

let IG = IngressGateway

// SignIns are the zones whose sign-in host has a listener here.
let SignIns = [
	if HolosAPI.staticSites.installed {HolosAPI.staticSites},
	if Capabilities.urls.enabled {Capabilities.urls},
]
let PN = PublicNames

holos: spec: tasks: (#ResourcesTasks & {
	resources: {
		// Not in ambient: the gateway is its own mesh proxy.
		Namespace: (IG.namespace): _

		// The listener's certificate: the zone's wildcard, from the private
		// CA, renewed by cert-manager, which istiod hands to the gateway as it
		// changes. Its name is its entry's in PrivateCA.requesters
		// (components/private-ca.cue).
		Certificate: wildcard: {
			metadata: namespace: IG.namespace
			spec: {
				PrivateCA.requesters[IG.namespace].wildcard
				secretName: "wildcard-tls"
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
		}

		// Each provider's listener's certificate: the wildcard of its zone,
		// such as the fly apps', *.app.<domain>, which the zone's wildcard
		// above cannot serve, since an X.509 wildcard covers one label
		// alone. Its name is its entry's in PrivateCA.requesters.
		for _, Z in IG.providerZones if Z.rendered {
			Certificate: (Z.certificate): {
				metadata: namespace: IG.namespace
				spec: {
					PrivateCA.requesters[IG.namespace][Z.certificate]
					secretName: "\(Z.certificate)-tls"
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
			}
		}

		// The certificates of the sign-in hosts of the static sites, where they
		// are installed (HolosAPI.staticSites), and of the workloads' URLs
		// (Capabilities.urls): each zone's other names are each project's own.
		for Z in SignIns {
			Certificate: (Z.signin.certificate): {
				metadata: namespace: IG.namespace
				spec: {
					PrivateCA.requesters[IG.namespace][Z.signin.certificate]
					secretName: "\(Z.signin.certificate)-tls"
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
			}
		}

		// The gateway Deployment's customization. istiod merges the
		// deployment key into the Deployment it generates (a strategic merge
		// patch). Two replicas, preferably on two nodes, so draining a worker
		// does not drop the gateway, unless the cluster runs fewer
		// (#Cluster.sizing).
		//
		// Where the cluster's ingress is hostPort, istiod also merges the
		// service key into the Service, a NodePort by the Gateway's
		// annotation below: each listener's port gets its pinned node port,
		// matched by port. The status port's is left to the API server.
		//
		// These tests read the cluster's ingress arm, as IngressGateway does,
		// not whether IG.nodePorts or IG.address is set: CUE v0.18.0 reports
		// a cyclic reference to the one that is absent (cue-lang/cue
		// d0182fcb6631, fixed on master by caad3a557b96).
		ConfigMap: (IG.parameters): {
			metadata: namespace: IG.namespace
			if Cluster.ingress.hostPort != _|_ {
				data: service: yaml.Marshal({
					spec: ports: [
						{port: 443, nodePort: IG.nodePorts.https},
						{port: 80, nodePort: IG.nodePorts.http},
					]
				})
			}

			// The Service hands a connection to a gateway pod on the node that
			// took it, and so does not put that node's address in place of the
			// client's (IngressGateway.keepsClientAddress).
			if IG.keepsClientAddress {
				data: service: yaml.Marshal({spec: externalTrafficPolicy: "Local"})
			}
			data: deployment: yaml.Marshal({
				spec: {
					replicas: Cluster.sizing.replicas.ingressGateway
					template: spec: topologySpreadConstraints: [{
						maxSkew:           1
						topologyKey:       "kubernetes.io/hostname"
						whenUnsatisfiable: "ScheduleAnyway"
						labelSelector: matchLabels: "gateway.networking.k8s.io/gateway-name": IG.name
					}]
				}
			})
		}

		Gateway: (IG.name): {
			metadata: {
				namespace: IG.namespace
				// The ServiceAccount istiod creates for the gateway and runs
				// it as, the name its mesh identity comes from. Without it the
				// name would be <name>-istio, a side effect of the class.
				annotations: "gateway.istio.io/service-account": IG.serviceAccount
				// A NodePort, not istiod's default LoadBalancer, where the
				// cluster's ingress is hostPort: there is no pool to draw
				// an address from.
				if Cluster.ingress.hostPort != _|_ {
					annotations: "networking.istio.io/service-type": "NodePort"
				}
			}
			spec: {
				gatewayClassName: "istio"
				// istiod sets it as the Service's loadBalancerIP, which
				// Cilium's LB IPAM honors from the cluster's pool. None where
				// the cluster's ingress is hostPort.
				if Cluster.ingress.loadBalancer != _|_ {
					addresses: [{type: "IPAddress", value: IG.address}]
				}
				infrastructure: parametersRef: {
					group: ""
					kind:  "ConfigMap"
					name:  IG.parameters
				}
				// On a cluster with a claim, each claim adds the listener
				// of its own zone, *.<claim>.<domain>, as a ListenerSet
				// (IngressGateway.#Claim, components/project),
				// from this namespace alone, which only git writes. A claim's
				// owner, admin in its namespace, can make no listener here.
				if IG.listenerSets {
					allowedListeners: namespaces: from: "Same"
				}
				listeners: [
					{
						name:     IG.listeners.https
						hostname: IG.wildcard
						port:     443
						protocol: "HTTPS"
						tls: {
							mode: "Terminate"
							certificateRefs: [{kind: "Secret", name: Certificate.wildcard.spec.secretName}]
						}
						// Only the platform's namespaces' routes may attach,
						// by the label each carries (IngressGateway.routes).
						// A claim's route is on its own zone's listener.
						allowedRoutes: namespaces: {
							from: "Selector"
							selector: matchLabels: IG.routes
						}
					},
					{
						name:     IG.listeners.http
						hostname: IG.wildcard
						port:     80
						protocol: "HTTP"
						// Only the redirect below.
						allowedRoutes: namespaces: from: "Same"
					},
					if Takes["substrate-shim"] {
						name:     IG.listeners.ate
						hostname: AteGateway.wildcard
						port:     443
						protocol: "TLS"
						// The Substrate shim's hosts,
						// <actor>.<atespace>.ate.<domain>, pass through to the
						// shim's own Gateway, which terminates TLS and holds
						// the policy. Envoy matches SNI to the most specific
						// name, so they come here rather than to https's
						// *.<domain>.
						tls: mode: "Passthrough"
						// Only TLSRoutes, and only from the shim's namespace,
						// where the one route to its Gateway's Service is.
						allowedRoutes: {
							kinds: [{group: "gateway.networking.k8s.io", kind: "TLSRoute"}]
							namespaces: {
								from: "Selector"
								selector: matchExpressions: [{
									key:      "kubernetes.io/metadata.name"
									operator: "In"
									values: [AteGateway.namespace]
								}]
							}
						}
					},
					for _, Z in IG.providerZones if Z.rendered {
						name:     Z.listener
						hostname: Z.wildcard
						port:     443
						protocol: "HTTPS"
						// A provider's apps' names, such as the fly apps',
						// <app>.app.<domain>, in a zone of their own, so no
						// app's name is beside a platform service's. More
						// specific than https's *.<domain>, so they come
						// here; http's *.<domain> already redirects them to
						// https.
						tls: {
							mode: "Terminate"
							certificateRefs: [{kind: "Secret", name: Certificate[Z.certificate].spec.secretName}]
						}
						// Only HTTPRoutes, and only from the provider's
						// namespace, where every route to a name in its zone
						// is. A claim's own namespace may not attach, so no
						// claim takes a name there.
						allowedRoutes: {
							kinds: [{group: "gateway.networking.k8s.io", kind: "HTTPRoute"}]
							namespaces: {
								from: "Selector"
								selector: matchExpressions: [{
									key:      "kubernetes.io/metadata.name"
									operator: "In"
									values: [Z.namespace]
								}]
							}
						}
					},
					for Z in SignIns {
						name:     Z.signin.listener
						hostname: Z.signin.host
						port:     443
						protocol: "HTTPS"
						// Each project's names are on a listener of the
						// project's own, a ListenerSet (components/project).
						tls: {
							mode: "Terminate"
							certificateRefs: [{kind: "Secret", name: Certificate[Z.signin.certificate].spec.secretName}]
						}
						allowedRoutes: Z.allowedRoutes
					},
					if PN.enabled {
						name:     PN.listener
						hostname: PN.wildcard
						port:     443
						protocol: "HTTPS"
						// Keycloak's and the Holos API's public names, on
						// this Gateway for whoever is on the private
						// network, every path. Admits what https does.
						tls: {
							mode: "Terminate"
							certificateRefs: [{kind: "Secret", name: PN.secret}]
						}
						allowedRoutes: namespaces: {
							from: "Selector"
							selector: matchLabels: IG.routes
						}
					},
					{
						name:     IG.listeners.k8s
						hostname: PlatformAuthenticator.host
						port:     443
						protocol: "TLS"
						// The Kubernetes API, k8s.<domain>, passes through to
						// holos-authenticator's own Gateway, which terminates
						// TLS, asks the authenticator about every request and
						// forwards it to the API server as an impersonation.
						// An exact hostname, so it comes here rather than to
						// https's *.<domain>. The impersonator's token and the
						// Lua that writes Impersonate-Group stay off this
						// Gateway.
						tls: mode: "Passthrough"
						// Only TLSRoutes, and only from the authenticator's
						// namespace, where the one route to its Gateway's
						// Service is.
						allowedRoutes: {
							kinds: [{group: "gateway.networking.k8s.io", kind: "TLSRoute"}]
							namespaces: {
								from: "Selector"
								selector: matchExpressions: [{
									key:      "kubernetes.io/metadata.name"
									operator: "In"
									values: [PlatformAuthenticator.namespace]
								}]
							}
						}
					},
				]
			}
		}

		// The public names' certificate, from Let's Encrypt, by a DNS-01
		// challenge, so nothing has to reach the cluster for it. The token
		// that answers it is a platform secret, copied here by a store that
		// may read it alone.
		if PN.enabled {
			ExternalSecret: (PN.acme.token): {
				metadata: namespace: IG.namespace
				spec: {
					refreshInterval: "1h"
					secretStoreRef: {kind: "SecretStore", name: "platform"}
					target: creationPolicy: "Owner"
					dataFrom: [{extract: key: PN.acme.token}]
				}
			}
			Issuer: (PN.acme.issuer): {
				metadata: namespace: IG.namespace
				spec: acme: {
					server: PN.acme.server
					privateKeySecretRef: name: "\(PN.acme.issuer)-account"
					solvers: [{
						selector: dnsZones: [PN.zone]
						dns01: cloudflare: apiTokenSecretRef: {
							name: PN.acme.token
							key:  PN.acme.tokenKey
						}
					}]
				}
			}
			// The policy that approves the wildcard from this Issuer, that
			// one name and no CA, and its use by cert-manager's controller. A
			// wave before the Certificate and in the same Application, as a
			// claim's is (components/project): a request that arrives before
			// its policy is denied for good, and cert-manager backs off for
			// an hour.
			CertificateRequestPolicy: (PN.certificate): {
				metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
				spec: {
					allowed: {
						dnsNames: (#Exactly & {names: [PN.wildcard]}).out
						isCA: false
					}
					selector: {
						issuerRef: {
							group: "cert-manager.io"
							kind:  "Issuer"
							name:  PN.acme.issuer
						}
						namespace: matchNames: [IG.namespace]
					}
				}
			}
			ClusterRole: "approver-policy:\(PN.certificate)": {
				metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
				rules: [{
					apiGroups: ["policy.cert-manager.io"]
					resources: ["certificaterequestpolicies"]
					verbs: ["use"]
					resourceNames: [PN.certificate]
				}]
			}
			ClusterRoleBinding: "approver-policy:\(PN.certificate)": {
				metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     "approver-policy:\(PN.certificate)"
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      PrivateCA.certManager.name
					namespace: PrivateCA.certManager.namespace
				}]
			}
			Certificate: (PN.certificate): {
				metadata: namespace: IG.namespace
				spec: {
					secretName: PN.secret
					dnsNames: [PN.wildcard]
					privateKey: {
						algorithm: "ECDSA"
						size:      256
					}
					issuerRef: {
						group: "cert-manager.io"
						kind:  "Issuer"
						name:  PN.acme.issuer
					}
				}
			}
		}

		// The second Gateway (PublicNames.gateway), the only one the site's
		// router forwards a connector to. Each listener is for one exact
		// host and admits routes from that service's namespace alone, and the
		// routes there match exact paths, so any other path is a 404.
		if PN.open {
			ConfigMap: (PN.gateway.parameters): {
				metadata: namespace: IG.namespace
				data: deployment: yaml.Marshal({
					spec: {
						replicas: Cluster.sizing.replicas.ingressGateway
						if PN.proxyProtocol {
							template: metadata: annotations: "proxy.istio.io/config": yaml.Marshal({
								gatewayTopology: proxyProtocol: {}
							})
						}
					}
				})
			}
			Gateway: (PN.gateway.name): {
				metadata: {
					namespace: IG.namespace
					annotations: "gateway.istio.io/service-account": PN.gateway.serviceAccount
				}
				spec: {
					gatewayClassName: "istio"
					addresses: [{type: "IPAddress", value: PN.gateway.address}]
					infrastructure: parametersRef: {
						group: ""
						kind:  "ConfigMap"
						name:  PN.gateway.parameters
					}
					listeners: [
						for S, NS in {
							keycloak:    Keycloak.namespace
							"holos-api": HolosAPI.namespace
							if PN.upload {"upload": HolosAPI.staticSites.by.namespace}
						} {
							name:     S
							hostname: PN.hosts[S]
							port:     443
							protocol: "HTTPS"
							tls: {
								mode: "Terminate"
								certificateRefs: [{kind: "Secret", name: PN.secret}]
							}
							allowedRoutes: {
								kinds: [{group: "gateway.networking.k8s.io", kind: "HTTPRoute"}]
								namespaces: {
									from: "Selector"
									selector: matchExpressions: [{
										key:      "kubernetes.io/metadata.name"
										operator: "In"
										values: [NS]
									}]
								}
							}
						},
					]
				}
			}
		}

		// Each Gateway's request log, with the client's address, and the ID of
		// the request in each answer (RequestLog, components/istio.cue). The
		// ingress Gateway logs refusals alone, so that the log stays small and
		// holds less about people. The second Gateway is open to the internet and
		// takes few requests, so it logs each one: who uploaded a site, and from
		// where, is looked up there (docs/public-names.md).
		for G in [{name: IG.name, refusals: true}, if PN.open {name: PN.gateway.name, refusals: false}] {
			let Target = {group: "gateway.networking.k8s.io", kind: "Gateway", name: G.name}
			Telemetry: (G.name): {
				metadata: namespace: IG.namespace
				spec: {
					targetRefs: [Target]
					accessLogging: (RequestLog.#Logging & {refusals: G.refusals}).out
				}
			}
			EnvoyFilter: "\(G.name)-request-id": {
				metadata: namespace: IG.namespace
				spec: (RequestLog.#Answer & {target: Target}).out
			}
		}

		// Who may use the upload name from outside, by the client's address
		// in the PROXY protocol header, where the cluster says so. It denies
		// rather than allows, so the other names stay as they are.
		if PN.open if len(PN.gateway.sources) > 0 {
			AuthorizationPolicy: "\(PN.gateway.name)-upload-sources": {
				metadata: namespace: IG.namespace
				spec: {
					targetRefs: [{group: "gateway.networking.k8s.io", kind: "Gateway", name: PN.gateway.name}]
					action: "DENY"
					rules: [{
						from: [{source: notRemoteIpBlocks: PN.gateway.sources}]
						to: [{operation: hosts: [PN.hosts.upload, "\(PN.hosts.upload):*"]}]
					}]
				}
			}
		}

		// Every plain HTTP request is redirected to the same URL over HTTPS.
		HTTPRoute: "https-redirect": {
			metadata: namespace: IG.namespace
			spec: {
				parentRefs: [{name: IG.name, sectionName: IG.listeners.http}]
				rules: [{
					filters: [{
						type: "RequestRedirect"
						requestRedirect: {
							scheme:     "https"
							statusCode: 301
						}
					}]
				}]
			}
		}

		// Argo CD's UI and API. The gateway terminates TLS and the server
		// serves plain HTTP behind it (server.insecure, components/argocd).
		// The argocd CLI goes through it with --grpc-web.
		HTTPRoute: argocd: {
			metadata: namespace: ArgoCD.namespace
			spec: {
				parentRefs: [IG.parentRef]
				hostnames: [IG.hosts.argocd]
				rules: [{
					backendRefs: [{
						name: "argocd-server"
						port: 80
					}]
				}]
			}
		}
	}

	// The admission rule for the program that writes the rules on the address of
	// the client here (project-access.cue).
	resources: _ProjectAccess.resources

	// What the waypoints of the projects share, and the admission rule for the same
	// program when it makes one (waypoints.cue).
	resources: _Waypoints.resources

	// What an owner of a project may write in a policy of its own, and what keeps the
	// platform's from its owners (access-rules.cue).
	resources: _OwnerRules.resources

	if PN.enabled {
		resources: (#ScopedSecretStore & {
			name:      "platform"
			namespace: IG.namespace
			secrets: [PN.acme.token]
		}).resources
	}
}).tasks
