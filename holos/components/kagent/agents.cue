package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// The admission rules of the capability agents (Kagent.projects): what a project may
// write in kagent's Agent, AgentTemplate, Harness and RemoteMCPServer (#KindRules,
// docs/upstream-kinds.md). What the capability is, for people and for Claude, is
// agents.cue of the module's root with its SKILL.md, which names the same fields and
// limits: change them together.
//
// They hold for kagent's page and API too, which write as its controller. A
// reference names an object of the agent's own project, since the fields for another
// namespace are not allowed. Two rules are not here, since admission cannot see what
// they need: how many agents a project has is in its quota (claimQuota,
// clusters.cue), and that no second tool server with the same address leads around
// requireApproval is kagent's to check (docs/forks.md).
if Kagent.projects.enabled {
	let P = Kagent.projects
	let Group = P.kinds.group
	let Limits = Cluster.agents.limits
	let Images = Cluster.capabilities.limits.workload.imagePrefixes

	// StartsWith is the CEL of whether a text is one of the starts and more path
	// after it. Each part of the path begins with a letter or a digit, so none is
	// a way up, and there is no query, user or escape in it.
	let StartsWith = {
		of: string
		starts: [...string]
		end: string
		let Starts = strings.Join([for S in starts {strings.Replace(S, ".", "\\.", -1)}], "|")
		out: [
			if len(starts) == 0 {"false"},
			"\(of).matches(\(json.Marshal("^(\(Starts))[A-Za-z0-9][-_.A-Za-z0-9]*(/[A-Za-z0-9][-_.A-Za-z0-9]*)*\(end)$")))",
		][0]
	}
	let Image = StartsWith & {starts: Images, end: "(:[A-Za-z0-9_][-_.A-Za-z0-9]*)?@sha256:[a-f0-9]{64}"}
	let ImageWords = [if len(Images) == 0 {"that the cluster allows, and it allows none"}, "that begins with \(strings.Join(Images, " or ")), with its digest"][0]

	// Template are the rules of an agent's template, whose fields are at path in the
	// object, and of as CEL gives as an optional.
	let Template = {
		path: string
		of:   string
		allowed: [for F in [
			"description",
			"modelConfig.name",
			"systemPrompt",
			"outputSchema",
			"outputSchemaStrict",
			"tools[].mcp.server.apiGroup",
			"tools[].mcp.server.kind",
			"tools[].mcp.server.name",
			"tools[].mcp.tools",
			"tools[].mcp.requireApproval",
			"tools[].subAgent.name",
			"tools[].subAgent.description",
			"tools[].subAgent.templateRef.name",
			"skills[].name",
			"skills[].source.oci",
			"skills[].source.git.url",
			"skills[].source.git.commit",
			"skills[].source.path",
			"plugins[].skills",
			"plugins[].source.oci",
			"plugins[].source.git.url",
			"plugins[].source.git.commit",
			"plugins[].source.path",
		] {"\(path).\(F)"}]

		// Instead are the fields that a project might write from kagent's own
		// documentation, with what to write in their place. The list of allowed
		// fields refuses them. A text from a ConfigMap has no limit here, and
		// changes when nobody may change the agent.
		let Instead = {
			systemPromptFrom: "write the instructions in \(path).systemPrompt, and not in a ConfigMap"
			promptTemplate:   "take out \(path).promptTemplate, and write the whole text in \(path).systemPrompt"
			outputSchemaFrom: "write the schema in \(path).outputSchema, and not in a ConfigMap"
		}
		let Git = StartsWith & {of: "s.?source.?git.?url.orValue('')", starts: Limits.gitSources, end: ""}
		let OCI = Image & {of: "s.?source.?oci.orValue('')"}
		let GitWords = [if len(Limits.gitSources) == 0 {""}, "a git url that begins with \(strings.Join(Limits.gitSources, " or ")), or "][0]
		checks: list.Concat([[
			{
				expression: "size(\(of).?systemPrompt.orValue('')) <= \(Limits.systemPrompt)"
				message:    "\(path).systemPrompt may have at most \(Limits.systemPrompt) characters: put what an agent needs only at times in a skill, or in an agent of its own"
			},
			{
				expression: "size(\(of).?description.orValue('')) <= \(Limits.description)"
				message:    "\(path).description may have at most \(Limits.description) characters"
			},
			{
				expression: "size(\(of).?tools.orValue([])) <= \(Limits.tools)"
				message:    "\(path).tools may have at most \(Limits.tools) entries"
			},
			{
				expression: "\(of).?tools.orValue([]).all(t, size(t.?subAgent.?description.orValue('')) <= \(Limits.description))"
				message:    "\(path).tools[].subAgent.description may have at most \(Limits.description) characters"
			},
		], [for F in ["skills", "plugins"] {
			expression: "\(of).?\(F).orValue([]).all(s, \(Git.out) || \(OCI.out))"
			message:    "\(path).\(F)[].source has to be one that the platform approved: \(GitWords)an oci image \(ImageWords)"
		}], [for F, M in Instead {
			expression: "!\(of).?\(F).hasValue()"
			message:    M
		}]])
	}

	_Resources: #Resources & (#CapabilityAdmission & {
		capability: P.capability
		resources: [for N in P.kinds.written {group: Group, resource: N}]
		contact: Cluster.providers.holosAPI.capabilities[P.capability].contact
		// It writes the harnesses of the platform's list in a project, and not what
		// the project tells it to (Kagent.harnessGuard).
		makers: [Capabilities.projects.user]
		rules: {
			let Inline = Template & {path: "spec.template.inline", of: "dyn(object).?spec.?template.?inline"}
			"agents.\(Group)": {
				version: P.kinds.version
				allowed: list.Concat([["spec.harnessRef.name", "spec.egressPolicyRefs[].name", "spec.template.ref.name"], Inline.allowed])
				checks: Inline.checks
			}
			let Shared = Template & {path: "spec", of: "dyn(object).?spec"}
			"agenttemplates.\(Group)": {
				version: P.kinds.version
				allowed: Shared.allowed
				checks:  Shared.checks
			}
			// A tool server that an agent calls: a Service of the project, or a host outside
			// the cluster, for which an owner's approval is needed too (OutsideHosts). An
			// address in another project is refused here, since the mesh refuses the
			// call with no words.
			let URL = "dyn(object).?spec.?url.orValue('')"
			let DNS = Cluster.network.dnsDomain
			let HOST = "\(URL).matches('^https://') ? \(URL).substring(8).split('/')[0].split(':')[0].lowerAscii() : ''"
			"remotemcpservers.\(Group)": {
				version: P.kinds.version
				allowed: [
					"spec.description",
					"spec.timeout",
					"spec.sseReadTimeout",
					"spec.actorJwt.audiences",
					"spec.actorJwt.expirationSeconds",
					"spec.headersFrom",
				]
				required: ["spec.url"]
				values: {
					"spec.protocol": ["STREAMABLE_HTTP", "SSE"]
					"spec.terminateOnClose": [true, false]
					"spec.allowedNamespaces.from": ["Same"]
					"spec.tls.disableVerify": [false]
				}
				checks: [
					{
						expression: "\(URL).matches('^http://[a-z0-9]([-a-z0-9]*[a-z0-9])?[.]' + request.namespace + '[.]svc([.]\(strings.Replace(DNS, ".", "[.]", -1)))?(:[0-9]{1,5})?(/[^?#@]*)?$') || (\(URL).matches('^https://([-A-Za-z0-9]+[.])+[A-Za-z][-A-Za-z0-9]*(:[0-9]{1,5})?(/[^#@]*)?$') && [\(HOST)].all(h, !h.endsWith('.svc') && !h.endsWith('.\(DNS)')))"
						message:    "spec.url has to be http://<a Service of the project>.<the project>.svc.\(DNS):<port>/<path>, or https:// and a host outside the cluster"
					},
					{
						// The agent's token proves who the agent is, so nobody may ask for one
						// that is good at a service of the platform's, or of another project.
						expression: "dyn(object).?spec.?actorJwt.?audiences.orValue([]).all(a, a.endsWith('.' + request.namespace))"
						message:    "spec.actorJwt.audiences[] has to be <the name of the MCPServer>.<the project>"
					},
					{
						expression: "!dyn(object).?spec.?tokenPassthrough.orValue(false)"
						message:    "take out spec.tokenPassthrough, which gives the tool server the token of the person: use spec.actorJwt"
					},
				]
			}
			// A harness of the project's own: an image that speaks kagent's runtime
			// contract, on the project's workers. Those that kagent ships come from
			// the platform's list (Harnesses), which says what each can do. The
			// platform's own carry the annotations of Harnesses.domain, which
			// Kagent.harnessGuard keeps everyone else from writing.
			"harnesses.\(Group)": {
				version:   P.kinds.version
				platforms: Harnesses.domain
				allowed: ["spec.byo", "spec.env[].name", "spec.env[].value", "spec.workload.args"]
				required: ["spec.workload.image", "spec.workload.command", "spec.substrate.workerPoolRef.name", "spec.substrate.snapshotPolicy.location"]
				checks: [
					{
						expression: "dyn(object).spec[?'byo'].hasValue()"
						message:    "a harness of a project has spec.byo, and an image of the project's: for one that kagent ships, name one of the platform's harnesses in the Agent"
					},
					{
						expression: (Image & {of: "dyn(object).spec.?workload.?image.orValue('')"}).out
						message: "spec.workload.image has to be an image \(ImageWords)"
					},
					// Not in values, since the kind fills in an empty name, which has to be
					// refused.
					{
						expression: "dyn(object).spec.?substrate.?workerPoolRef.?name.orValue('') == '\(Kagent.placeholderName)'"
						message:    "spec.substrate.workerPoolRef.name has to be \(Kagent.placeholderName), the project's own workers"
					},
					{
						expression: "dyn(object).spec.?substrate.?snapshotPolicy.?location.orValue('') == '\(Substrate.snapshots.location)' + request.namespace + '/'"
						message:    "spec.substrate.snapshotPolicy.location has to be \(Substrate.snapshots.location)<the project>/"
					},
				]
			}
		}
	}).out
}
