package holos

import "list"

// #ClaudeAgent is a claim's agent on kagent's Claude harness, the kagent half
// of a product that runs one: Planboard's planning agent
// (components/product-planboard) and the item agent
// (components/product-item-agent). The product's component fills in what is
// its own, the image, the environment, the Secrets, the models, the template
// and the egress, and renders resources into its platform bucket, since none
// of it is the owner's to change in git:
//
//	(#ClaudeAgent & {
//		project: CLAIM
//		class:   Read.claim.runtime.sandboxClass
//		labels:  Labels
//		...
//	}).resources
//
// kagent runs the agent's actors in the atespace of the agent's namespace, the
// claim's, which project-<claim> makes, and only gets an atespace that exists
// (kagent's go/core/internal/substrate/actor_template.go and client.go). The
// controller watches the namespace because kagent's values list it
// (Kagent.claims, components/kagent).
//
// The names here are fixed per claim: the Harness claude, the placeholder
// WorkerPool <class> in the claim's namespace and the pool <class>-<claim> in
// ate-workers. So a claim takes at most one product that runs a Claude agent.
//
// Every object here is rendered and healed by Argo CD, so neither kubectl nor
// Argo CD lets the owner point the agent at another image, model or pool.
// kagent's API still lets anyone it admits create Harnesses and
// EgressPolicies of their own in a watched namespace (README.md, The agent;
// security-a-kagent-user-can-send-a-bound-claims-secrets-to).
#ClaudeAgent: {
	// project is the claim's name: the namespace of everything but the pool,
	// and the atespace kagent runs the agent's actors in.
	project: string
	// class is the sandbox class the claim's runtime asks for
	// (#Project.runtime). The product's component has already checked that
	// this cluster runs it (claimSandboxClasses, collections.cue).
	class: string
	// labels are on every object.
	labels: [string]: string

	// harness is the Harness every Agent here runs on: its name, the image,
	// by digest, which the controller requires of an image, and its env,
	// literal values on the actor's container, which the Claude harness
	// passes on to claude and so to every command it runs. An AgentTemplate
	// has no env, so this is how a binding's values reach the agent. kagent
	// refuses names the Claude harness owns and the trust variables, and adds
	// those itself: GIT_SSL_CAINFO and SSL_CERT_FILE among them, set to the
	// egress gateway's bundle at /run/kagent/egress/trust-bundle.pem
	// (actor_template.go, egressTrustEnvironment), so git and any Go client
	// trust the gateway's https interception with nothing set here.
	//
	// Substrate refuses an ActorTemplate with more than 32 environment
	// variables, and kagent adds at least nine of its own to the Harness's
	// when it compiles one: the six trust variables, SSL_CERT_DIR, its
	// bootstrap descriptor and the service version (actor_template.go,
	// ActorTemplateForRevision). Past the limit kagent fails the Agent, not
	// the render, so the render holds env to #MaxHarnessEnv entries, which
	// leaves kagent room for a few more of its own: a Harness with more fails
	// here, list.MaxItems naming the bound.
	harness: {
		name:  string | *"claude"
		image: string
		env: [...{name: string, value: string}] & list.MaxItems(#MaxHarnessEnv)
	}

	// secrets are the Secrets in the claim's namespace the credential provider
	// may get, by name, and nothing else there. Each leaves the cluster only on
	// a request an egress policy sends to the host that policy names.
	// credentialReader names the Role and the RoleBinding that grant it.
	secrets: [string, ...string]
	credentialReader: string

	// modelSecret is the Secret, one of secrets, that holds the model key
	// under Kagent.modelKey, ANTHROPIC_API_KEY. kagent puts the key on the
	// actor's requests to api.anthropic.com at the egress gateway, as an
	// ate-secret:// reference to this namespace, which the credential
	// provider resolves through the Role, so it never enters the sandbox. The
	// key is the claim's: the credential provider authorizes by atespace and
	// namespace and not by destination, so a platform key shared to the claim
	// could be sent anywhere by its owner.
	modelSecret: string

	// models are the agents, by the name of the ModelConfig, the
	// AgentTemplate and the Agent of each, since modelConfig is a field of
	// the template.
	models: [string]: {
		model:       string
		description: string
	}

	// template is what every AgentTemplate shares: the system prompt, which
	// kagent passes to Claude Code as --append-system-prompt-file, after
	// Claude Code's own, and any plugins.
	template: {...}

	// egress are the agent's EgressPolicies, by name, each its destinations,
	// beside the egress kagent infers from the model and gives every actor
	// for the controller. Every Agent names them all, in this order. A
	// destination with authentication replaces a header the request already
	// carries, so the client in the sandbox sends a placeholder.
	egress: [string]: [...{...}]

	// pool is the pool of the class that the claim's pools copy: the
	// platform's gVisor pool, or the microVM class's test pool, each in
	// ate-workers (Substrate.workerPool and Substrate.microvm.workerPool,
	// substrate.cue). Its name is the class's, so the claim's pool in
	// ate-workers is <class>-<claim> and the placeholder in the claim's
	// namespace <class>. Only its name and spec are read: the test pool's
	// holos.run/worker-pool label, which a template selects it by, stays off
	// the claim's copy. default is whether the class is the platform pool's,
	// gvisor, which every claim had before the field.
	pool: {
		gvisor:  Substrate.workerPool
		microvm: Substrate.microvm.workerPool
	}[class]
	default: class == Substrate.workerPool.sandboxClass

	let Project = project
	let Class = class
	let Labels = labels
	let Runtime = harness
	let Secrets = secrets
	let Reader = credentialReader
	let ModelSecret = modelSecret
	let Models = models
	let Template = template
	let Egress = egress
	let Pool = pool
	let Default = default

	resources: #Resources & {
		// The credential provider resolves the actors' ate-secret://
		// references in the claim's namespace (the substrate component's
		// namespace policy), and may get these Secrets by name and nothing
		// else there, as in kagent's. get is its one call.
		Role: (Reader): {
			metadata: {
				namespace: Project
				labels:    Labels
			}
			rules: [{
				apiGroups: [""]
				resources: ["secrets"]
				resourceNames: Secrets
				verbs: ["get"]
			}]
		}
		RoleBinding: (Reader): {
			metadata: {
				namespace: Project
				labels:    Labels
			}
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "Role"
				name:     Reader
			}
			subjects: [{
				kind:      "ServiceAccount"
				name:      "k8s-credential-provider"
				namespace: Substrate.namespace
			}]
		}

		// The agent's runtime. It keeps the image's entrypoint, which the
		// Claude adapter runs whatever command a Harness gives. Its actors
		// land on the workers of <class>-<claim> (below), and their snapshots
		// go under a directory of the claim's own in Substrate's bucket, which
		// ate-api-server's PerTemplateSnapshotLocation gate admits
		// (components/substrate).
		Harness: (Runtime.name): {
			metadata: {
				namespace: Project
				labels:    Labels
			}
			spec: {
				claude: {}
				workload: image: Runtime.image
				env: Runtime.env
				substrate: {
					workerPoolRef: name:      Pool.name
					snapshotPolicy: location: "\(Substrate.snapshots.location)\(Project)/"
				}
			}
		}

		// The Harness's workerPoolRef is a local reference, and the
		// controller reads the pool's sandbox class from the WorkerPool of
		// that name in the Harness's namespace, reporting WorkerPoolNotFound
		// without one, as for kagent's own (components/kagent). This one
		// exists to be found: the name and class of the claim's class's pool
		// (pool), no workers, and no kagent.dev labels, so no actor selects a
		// worker of it. ate-controller still makes its worker Deployment, at
		// 0, and an unused ateworker ServiceAccount. Under microvm it also
		// takes the test pool's node selector, the class's admin label, which
		// holos/rendertest holds every pool of the class to, a placeholder
		// too; on gvisor it has none, as before the field.
		WorkerPool: (Pool.name): {
			metadata: {
				namespace: Project
				labels:    Labels
			}
			spec: {
				replicas:       0
				workerImage:    Pool.spec.workerImage
				sandboxClasses: Pool.spec.sandboxClasses
				if Class == Substrate.microvm.sandboxClass {
					template: nodeSelector: Pool.spec.template.nodeSelector
				}
			}
		}

		// The workers the agent's actors run on. kagent selects workers by
		// two labels, the Harness's pool name and the Harness's namespace,
		// and Substrate matches them across every worker in the cluster
		// (actor_template.go, workerSelectorForPool). The platform pool's
		// carry kagent's namespace, and a label has one value, so the claim
		// gets a pool of its own: the spec of its class's pool (pool),
		// beside it in its privileged namespace, labeled for the claim, and
		// so <class>-<claim>, gvisor-<claim> by default. A microvm copy
		// selects the class's admin label, as the test pool does, but
		// carries none of that pool's labels, so a template that selects the
		// test pool by holos.run/worker-pool does not land on the claim's
		// workers. It also keeps the claim's agent sessions off another
		// claim's workers; an actor whose template has no worker selector
		// can still land on any pool's. Workers in the claim's own namespace
		// would need it privileged.
		WorkerPool: "\(Pool.name)-\(Project)": {
			metadata: {
				namespace: Pool.namespace
				labels: Labels & {
					"kagent.dev/worker-pool-name":      Pool.name
					"kagent.dev/worker-pool-namespace": Project
				}
			}
			spec: Pool.spec
			// The copy takes the platform pool's replicas and resources.
			// Where sizing.gvisorWorkerMemory gives each platform worker more
			// than half a node, as on marina, the copy's workers would find no
			// node with room and stay Pending, so the render refuses a gVisor
			// claim there, with this field's conflict, until the copy is sized
			// of its own.
			if Default && Cluster.sizing.gvisorWorkerMemory != _|_ {
				spec: gvisorClaimPoolCopiesPlatformWorkerMemory: true & false
			}
		}

		for NAME, M in Models {
			ModelConfig: (NAME): {
				metadata: {
					namespace: Project
					labels:    Labels
				}
				spec: {
					provider:        "Anthropic"
					model:           M.model
					apiKeySecret:    ModelSecret
					apiKeySecretKey: Kagent.modelKey
				}
			}
		}

		// One AgentTemplate per model, since the model is the template's;
		// the rest is template.
		for NAME, M in Models {
			AgentTemplate: (NAME): {
				metadata: {
					namespace: Project
					labels:    Labels
				}
				spec: Template & {
					description: M.description
					modelConfig: name: NAME
				}
			}
		}

		// The Agents, which kagent's UI lists for chat: each its template on
		// the Harness, with the egress policies.
		for NAME, _ in Models {
			Agent: (NAME): {
				metadata: {
					namespace: Project
					labels:    Labels
				}
				spec: {
					harnessRef: name: Runtime.name
					template: ref: name: NAME
					egressPolicyRefs: [for E, _ in Egress {name: E}]
				}
			}
		}

		for NAME, DESTINATIONS in Egress {
			EgressPolicy: (NAME): {
				metadata: {
					namespace: Project
					labels:    Labels
				}
				spec: destinations: DESTINATIONS
			}
		}
	}
}

// #MaxHarnessEnv is the most environment variables a #ClaudeAgent's Harness
// may set, of Substrate's 32 per ActorTemplate, which kagent shares
// (#ClaudeAgent.harness).
#MaxHarnessEnv: 20
