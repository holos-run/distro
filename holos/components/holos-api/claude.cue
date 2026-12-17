package holos

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// The platform's Claude kinds (HolosAPI.claude, components/holos-api.cue):
// Claude as a Holos API stack that orchestrates kagent. The Holos API
// composes, kagent runs. Each kind is graph-backed (the Kind's graph,
// holos-run/holos-api's GraphRef): a layer or a stack of it runs no actor of
// holos-api's, and holos-api writes one instance of its graph kind in the
// project's namespace, owned by the record, which the definitions below
// expand into kagent's objects in the same namespace. graphs.cue renders the
// definitions beside the data services', with KRO's access to their kinds
// and the write guard of their children.
//
//   - claude-tools, a layer of role tools, ClaudeToolsGraph: the ModelConfig
//     N on Anthropic, which reads the model key from the Secret
//     anthropicSecret; the EgressPolicies N-github, github.com with the
//     token as git's Basic credential, and N-github-api, api.github.com with
//     it as a bearer token, both from the Secret githubSecret; and the Role
//     and RoleBinding N-credential-reader, which let Substrate's credential
//     provider get those two Secrets in the namespace and nothing else.
//     Many stacks share one.
//   - claude-workspace, a layer of role workspace, ClaudeWorkspaceGraph: the
//     Harness N, the Claude harness image with the repository, the base
//     branch, the developer, the run mode and the planning root in its
//     environment, on the claim's worker pool (Kagent.pools). One for each
//     developer.
//   - claude-agent, a stack on one layer of each, ClaudeAgentGraph: the
//     Agent N on the workspace's Harness, the tools' ModelConfig and
//     EgressPolicies, with the item agent's prompt; and its A2A front, the
//     ConfigMap, Deployment and Service N-a2a, an nginx that forwards every
//     request to kagent's A2A gateway for this one Agent. The Service is the
//     stack's endpoint, http://N-a2a.<namespace>.svc:80. The kind gives no
//     secret to the stacks that depend on it yet: kagent accepts only a
//     Keycloak ID token of a person, which a stack's actor has none of, so a
//     dependent could not call the endpoint. A machine path to kagent is
//     later work.
//
// N is the graph's name, which holos-api makes, lg- or sg- and a hash of
// the project and the record's name, so every child is unique in the
// namespace. The record's api.holos.run/layer or api.holos.run/stack label,
// which holos-api puts on the graph, is on each child.
//
// The credentials are the project's own: graph-backed kinds have no
// credentials of holos-api's. The product engineer makes the two Secrets in
// the project's namespace, and keeps the GitHub token fresh
// (docs/claude-agent-stack.md). Neither value enters the sandbox: kagent puts
// each on the actor's requests at Substrate's egress gateway, as an
// ate-secret:// reference the credential provider resolves through the Role.
//
// kagent reconciles the objects only in a claim it watches (Kagent.claims):
// a project whose claim does not opt in with kagent: true gets the objects
// and an Agent that never becomes Ready, so its stack never does.

let CL = HolosAPI.claude

