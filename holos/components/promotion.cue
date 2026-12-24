package holos

import "strings"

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
	// The two are the per-cluster artifacts cmd/render pushes (artifacts,
	// below): a new artifact needs its repository here first.
	repositories: [artifacts.components, artifacts.apps]

	// artifacts are the repositories of cmd/render's two artifacts of a
	// cluster, in each organization: components, every file of the cluster's
	// render but its Applications and AppProjects, and apps, those, which
	// name the components artifact by digest (Sync, below).
	artifacts: {
		components: "components"
		apps:       "apps"
	}

	// root is the root Application, which syncs the apps artifact from
	// trusted at a digest. Bootstrap applies it and Kargo moves it, so no
	// render of the artifacts holds it (Sync.root); it keeps the git root's
	// name, argocd-apps, so the cutover from git orphans nothing and the
	// committed render's git root, which keeps the name, is the way back
	// (docs/bootstrap-and-break-glass.md).
	root: "argocd-apps"

	// kargo is the cluster's own Kargo Project that promotes its apps
	// artifact into the root (cut-marina-over-to-its-trusted-artifact): a
	// Warehouse on trusted's apps repository, and one Stage, named after the
	// cluster, that promotes each new Freight into the root by digest, on
	// its own unless the cluster promotes only by hand
	// (#Cluster.promotion.autoPromote).
	// The kargo component renders them, into the components artifact. The
	// root carries the annotation authorized, which lets the Stage alone
	// move it.
	kargo: {
		project:   "\(Brand.slug)-promotion"
		warehouse: artifacts.apps
		stage:     Cluster.name
		// image is the apps artifact as the Warehouse names it, without the
		// oci:// scheme the root's repoURL has.
		image: "\(Quay.host)/\(trusted)/\(artifacts.apps)"
		// tags are the tags the Warehouse considers: cmd/render's whole
		// form (artifactTag), the 8-digit commit count, the commit time and
		// 12 hex digits of the commit, which sort in commit order, and a
		// render with a site directory's, which adds the site's 8-digit
		// count after a dot and 12 hex digits of the site commit after a
		// hyphen, and sorts after the same distro commit's plain tag. Not
		// the sha256-<digest> tags a cosign or oras copy can leave, which
		// would sort after every real one, nor a hand-made tag such as
		// 99999999-x. The expression admits any
		// tag of that form in trusted, attested or not: the attestation is
		// checked before the sync instead (policy, below), so an unattested
		// tag becomes Freight whose Promotion is refused
		// (docs/promotion-registry.md).
		tags: "^[0-9]{8}(\\.[0-9]{8})?-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{12}(-[0-9a-f]{12})?$"
		// below is every tag whose commit count is below the cluster's
		// floor (#Cluster.promotion.floor), rendered before the check
		// refused, which the Warehouse ignores: one alternative for each
		// nonzero digit of the floor, the floor's digits before it, a smaller
		// digit there, and any digits after, then the hyphen of a plain tag
		// or the dot of a site's. With no floor, none.
		if Cluster.promotion.floor != _|_ {
			let F = Cluster.promotion.floor
			let Smaller = {"1": "0", "2": "[01]", "3": "[0-2]", "4": "[0-3]", "5": "[0-4]", "6": "[0-5]", "7": "[0-6]", "8": "[0-7]", "9": "[0-8]"}
			below: "^(" + strings.Join([for i, D in strings.Split(F, "") if D != "0" {
				strings.SliceRunes(F, 0, i) + Smaller[D] + "[0-9]{\(7-i)}"
			}], "|") + ")[-.]"
		}
		authorized: "kargo.akuity.io/authorized-stage": "\(project):\(stage)"

		// receiver is where the cluster's Quay posts each push to trusted's
		// apps repository, so the Warehouse looks at once and not at its
		// next poll: a receiver named name in the ProjectConfig, on Kargo's
		// external webhooks server (Kargo.externalWebhooks).
		//
		// Kargo serves it at a path it makes from the Project's name, the
		// receiver's name and a secret, their SHA-256 in hex (Kargo v1.12.8,
		// pkg/webhook/external/receiver.go, buildWebhookPath, which warns
		// against changing it). Quay signs nothing, so the URL is the
		// credential. The secret is generated in Quay's namespace, in
		// secret.name, and the quay component makes the URL from it, in
		// url.name, by the template urlTemplate, which the Repository reads;
		// the kargo component copies the secret into the Project's
		// namespace, where Kargo makes the same path from it.
		receiver: {
			name: "quay"
			secret: {
				name: "kargo-receiver"
				key:  "secret"
			}
			url: {
				name: "kargo-receiver-url"
				key:  "url"
			}
			urlTemplate: "https://\(Kargo.externalWebhooks.host)/quay/{{ printf \"%s%s%s\" \"\(project)\" \"\(name)\" .\(secret.key) | sha256sum }}"
		}
	}

	// policy is the check before the sync (the Attested_Promotion planning
	// project, items 11 and 12): two policies, which the kyverno component
	// renders on a cluster that promotes, so that an Application on the
	// cluster syncs only a digest in trusted that the worker or break-glass
	// attested for the cluster (docs/promotion-registry.md, Who can push to
	// trusted).
	//
	//   - sources, a ValidatingAdmissionPolicy, in the API server, with no
	//     network: every source of every Application is one of the two
	//     trusted repositories at a digest, an operation syncs nothing else,
	//     and only Kargo's controller (the root) or Argo CD's application
	//     controller (every other platform Application), and
	//     system:masters, change a platform Application's spec. It holds
	//     when Kyverno and Quay are down.
	//   - attested, a Kyverno ImageValidatingPolicy, in Kyverno's webhook,
	//     which the API server calls only when an Application is created or
	//     its spec changes: each digest has an SLSA v1 provenance
	//     attestation from a key in AttestationKeys that names the cluster
	//     and the artifact.
	//   - guard, a ValidatingAdmissionPolicy that keeps the check itself:
	//     Kyverno's Deployment, its configuration and credential, the
	//     policies.kyverno.io objects, the two CRDs, the kyverno and argocd
	//     namespaces, and the Applications argocd-apps and kyverno change
	//     only through Argo CD's application controller, which syncs attested
	//     content, or system:masters; Kyverno's replicas stay at one or more.
	//
	// enforce is whether both refuse (Deny, and the webhook fails closed),
	// or only warn and record (Warn and Audit, and the webhook is ignored
	// when it fails). They were first rolled out with false, so that the
	// promotion that delivered them could not be refused by them, and
	// turned to true once a promotion had passed them (distro #365 and the
	// change after it). Each cluster sets it (#Cluster.promotion), so a
	// cluster that starts to promote later takes the check the same way.
	policy: {
		sources:  "trusted-application-sources"
		attested: "trusted-artifacts-attested"
		enforce:  Cluster.promotion.enforce
		guard:    "kyverno-guard"
		// The writers the identity rule admits to a platform Application's
		// spec, by user name, beside system:masters, which is break-glass:
		// Kargo's controller to the root, which nothing else manages, and
		// Argo CD's application controller to every other one, which it
		// syncs from the root's attested artifact.
		rootWriters: [Kargo.controller.user]
		applicationController: ArgoCD.applicationController.user
		platformWriters: [applicationController]
		// The writers the guard admits beside them: Kubernetes' storage
		// version migrator, which rewrites an object unchanged when a
		// StorageVersionMigration asks it to.
		guardWriters: [for W in platformWriters {W}, "system:serviceaccount:kube-system:storage-version-migrator-controller"]
		// The holos-controller writes trusted+sync's credential into
		// Kyverno's namespace (organizations, below).
		robotWriter: "system:serviceaccount:\(PlatformController.namespace):\(PlatformController.name)-manager"
	}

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
	//     trusted/, Kargo's for every Warehouse, from the chart's shared
	//     namespace, which every Project's Warehouses read, and Kyverno's,
	//     to read the attestations the check before the sync verifies.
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
					// Kargo's, in the platform's own Project's namespace,
					// so no other Project reads it, or in the chart's shared
					// namespace until the cluster has moved
					// (#Cluster.promotion.kargoCredential).
					if Cluster.promotion.kargoCredential != "project" {namespace: Kargo.sharedNamespace, format: "Kargo"},
					if Cluster.promotion.kargoCredential != "shared" {namespace: Promotion.kargo.project, format: "Kargo"},
					// Kyverno's, for the policy that checks each
					// Application's digest (policy, above), which reads
					// credentials only in Kyverno's own namespace.
					{namespace: Kyverno.namespace},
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
//
// wave is the grant's sync wave: before the rest of its component, unless the
// component makes the namespace itself at a later one.
#RobotGrant: {
	wave: int | *-1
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
			annotations: "argocd.argoproj.io/sync-wave": "\(wave)"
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

