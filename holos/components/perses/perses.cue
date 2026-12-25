package holos

import "encoding/yaml"

// perses is the server of the dashboards (Perses, components/perses.cue), with its
// sign-in in front of it, and the dashboard of the platform.
//
//   - Perses runs with Kubernetes' own rules: it asks who a token is, and what they
//     may see, of the API server that its kubeconfig names. Here that is the reader's
//     door review, which answers for a person of Keycloak and for the operator.
//     Perses shows itself there with a token of its own, which nothing else accepts.
//   - Its database is a directory of its pod. All that is in it, the operator
//     writes again.
//   - The mesh admits the ingress Gateway alone to the sign-in, and the sign-in and
//     the operator alone to Perses. Perses connects to the reader and to the DNS.
let P = Perses
let S = P.proxy
let O = P.operator
let NS = P.namespace
let CA = "/etc/private-ca"
let Reader = "/etc/perses-reader"
let Restricted = {
	allowPrivilegeEscalation: false
	readOnlyRootFilesystem:   true
	capabilities: drop: ["ALL"]
}
let SA = {in: string, out: "\(Istio.trustDomain)/ns/\(NS)/sa/\(in)"}

// A cluster that names the component sets its pin (clusters.cue).
holos: spec: tasks: {if Cluster.pins.perses != _|_ {(#ResourcesTasks & {
	resources: {
		for N in [P.name, S.name] {
			ServiceAccount: (N): {
				metadata: namespace: NS
				automountServiceAccountToken: false
			}
		}

		// The reader stands where the API server would.
		ConfigMap: "\(P.name)-reader": {
			metadata: namespace: NS
			data: kubeconfig: yaml.Marshal({
				apiVersion: "v1"
				kind:       "Config"
				clusters: [{name: "reader", cluster: {
					server:                  TelemetryReader.doors.review
					"certificate-authority": "\(CA)/\(PrivateCA.bundleKey)"
				}}]
				users: [{name: P.name, user: tokenFile: "\(Reader)/token"}]
				contexts: [{name: "reader", context: {cluster: "reader", user: P.name}}]
				"current-context": "reader"
			})
		}

		Perses: (P.name): {
			metadata: namespace: NS
			spec: {
				image:              P.image
				replicas:           1
				containerPort:      P.port
				livenessProbe: {
					httpGet: {path: "/api/v1/health", port: P.port}
					failureThreshold: 6
				}
				readinessProbe: httpGet: {path: "/api/v1/health", port: P.port}
				serviceAccountName: P.name
				metadata: labels: P.labels
				storage: emptyDir: sizeLimit: "256Mi"
				client: kubernetesAuth: enable: true

				config: {
					database: file: {folder: "/perses", extension: "json"}
					security: {
						readonly:    false
						enable_auth: true
						cookie: secure: true
						authentication: {
							disable_sign_up: true
							providers: {
								enable_native: false
								kubernetes: enable: true
							}
						}
						// How long an answer holds. A person who loses a role sees the
						// names of the dashboards for that long, and no data: the reader
						// asks for each query.
						authorization: provider: kubernetes: {
							enable:               true
							kubeconfig:           "\(Reader)/kubeconfig"
							authorizer_allow_ttl: "30s"
							authorizer_deny_ttl:  "5s"
							authenticator_ttl:    "30s"
						}
					}
					// A data source is the platform's to make, one for each signal in
					// each project, and all of them are the reader.
					datasource: {
						global: disable:  true
						project: disable: false
						disable_local: true
						proxy: {
							allowed_hosts: [TelemetryReader.host]
							deny_private_networks: false
						}
					}
					ephemeral_dashboard: {enable: false, cleanup_interval: "1h"}
					frontend: {
						disable: false
						explorer: enable: true
						information: """
							# Dashboards

							Open a project to see its dashboards: **App** for one app, and **Project** for all of it. You see the projects that you are a member of.

							To make a dashboard, write a `PersesDashboard` in the project, with kubectl or in Git. It cannot be changed on this page.

							[Sign out](/oauth2/sign_out)
							"""
					}
				}

				env: [
					{name: "SSL_CERT_FILE", value: "\(CA)/\(PrivateCA.bundleKey)"},
					{name: "GOMEMLIMIT", value: "400MiB"},
				]
				volumes: [{
					name: "private-ca"
					configMap: name: PrivateCA.bundle
				}, {
					name: "reader"
					projected: sources: [
						{serviceAccountToken: {path: "token", audience: TelemetryReader.review.audience, expirationSeconds: 3600}},
						{configMap: name: "\(P.name)-reader"},
					]
				}]
				volumeMounts: [
					{name: "private-ca", mountPath: CA, readOnly: true},
					{name: "reader", mountPath: Reader, readOnly: true},
				]
				podSecurityContext: {
					runAsNonRoot: true
					runAsUser:    65534
					runAsGroup:   65534
					fsGroup:      65534
					seccompProfile: type: "RuntimeDefault"
				}
				containerSecurityContext: Restricted
				resources: {
					requests: {cpu: "20m", memory: "128Mi"}
					limits: memory: "512Mi"
				}
			}
		}

		// The dashboard of the platform, for its owners.
		let Platform = (P.#Objects & {
			project: P.platform
			signals: ["metrics"]
			dashboards: platform: Dashboards.platform
		}).out
		for D in Platform {
			(D.object.kind): (D.object.metadata.name): {for K, V in D.object if K != "apiVersion" && K != "kind" {(K): V}}
		}

		// The sign-in: a public client with one redirect, and PKCE.
		Client: (P.clientId): {
			metadata: namespace: NS
			spec: {
				clientId:    P.clientId
				type:        "public"
				description: "The dashboards"
				instanceRef: PlatformController.instance
				redirectUris: [P.callback]
			}
		}
		ReferenceGrant: "\(P.name)-clients": {
			apiVersion: "security.holos.run/v1alpha1"
			metadata: namespace: PlatformController.instance.namespace
			spec: {
				from: [{group: "keycloak.holos.run", kind: "Client", namespace: NS}]
				to: [{group: "keycloak.holos.run", kind: "Instance", name: PlatformController.instance.name}]
			}
		}
		(#GeneratedSecret & {
			name:      S.cookie
			namespace: NS
			generator: spec: secretKeys: ["cookie-secret"]
		}).resources

		// It admits every account of the realm, since a person with no project sees
		// an empty page. Unlike a claim's (#ClaimRouteProxyArgs) it sends the ID token
		// upstream, whose audience is this client, and which it renews each minute.
		Deployment: (S.name): {
			metadata: {
				namespace: NS
				labels:    S.labels
			}
			spec: {
				replicas: 1
				selector: matchLabels: S.labels
				template: {
					metadata: labels: S.labels
					spec: {
						serviceAccountName:           S.name
						automountServiceAccountToken: false
						securityContext: {
							runAsNonRoot: true
							runAsUser:    2000
							runAsGroup:   2000
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  "oauth2-proxy"
							image: OAuth2Proxy.image
							args: [
								"--http-address=0.0.0.0:\(S.port)",
								"--provider=oidc",
								"--oidc-issuer-url=\(Keycloak.issuer)",
								"--client-id=\(P.clientId)",
								"--client-secret-file=/dev/null",
								"--code-challenge-method=S256",
								"--scope=openid profile email groups",
								"--oidc-groups-claim=\(Keycloak.groupsClaim)",
								"--redirect-url=\(P.callback)",
								"--upstream=http://\(P.name).\(NS).svc.\(Cluster.network.dnsDomain):\(P.port)",
								"--pass-host-header=true",
								"--pass-authorization-header=true",
								"--set-authorization-header=false",
								"--pass-user-headers=false",
								"--pass-access-token=false",
								"--pass-basic-auth=false",
								"--cookie-refresh=1m",
								"--cookie-name=__Host-perses",
								"--cookie-secure=true",
								"--cookie-samesite=lax",
								"--email-domain=*",
								"--skip-provider-button=true",
								// A call of the page's own gets 401 when the session is
								// over, and not the page of the sign-in.
								"--api-route=^/(api|proxy)/",
								"--backend-logout-url=\(Keycloak.issuer)/protocol/openid-connect/logout?id_token_hint={id_token}",
								"--whitelist-domain=\(P.host)",
							]
							env: [
								{
									name: "OAUTH2_PROXY_COOKIE_SECRET"
									valueFrom: secretKeyRef: {name: S.cookie, key: "cookie-secret"}
								},
								{name: "SSL_CERT_FILE", value: "\(OAuth2Proxy.caMount)/\(PrivateCA.bundleKey)"},
							]
							ports: [{name: "http", containerPort: S.port}]
							livenessProbe: httpGet: {path: "/ping", port: "http"}
							readinessProbe: httpGet: {path: "/ready", port: "http"}
							volumeMounts: [{name: "private-ca", mountPath: OAuth2Proxy.caMount, readOnly: true}]
							resources: {
								requests: {cpu: "10m", memory: "32Mi"}
								limits: memory: "128Mi"
							}
							securityContext: Restricted
						}]
						volumes: [{name: "private-ca", configMap: name: PrivateCA.bundle}]
					}
				}
			}
		}
		Service: (S.name): {
			metadata: namespace: NS
			spec: {
				selector: S.labels
				ports: [{name: "http", port: S.port, targetPort: "http"}]
			}
		}

		// A client cannot say who it is, by a header of its own, and nobody signs a
		// person out but the page itself, as on a claim's route (ClaimRoute.signOut).
		// The metrics of Perses are not for the people who sign in.
		HTTPRoute: (P.name): {
			metadata: namespace: NS
			spec: {
				let ToProxy = {
					filters: [{
						type: "RequestHeaderModifier"
						requestHeaderModifier: remove: OAuth2Proxy.identityHeaders
					}]
					backendRefs: [{name: S.name, port: S.port}]
				}
				let ToStart = {
					filters: [{
						type: "RequestRedirect"
						requestRedirect: {
							path: {type: "ReplaceFullPath", replaceFullPath: "/"}
							statusCode: 302
						}
					}]
				}
				parentRefs: [IngressGateway.parentRef]
				hostnames: [P.host]
				rules: [
					ToProxy & {
						matches: [{
							path: {type: "Exact", value: ClaimRoute.signOut.path}
							headers: [{
								type:  "RegularExpression"
								name:  "Sec-Fetch-Site"
								value: ClaimRoute.signOut.fetchSite
							}]
						}]
					},
					ToStart & {matches: [
						{path: {type: "Exact", value: ClaimRoute.signOut.path}},
						{path: {type: "PathPrefix", value: "/metrics"}},
					]},
					ToProxy,
				]
			}
		}

		// Who may call each of the two, by their identity in the mesh. Prometheus is
		// outside the mesh and has none, so the NetworkPolicy says which pods it is.
		AuthorizationPolicy: (S.name): {
			metadata: namespace: NS
			spec: {
				selector: matchLabels: S.labels
				action: "ALLOW"
				rules: [{
					from: [{source: principals: [IngressGateway.principal]}]
					to: [{operation: ports: ["\(S.port)"]}]
				}]
			}
		}
		AuthorizationPolicy: (P.name): {
			metadata: namespace: NS
			spec: {
				selector: matchLabels: P.labels
				action: "ALLOW"
				rules: [for FROM in [
					{principals: [for A in [S.name, O.name] {(SA & {in: A}).out}]},
					if Monitoring.enabled {notPrincipals: ["*"]},
				] {
					from: [{source: FROM}]
					to: [{operation: ports: ["\(P.port)"]}]
				}]
			}
		}

		// The namespace refuses what no policy names (components/perses-operator).
		// HBONE is the mesh's port.
		NetworkPolicy: (S.name): {
			metadata: namespace: NS
			spec: {
				podSelector: matchLabels: S.labels
				policyTypes: ["Ingress"]
				ingress: [{ports: [{protocol: "TCP", port: 15008}]}]
			}
		}
		NetworkPolicy: (P.name): {
			metadata: namespace: NS
			spec: {
				podSelector: matchLabels: P.labels
				policyTypes: ["Ingress", "Egress"]
				ingress: [{
					ports: [{protocol: "TCP", port: 15008}]
				}, if Monitoring.enabled {
					from: [{
						namespaceSelector: matchLabels: "kubernetes.io/metadata.name": Monitoring.namespace
						podSelector: matchLabels: "app.kubernetes.io/name":            "prometheus"
					}]
					ports: [{protocol: "TCP", port: P.port}]
				}]
				egress: [{
					to: [{
						namespaceSelector: matchLabels: "kubernetes.io/metadata.name": "kube-system"
						podSelector: matchLabels: "k8s-app":                           "kube-dns"
					}]
					ports: [for T in ["UDP", "TCP"] {protocol: T, port: 53}]
				}, {
					to: [{
						namespaceSelector: matchLabels: "kubernetes.io/metadata.name": TelemetryReader.namespace
						podSelector: matchLabels: TelemetryReader.labels
					}]
					ports: [for D in ["query", "review"] {protocol: "TCP", port: TelemetryReader.ports[D]}]
				}]
			}
		}

		if Monitoring.enabled {
			PodMonitor: (P.name): {
				metadata: namespace: NS
				spec: {
					selector: matchLabels: P.labels
					podMetricsEndpoints: [{targetPort: P.port, interval: "30s"}]
				}
			}
			PrometheusRule: (P.name): {
				metadata: namespace: NS
				spec: groups: [{
					name: P.name
					rules: [{
						alert: "DashboardsDown"
						expr:  "absent(up{job=\"\(NS)/\(P.name)\"} == 1)"
						for:   "10m"
						labels: severity: "warning"
						annotations: {
							summary:     "The dashboards of the projects do not answer."
							description: "Perses has not answered for 10 minutes. A project still reads its logs and metrics with kubectl."
						}
					}]
				}]
			}
		}
	}
}).tasks
}}
