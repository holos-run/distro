@extern(embed)
package holos

// _Agents is what the capability agents is, on every cluster that offers it:
// the words that people and Claude read, the kinds, and the list of the Holos
// console. A cluster adds who may use it (providers.holosAPI.capabilities,
// clusters.cue). The kinds are kagent's (components/kagent-crds), and what a
// project gets when an owner turns it on is Kagent.projects
// (components/kagent-projects.cue).
_Agents: {
	displayName: "Agents"
	description: "Run agents of your own on kagent: each has a model, instructions and tools, and the people of the project talk to it on kagent's page."
	category:    "agents"

	instructions: _ @embed(file=agents/SKILL.md, type=text)

	let Group = "api.kagent.dev"
	resources: [{group: Group, resource: "agents"}, {group: Group, resource: "agenttemplates"}, {group: Group, resource: "harnesses"}, {group: Group, resource: "remotemcpservers"}]

	lists: [{
		group:    Group
		resource: "agents"
		columns: [
			{label: "Agent", path: "metadata.name"},
			{label: "Harness", path: "spec.harnessRef.name"},
			{label: "Made", path: "metadata.creationTimestamp", format: "Time"},
		]
	}]
}
