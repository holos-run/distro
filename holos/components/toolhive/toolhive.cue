package holos

import "encoding/yaml"

// toolhive is the platform's one ToolHive MCP server (ToolHive,
// components/toolhive.cue) at https://toolhive.<ingressDomain>/mcp, behind
// a Keycloak ID token and Cedar. The toolhive-operator component, before
// it, holds its namespace.
//
// For the MCPServer the operator runs a proxy runner, the Deployment and
// Service mcp-<name>-proxy, which checks every request's bearer token
// against the realm and every MCP call against the Cedar policies, and the
// proxy runner creates the MCP server itself, the StatefulSet <name> and
// the Service mcp-<name>, which it forwards permitted requests to. Neither
// creates a route or a NetworkPolicy (stacklok/toolhive issue 1129), so both
// are here: the route to the proxy, and the policies that make the proxy
// the only way to the MCP server (Isolation, below).
//
// Every kind's CRD comes from an earlier component: the toolhive.stacklok.dev
// kinds from toolhive-crds, HTTPRoute from gateway-api.
let T = ToolHive
let S = T.server
let NS = S.namespace

// The pods' labels, which the NetworkPolicies select on: the proxy runner's
// (labelsForMCPServer, cmd/thv-operator/controllers/mcpserver_controller.go)
// and the MCP server's, which the proxy runner sets on its StatefulSet
// (pkg/container/kubernetes/client.go, DeployWorkload).
let Pods = {
	proxy: {
		"app.kubernetes.io/name":     "mcpserver"
		"app.kubernetes.io/instance": S.name
	}
	server: {
		app:      S.name
		toolhive: "true"
	}
}

// OIDC and Authz are the MCPOIDCConfig and MCPAuthzConfig the MCPServer
// names.
let OIDC = "keycloak"
let Authz = S.name

// Restricted is the MCP server container's security context. The proxy
// runner already applies one that satisfies the namespace's restricted Pod
// Security; this pins it explicitly, so a change upstream cannot loosen it.
let Restricted = {
	allowPrivilegeEscalation: false
	runAsNonRoot:             true
	capabilities: drop: ["ALL"]
	seccompProfile: type: "RuntimeDefault"
}

// UI is the page at the host's root, https://toolhive.<ingressDomain>/,
// for a person in a browser: ToolHive has no web UI of its own (Stacklok
// archived its Cloud UI on 2026-08-28), so the page is the start page's
// image (StartPage, components/start) with a data file of its own, the MCP
// server, its URL and the commands that connect a client, behind
// oauth2-proxy and the realm's sign-in. The two run in one pod, oauth2-proxy
// on port, and the page on pagePort, which only oauth2-proxy reaches, over
// the pod's loopback; the route sends every path but the proxy runner's to
// oauth2-proxy. client is the realm's public client, with PKCE and
// oauth2-proxy's callback as its one redirect URI, and cookie the
// generated Secret of oauth2-proxy's cookie secret.
let UI = {
	name:     "toolhive-ui"
	port:     4180
	pagePort: 8080
	client:   name
	callback: "\(S.url)/oauth2/callback"
	cookie:   "\(name)-cookie"
	pods: {
		"app.kubernetes.io/name":     name
		"app.kubernetes.io/instance": name
	}
	configDir:  "/etc/start"
	configFile: "start.yaml"
	caMount:    "/etc/private-ca"
}

// MCPPaths are the proxy runner's paths on the host, which the route sends
// to it as before: the MCP endpoint, and the protected resource metadata an
// MCP client reads to find the realm. Every other path is the page's.
let MCPPaths = ["/mcp", "/.well-known/"]

// Page is the page's data file, in the start image's schema
// (holos-run/container-builder, start/README.md).
let Page = {
	cluster: "ToolHive on \(Cluster.name)"
	domain:  S.host
	groups: ["MCP servers"]
	links: [{
		title:       S.name
		url:         "\(S.url)/mcp"
		description: "The MCP reference server, over streamable HTTP. It takes a kubectl ID token of the realm; members of \(Keycloak.groups.owners.path) may call every tool but get-env, and everyone else sees no tools."
		group:       "MCP servers"
	}]
	commands: [{
		title:       "Get a token"
		description: "A kubectl ID token of the realm, which lasts five minutes: the device flow prints a URL to sign in at"
		command:     """
			TOKEN=$(kubectl oidc-login get-token \\
			  --oidc-issuer-url=\(Keycloak.issuer) \\
			  --oidc-client-id=\(Keycloak.clients.kubectl) --grant-type=device-code \\
			  | jq -r .status.token)

			"""
	}, {
		title:       "Add \(S.name) to Claude Code"
		description: "With the token above as its bearer token"
		command:     """
			claude mcp add --transport http \(S.name) \(S.url)/mcp \\
			  --header "Authorization: Bearer $TOKEN"

			"""
	}, {
		title:       "List its tools with curl"
		description: "Opens an MCP session, then lists the tools the token may call"
		command:     """
			U=\(S.url)/mcp
			SID=$(curl -s -D - -o /dev/null "$U" -H "Authorization: Bearer $TOKEN" \\
			  -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \\
			  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"curl","version":"0"}}}' \\
			  | tr -d '\\r' | sed -n 's/^[Mm]cp-[Ss]ession-[Ii]d: //p')
			curl -s "$U" -H "Authorization: Bearer $TOKEN" -H "Mcp-Session-Id: $SID" \\
			  -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \\
			  -d '{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}' \\
			  | sed -n 's/^data: //p' | jq -r '.result.tools[].name'

			"""
	}]
}