// _ClaudeKinds are the three Kinds, by name, in holos-api's namespace, which
// the component renders where HolosAPI.claude is on.
_ClaudeKinds: {
	(CL.tools.name): {
		apiVersion: "api.holos.run/v1alpha1"
		kind:       "Kind"
		metadata: {
			name:      CL.tools.name
			namespace: HolosAPI.namespace
		}
		spec: {
			displayName: "Claude tools"
			description: "The model and the GitHub egress of Claude agents in kagent, shared by every Claude agent stack that lists the layer."
			type:        "Layer"
			role:        CL.tools.role
			graph: {
				apiVersion: "\(CL.group)/\(CL.version)"
				kind:       CL.tools.kind
			}
			parameters: [{
				name:         "model"
				defaultValue: _ClaudeModels.sonnet
				description:  "The Anthropic model the agents run on, such as \(_ClaudeModels.sonnet) or \(_ClaudeModels.haiku)."
			}, {
				name:         "anthropicSecret"
				defaultValue: "claude-anthropic"
				description:  "The Secret in the project's namespace that holds the Anthropic API key under \(Kagent.modelKey)."
			}, {
				name:         "githubSecret"
				defaultValue: "claude-github"
				description:  "The Secret in the project's namespace that holds the GitHub token: authorization, the base64 of x-access-token:<token>, for git, and token, for gh."
			}]
		}
	}
	(CL.workspace.name): {
		apiVersion: "api.holos.run/v1alpha1"
		kind:       "Kind"
		metadata: {
			name:      CL.workspace.name
			namespace: HolosAPI.namespace
		}
		spec: {
			displayName: "Claude workspace"
			description: "One developer's Claude harness in kagent: the repository, the base branch, the planning root and how far the agent goes before it stops."
			type:        "Layer"
			role:        CL.workspace.role
			graph: {
				apiVersion: "\(CL.group)/\(CL.version)"
				kind:       CL.workspace.kind
			}
			parameters: [{
				name:        "repository"
				required:    true
				description: "The GitHub repository the agent works in, as owner/name."
			}, {
				name:         "baseBranch"
				defaultValue: "main"
				description:  "The branch the agent starts from and opens pull requests against."
			}, {
				name:        "developer"
				required:    true
				description: "The username of the developer the agent acts for, which every pull request names."
			}, {
				name:         "mode"
				defaultValue: "stop"
				description:  "stop, the agent stops after one item for the developer to review, or continue."
			}, {
				name:        "boardRepository"
				description:  "The GitHub repository of a Planboard planning root kept as markdown, as owner/name, whose items the agent moves; empty for none."
			}, {
				name:         "boardRef"
				defaultValue: "main"
				description:  "The branch of the planning root the agent pushes each item's change to."
			}, {
				name:         "boardRoot"
				defaultValue: "."
				description:  "The planning root's path in its repository, . for the top."
			}, {
				name:        "boardProject"
				description:  "The Planboard project whose items the agent works; empty for none."
			}, {
				name:         "image"
				defaultValue: _ClaudeHarness.image
				description:  "The harness image, pinned by digest: kagent's Claude harness, or one built from it with gh (images/claude-harness)."
			}]
		}
	}
	(CL.agent.name): {
		apiVersion: "api.holos.run/v1alpha1"
		kind:       "Kind"
		metadata: {
			name:      CL.agent.name
			namespace: HolosAPI.namespace
		}
		spec: {
			displayName: "Claude agent"
			description: "A Claude agent in kagent that works Planboard items as pull requests, on a Claude tools layer and a Claude workspace layer."
			type:        "Stack"
			role:        CL.agent.role
			graph: {
				apiVersion: "\(CL.group)/\(CL.version)"
				kind:       CL.agent.kind
			}
			// No secretsGiven: a dependent stack would get the endpoint and no
			// token kagent accepts (the comment at the top of this file).
		}
	}
}

// _ClaudeModels are the Anthropic models the kinds name, by family.
_ClaudeModels: {
	sonnet: "claude-sonnet-5-5"
	haiku:  "claude-haiku-5-5"
}

// _ClaudeHarness is the workspace's default image: kagent's own Claude harness
// of the release the cluster pins (Kagent.harnessImages), which has git and
// not gh, so the agent pushes its branch and gives the developer the link to
// open the pull request. A workspace may name an image of the harness with gh
// (images/claude-harness), pinned by digest, which the controller requires.
_ClaudeHarness: {
	image: Kagent.harnessImages.claude
	// workspace and board are where the agent clones the repository it
	// works in and the planning root's, under /data/workspace, the Claude
	// harness's workspace and Claude's working directory, on the actor's
	// durable /data (kagent's go/harness/claude, executor.go).
	workspace: "/data/workspace"
	repo:      "\(workspace)/repo"
	board:     "\(workspace)/board"
}

