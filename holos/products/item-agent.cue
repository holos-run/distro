package products

import proj "go.holos.run/distro/holos/projects"

// item-agent is Claude on kagent's Claude harness, working the items of a
// Planboard project against a repository on GitHub, for one developer of the
// claim: it clones the repository, makes an item's change on a branch
// agent/<item>, pushes it and opens a pull request against the base branch,
// as a GitHub App scoped to the repository (README.md, The item agent). It
// runs no actor of its own beside the agent, so a cluster takes it with
// Substrate and kagent, and the component that renders it is
// components/product-item-agent.
//
// Demo scaffolding, not part of the Holos product: it stands up the AI-native
// lifecycle demo on marina, and the product neither installs nor names it. In
// the product the platform team installs nothing for a product feature; a
// product engineer installs into the claimed namespace (Jeff, 2026-12-17).
products: "item-agent": {
	components: ["substrate", "kagent-crds", "kagent"]
	// Its agent is a #ClaudeAgent (components/claude-agent.cue).
	claudeAgent: true
	// Its image is in the claim's Quay organization, in a repository the
	// binding makes there, as Planboard's are.
	requires: registry: "quay"

	#Values: {
		#project: _

		// #repoPattern is the shape of a GitHub repository, owner/name. These
		// strings reach the agent's environment and the GitHub App's token
		// request, so no quote, space or slash beyond the one gets past here.
		#repoPattern: "^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9][A-Za-z0-9._-]*$"

		// #branchPattern is the shape of a branch name the binding sets.
		#branchPattern: "^[A-Za-z0-9][A-Za-z0-9._/-]*$"

		// repo is the repository the agent works in, on github.com, and
		// baseBranch the branch it clones and opens pull requests against.
		// The defaults are the Onyx fork of the AI-native lifecycle demo.
		repo:       *"holos-run/onyx-foss" | =~#repoPattern
		baseBranch: *"holos" | =~#branchPattern

		// developer is the Keycloak username of the developer the agent acts
		// for, which every pull request names in a line Developer: <username>.
		// It is required, and one of the claim's owners or editors, which the
		// component checks (components/product-item-agent).
		developer!: proj.#Username

		// mode is how involved the developer is in a run: stop, the agent
		// stops after one item and waits for the developer, or continue, it
		// goes on to the next item it is given. The Harness carries it as
		// ITEM_RUN_MODE.
		mode: *"stop" | "continue"

		// #models are the Anthropic models the agent runs on, by family, the
		// same as Planboard's (products/planboard.cue). model is one of them,
		// Sonnet by default.
		#models: {
			sonnet: "claude-sonnet-5-5"
			haiku:  "claude-haiku-5-5"
		}
		model: *#models.sonnet | #models.haiku

		// planboard is where the items live, if the agent reads and moves
		// them on a Planboard planning root kept as plain markdown in git,
		// which it edits by hand, with no planboard command: the root's
		// repository on github.com, under the same owner as repo, since the
		// agent's token is the owner's installation's; the branch it pushes
		// each change to; the root's path in the repository, . for the
		// repository's top; and the Planboard project whose items the agent
		// works. Without it the agent takes the item's text from the run's
		// prompt and moves no item.
		planboard?: {
			repo: =~#repoPattern
			ref:  *"main" | =~#branchPattern
			root: *"." | =~"^[A-Za-z0-9_-][A-Za-z0-9._-]*(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*$"
			// project is a Planboard project's name, a directory name, as
			// Planboard's #projectPattern is.
			project: =~"^[A-Za-z0-9][A-Za-z0-9_-]*$"
		}

		// githubApp.enabled renders the GitHub App's token: a generator in
		// the platform's management namespace that mints an installation
		// token from the App's Secret item-agent-github-app there, and its
		// copy in the claim's namespace that the agent's egress reads. Off
		// until the platform's owner has made that Secret (README.md, The
		// item agent), so the render does not make an ExternalSecret that
		// can only fail, and before the repository's rulesets protect its
		// branches and tags from the token. Until then the agent's
		// EgressPolicies render with no authentication, so it can clone
		// and not push.
		githubApp: enabled: *false | true
	}
}
