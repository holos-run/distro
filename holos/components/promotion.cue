package holos

// Promotion names the two Quay organizations a cluster that promotes by
// digest keeps in its own Quay (the Attested_Promotion planning project,
// interview Q3): candidates, where the render worker pushes what it renders,
// and trusted, where only the worker's promote step copies what passed the
// gates, and which the cluster's Kargo and Argo CD read. The quay component
// makes both as holos-controller Organizations with their robots, and
// docs/promotion-registry.md is the runbook for the tokens.
//
// Every repository in both is private: each is a Repository record with
// visibility private (repositories, below), since a robot cannot make one by
// pushing, so the anonymous pull that FEATURE_ANONYMOUS_ACCESS allows for the
// demo organization is refused here. CREATE_PRIVATE_REPO_ON_PUSH
// (components/quay) covers a repository a person makes by pushing.
Promotion: {
	// enabled is whether the cluster promotes from its trusted organization:
	// it runs Quay and names kargo, which watches trusted.
	enabled: Quay.enabled && Takes.kargo

	// worker is the render worker's platform namespace on the build cluster,
	// shipyard (render-worker-and-workflow, interview Q17). The worker holds
	// the push tokens, so it is not a claim's namespace; the <slug>- prefix
	// keeps it from every claim (Projects.reserved). Its copies of a target
	// cluster's tokens are named <cluster>-<organization>-<robot>, copied by
	// hand (docs/promotion-registry.md).
	worker: namespace: "\(Brand.slug)-render"

	// tokens is the namespace on this cluster the controller writes the
	// worker's and break-glass's tokens to, the management project, which
	// only the platform's owners read. Nothing in the cluster reads them:
	// the runbook copies the worker's to shipyard, and break-glass reads its
	// own from here.
	tokens: namespace: SecretsManager.platform.namespace

	candidates: "candidates"
	trusted:    "trusted"

	// repositories are the repositories in each of the two, declared as
	// holos-controller Repositories, private: the robots cannot make one.
	// Quay makes a repository on push only for a user who may create
	// repositories in the organization, which a robot is only through a
	// team, and the controller puts its robots in no team, so a push robot's
	// push to a repository that does not exist is refused. The robots get
	// their roles on each from the controller's grant on the repository and
	// the organization's default permissions.
	// The two are the per-cluster artifacts cmd/render pushes, the
	// components artifact and the apps artifact that names it by digest
	// (cmd-render-renders-two-reproducible-artifacts-per-cluster): a new
	// artifact needs its repository here first.
	repositories: ["components", "apps"]

	// organizations are the two, by name, with their robots, each by its
	// short name: Quay names it <organization>+<name>. Each robot holds its
	// role on every repository in the organization: the controller grants it
	// on each repository that exists, and an organization default permission
	// gives it on each one made later. Each Secret is named
	// <organization>-<robot>. The controller's ownership marker,
	// <organization>+holos-owner, is beside them, with no repository
	// permissions.
	//
	//   - candidates+render pushes the render worker's artifacts.
	//   - candidates+promote pulls them for the promote step's gates and copy.
	//   - trusted+promote pushes, and only the worker's promote step uses it.
	//   - trusted+sync pulls: Argo CD's credential for every OCI source under
	//     trusted/, and Kargo's for every Warehouse, from the chart's shared
	//     namespace, which every Project's Warehouses read.
	//   - candidates+breakglass and trusted+breakglass push for break-glass,
	//     run by hand from a laptop (interview Q16): separate from the
	//     worker's, so the worker's trusted push robot is the worker's alone,
	//     and Quay's logs tell the two apart. Their tokens stay on this
	//     cluster and are never copied to shipyard.
	organizations: {
		(candidates): robots: {
			render: role:     "write"
			promote: role:    "read"
			breakglass: role: "write"
		}
		(trusted): robots: {
			promote: role:    "write"
			breakglass: role: "write"
			sync: {
				role: "read"
				secrets: [
					{namespace: ArgoCD.namespace, format: "ArgoCD"},
					{namespace: Kargo.sharedNamespace, format: "Kargo"},
				]
			}
		}
	}

	organizations: [ORG=string]: robots: [ROBOT=string]: {
		name: ROBOT
		role: "read" | "write"
		// secrets are one DockerConfigJSON Secret in tokens.namespace unless
		// the robot names its own.
		secrets: *[{namespace: tokens.namespace}] | [...]
		secrets: [...{
			namespace: string
			name:      "\(ORG)-\(ROBOT)"
			format:    *"DockerConfigJSON" | "ArgoCD" | "Kargo"
		}]
	}
}

// #RobotGrant is the security.holos.run ReferenceGrant that lets an
// Organization in Quay's namespace write one robot Secret, secret, into its
// namespace, by that one name. A to entry without a name would let it write
// any Secret there.
#RobotGrant: {
	secret: {
		namespace: string
		name:      string
		...
	}
	grant: {
		apiVersion: "security.holos.run/v1alpha1"
		kind:       "ReferenceGrant"
		metadata: {
			name:      secret.name
			namespace: secret.namespace
			annotations: "argocd.argoproj.io/sync-wave": "-1"
		}
		spec: {
			from: [{
				group:     "quay.holos.run"
				kind:      "Organization"
				namespace: Quay.namespace
			}]
			to: [{
				group: ""
				kind:  "Secret"
				name:  secret.name
			}]
		}
	}
}
