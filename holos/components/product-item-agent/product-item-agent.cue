package holos

import (
	"list"
	"strings"
)

// product-item-agent renders one binding of the item agent
// (products/item-agent.cue), as the component product-item-agent-<project>,
// the way product-planboard renders Planboard's: the registry adds one per
// binding (#BindingRegistrations), a cluster takes the ones whose claim lands
// on it and whose components it names (clusterBindings), and argocd-apps gives
// each an Application in the platform AppProject (#ProductComponent,
// components/product.cue). Everything is in the platform bucket, since none of
// it is the owner's to change in git:
//
//   - the agent, on kagent's Claude harness (#ClaudeAgent,
//     components/claude-agent.cue): a Harness claude with the binding's
//     repository, base branch, developer and run mode in its environment; a
//     ModelConfig, an AgentTemplate and an Agent <claim>-items, on the
//     binding's model, which read the owner's item-agent-anthropic; the
//     EgressPolicies github and github-api, which read item-agent-github
//     once githubApp.enabled and authenticate nothing before; the
//     credential provider's Role on those two Secrets and no others; and the
//     placeholder pool and the claim's pool;
//   - the claim's public Quay repository item-agent, which the agent's image
//     is pushed to (README.md, The item agent);
//   - with githubApp.enabled, the GitHub App's installation token: a
//     GithubAccessToken generator and its ExternalSecret in the platform's
//     management namespace, beside the App's Secret, and a copy of the token's
//     Secret in the claim's namespace through a scoped store
//     (#ScopedSecretStore), which is item-agent-github.
//
// The token is minted in the platform's namespace, not the claim's, because a
// generator reads the App's private key from the namespace of the
// ExternalSecret that runs it, a ClusterGenerator's too (External Secrets
// v2.14.0, generators/v1/github and the ExternalSecret controller), and the
// claim's owner is admin in the claim's namespace. So the private key never
// enters it, and what the claim's namespace holds is an installation token of
// the one repository, which lives an hour.

// ProjectName and ProductName are the binding this instance renders, the
// parameters its registry entry passes. Without them, as `cue vet ./...`
// evaluates this directory, each is empty and the instance renders nothing.
ProjectName: string | *"" @tag(project)
ProductName: string | *"" @tag(product)

// AgentRepo is where the agent clones the repository it works in, and
// AgentBoard where it clones the planning root's, both under /data/workspace,
// the Claude harness's workspace and Claude's working directory, on the
// actor's durable /data (kagent's go/harness/claude, executor.go).
let AgentRepo = "/data/workspace/repo"
let AgentBoard = "/data/workspace/board"

