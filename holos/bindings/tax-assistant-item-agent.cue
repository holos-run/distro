package bindings

// The AI-native lifecycle demo's item agent, which works the items of
// Onyx_Demo_Changes against the Onyx fork for priya.raman, tax-assistant's
// developer, and stops after each one for her. The items are plain markdown in
// holos-run/onyx-demo-board, which the agent edits by hand until the hosted
// board can take an agent's sign-in. The GitHub App's token is on: the App's
// Secret is in the management namespace, and the fork's rulesets protect
// holos, holos-* and every tag (README.md, The item agent).
bindings: "tax-assistant-item-agent": {
	project: "tax-assistant"
	productRefs: [{name: "item-agent"}]
	values: "item-agent": {
		developer: "priya-raman"
		planboard: {
			repo:    "holos-run/onyx-demo-board"
			root:    "."
			project: "Onyx_Demo_Changes"
		}
		githubApp: enabled: true
	}
}