// The definitions' expressions: the graph's name and namespace, and the
// record's label, the layer's or the stack's, on each child.
let GN = "${schema.metadata.name}"
let GNS = "${schema.metadata.namespace}"
let Labels = "${schema.metadata.?labels.orValue({}).transformMap(k, v, k == '\(HolosAPI.dataServices.layerLabel)' || k == '\(CL.stackLabel)', v)}"
let P = "schema.spec.parameters"

// Fields of every graph's schema, as holos-api writes them (holos-run/
// holos-api, GraphRef).
let Project = #"string | required=true immutable=true maxLength=63 pattern="^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" description="The project's ID.""#
let Instance = #"string | required=true immutable=true maxLength=63 pattern="^[a-z]([-a-z0-9]*[a-z0-9])?$" description="The layer's or the stack's name, its ID in the API.""#
let SecretName = "maxLength=63 pattern=\"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$\""
let RepoBody = "[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9][A-Za-z0-9._-]*"
let Repo = "^\(RepoBody)$"
let Branch = "^[A-Za-z0-9][A-Za-z0-9._/-]*$"
// The fields holos-api writes beside project and instance, declared in every
// schema so that what it writes is what is stored, and it does not write the
// instance again at each poll (graphSpec, holos-run/holos-api): secrets, by
// taken secret's name the Secret's name, and layers, by role the layer's name
// and graph. LayerRefType is a layer's entry, the custom type LayerRef.
let Secrets = "map[string]string"
let LayerRefType = {name: "string", graph: "string"}
let Layers = "map[string]LayerRef"
let Columns = [
	{name: "Project", type: "string", jsonPath: ".spec.project"},
	{name: "Instance", type: "string", jsonPath: ".spec.instance"},
	{name: "State", type: "string", jsonPath: ".status.state"},
	{name: "Age", type: "date", jsonPath: ".metadata.creationTimestamp"},
]

// _ClaudeGraphs are the three definitions, which graphs.cue renders.
_ClaudeGraphs: [ClaudeTools, ClaudeWorkspace, ClaudeAgent]

