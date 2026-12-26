package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// ModelReads is what the model gateway (AgentGateway) lets through to a model
// provider, since its masks (ModelMasks) read text alone
// (what-cannot-be-read-is-refused, Model_Use_Within_Bounds). It lists what passes and
// not what is refused, so a new kind of content is refused until someone has looked at
// it. Two settings let a project send more (#Cluster.capabilities.models.unread).
//
// It works in two steps, since an authorization rule can say no and not why:
//
//   - messages is CEL for the model's transformation. It puts one message in the place
//     of all, a word for why, when a part of the request may not pass. An expression
//     that fails is a no too.
//   - guards are the gateway's own checks, one for each reason. Each finds its word,
//     refuses the call and says what was found and whom to ask.
//
// An app that writes one of the words itself has its own call refused.
ModelReads: {
	let M = ModelsOffered

	// contact is whom a project asks for more than it has.
	contact: [if Cluster.capabilities != _|_ for ID, O in Cluster.capabilities.offered if ID == "model-access" {O.contact}, "the platform team"][0]
	let Contact = contact

	// reasons are why a call is refused. The first is the reason when the call would be
	// refused for any project (passes), and so on. The last one is left.
	reasons: [...{name: string, passes: string, message: string}]
	reasons: [{
		name: "unknown"
		passes: (_passes & {files: "true", tools: "true"}).out
		message: "The request holds a field, a kind of content or a tool that the model gateway does not know, so its checks cannot read it. To have it added, ask \(Contact)."
	}, {
		name: "provider-tools"
		passes: (_passes & {files: "true", tools: _projects.providerTools}).out
		message: "The request holds a tool that the model provider runs, such as web search, web fetch, code execution or an MCP server, the result of one, or a link that the provider opens. These reach the internet from outside the bank, so the model gateway refuses them. Take it out of the conversation, or run the tool in your own app. To have it allowed for your project, ask \(Contact)."
	}, {
		name:    "files"
		passes:  "true"
		message: "The request holds an image, a PDF or another file, or a quote from one, which the checks of the model gateway cannot read. Take it out of the conversation, or send its text. To have files allowed for your project, ask \(Contact)."
	}]

	// messages is CEL that gives the messages of the request, as the masks prepare them
	// (ModelMasks.transformation), or the word of the reason in their place.
	messages: "default(\((_passes & {files: _projects.files, tools: _projects.providerTools}).out), false) ? \(ModelMasks.transformation.messages) : " +
		strings.Join([for R in reasons if R.passes != "true" {"!default(\(R.passes), false) ? \((_word & {name: R.name}).messages) : "}], "") +
		(_word & {name: reasons[len(reasons)-1].name}).messages

	guards: [for R in reasons {
		scope: ["messages"]
		regex: {action: "reject", rules: [{pattern: "^\((_word & {name: R.name}).out)$"}]}
		// The error is in the form of the provider's own, so that its libraries show it.
		// They do not send a call again after a 400.
		rejection: {
			status: 400
			headers: set: "content-type": "application/json"
			body: json.Marshal({type: "error", error: {type: "invalid_request_error", message: R.message}})
		}
	}]

	// refused is the name of the reason that a call was refused for. It is CEL over the
	// results of the guards, which are after those of the masks.
	refused: strings.Join([for I, R in reasons {"default(guardrails[\(I+len(ModelMasks.guards))].action == \"reject\", false) ? \(json.Marshal(R.name)) : "}], "") + "\"\""

	_word: {
		name:     string
		out:      "holos-refused-\(name)"
		messages: "[{\"role\": \"user\", \"content\": \(json.Marshal(out))}]"
	}

	// _projects is CEL that says whether the call's project has a setting.
	_projects: {
		for S in ["files", "providerTools"] {
			(S): "jwt[\"actor.ate.dev\"].atespace in \(json.Marshal(list.SortStrings([for P, U in M.unread if U[S] {P}])))"
		}
	}

	// _passes is CEL that is true when each part of the request may pass, where files
	// and tools say whether this project may send files and use the provider's tools.
	_passes: {
		files: string
		tools: string

		// An error of a function, such as all on a number, is not one that default
		// catches: the gateway then takes the messages out, and refuses a request that has
		// none. So each list is checked before it is read, for the words of the refusal.

		// The fields of a request. Not here: fallbacks, which names other models than
		// the project's, and what the provider keeps from one call to the next.
		let Fields = "llmRequest.all(k, k in \(json.Marshal(_fields)) || (k in [\"mcp_servers\", \"container\"] && (\(tools) || llmRequest[k] == null || llmRequest[k] == [])))"

		// The gateway does not read a block that says it is signed, or the citations of a
		// text, which quote a file or what a tool of the provider found.
		let Text = {
			#b:  string
			out: "(\(#b).type == \"text\" && type(\(#b).text) == string && \((_unsigned & {b: #b}).out) && (!has(\(#b).citations) || \(#b).citations == null || \(#b).citations == [] || \(files) || \(tools)))"
		}

		// A link is opened by the provider, as its web fetch is. A document can hold
		// blocks of its own.
		let Source = {
			#s:  string
			out: "(\(#s).type in [\"base64\", \"text\", \"file\"] || (\(#s).type == \"url\" && \(tools)))"
		}
		let File = {
			#b: string
			let Search = "(\(#b).type == \"search_result\" && type(\(#b).content) == list && \(#b).content.all(d, \((Text & {#b: "d"}).out)))"
			let Blocks = "(\(#b).source.type == \"content\" && (type(\(#b).source.content) == string || (type(\(#b).source.content) == list && \(#b).source.content.all(d, \((Text & {#b: "d"}).out) || (d.type == \"image\" && \((Source & {#s: "d.source"}).out))))))"
			out: "(\(files) && \((_unsigned & {b: #b}).out) && (\(Search) || (\(#b).type in [\"image\", \"document\"] && (\((Source & {#s: "\(#b).source"}).out) || \(Blocks)))))"
		}

		let System = "(!has(llmRequest.system) || type(llmRequest.system) == string || (type(llmRequest.system) == list && llmRequest.system.all(b, \((Text & {#b: "b"}).out))))"

		let Result = "(!has(b.content) || type(b.content) == string || (type(b.content) == list && b.content.all(c, \((Text & {#b: "c"}).out) || \((File & {#b: "c"}).out) || (c.type == \"tool_reference\" && c.all(k, k in [\"type\", \"tool_name\", \"cache_control\"]) && c.tool_name.matches(\(json.Marshal(_toolName)))))))"
		let Block = strings.Join([
			(Text & {#b: "b"}).out,
			"b.type in [\"thinking\", \"redacted_thinking\"]",
			"(b.type == \"tool_use\" && \((_unsigned & {b: "b"}).out))",
			"(b.type == \"tool_result\" && \((_unsigned & {b: "b"}).out) && \(Result))",
			(File & {#b: "b"}).out,
			"(b.type in [\"tool_addition\", \"tool_removal\"] && b.tool.type == \"tool_reference\" && b.tool.all(k, k in [\"type\", \"name\"]) && b.tool.name.matches(\(json.Marshal(_toolName))))",
			// The summary of a conversation that was too long. An encrypted one is not read.
			"(b.type == \"compaction\" && (!has(b.encrypted_content) || b.encrypted_content == null) && (type(b.content) == string || b.content == null) && \((_unsigned & {b: "b"}).out))",
			// What a tool of the provider found can hold an image or a PDF. In JSON as text, a
			// quote in a string has a backslash before it, so this finds fields alone.
			"(b.type in \(json.Marshal(_providerBlocks)) && \(tools) && \((_unsigned & {b: "b"}).out) && (\(files) || !toJson(b).matches(\(json.Marshal(_file)))))",
			"(b.type == \"container_upload\" && \(tools) && \(files))",
		], " || ")
		let Messages = "type(llmRequest.messages) == list && llmRequest.messages.all(m, m.all(k, k in [\"role\", \"content\", \"clear_at\", \"output_config\"]) && (type(m.content) == string || (type(m.content) == list && m.content.all(b, \(Block)))))"

		let Tools = "(!has(llmRequest.tools) || (type(llmRequest.tools) == list && llmRequest.tools.all(t, !has(t.type) || t.type == null || t.type == \"custom\" || t.type.matches(\(json.Marshal(_appTools))) || (t.type.matches(\(json.Marshal(_providerTools))) && \(tools)))))"

		out: strings.Join([Fields, System, Messages, Tools], " && ")
	}

	_fields: [
		"model", "max_tokens", "messages", "system", "stream", "stop_sequences", "metadata",
		"temperature", "top_p", "top_k", "thinking", "output_config", "output_format",
		"tools", "tool_choice", "cache_control", "context_management",
		"service_tier", "speed", "inference_geo", "diagnostics",
	]

	// _unsigned is CEL that says that a block has none of the keys that make the
	// gateway's checks pass over it.
	_unsigned: {
		b:   string
		out: "![\"signature\", \"thoughtSignature\", \"thought_signature\", \"reasoning_signature\", \"fingerprint\"].exists(s, s in \(b))"
	}

	// _file matches an image, or a file that is not text, in JSON as text.
	_file: #""type":"image"|"media_type":"(?:image|application)/"#

	// _toolName is the form of a tool's name. The app says with it which of its tools the
	// model may use from now on, or which one a search of its own found. A whole tool in
	// that place is refused, since no check reads it there.
	_toolName: "^[a-zA-Z0-9_-]{1,128}$"

	// _appTools are the tools that the provider describes and the app runs, and
	// _providerTools those that the provider runs, by their type. A type ends in the
	// date of its version, and any date passes.
	_appTools:      "^(bash|text_editor|memory|computer|computer_toolset|browser_toolset|wait)_[0-9]{8}$"
	_providerTools: "^(web_search_[0-9]{8}|web_fetch_[0-9]{8}|code_execution_[0-9]{8}|advisor_[0-9]{8}|tool_search_tool_(regex|bm25)(_[0-9]{8})?|mcp_toolset)$"
	_providerBlocks: [
		"server_tool_use", "web_search_tool_result", "web_fetch_tool_result", "code_execution_tool_result",
		"bash_code_execution_tool_result", "text_editor_code_execution_tool_result", "tool_search_tool_result",
		"advisor_tool_result", "mcp_tool_use", "mcp_tool_result",
	]

	// A setting for a project that may use no model is a mistake in its name.
	_unreadProjects: {
		for P, _ in M.unread {(P): or([for _, V in M.providers for N, _ in V.projects {N}]) & P}
	}
}