// Sync is where this cluster's Applications sync from, and what its
// AppProjects allow. argocd-apps reads it for the platform's, and
// components/project for a claim's.
//
// A render with no componentsDigest (argocd.cue), render.sh's and CI's, syncs
// from the cluster's git source, #Cluster.source: each Application syncs its
// directory of the committed render, holos/deploy/clusters/<cluster>/..., at
// the source's branch, its AppProject allows that repository alone and
// requires its signing keys, and the render holds the root Application,
// argocd-apps' own.
//
// cmd/render's second pass on a cluster that promotes, with the digest of the
// components artifact it pushed in its first, syncs from that artifact in the
// cluster's trusted organization, where the promote step copies it
// (Promotion): each Application syncs its directory in the artifact, the same
// path below clusters/<cluster>/, at the digest. An AppProject allows only the
// trusted repositories: a claim's the components artifact, and the platform's
// the apps artifact too, which the root Application syncs. It requires no
// signing keys, since Argo CD checks none on an OCI source; the promote step's
// gates take their place. The render holds no root Application: bootstrap
// applies it, and Kargo moves it to each apps artifact, which a rendered root
// with selfHeal would undo.
Sync: {
	oci: Promotion.enabled && componentsDigest != ""

	if !oci {
		repoURL:        Cluster.source.repoURL
		targetRevision: Cluster.source.targetRevision
		sourceRepos: [repoURL]
		claimSourceRepos: [repoURL]
		signingKeys: Cluster.source.signingKeys
		root:        true
	}
	if oci {
		let Trusted = "oci://\(Quay.host)/\(Promotion.trusted)"
		repoURL:        #OCIRepoURL & "\(Trusted)/\(Promotion.artifacts.components)"
		apps:           #OCIRepoURL & "\(Trusted)/\(Promotion.artifacts.apps)"
		targetRevision: componentsDigest
		sourceRepos: [repoURL, apps]
		claimSourceRepos: [repoURL]
		signingKeys: {}
		root: false
	}

	// #Path is the path in the source of a directory of the cluster's render,
	// named by its path in deploy/, such as clusters/<cluster>/components/<name>.
	#Path: {
		deploy: strings.HasPrefix("clusters/\(Cluster.name)/")
		if !oci {path: "holos/deploy/\(deploy)"}
		if oci {path: strings.TrimPrefix(deploy, "clusters/\(Cluster.name)/")}
	}
}