let ClaudeTools = {
	kind:       CL.tools.kind
	plural:     CL.tools.plural
	definition: CL.tools.definition
	schema: {
		spec: {
			project:  Project
			instance: Instance
			parameters: {
				model:           #"string | default="\#(_ClaudeModels.sonnet)" pattern="^claude-[a-z0-9.-]+$" description="The Anthropic model.""#
				anthropicSecret: #"string | default="claude-anthropic" \#(SecretName) description="The Secret that holds the Anthropic API key under \#(Kagent.modelKey).""#
				githubSecret:    #"string | default="claude-github" \#(SecretName) description="The Secret that holds the GitHub token under authorization and token.""#
			}
			secrets: Secrets
			layers:  Layers
		}
		types: LayerRef: LayerRefType
		status: modelConfig: "${modelConfig.metadata.name}"
		additionalPrinterColumns: Columns
	}
	resources: [...#GraphChild] & [
		{
			id:     "modelConfig"
			suffix: ""
			template: {
				apiVersion: "api.kagent.dev/v1alpha3"
				kind:       "ModelConfig"
				metadata: labels: Labels
				spec: {
					provider:        "Anthropic"
					model:           "${\(P).model}"
					apiKeySecret:    "${\(P).anthropicSecret}"
					apiKeySecretKey: Kagent.modelKey
				}
			}
			readyWhen: ["${modelConfig.?status.?conditions.orValue([]).exists(c, c.type == 'Accepted' && c.status == 'True')}"]
		},
		// github.com for git, with the token as git's Basic credential,
		// x-access-token:<token>, and api.github.com for gh, with the token
		// as a bearer token. Each replaces the placeholder header the
		// harness's environment makes git and gh send (ClaudeWorkspace).
		{
			id:     "egressGitHub"
			suffix: "-github"
			template: {
				apiVersion: "api.kagent.dev/v1alpha3"
				kind:       "EgressPolicy"
				metadata: labels: Labels
				spec: destinations: [{
					origin: "https://github.com:443"
					authentication: {
						header: "Authorization"
						prefix: "Basic "
						secretKeyRef: {name: "${\(P).githubSecret}", key: "authorization"}
					}
				}]
			}
		},
		{
			id:     "egressGitHubAPI"
			suffix: "-github-api"
			template: {
				apiVersion: "api.kagent.dev/v1alpha3"
				kind:       "EgressPolicy"
				metadata: labels: Labels
				spec: destinations: [{
					origin: "https://api.github.com:443"
					authentication: {
						header: "Authorization"
						prefix: "Bearer "
						secretKeyRef: {name: "${\(P).githubSecret}", key: "token"}
					}
				}]
			}
		},
		// The credential provider resolves the actors' ate-secret://
		// references in the claim's namespace (the substrate component's
		// namespace policy, for a claim kagent watches), and may get these
		// two Secrets by name and nothing else there. get is its one call.
		{
			id:     "roleCredentialReader"
			suffix: "-credential-reader"
			template: {
				apiVersion: "rbac.authorization.k8s.io/v1"
				kind:       "Role"
				metadata: labels: Labels
				rules: [{
					apiGroups: [""]
					resources: ["secrets"]
					resourceNames: ["${\(P).anthropicSecret}", "${\(P).githubSecret}"]
					verbs: ["get"]
				}]
			}
		},
		{
			id:     "roleBindingCredentialReader"
			suffix: "-credential-reader"
			template: {
				apiVersion: "rbac.authorization.k8s.io/v1"
				kind:       "RoleBinding"
				metadata: labels: Labels
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Role"
					name:     "${roleCredentialReader.metadata.name}"
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      _ClaudeCredentialProvider
					namespace: Substrate.namespace
				}]
			}
		},
	]
}

// _ClaudeCredentialProvider is Substrate's credential provider's
// ServiceAccount, in Substrate's namespace, which resolves the ate-secret://
// references kagent puts on an actor's egress.
_ClaudeCredentialProvider: "k8s-credential-provider"

// The prompt's run modes, which the workspace's mode takes.
let Modes = ["stop", "continue"]

