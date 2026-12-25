@extern(embed)
package holos

// ToolServerProxyAccount is the end of the name of the ServiceAccount that ToolHive's
// operator makes for the proxy of each tool server.
ToolServerProxyAccount: "-proxy-runner"

// _ToolServers is what the capability tool-servers is, on every cluster that offers
// it: ToolHive's own MCPServer, which runs a tool server for agents and people behind a
// proxy that checks who calls which tool. A cluster adds who may use it
// (providers.holosAPI.capabilities, clusters.cue). What a project gets when an owner
// turns it on is ToolHive.projects (components/toolhive.cue). What a project may
// write in the kinds is not settled yet, so nobody but the platform team writes them.
_ToolServers: {
	displayName: "Tool servers"
	description: "Run a tool server (MCP) in your project with ToolHive, behind a proxy that checks who calls which tool. It is being tried: the platform team still writes the servers."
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
