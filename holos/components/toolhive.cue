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
		objects: [{
			resource: "rolebindings"
			object: {
				metadata: {
					name: O.release
					labels: "holos.run/project": "$(project)"
				}
				roleRef: name: P.role
				subjects: [{name: O.release, namespace: O.namespace}]
			}
		}]
		// The kinds that the operator has a finalizer on, each at a version that the
		// cluster serves. The program does nothing for a project while it cannot list one.
		last: [for KIND in ["MCPServer", "MCPAuthzConfig", "MCPOIDCConfig", "MCPExternalAuthConfig", "MCPTelemetryConfig", "MCPToolConfig", "MCPWebhookConfig", "MCPGroup", "EmbeddingServer"] {
			apiVersion: "toolhive.stacklok.dev/\([if KIND == "MCPWebhookConfig" {"v1alpha1"}, "v1beta1"][0])"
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