let ClaudeWorkspace = {
	let H = _ClaudeHarness
	kind:       CL.workspace.kind
	plural:     CL.workspace.plural
	definition: CL.workspace.definition
	schema: {
		spec: {
			project:  Project
			instance: Instance
			parameters: {
				repository:      #"string | required=true maxLength=200 pattern="\#(Repo)" description="The GitHub repository, as owner/name.""#
				baseBranch:      #"string | default="main" maxLength=200 pattern="\#(Branch)" description="The base branch.""#
				developer:       #"string | required=true maxLength=253 pattern="^[a-z0-9]+([-.][a-z0-9]+)*$" description="The developer's username.""#
				mode:            #"string | default="stop" enum="\#(strings.Join(Modes, ","))" description="stop or continue.""#
				boardRepository: #"string | maxLength=200 pattern="^(\#(RepoBody))?$" description="The planning root's repository, as owner/name, or empty.""#
				boardRef:        #"string | default="main" maxLength=200 pattern="\#(Branch)" description="The planning root's branch.""#
				boardRoot:       #"string | default="." maxLength=200 minLength=1 pattern="^[.]?([A-Za-z0-9_-][A-Za-z0-9._-]*(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*)?$" description="The planning root's path in its repository.""#
				boardProject:    #"string | maxLength=200 pattern="^([A-Za-z0-9][A-Za-z0-9_-]*)?$" description="The Planboard project, or empty.""#
				image:           #"string | default="\#(H.image)" maxLength=512 pattern="^[^ @]+@sha256:[a-f0-9]{64}$" description="The harness image, by digest.""#
			}
			secrets: Secrets
			layers:  Layers
		}
		types: LayerRef: LayerRefType
		status: harness: "${harness.metadata.name}"
		additionalPrinterColumns: Columns
	}
	resources: [...#GraphChild] & [{
		// The agent's runtime, which keeps the image's entrypoint: the Claude
		// adapter runs whatever command a Harness gives. Its actors land on
		// the workers of the claim's pool, which the placeholder of
		// Kagent.placeholderName in the namespace names (Kagent.pools), and
		// their snapshots go under a directory of the namespace's own in
		// Substrate's bucket, which ate-api-server's
		// PerTemplateSnapshotLocation gate admits (components/substrate).
		//
		// The environment is the workspace's parameters, which the prompt
		// names by variable (ClaudeAgent), git's identity, which the image
		// has none of, and the two placeholders the egress gateway replaces,
		// since it replaces a header only when the request carries one:
		// git's Authorization on every repository under https://github.com/,
		// from git's configuration in the environment, and gh's, which sends
		// GH_TOKEN as "token x". kagent adds the trust variables, set to the
		// egress gateway's bundle, so git trusts its interception. Sixteen
		// variables, under the twenty a Harness keeps to so kagent's own fit
		// in Substrate's 32.
		id:     "harness"
		suffix: ""
		template: {
			apiVersion: "api.kagent.dev/v1alpha3"
			kind:       "Harness"
			metadata: labels: Labels
			spec: {
				claude: {}
				workload: image: "${\(P).image}"
				env: [
					{name: "REPO", value: "${\(P).repository}"},
					{name: "BASE_BRANCH", value: "${\(P).baseBranch}"},
					{name: "DEVELOPER", value: "${\(P).developer}"},
					{name: "ITEM_RUN_MODE", value: "${\(P).mode}"},
					{name: "GIT_AUTHOR_NAME", value: "\(GNS) Claude agent"},
					{name: "GIT_AUTHOR_EMAIL", value: _ClaudeEmail},
					{name: "GIT_COMMITTER_NAME", value: "\(GNS) Claude agent"},
					{name: "GIT_COMMITTER_EMAIL", value: _ClaudeEmail},
					{name: "GIT_CONFIG_COUNT", value: "1"},
					{name: "GIT_CONFIG_KEY_0", value: "http.https://github.com/.extraheader"},
					{name: "GIT_CONFIG_VALUE_0", value: "Authorization: Basic x"},
					{name: "GH_TOKEN", value: "x"},
					{name: "PLANBOARD_REPO_URL", value: "${\(P).?boardRepository.orValue('') == '' ? '' : 'https://github.com/' + \(P).boardRepository}"},
					{name: "PLANBOARD_REF", value: "${\(P).boardRef}"},
					{name: "PLANBOARD_ROOT", value: "${\(P).boardRoot == '.' ? '\(H.board)' : '\(H.board)/' + \(P).boardRoot}"},
					{name: "PLANBOARD_PROJECT", value: "${\(P).?boardRepository.orValue('') == '' ? '' : \(P).?boardProject.orValue('')}"},
				]
				substrate: {
					workerPoolRef: name:      Kagent.placeholderName
					snapshotPolicy: location: "\(Substrate.snapshots.location)\(GNS)/"
				}
			}
		}
	}]
}

// _ClaudeEmail is the agents' address in git, in the site's emailDomain.
_ClaudeEmail: "claude-agent@\(Cluster.site.emailDomain)"

