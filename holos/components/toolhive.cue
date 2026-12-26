package holos

import "strings"

// ToolHive is Stacklok's MCP server operator (interview Q3, last and best
// effort): its pins and the names the toolhive-crds, toolhive-operator and
// toolhive components share. The operator runs in its own namespace and
// manages MCP servers in server.namespace, and in the projects that use tool
// servers (projects, below), and nowhere else. Each MCPServer there is a
// proxy runner, which authenticates and authorizes every request, in front
// of the MCP server's own pod, which only the proxy reaches.
//
// To bump a cluster, set its pins.toolhive: version to the new release's, the
// operator, proxy runner and vMCP index digests from ghcr.io/stacklok/toolhive
// and the registry API's from its own repository; then re-read the
// operator chart's values.yaml against the toolhive-operator component's
// and the CRDs against the toolhive component's, and re-render: holos pulls
// the charts by version into the components' vendor/ caches, which are
// committed.
ToolHive: {
	// version is the release's, which is also its charts' version and,
	// with a v, its images' tag.
	version:  Cluster.pins.toolhive.version
	registry: "ghcr.io/stacklok/toolhive"

	// charts are the release's two OCI charts. The digests are for the
	// reader: holos pulls by version.
	charts: {
		crds: {
			name:   "oci://\(registry)/toolhive-operator-crds"
			digest: Cluster.pins.toolhive.charts.crds
		}
		operator: {
			name:   "oci://\(registry)/toolhive-operator"
			digest: Cluster.pins.toolhive.charts.operator
		}
	}

	// images are the operator's, the proxy runner's it starts for each
	// MCPServer, and the Virtual MCP server's and the registry API's, which
	// nothing here runs but which the chart hands the operator, by index
	// digest. The registry API has its own version, the chart's default.
	images: {
		operator:    "\(registry)/operator:v\(version)@\(Cluster.pins.toolhive.digests.operator)"
		proxyrunner: "\(registry)/proxyrunner:v\(version)@\(Cluster.pins.toolhive.digests.proxyrunner)"
		vmcp:        "\(registry)/vmcp:v\(version)@\(Cluster.pins.toolhive.digests.vmcp)"
		registryAPI: "ghcr.io/stacklok/thv-registry-api:\(Cluster.pins.toolhive.registryAPI.version)@\(Cluster.pins.toolhive.registryAPI.digest)"
	}

	// operator is the operator's namespace and Helm release.
	operator: {
		namespace: "toolhive-system"
		release:   "toolhive-operator"
	}

	// projects lets the operator work in each project whose owners turned the
	// capability tool-servers on (the Tools_And_Outside_Services planning
	// project), on a cluster that offers it. It creates, reads and changes
	// Secrets, roles and workloads wherever it is bound, so it has no right on
	// the whole cluster, and the kit of the capability binds it in one project at a
	// time (Capabilities.projects):
	//
	//   - The RoleBinding of role, the chart's own ClusterRole, to the operator.
	//     When the project is deleted it stays until the last object of the kinds
	//     that the operator has a finalizer on is gone.
	//   - The project's name in listConfigMap, which the operator reads at its
	//     start as WATCH_NAMESPACE. capabilities-projects writes it and starts the
	//     operator again when it changes. What runs is not touched by that.
	//
	// While a namespace of the list has no RoleBinding, the operator works for
	// nobody, and its health checks still pass. So the program keeps such a project
	// off the list. An empty list would mean the whole cluster, so the
	// platform's own namespace is always on it.
	projects: {
		capability: "tool-servers"
		enabled:    Takes["toolhive-operator"] && Cluster.providers.holosAPI.capabilities[capability] != _|_
		role:       "\(operator.release)-manager-role"

		// listConfigMap is not in Git. While it is not there, as on a new cluster,
		// the operator takes defaultConfigMap, which is.
		listConfigMap:    "toolhive-namespaces"
		defaultConfigMap: "\(listConfigMap)-default"
		listKey:          "WATCH_NAMESPACE"

		// proxyAccount is the end of the name of the ServiceAccount that the
		// operator makes for each proxy. No pod of a project's own may run as one
		// (#ManifestImpersonation, manifests.cue, and proxyGuard, the admission
		// rule of the component toolhive-operator).
		proxyAccount: ToolServerProxyAccount
		proxyGuard:   "toolhive-proxy-accounts"

		// group is that of ToolHive's kinds, and version the one that a project writes.
		group:   "toolhive.stacklok.dev"
		version: "v1beta1"

		// port is the one that each proxy listens on.
		port: 8080

		// agents and people are the two ways to sign in. The kit puts an MCPOIDCConfig of
		// each name in the project, and an MCPServer names one (oidcConfigRef.name).
		//
		//   - agents takes the token that Agent Substrate gives an agent. root is
		//     the ConfigMap with the root certificate of its issuer, from the
		//     ClusterTrustBundle bundle.
		//   - people takes a token of the realm. Each project has a public client of
		//     its own there, client, whose name is the audience too, so a token for one
		//     project's servers is good for no other's. url is where a server is for
		//     them, on the host of the platform's own, behind the ingress Gateway.
		agents: {
			config: "agents"
			root: {
				name:   ToolServerRoot
				key:    "ca.crt"
				bundle: strings.Replace(Substrate.signers.serviceDNS, "/", ":", 1) + ":primary-bundle"
			}
		}
		people: {
			config: "people"
			client: "tool-servers-$(project)"
			path:   "/projects/$(project)/$(name)/mcp"
			url:    "\(server.url)\(path)"
		}

		// serverLabel is on the pod of each tool server in a project, and not on its proxy.
		// The admission policy podLabels puts it there, with the server's name as
		// app.kubernetes.io/name, by which an owner approves a host for the pod.
		// ToolHive gives that pod no such name, and a project may not write the pod.
		serverLabel: "holos.run/tool-server"
		podLabels:   "toolhive-server-pods"

		if enabled {
			_needs: "the program that sets up a project"
			if !Capabilities.projects.enabled {
				_needs: "cluster \(Cluster.name) offers the capability \(capability) (providers.holosAPI.capabilities, clusters.cue), which needs pins.capabilities.projects (pins/\(Cluster.name).cue)"
			}
		}
	}

	// server is the platform's own MCP server and where it runs. name is the MCPServer's, which
	// the operator names the proxy runner's Deployment and Service after,
	// mcp-<name>-proxy, and the proxy runner names the MCP server's
	// StatefulSet and its Service after, <name> and mcp-<name>.
	server: {
		namespace: "toolhive"
		name:      "everything"
		// The MCP reference server's "everything", as Stacklok's dockyard
		// packages it for the ToolHive catalog (stacklok/toolhive-catalog,
		// registries/toolhive/servers/everything), by index digest. It
		// needs no network: npx runs the package from the image's own
		// node_modules. Its streamableHttp argument serves MCP over HTTP at
		// /mcp on port, below, so the proxy reaches it over the network, which
		// the NetworkPolicy can hold, rather than by attaching to its stdio
		// through the API server.
		image: "ghcr.io/stacklok/dockyard/npx/server-everything:\(Cluster.pins.toolhive.everything.version)@\(Cluster.pins.toolhive.everything.digest)"
		port:  3001
		// proxy is the proxy runner's port and Service, which the ingress
		// Gateway routes to.
		proxy: {
			port:    8080
			service: "mcp-\(name)-proxy"
		}
		// host and url are the server's public name, under the ingress
		// Gateway's wildcard certificate; MCP clients use url/mcp.
		host: IngressGateway.hosts.toolhive
		url:  "https://\(host)"
	}
}

