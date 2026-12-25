package holos

import (
	"list"
	"strings"
)

// Harnesses is the platform's list of harnesses: the programs that run a
// project's kagent agents. An Agent names one in spec.harnessRef. The kagent
// component renders a kagent Harness for each entry that is enabled, under
// the entry's name, into each project with agents that may use it
// (components/kagent.cue, Kagent.harnesses; components/kagent).
//
// To add a harness, add an entry here and render. Nothing else changes: no
// rule, policy or page names a harness, and TestNoHarnessByName
// (rendertest/harnesses_test.go) fails on one that does. To take a harness
// away, set enabled to false, or delete the entry. A session that runs keeps
// its version, a new Agent on it does not become ready, and the render warns
// of each Agent in a claim's own manifests that still names it (warnings).
Harnesses: {
	// domain is the domain of the annotations that say on a Harness what the
	// harness can do (#Harness). Only the platform may write one
	// (Kagent.harnessGuard): a kagent Harness has no field for these, and
	// kagent believes approval and tool-list.
	domain: "harnesses.holos.run"

	entries: [NAME=string]: #Harness & {name: NAME}
	entries: {
		// kagent's own harness, the default: it works with the models of more
		// than one maker.
		kagent: {
			type:    "kagent"
			default: true
			modelFormats: ["anthropic", "openai", "openai-responses"]
			approval: true
			toolList: true
			// It has memory only with an embedding model in its spec, and the
			// platform has none yet.
			memory: false
		}
		claude: {
			type: "claude"
			modelFormats: ["anthropic"]
			approval: true
			// Claude Code gets every tool of a server that an Agent names.
			toolList: false
			memory:   false
		}
		// Off until the gateway has a model that speaks OpenAI's Responses
		// format, the only one that Codex takes.
		codex: {
			enabled: false
			type:    "codex"
			modelFormats: ["openai-responses"]
			approval: true
			// Its source keeps to a list, and nobody has seen it do so here.
			toolList: false
			memory:   false
		}
		// A LangGraph program that kagent does not ship. It shows that a harness
		// comes with one entry. It runs every tool of a server without asking.
		langgraph: {
			type:  "byo"
			image: "quay.marina.bank.internal/agent-trial/langgraph-harness@sha256:db16e1d6efed0f63ce3f9bff047a98c6926eddecc7214f60c8c4c5d961016809"
			command: ["/app/.venv/bin/python", "/app/agent/main.py"]
			modelFormats: ["anthropic"]
			approval: false
			toolList: false
			memory:   false
			projects: ["agents-first-try"]
		}
	}

	// names are the names of every entry, sorted, those that are off too, so
	// that turning one on finds its name free in each project.
	names: list.SortStrings([for N, _ in entries {N}])

	// default is the name of the one entry the instructions and the console
	// offer first. Two of them, or none, fails cue vet here.
	default: [for N, E in entries if E.enabled && E.default {N}][0]
	_oneDefault: len([for _, E in entries if E.enabled && E.default {E.name}]) & 1

	// #For is the entries that project may use, by name.
	#For: {
		project: string
		out: {
			for N, E in entries if E.enabled
			// all is a string, and the names of projects are a list.
			let OPEN = (E.projects & string) != _|_
			if list.Contains([if OPEN {project}, if !OPEN for P in E.projects {P}], project) {
				(N): E
			}
		}
	}

	// warnings are sentences the render prints (Warnings, warnings.cue)
	// and goes on: one for each Agent in a claim's own manifests
	// (projectManifestDocuments, manifests.cue) whose harness is neither an
	// entry the claim may use nor a Harness of the claim's own. They do not
	// fail the render, since an Agent whose harness is gone keeps the
	// sessions it has.
	warnings: [
		for NAME, DOCS in projectManifestDocuments
		let ALLOWED = (#For & {project: NAME}).out
		let OWN = [for D in DOCS if D.kind == "Harness" {D.name}]
		for D in DOCS if D.kind == "Agent"
		let REF = *(D.object.spec.harnessRef.name & string) | ""
		if REF != "" && ALLOWED[REF] == _|_ && !list.Contains(OWN, REF) {
			let WHY = [
				if entries[REF] == _|_ {"which is not in the platform's list"},
				if entries[REF] != _|_ if !entries[REF].enabled {"which the platform has turned off"},
				"which the platform does not offer to \(NAME)",
			][0]
			"\(D.where): Agent \(D.name) names harness \(REF), \(WHY) (harnesses.cue), so it cannot become ready. \(NAME) may use \(strings.Join(list.SortStrings([for N, _ in ALLOWED {N}]), ", "))"
		},
	]
}

// #Harness is an entry of the platform's list (Harnesses).
#Harness: {
	// name is what an Agent's harnessRef gives, and the Harness's own name.
	name: =~"^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$"

	// enabled renders it. An entry that is off keeps its name reserved.
	enabled: *true | false

	// type is kagent's: a harness it ships, or byo for any other, whose image
	// speaks kagent's runtime contract. Such an image must be ready within 30
	// seconds at each wake-up of a session, and not only at its start, or the
	// session takes no message (README.md, The list of harnesses).
	type: "kagent" | "claude" | "codex" | "byo"

	// image is the harness's image, by digest. A type that kagent ships takes
	// the release the cluster pins where the entry names none
	// (Kagent.harnessImages).
	image?: =~"^[^[:space:]@]+@sha256:[a-f0-9]{64}$"
	// command is the image's entrypoint.
	command?: [string, ...string]
	// env is the environment of its program, beside the platform's own
	// (Kagent.telemetry). It is no place for a secret: whoever reads the project
	// reads it.
	env?: [=~"^[A-Za-z_][A-Za-z0-9_]*$"]: string
	if type == "byo" {
		image!:   _
		command!: _
	}

	// modelFormats are the API formats of the models it speaks, one or more:
	// Anthropic's Messages, OpenAI's Chat Completions, and OpenAI's
	// Responses.
	modelFormats: [#ModelFormat, ...#ModelFormat] & list.UniqueItems()

	// approval is whether it waits for a person before it runs a tool that an
	// Agent marks requireApproval. Without it, the platform's build of kagent
	// leaves such an Agent not ready. Say true only of an image that somebody
	// has seen wait: kagent does not test it.
	approval!: bool

	// toolList is whether it gives an agent only the tools that a template
	// lists of a server, where it lists some. Without it, the platform's build
	// of kagent leaves such an Agent not ready, and says so. Say true only of an
	// image that somebody has seen keep to a list, as for approval.
	toolList!: bool

	// memory is whether an agent on it has kagent's memory, as the entry
	// renders it, and not whether the harness could have it.
	memory!: bool

	// projects are who may use it: all, or the names of projects. A name is
	// not checked against the claims, since a project claimed in the console
	// is none.
	projects: *"all" | [string, ...string]

	// default is whether the instructions and the console offer it first. It
	// is then on, and open to every project.
	default: *false | true
	if default {
		enabled:  true
		projects: "all"
	}
}

#ModelFormat: "anthropic" | "openai" | "openai-responses"