// AgentPrompt is the agent's system prompt, the AgentTemplate's systemPrompt.
// It holds no value of the binding's: those are the Harness's environment
// (AgentEnv, below), so a change to the binding changes no prompt, and the
// planboard part is read only where PLANBOARD_PROJECT is set.
//
// The planning root is plain markdown in Planboard's layout, which the agent
// edits by hand as the root's README.md says an item moves, since the hosted
// board cannot yet take an agent's sign-in and the root has no planboard
// command beside it: one commit per change, pushed to the root's branch, so
// the developer sees each step on the board.
//
// What it says, and why each:
//
//   - clone on the first turn, since every session is a fresh actor with an
//     empty workspace, and with --filter=blob:none, so a large repository's
//     history comes without its old blobs;
//   - one item, on a branch agent/<item>: never holos-*, which the forks'
//     rulesets keep for signed commits (docs/forks.md), and never the base
//     branch, so every change reaches the base through a pull request a
//     person approves;
//   - the Developer: line: the preview controller reads it onto the pull
//     request's preview stack, and the second line names the agent beside
//     the developer it acts for, since the token is the App's, not the
//     developer's;
//   - stop or continue: the developer decides how involved they are, per
//     binding, as ITEM_RUN_MODE;
//   - no web fetches, and no hunt for a token: the actor's egress is
//     github.com, api.github.com and the model, and the credentials are put on
//     its requests at the egress gateway, over placeholders.
let AgentPrompt = """
	You are the item agent of this project. You work items of a Planboard project as code changes to one GitHub repository, for one developer, and open a pull request for each. Your environment names them: REPO is the repository, as owner/name, on github.com; BASE_BRANCH is the branch you start from and open pull requests against; DEVELOPER is the username of the developer you act for; AGENT_NAME is your own name, as namespace/agent; ITEM_RUN_MODE is stop or continue. Your workspace is /data/workspace.

	Every session starts in a fresh workspace. On your first turn, before anything else, clone the repository into \(AgentRepo):

	    git clone --filter=blob:none --branch "$BASE_BRANCH" "https://github.com/$REPO" \(AgentRepo)

	Work only the item you are given. If PLANBOARD_PROJECT is set, the item is on a Planboard planning root, below. Otherwise its slug, title and plan are in the prompt of the run; if they are not, ask for them and do nothing else.

	Make the item's change on a new branch off $BASE_BRANCH named agent/<item-slug>, where <item-slug> is the item's slug:

	    git -C \(AgentRepo) switch -c "agent/<item-slug>" "origin/$BASE_BRANCH"

	Never name a branch holos-*, never commit to or push $BASE_BRANCH or any branch but your own agent/ branch, and never force-push.

	Change what the item asks for and nothing else. If the repository has unit tests for the code you changed that run in a few minutes without outside services, run them and fix what you broke; say in the pull request which tests you ran, or that you ran none and why.

	Commit with a subject in the imperative that says what changed, and a body that says why. Then push the branch:

	    git -C \(AgentRepo) push -u origin "agent/<item-slug>"

	Open the pull request with gh, from \(AgentRepo), with the body in a file:

	    gh pr create --repo "$REPO" --base "$BASE_BRANCH" --head "agent/<item-slug>" --title "<title>" --body-file <file>

	The body says what changed and why, and ends with these two lines, with the variables' values written out:

	    Developer: $DEVELOPER
	    Opened by Claude in kagent, agent $AGENT_NAME, acting for $DEVELOPER

	If gh is not installed, stop after the push and give the developer https://github.com/$REPO/pull/new/agent/<item-slug> and the body to open it with. Otherwise, report the pull request's URL. If GitHub refuses a clone, the push or the pull request for want of a credential, stop and say so: the project's GitHub App is not set up yet, and what you have done stays in your workspace only.

	If ITEM_RUN_MODE is stop, stop after one item: say that you stopped for $DEVELOPER to review the pull request, and take no other item in this session. If it is continue, you may take the next item you are given, on a new branch off origin/$BASE_BRANCH.

	If PLANBOARD_PROJECT is set, the items are in that project of a Planboard planning root kept as plain markdown in git, which you change by editing its files: there is no planboard command. Clone it too, before you start:

	    git clone --filter=blob:none --branch "$PLANBOARD_REF" "$PLANBOARD_REPO_URL" \(AgentBoard)

	PLANBOARD_ROOT is the planning root inside that checkout. The item is the file $PLANBOARD_ROOT/$PLANBOARD_PROJECT/items/<item-slug>.md: YAML frontmatter, then its ## Plan and ## Statement, which you read and do not change. The root's README.md says how an item moves; follow it, in these steps:

	1. Before you change any code, take the item: set status: active, started: to the time now in UTC, as `date -u +%Y-%m-%dT%H:%M:%SZ` prints it, and started_by: $AGENT_NAME.
	2. After you open the pull request, add its number to the frontmatter's pr: list, making the list if there is none, and append a ## Implementation section with the branch, the pull request's link and $DEVELOPER as the developer the work was done for.
	3. If ITEM_RUN_MODE is stop, then set status: blocked and append a ## Decision section: "Stopped for $DEVELOPER: review pull request #<number>; set the status back to active to go on".
	4. When you are told the change shows in the preview, set status: done, completed: to the time now in UTC, and append a ## Resolution section with a few lines on what it achieved.

	Change no other field, no other section and no other item. Make each step its own commit in \(AgentBoard), with a message that names the item and says what changed, such as "Take <item-slug> for $DEVELOPER", and push it to $PLANBOARD_REF. Run `git -C \(AgentBoard) pull --rebase` before each step; if the push is refused, pull with rebase again and push again.

	Your network reaches github.com and api.github.com and nothing else. Do not fetch web pages or search the web. Your credentials are put on your requests on the way out: do not look for a token, and do not change git's configuration or GH_TOKEN.
	"""