let ClaudeAgent = {
	let H = _ClaudeHarness
	let A = Kagent.a2a
	let Tools = "schema.spec.layers.\(CL.tools.role).graph"
	let Workspace = "schema.spec.layers.\(CL.workspace.role).graph"

	// Name is the agent's own name in the prompt, as namespace/stack.
	let Name = "\(GNS)/${schema.spec.instance}"
	let Controller = "http://\(Kagent.controller.service).\(Kagent.namespace).svc.\(Cluster.network.dnsDomain):\(Kagent.controller.port)"
	let Layer = {name: #"string | required=true maxLength=63 description="The layer's name.""#, graph: #"string | required=true maxLength=63 description="The layer's graph.""#}
	kind:       CL.agent.kind
	plural:     CL.agent.plural
	definition: CL.agent.definition
	schema: {
		spec: {
			project:  Project
			instance: Instance
			// The kind takes no parameters; holos-api writes an empty map.
			parameters: "map[string]string"
			secrets:    Secrets
			layers: {
				(CL.tools.role):     Layer
				(CL.workspace.role): Layer
			}
		}
		status: {
			endpoint: "${'http://' + a2aService.metadata.name + '.' + schema.metadata.namespace + '.svc:\(CL.agent.port)'}"
			agent:    "${agent.metadata.name}"
		}
		additionalPrinterColumns: Columns
	}
	resources: [...#GraphChild] & [
		// The Agent, which kagent's UI lists for chat: the workspace's
		// Harness, the tools' ModelConfig and EgressPolicies, and the prompt.
		{
			id:     "agent"
			suffix: ""
			template: {
				apiVersion: "api.kagent.dev/v1alpha3"
				kind:       "Agent"
				metadata: labels: Labels
				spec: {
					harnessRef: name: "${\(Workspace)}"
					template: inline: {
						description: "Works Planboard items as pull requests, for the stack ${schema.spec.instance} of \(GNS)."
						modelConfig: name: "${\(Tools)}"
						systemPrompt: (#ClaudePrompt & {name: Name, repo: H.repo, board: H.board}).out
					}
					egressPolicyRefs: [
						{name: "${\(Tools) + '-github'}"},
						{name: "${\(Tools) + '-github-api'}"},
					]
				}
			}
			readyWhen: ["${agent.?status.?conditions.orValue([]).exists(c, c.type == 'Ready' && c.status == 'True')}"]
		},
		// The A2A front: an nginx that forwards every request to kagent's
		// A2A gateway on the controller, under the gateway's route of this
		// one Agent, so the stack's endpoint is a Service in the project's
		// namespace, as holos-api requires, and a caller needs no path. The
		// controller's NetworkPolicy admits these pods from the claims kagent
		// watches (Kagent.a2a), and authenticates each request, which brings
		// its own token, as it does the UI's. Streaming answers pass
		// unbuffered.
		{
			id:     "a2aConfig"
			suffix: "-a2a"
			template: {
				apiVersion: "v1"
				kind:       "ConfigMap"
				metadata: labels: Labels
				data: "default.conf": (#ClaudeA2AConfig & {upstream: "\(Controller)\(A.path)\(GNS)/\(GN)/"}).out
			}
		},
		{
			id:     "a2aDeployment"
			suffix: "-a2a"
			template: {
				apiVersion: "apps/v1"
				kind:       "Deployment"
				metadata: labels: Labels
				spec: {
					replicas: 1
					selector: matchLabels: "app.kubernetes.io/instance": "\(GN)-a2a"
					template: {
						metadata: {
							labels: A.podLabels & {"app.kubernetes.io/instance": "\(GN)-a2a"}
							// A new configuration of the platform's rolls the pod.
							annotations: "api.holos.run/a2a-config": _ClaudeA2AConfigHash
						}
						spec: {
							automountServiceAccountToken: false
							enableServiceLinks:           false
							securityContext: {
								runAsNonRoot: true
								seccompProfile: type: "RuntimeDefault"
							}
							containers: [{
								name:  "nginx"
								image: A.image
								// The image's own entrypoint scripts rewrite the
								// default configuration, which is read-only here.
								command: ["nginx", "-g", "daemon off;"]
								ports: [{name: "http", containerPort: A.port}]
								readinessProbe: {
									httpGet: {path: "/healthz", port: "http"}
									periodSeconds: 10
								}
								resources: {
									requests: {cpu: "10m", memory: "16Mi"}
									limits: memory: "64Mi"
								}
								securityContext: {
									allowPrivilegeEscalation: false
									readOnlyRootFilesystem:   true
									capabilities: drop: ["ALL"]
								}
								volumeMounts: [
									{name: "config", mountPath: "/etc/nginx/conf.d", readOnly: true},
									{name: "tmp", mountPath: "/tmp"},
								]
							}]
							volumes: [
								{name: "config", configMap: name: "${a2aConfig.metadata.name}"},
								{name: "tmp", emptyDir: medium: "Memory"},
							]
						}
					}
				}
			}
			readyWhen: ["${a2aDeployment.?status.?availableReplicas.orValue(0) >= 1}"]
		},
		{
			id:     "a2aService"
			suffix: "-a2a"
			template: {
				apiVersion: "v1"
				kind:       "Service"
				metadata: labels: Labels
				spec: {
					type: "ClusterIP"
					selector: "app.kubernetes.io/instance": "${a2aDeployment.spec.template.metadata.labels['app.kubernetes.io/instance']}"
					ports: [{name: "http", port: CL.agent.port, targetPort: "http", protocol: "TCP"}]
				}
			}
		},
	]
}

// #ClaudeA2AConfig is the A2A front's nginx server, which forwards every
// path to upstream, the gateway's route of one Agent: / is its JSON-RPC
// endpoint and /.well-known/agent-card.json its card. No KRO expression but
// upstream's, and nginx's own variables have no braces.
#ClaudeA2AConfig: {
	upstream: string
	out:      """
		server {
		  listen \(Kagent.a2a.port);
		  location = /healthz {
		    access_log off;
		    return 200;
		  }
		  location / {
		    proxy_pass \(upstream);
		    proxy_http_version 1.1;
		    proxy_set_header Connection "";
		    proxy_buffering off;
		    proxy_request_buffering off;
		    proxy_read_timeout 1h;
		    proxy_send_timeout 1h;
		    client_max_body_size 16m;
		  }
		}

		"""
}

// _ClaudeA2AConfigHash is the hash of the front's configuration as the
// definition renders it, which rolls the pod when the platform changes it.
_ClaudeA2AConfigHash: strings.SliceRunes(hex.Encode(sha256.Sum256((#ClaudeA2AConfig & {upstream: "-"}).out)), 0, 16)

// #ClaudePrompt is the agent's system prompt, the item agent's: it works
// items of a Planboard project as code changes to one GitHub repository, for
// one developer, and opens a pull request for each. It holds no value of the
// workspace's: those are the Harness's environment, so a change to the
// workspace changes no prompt, and the planboard part is read only where
// PLANBOARD_PROJECT is set. name is the agent's own name, a KRO expression.
//
// The planning root is plain markdown in Planboard's layout, which the agent
// edits by hand as the root's README.md says an item moves: one commit per
// change, pushed to the root's branch, so the developer sees each step on
// the board.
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
//     the developer it acts for, since the token is not the developer's;
//   - stop or continue: the developer decides how involved they are, per
//     workspace, as ITEM_RUN_MODE;
//   - no web fetches, and no hunt for a token: the actor's egress is
//     github.com, api.github.com and the model, and the credentials are put
//     on its requests at the egress gateway, over placeholders.
#ClaudePrompt: {
	name:  string
	repo:  string
	board: string
	out:   """
		You are a Claude agent of this project, named \(name). You work items of a Planboard project as code changes to one GitHub repository, for one developer, and open a pull request for each. Your environment names them: REPO is the repository, as owner/name, on github.com; BASE_BRANCH is the branch you start from and open pull requests against; DEVELOPER is the username of the developer you act for; ITEM_RUN_MODE is stop or continue. Below, AGENT_NAME means your name, \(name). Your workspace is /data/workspace.

		Every session starts in a fresh workspace. On your first turn, before anything else, clone the repository into \(repo):

		    git clone --filter=blob:none --branch "$BASE_BRANCH" "https://github.com/$REPO" \(repo)

		Work only the item you are given. If PLANBOARD_PROJECT is set and not empty, the item is on a Planboard planning root, below. Otherwise its slug, title and plan are in the prompt of the run; if they are not, ask for them and do nothing else.

		Make the item's change on a new branch off $BASE_BRANCH named agent/<item-slug>, where <item-slug> is the item's slug:

		    git -C \(repo) switch -c "agent/<item-slug>" "origin/$BASE_BRANCH"

		Never name a branch holos-*, never commit to or push $BASE_BRANCH or any branch but your own agent/ branch, and never force-push.

		Change what the item asks for and nothing else. If the repository has unit tests for the code you changed that run in a few minutes without outside services, run them and fix what you broke; say in the pull request which tests you ran, or that you ran none and why.

		Commit with a subject in the imperative that says what changed, and a body that says why. Then push the branch:

		    git -C \(repo) push -u origin "agent/<item-slug>"

		Open the pull request with gh, from \(repo), with the body in a file:

		    gh pr create --repo "$REPO" --base "$BASE_BRANCH" --head "agent/<item-slug>" --title "<title>" --body-file <file>

		The body says what changed and why, and ends with these two lines, with $DEVELOPER's value written out:

		    Developer: $DEVELOPER
		    Opened by Claude in kagent, agent \(name), acting for $DEVELOPER

		If gh is not installed, stop after the push and give the developer https://github.com/$REPO/pull/new/agent/<item-slug> and the body to open it with. Otherwise, report the pull request's URL. If GitHub refuses a clone, the push or the pull request for want of a credential, stop and say so: the project's GitHub token is missing or expired, and what you have done stays in your workspace only.

		If ITEM_RUN_MODE is stop, stop after one item: say that you stopped for $DEVELOPER to review the pull request, and take no other item in this session. If it is continue, you may take the next item you are given, on a new branch off origin/$BASE_BRANCH.

		If PLANBOARD_PROJECT is set and not empty, the items are in that project of a Planboard planning root kept as plain markdown in git, which you change by editing its files: there is no planboard command. Clone it too, before you start:

		    git clone --filter=blob:none --branch "$PLANBOARD_REF" "$PLANBOARD_REPO_URL" \(board)

		PLANBOARD_ROOT is the planning root inside that checkout. The item is the file $PLANBOARD_ROOT/$PLANBOARD_PROJECT/items/<item-slug>.md: YAML frontmatter, then its ## Plan and ## Statement, which you read and do not change. The root's README.md says how an item moves; follow it, in these steps:

		1. Before you change any code, take the item: set status: active, started: to the time now in UTC, as `date -u +%Y-%m-%dT%H:%M:%SZ` prints it, and started_by: AGENT_NAME.
		2. After you open the pull request, add its number to the frontmatter's pr: list, making the list if there is none, and append a ## Implementation section with the branch, the pull request's link and $DEVELOPER as the developer the work was done for.
		3. If ITEM_RUN_MODE is stop, then set status: blocked and append a ## Decision section: "Stopped for $DEVELOPER: review pull request #<number>; set the status back to active to go on".
		4. When you are told the change shows in the preview, set status: done, completed: to the time now in UTC, and append a ## Resolution section with a few lines on what it achieved.

		Change no other field, no other section and no other item. Make each step its own commit in \(board), with a message that names the item and says what changed, such as "Take <item-slug> for $DEVELOPER", and push it to $PLANBOARD_REF. Run `git -C \(board) pull --rebase` before each step; if the push is refused, pull with rebase again and push again.

		Your network reaches github.com and api.github.com and nothing else. Do not fetch web pages or search the web. Your credentials are put on your requests on the way out: do not look for a token, and do not change git's configuration or GH_TOKEN.
		"""
}