if ToolHive.projects.enabled {
	Capabilities: projects: kits: (ToolHive.projects.capability): {
		let O = ToolHive.operator
		let P = ToolHive.projects
		let Project = "$(project)"
		let Labels = {"holos.run/project": Project}
		let SignIn = {
			name: string
			spec: {...}
			let NAME = name
			let SPEC = spec
			out: {
				resource: "mcpoidcconfigs"
				object: {
					apiVersion: "\(P.group)/\(P.version)"
					kind:       "MCPOIDCConfig"
					metadata: {"name": NAME, namespace: Project, labels: Labels}
					"spec": {
						type: "inline"
						// Both issuers have an address in the cluster or in the garage.
						inline: SPEC & {jwksAllowPrivateIP: true}
					}
				}
			}
		}
		objects: [{
			resource: "rolebindings"
			object: {
				metadata: {
					name:   O.release
					labels: Labels
				}
				roleRef: name: P.role
				subjects: [{name: O.release, namespace: O.namespace}]
			}
		}, {
			// Before the first server: who may call a proxy, and who may call what is
			// behind it. A proxy is called by the project, by the agents, whose calls
			// Substrate's gateway carries, and by the ingress Gateway for people. It checks
			// each one's token.
			resource: "authorizationpolicies"
			object: {
				apiVersion: "security.istio.io/v1"
				kind:       "AuthorizationPolicy"
				metadata: {name: "platform-callers-tool-servers", namespace: Project, labels: Labels}
				spec: (ProjectCallers.#Server & {
					namespace: Project
					selector: "app.kubernetes.io/name": "mcpserver"
					port: P.port
					rules: [{
						from: [{source: principals: [IngressGateway.principal]}]
						to: [{operation: ports: ["\(P.port)"]}]
					}]
				}).out
			}
		}, {
			// The tool server itself checks no token, so it takes calls from a proxy alone.
			// This is a DENY, since the project's own pods are let in everywhere by
			// another policy, and ALLOW policies add up. Only ToolHive runs a pod
			// as the account of a proxy (proxyGuard).
			resource: "authorizationpolicies"
			object: {
				apiVersion: "security.istio.io/v1"
				kind:       "AuthorizationPolicy"
				metadata: {name: "platform-tool-servers-closed", namespace: Project, labels: Labels}
				spec: {
					selector: matchLabels: (P.serverLabel): "true"
					action: "DENY"
					rules: [
						{from: [{source: notPrincipals: ["*\(P.proxyAccount)"]}]},
						{from: [{source: notNamespaces: [Project]}]},
					]
				}
			}
		}, {
			resource: "configmaps"
			object: {
				apiVersion: "v1"
				kind:       "ConfigMap"
				metadata: {name: P.agents.root.name, namespace: Project, labels: Labels}
			}
			trustBundle: {name: P.agents.root.bundle, key: P.agents.root.key}
		}, (SignIn & {name: P.agents.config, spec: {
			issuer: Substrate.issuer
			caBundleRef: configMapRef: {name: P.agents.root.name, key: P.agents.root.key}
		}}).out, (SignIn & {name: P.people.config, spec: {
			issuer: Keycloak.issuer
			caBundleRef: configMapRef: {name: PrivateCA.bundle, key: PrivateCA.bundleKey}
		}}).out, {
			resource: "clients"
			object: {
				apiVersion: "keycloak.holos.run/v1alpha1"
				kind:       "Client"
				metadata: {name: P.people.client, namespace: O.namespace, labels: Labels}
				spec: {
					clientId:            P.people.client
					type:                "public"
					description:         "The tool servers of the project \(Project)"
					instanceRef:         PlatformController.instance
					ownAudience:         true
					fullScopeAllowed:    false
					accessTokenLifespan: "1h"
					// An MCP client on the person's own computer.
					redirectUris: ["http://127.0.0.1/*", "http://localhost/*"]
				}
			}
		}, {
			// The routes are in the platform's namespace, since the shared listener takes
			// none from a project.
			resource: "referencegrants"
			object: {
				apiVersion: "gateway.networking.k8s.io/v1"
				kind:       "ReferenceGrant"
				metadata: {name: "tool-servers", namespace: Project, labels: Labels}
				spec: {
					from: [{group: "gateway.networking.k8s.io", kind: "HTTPRoute", namespace: ToolHive.server.namespace}]
					to: [{group: "", kind: "Service"}]
				}
			}
		}, {
			// The route of each server for people: its proxy, and the document that tells an
			// MCP client where to sign in (RFC 9728).
			resource: "httproutes"
			each: {
				apiVersion: "\(P.group)/\(P.version)"
				kind:       "MCPServer"
				resource:   "mcpservers"
				field: ["spec", "oidcConfigRef", "name"]
				value: P.people.config
			}
			object: {
				apiVersion: "gateway.networking.k8s.io/v1"
				kind:       "HTTPRoute"
				metadata: {name: "\(Project).$(name)", namespace: ToolHive.server.namespace, labels: Labels}
				spec: {
					parentRefs: [IngressGateway.parentRef]
					hostnames: [ToolHive.server.host]
					let Proxy = [{kind: "Service", name: "mcp-$(name)-proxy", namespace: Project, port: P.port}]
					rules: [{
						matches: [{path: {type: "PathPrefix", value: P.people.path}}]
						filters: [{
							type: "URLRewrite"
							urlRewrite: path: {type: "ReplacePrefixMatch", replacePrefixMatch: "/mcp"}
						}]
						backendRefs: Proxy
					}, {
						matches: [{path: {type: "Exact", value: "/.well-known/oauth-protected-resource\(P.people.path)"}}]
						backendRefs: Proxy
					}]
				}
			}
		}]
		// The kinds that the operator has a finalizer on, each at a version that the
		// cluster serves. The program does nothing for a project while it cannot list one.
		last: [for KIND in ["MCPServer", "MCPAuthzConfig", "MCPOIDCConfig", "MCPExternalAuthConfig", "MCPTelemetryConfig", "MCPToolConfig", "MCPWebhookConfig", "MCPGroup", "EmbeddingServer"] {
			apiVersion: "\(P.group)/\([if KIND == "MCPWebhookConfig" {"v1alpha1"}, "v1beta1"][0])"
			kind:       KIND
			resource:   "\(strings.ToLower(KIND))s"
		}]
		list: {
			namespace: O.namespace
			name:      P.listConfigMap
			key:       P.listKey
			names: always: [ToolHive.server.namespace]
			restart: O.release
		}
	}
}

// Argo CD may write them in a project of the console too, from a repository of the
// project's (GitKinds), since the rules hold it as they hold a person. They are no
// contract kinds (Contracts): an editor writes a tool server as an owner does.
if ToolHive.projects.enabled {
	for KIND, R in {MCPServer: "mcpservers", MCPAuthzConfig: "mcpauthzconfigs"} {
		GitKinds: "\(ToolHive.projects.group)/\(R)": {group: ToolHive.projects.group, resource: R, kind: KIND}
	}
}
