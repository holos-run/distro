@extern(embed)
package holos

// ToolServerProxyAccount is the end of the name of the ServiceAccount that ToolHive's
// operator makes for the proxy of each tool server.
ToolServerProxyAccount: "-proxy-runner"

// ToolServerRoot is the ConfigMap in each project with tool servers that has the root
// certificate of the issuer of the agents' tokens.
ToolServerRoot: "tool-servers-agents-ca"

// _ToolServers is what the capability tool-servers is, on every cluster that offers
// it: ToolHive's own MCPServer, which runs a tool server for agents and people behind a
// proxy that checks who calls which tool. A cluster adds who may use it
// (providers.holosAPI.capabilities, clusters.cue). What a project gets when an owner
// turns it on is ToolHive.projects (components/toolhive.cue). The
// rules of what a project may write in the kinds are in
// components/toolhive-operator/projects.cue: change the instructions with them.
_ToolServers: {
	displayName: "Tool servers"
	description: "Run a tool server (MCP) in your project with ToolHive, for its agents or its people, behind a proxy that checks who calls which tool."
	category:    "agents"

	instructions: _ @embed(file=tool-servers/SKILL.md, type=text)

	let GROUP = "toolhive.stacklok.dev"
	resources: [
		{group: GROUP, resource: "mcpservers"},
		{group: GROUP, resource: "mcpauthzconfigs"},
	]
	lists: [{
		group:    GROUP
		resource: "mcpservers"
		columns: [
			{label: "Name", path: "metadata.name"},
			{label: "State", path: "status.phase"},
			{label: "Created", path: "metadata.creationTimestamp", format: "Time"},
		]
	}]
}