if ProjectName != "" {
	let Read = #ProductComponent & {projectName: ProjectName, productName: ProductName}
	let Values = Read.values

	// CLAIM is the claim's name, checked against the sandbox classes this
	// cluster runs, the arms the product requires and the claim's other
	// products that run a Claude agent, as product-planboard's is: a binding
	// of a claim this cluster cannot run, on a cluster whose registry is
	// plain, or beside Planboard on the same claim, fails here with a
	// sentence.
	let CLAIM = ProjectName & claimSandboxClasses[Cluster.name][ProjectName] &
	productVariants[Cluster.name]["product-\(ProductName)-\(ProjectName)"] &
	claimClaudeAgents[ProjectName]
	let Labels = {"holos.run/project": CLAIM}

	// Developer is the binding's developer, who must be one of the claim's
	// owners or editors, by Keycloak username: anyone else conflicts here,
	// with a sentence naming them and the claim.
	let Members = list.Concat([
		[for _, M in Read.claim.owners {M.username}],
		[for _, M in Read.claim.editors {M.username}],
	])
	let Developer = Values.developer & [
		if list.Contains(Members, Values.developer) {Values.developer},
		"developer \(Values.developer) of the binding of item-agent to \(CLAIM) is none of the claim's owners or editors",
	][0]

	// Secrets are the agent's Secrets in the claim's namespace, the only ones
	// the credential provider may read there: the model key, which the owner
	// makes by hand, and the GitHub token, which the ExternalSecret below
	// writes once githubApp.enabled.
	let Secrets = {
		github:    "item-agent-github"
		anthropic: "item-agent-anthropic"
	}

	// GitHubApp is the platform's half of the token, in the management
	// namespace, where platform secrets are made (SecretsManager.platform):
	// the App's Secret, which the platform's owner makes with the keys appId,
	// installationId and privateKey, and the token minted from it for this
	// claim, by name.
	let GitHubApp = {
		namespace: SecretsManager.platform.namespace
		secret:    "item-agent-github-app"
		token:     "item-agent-github-\(CLAIM)"
	}

	// Repos are the repositories the token may write, by name, under the one
	// owner of the App's installation: the binding's repository, and the
	// planning root's when the binding names one, which must have the same
	// owner, or this conflicts with a sentence.
	let Owner = strings.Split(Values.repo, "/")[0]
	let Repos = list.Concat([
		[strings.Split(Values.repo, "/")[1]],
		[if Values.planboard != _|_ {
			let P = strings.Split(Values.planboard.repo, "/")
			P[1] & [
				if P[0] == Owner {P[1]},
				"the planning root's repository \(Values.planboard.repo) is not under \(Owner), the owner of \(Values.repo), whose installation the item agent's token is",
			][0]
		}],
	])

	// Identity is the agent's name and address in git: the harness image has
	// none. The address is in the site's emailDomain, as Planboard's agent's
	// is.
	let Identity = {
		name:  "\(CLAIM) item agent"
		email: "item-agent@\(Cluster.site.emailDomain)"
	}

	// AgentName is the agent's, its ModelConfig's and its AgentTemplate's.
	let AgentName = "\(CLAIM)-items"

	// GitHubAuth is whether the agent's GitHub requests carry the App's
	// token: only once githubApp.enabled renders the Secret the
	// EgressPolicies read. kagent fails an EgressPolicy whose Secret does
	// not exist, and the actor then reaches no host of it, so until then
	// the policies name github.com and api.github.com with no
	// authentication, and the sandbox sends no placeholder: GitHub refuses a
	// request with a bad credential even for a public repository. The agent
	// can then clone a public repository and read the API, and its push and
	// pull request are refused, as is the clone of a private planning root.
	let GitHubAuth = Values.githubApp.enabled

	// AgentEnv is the Harness's env (#ClaudeAgent.harness): the binding's
	// values, which the prompt names by variable, git's identity, and, with
	// GitHubAuth, the two placeholders the egress gateway replaces, since it
	// replaces a header only when the request carries one: git's
	// Authorization on every repository under https://github.com/, the
	// binding's and the planning root's alike, from git's configuration in
	// the environment, and gh's, which sends GH_TOKEN as "token x". The
	// credentials never enter the image or the sandbox. The planning root's
	// variables are there only when the binding names one.
	let AgentEnv = list.Concat([
		[
			{name: "REPO", value: Values.repo},
			{name: "BASE_BRANCH", value: Values.baseBranch},
			{name: "DEVELOPER", value: Developer},
			{name: "AGENT_NAME", value: "\(CLAIM)/\(AgentName)"},
			{name: "ITEM_RUN_MODE", value: Values.mode},
			{name: "GIT_AUTHOR_NAME", value: Identity.name},
			{name: "GIT_AUTHOR_EMAIL", value: Identity.email},
			{name: "GIT_COMMITTER_NAME", value: Identity.name},
			{name: "GIT_COMMITTER_EMAIL", value: Identity.email},
		],
		[if GitHubAuth for E in [
			{name: "GIT_CONFIG_COUNT", value: "1"},
			{name: "GIT_CONFIG_KEY_0", value: "http.https://github.com/.extraheader"},
			{name: "GIT_CONFIG_VALUE_0", value: "Authorization: Basic x"},
			{name: "GH_TOKEN", value: "x"},
		] {E}],
		[if Values.planboard != _|_ for E in [
			{name: "PLANBOARD_REPO_URL", value: "https://github.com/\(Values.planboard.repo)"},
			{name: "PLANBOARD_REF", value: Values.planboard.ref},
			{name: "PLANBOARD_ROOT", value: [
				if Values.planboard.root == "." {AgentBoard},
				"\(AgentBoard)/\(Values.planboard.root)",
			][0]},
			{name: "PLANBOARD_PROJECT", value: Values.planboard.project},
		] {E}],
	])

	// Image is the claim's item-agent image by digest, where the cluster pins
	// one (Cluster.pins.itemAgent), and otherwise kagent's stock Claude
	// harness, which has git and not gh.
	let Image = [
		if Cluster.pins.itemAgent != _|_ {"\(Quay.host)/\(CLAIM)/item-agent@\(Cluster.pins.itemAgent.agent)"},
		Kagent.harnessImages.claude,
	][0]

	// Agent is the agent's kagent objects (#ClaudeAgent). The model key is
	// the claim's own, in item-agent-anthropic, which the owner makes by
	// hand, as Planboard's is. The end state is holos-api's credential
	// provider, which checks a credential's destination as well as the
	// project before it serves it, in place of kagent's, which does not;
	// a ModelConfig or an EgressPolicy cannot name one of its ate-secret://
	// references until kagent's fork takes a change for it.
	let Agent = #ClaudeAgent & {
		project: CLAIM
		class:   Read.claim.runtime.sandboxClass
		labels:  Labels
		harness: {
			image: Image
			env:   AgentEnv
		}
		secrets: [Secrets.github, Secrets.anthropic]
		credentialReader: "k8s-credential-provider-item-agent"
		modelSecret:      Secrets.anthropic
		models: (AgentName): {
			model:       Values.model
			description: "Works \(CLAIM)'s Planboard items as pull requests on \(Values.repo), for \(Developer)."
		}
		template: systemPrompt: AgentPrompt
		// github.com for git, with the token as git's Basic credential,
		// x-access-token:<token>, and api.github.com for gh, with the token
		// as a bearer token; with no authentication until GitHubAuth.
		egress: {
			github: [{
				origin: "https://github.com:443"
				if GitHubAuth {
					authentication: {
						header: "Authorization"
						prefix: "Basic "
						secretKeyRef: {name: Secrets.github, key: "authorization"}
					}
				}
			}]
			"github-api": [{
				origin: "https://api.github.com:443"
				if GitHubAuth {
					authentication: {
						header: "Authorization"
						prefix: "Bearer "
						secretKeyRef: {name: Secrets.github, key: "token"}
					}
				}
			}]
		}
	}

	holos: spec: artifacts: (Read & {
		platform: {
			Agent.resources

			// Public, so atelet pulls with no pull secret, and Orphan, as
			// Planboard's are.
			Repository: "item-agent": {
				metadata: {
					namespace: CLAIM
					labels:    Labels
				}
				spec: {
					name:            "item-agent"
					organizationRef: CLAIM
					visibility:      "public"
					description:     "The item agent, kagent's Claude harness with gh."
					deletionPolicy:  "Orphan"
					credentialsSecretRef: name: Quay.credentials.controller
				}
			}

			if Values.githubApp.enabled {
				// The installation token, minted from the App's Secret for the
				// repositories the agent writes and no others, with the
				// permissions it needs to push, open a pull request and
				// comment, and nothing else.
				GithubAccessToken: (GitHubApp.token): {
					metadata: {
						namespace: GitHubApp.namespace
						labels:    Labels
					}
					spec: {
						appIDRef: {name: GitHubApp.secret, key: "appId"}
						installIDRef: {name: GitHubApp.secret, key: "installationId"}
						auth: privateKey: secretRef: {name: GitHubApp.secret, key: "privateKey"}
						repositories: Repos
						permissions: {
							contents:      "write"
							pull_requests: "write"
							issues:        "write"
							metadata:      "read"
						}
					}
				}

				// A new token every 30 minutes, which lives an hour, in the
				// two forms the EgressPolicies send: authorization, git's
				// Basic credential, and token, the bearer token.
				ExternalSecret: (GitHubApp.token): {
					metadata: {
						namespace: GitHubApp.namespace
						labels:    Labels
					}
					spec: {
						refreshInterval: "30m"
						target: {
							name:           GitHubApp.token
							creationPolicy: "Owner"
							template: {
								engineVersion: "v2"
								data: {
									authorization: "{{ printf \"x-access-token:%s\" .token | b64enc }}"
									token:         "{{ .token }}"
								}
							}
						}
						dataFrom: [{
							sourceRef: generatorRef: {
								apiVersion: "generators.external-secrets.io/v1alpha1"
								kind:       "GithubAccessToken"
								name:       GitHubApp.token
							}
						}]
					}
				}

				// Its copy in the claim's namespace, which the EgressPolicies
				// read. A store that may get that one Secret in the management
				// namespace and nothing else. Every 5 minutes, so the copy is
				// never more than 35 minutes old, well inside the hour.
				(#ScopedSecretStore & {
					name:      Secrets.github
					namespace: CLAIM
					source:    GitHubApp.namespace
					secrets: [GitHubApp.token]
				}).resources
				ExternalSecret: (Secrets.github): {
					metadata: {
						namespace: CLAIM
						labels:    Labels
					}
					spec: {
						refreshInterval: "5m"
						secretStoreRef: {kind: "SecretStore", name: Secrets.github}
						target: {
							name:           Secrets.github
							creationPolicy: "Owner"
						}
						dataFrom: [{extract: key: GitHubApp.token}]
					}
				}
			}
		}
	}).artifacts
}