// ProxyArgs are oauth2-proxy's, every one stated, as a Planboard binding's
// board states them (components/product-planboard): a public client with
// PKCE, so no client secret, past oauth2-proxy's check with
// /dev/null (its issue 1714); any user of the realm may sign in, since the
// page shows nothing the token does not decide; and nothing of the person
// goes upstream, which needs none.
let ProxyArgs = [
	"--http-address=0.0.0.0:\(UI.port)",
	"--provider=oidc",
	"--oidc-issuer-url=\(Keycloak.issuer)",
	"--client-id=\(UI.client)",
	"--client-secret-file=/dev/null",
	"--code-challenge-method=S256",
	"--scope=openid profile email",
	"--redirect-url=\(UI.callback)",
	"--upstream=http://127.0.0.1:\(UI.pagePort)",
	"--pass-authorization-header=false",
	"--set-authorization-header=false",
	"--pass-access-token=false",
	"--pass-user-headers=false",
	"--pass-basic-auth=false",
	"--pass-host-header=false",
	"--cookie-refresh=1m",
	"--cookie-secure=true",
	"--cookie-samesite=lax",
	"--email-domain=*",
	"--skip-provider-button=true",
]

holos: spec: artifacts: [(#ResourcesArtifact & {resources: _Resources}).artifact]

_Resources: #Resources & {
	// The realm, by its ID tokens (ADR 0002): the proxy runner fetches the
	// realm's discovery document and keys through the ingress Gateway, at
	// a private address, trusting the private root alone. The audience is
	// set on the MCPServer.
	MCPOIDCConfig: (OIDC): {
		metadata: namespace: NS
		spec: {
			type: "inline"
			inline: {
				issuer: Keycloak.issuer
				caBundleRef: configMapRef: {
					name: PrivateCA.bundle
					key:  PrivateCA.bundleKey
				}
				// Keycloak's name resolves to the ingress Gateway's
				// LoadBalancer address, which is private, and the proxy
				// runner refuses a private discovery or JWKS address
				// without this.
				jwksAllowPrivateIP: true
			}
		}
	}

	// Cedar. Once any authorization is configured the proxy denies what no
	// policy permits, and it filters tools/list, prompts/list and
	// resources/list to what the caller may call, get or read. The principal
	// is Client::"<sub>", a member of THVGroup::"<group>" for each entry of
	// the token's groups claim, which the realm writes as full paths
	// (Keycloak.groupsClaim).
	//
	// /platform/owners may call every tool, get every prompt and read every
	// resource, but nobody may call get-env, which returns the MCP server's
	// whole environment. Everyone else may open a session but is denied
	// every tool, prompt and resource, and sees empty lists.
	MCPAuthzConfig: (Authz): {
		metadata: namespace: NS
		spec: {
			type: "cedarv1"
			config: {
				group_claim_name: Keycloak.groupsClaim
				entities_json:    "[]"
				policies: [
					"permit(principal in THVGroup::\"\(Keycloak.groups.owners.path)\", action in [Action::\"call_tool\", Action::\"get_prompt\", Action::\"read_resource\"], resource);",
					"forbid(principal, action == Action::\"call_tool\", resource == Tool::\"get-env\");",
				]
			}
		}
	}

	MCPServer: (S.name): {
		metadata: namespace: NS
		spec: {
			image: S.image
			// Over HTTP: the proxy reaches the MCP server at mcp-<name>,
			// port mcpPort, never by attaching to its stdio, so the proxy's
			// Role has no pods/attach.
			transport: "streamable-http"
			args: ["streamableHttp"]
			env: [{name: "PORT", value: "\(S.port)"}]
			mcpPort:   S.port
			proxyPort: S.proxy.port

			// ID tokens of the kubectl client, the audience every platform
			// service behind a person's token checks (the Substrate shim,
			// holos-authenticator, interview Q61). resourceUrl is what the
			// proxy's protected resource metadata names, the public URL.
			oidcConfigRef: {
				name:        OIDC
				audience:    Keycloak.clients.kubectl
				resourceUrl: "\(S.url)/mcp"
				scopes: ["openid", "profile", "email", Keycloak.groupsClaim]
			}
			authzConfigRef: name: Authz

			// Every MCP request's outcome, allowed or denied, with the
			// caller's identity, in the proxy runner's log.
			audit: enabled: true

			resources: {
				requests: {cpu: "10m", memory: "64Mi"}
				limits: memory: "256Mi"
			}
			// The MCP server's container, mcp, pinned to restricted Pod
			// Security (Restricted, above).
			podTemplateSpec: spec: {
				securityContext: {
					runAsNonRoot: true
					seccompProfile: type: "RuntimeDefault"
				}
				containers: [{
					name:            "mcp"
					securityContext: Restricted
				}]
			}
		}
	}

	// The route: the MCP paths to the proxy runner, never to the MCP
	// server, which would bypass the token and the policies, and every
	// other path to the page's oauth2-proxy (UI). The https listener takes
	// routes from every namespace.
	HTTPRoute: (S.name): {
		metadata: namespace: NS
		spec: {
			parentRefs: [IngressGateway.parentRef]
			hostnames: [S.host]
			rules: [{
				matches: [for P in MCPPaths {path: {type: "PathPrefix", value: P}}]
				backendRefs: [{name: S.proxy.service, port: S.proxy.port}]
			}, {
				backendRefs: [{name: UI.name, port: UI.port}]
			}]
		}
	}

	// Isolation. The MCP server checks no token, so its pod admits only the
	// proxy runner, at its port, and may send nothing anywhere: it needs no
	// network beyond answering. The proxy runner admits only the ingress
	// Gateway's pods. The namespace is outside the mesh, so nothing else
	// is in the path. The kubelet's probes come from the node, which Cilium
	// always admits.
	NetworkPolicy: "\(S.name)-server": {
		metadata: namespace: NS
		spec: {
			podSelector: matchLabels: Pods.server
			policyTypes: ["Ingress", "Egress"]
			ingress: [{
				from: [{podSelector: matchLabels: Pods.proxy}]
				ports: [{protocol: "TCP", port: S.port}]
			}]
			egress: []
		}
	}
	// The proxy runner may send to four places alone: the cluster's DNS;
	// the MCP server; Keycloak, through the ingress Gateway, whose address
	// keycloak.<ingressDomain> resolves to and which Cilium translates to
	// the gateway's pods before it applies the policy; and the API server,
	// where it creates and watches the MCP server's StatefulSet and
	// Services. The API server is a host-network static pod on the control
	// plane, so it is matched by its address, a node's, which Cilium admits
	// to an ipBlock under policyCIDRMatchMode nodes (components/cilium).
	NetworkPolicy: "\(S.name)-proxy": {
		metadata: namespace: NS
		spec: {
			podSelector: matchLabels: Pods.proxy
			policyTypes: ["Ingress", "Egress"]
			ingress: [{
				from: [{
					namespaceSelector: matchLabels: "kubernetes.io/metadata.name":      IngressGateway.namespace
					podSelector: matchLabels: "gateway.networking.k8s.io/gateway-name": IngressGateway.name
				}]
				ports: [{protocol: "TCP", port: S.proxy.port}]
			}]
			egress: [
				{
					to: [{
						namespaceSelector: matchLabels: "kubernetes.io/metadata.name": "kube-system"
						podSelector: matchLabels: "k8s-app":                           "kube-dns"
					}]
					ports: [{protocol: "UDP", port: 53}, {protocol: "TCP", port: 53}]
				},
				{
					to: [{podSelector: matchLabels: Pods.server}]
					ports: [{protocol: "TCP", port: S.port}]
				},
				{
					to: [{
						namespaceSelector: matchLabels: "kubernetes.io/metadata.name":      IngressGateway.namespace
						podSelector: matchLabels: "gateway.networking.k8s.io/gateway-name": IngressGateway.name
					}]
					ports: [{protocol: "TCP", port: 443}]
				},
				{
					to: [{ipBlock: cidr: "\(Cluster.apiServer.address)/32"}]
					ports: [{protocol: "TCP", port: Cluster.apiServer.port}]
				},
			]
		}
	}

	// The page (UI): its client, the ReferenceGrant the client needs, the
	// cookie secret, the pod, its Service, and the NetworkPolicy that
	// admits the ingress Gateway alone.
	Client: (UI.client): {
		metadata: namespace: NS
		spec: {
			clientId:    UI.client
			type:        "public"
			description: "The ToolHive page"
			instanceRef: PlatformController.instance
			redirectUris: [UI.callback]
		}
	}
	ReferenceGrant: "\(UI.name)-clients": {
		apiVersion: "security.holos.run/v1alpha1"
		metadata: namespace: PlatformController.instance.namespace
		spec: {
			from: [{group: "keycloak.holos.run", kind: "Client", namespace: NS}]
			to: [{group: "keycloak.holos.run", kind: "Instance", name: PlatformController.instance.name}]
		}
	}
	(#GeneratedSecret & {
		name:      UI.cookie
		namespace: NS
		generator: spec: secretKeys: ["cookie-secret"]
	}).resources

	ConfigMap: (UI.name): {
		metadata: namespace:   NS
		data: (UI.configFile): yaml.Marshal(Page)
	}
	ServiceAccount: (UI.name): {
		metadata: namespace: NS
		automountServiceAccountToken: false
	}
	Deployment: (UI.name): {
		metadata: namespace: NS
		spec: {
			replicas: 1
			selector: matchLabels: UI.pods
			template: {
				metadata: labels: UI.pods
				spec: {
					serviceAccountName:           UI.name
					automountServiceAccountToken: false
					securityContext: {
						runAsNonRoot: true
						runAsUser:    65532
						runAsGroup:   65532
						seccompProfile: type: "RuntimeDefault"
					}
					containers: [{
						name:  "oauth2-proxy"
						image: OAuth2Proxy.image
						args:  ProxyArgs
						env: [{
							name: "OAUTH2_PROXY_COOKIE_SECRET"
							valueFrom: secretKeyRef: {name: UI.cookie, key: "cookie-secret"}
						}, {name: "SSL_CERT_FILE", value: "\(UI.caMount)/\(PrivateCA.bundleKey)"}]
						ports: [{name: "http", containerPort: UI.port, protocol: "TCP"}]
						livenessProbe: httpGet: {path: "/ping", port: "http"}
						readinessProbe: httpGet: {path: "/ready", port: "http"}
						volumeMounts: [{name: "private-ca", mountPath: UI.caMount, readOnly: true}]
						resources: {
							requests: {cpu: "10m", memory: "32Mi"}
							limits: memory: "128Mi"
						}
						securityContext: Restricted & {readOnlyRootFilesystem: true}
					}, {
						name:  "page"
						image: "ghcr.io/holos-run/start:\(Cluster.pins.start.version)@\(Cluster.pins.start.digest)"
						args: ["-listen", ":\(UI.pagePort)", "-config", "\(UI.configDir)/\(UI.configFile)"]
						ports: [{name: "page", containerPort: UI.pagePort, protocol: "TCP"}]
						livenessProbe: httpGet: {path: "/healthz", port: "page"}
						readinessProbe: httpGet: {path: "/healthz", port: "page"}
						volumeMounts: [{name: "config", mountPath: UI.configDir, readOnly: true}]
						resources: {
							requests: {cpu: "10m", memory: "16Mi"}
							limits: memory: "64Mi"
						}
						securityContext: Restricted & {readOnlyRootFilesystem: true}
					}]
					volumes: [
						{name: "private-ca", configMap: name: PrivateCA.bundle},
						{name: "config", configMap: name: UI.name},
					]
				}
			}
		}
	}
	Service: (UI.name): {
		metadata: namespace: NS
		spec: {
			selector: UI.pods
			ports: [{name: "http", port: UI.port, targetPort: "http", protocol: "TCP"}]
		}
	}
	// The page's pod admits the ingress Gateway alone, on oauth2-proxy's
	// port; the page's own port is reached over the pod's loopback, which no
	// NetworkPolicy sees, and by the kubelet's probes. It may send to the
	// cluster's DNS and to Keycloak through the ingress Gateway alone.
	NetworkPolicy: (UI.name): {
		metadata: namespace: NS
		spec: {
			podSelector: matchLabels: UI.pods
			policyTypes: ["Ingress", "Egress"]
			ingress: [{
				from: [{
					namespaceSelector: matchLabels: "kubernetes.io/metadata.name":      IngressGateway.namespace
					podSelector: matchLabels: "gateway.networking.k8s.io/gateway-name": IngressGateway.name
				}]
				ports: [{protocol: "TCP", port: UI.port}]
			}]
			egress: [{
				to: [{
					namespaceSelector: matchLabels: "kubernetes.io/metadata.name": "kube-system"
					podSelector: matchLabels: "k8s-app":                           "kube-dns"
				}]
				ports: [{protocol: "UDP", port: 53}, {protocol: "TCP", port: 53}]
			}, {
				to: [{
					namespaceSelector: matchLabels: "kubernetes.io/metadata.name":      IngressGateway.namespace
					podSelector: matchLabels: "gateway.networking.k8s.io/gateway-name": IngressGateway.name
				}]
				ports: [{protocol: "TCP", port: 443}]
			}]
		}
	}
}
