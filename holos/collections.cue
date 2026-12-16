package holos

import (
	"list"
	"strings"

	bnd "go.holos.run/distro/holos/bindings"
	ppl "go.holos.run/distro/holos/people"
	prod "go.holos.run/distro/holos/products"
	proj "go.holos.run/distro/holos/projects"
)

// collections.cue binds the ProjectClaim collection (projects/), the people
// collection (people/), the product collection (products/) and the collection
// of bindings (bindings/) into the root of package holos. CUE loads only
// root-level holos/*.cue files as ancestors of the platform and of each
// component, so a collection, which is a package of its own in a subdirectory,
// is visible to them only through this import. The registry (registry.cue)
// adds a component per claim from here, clusterProjects, below, is which
// claims each cluster takes, the project component (components/project)
// renders each on those clusters, and holos-authenticator's allowlist
// (components/holos-authenticator.cue) reads the owners' groups and usernames
// from the definitions below. clusterPeople, below, is which people each
// cluster has, and keycloak-realm renders a User for each. Nothing here gives a
// person a group or a place on the allowlist: a group is a claim's, for its
// owners, editors and viewers, and a place on the allowlist a claim's for its
// owners alone. A binding binds products to a claim: the registry adds a
// component per binding and product (productBindings, below), bindingValues is
// its values as the product's schema resolves them, clusterBindings is which
// bindings each cluster takes, and the product's component
// (components/product-<product>) renders each on those clusters.
//
// Only what the platform needs is here: the platform instance loads the
// root files and platform/, not components/*.cue, so Keycloak, Quay and the
// other definitions there are out of its reach. The checks that need them,
// which names a claim may not take, are Projects' (components/project.cue),
// which every project component's render evaluates.

// projects is the collection, keyed by project name.
projects: proj.projects

// people is the collection, keyed by email.
people: ppl.people

// products is the collection, keyed by name.
products: prod.products

// bindings is the collection, keyed by name.
bindings: bnd.bindings

// #ClusterSelected is whether selector selects a cluster with labels, by
// Kubernetes' rules: every requirement holds, so {} selects every cluster;
// NotIn holds of a cluster without the key, as DoesNotExist does.
#ClusterSelected: {
	selector: proj.#ClusterSelector
	labels:   proj.#Labels

	let Keys = [for K, _ in labels {K}]
	let Pairs = [for K, V in labels {"\(K)=\(V)"}]

	// unmet are the requirements that do not hold, by key.
	unmet: [
		for K, V in selector.matchLabels
		if !list.Contains(Pairs, "\(K)=\(V)") {K},

		for R in selector.matchExpressions
		let Found = len([
			if R.values != _|_ for V in R.values
			if list.Contains(Pairs, "\(R.key)=\(V)") {V},
		]) > 0
		let Holds = {
			In:           Found
			NotIn:        !Found
			Exists:       list.Contains(Keys, R.key)
			DoesNotExist: !list.Contains(Keys, R.key)
		}
		if !Holds[R.operator] {R.key},
	]
	selected: len(unmet) == 0
}

// clusterProjects are the claims each cluster takes, by cluster name and then
// project name: the ones whose clusterSelector selects it. Whatever reads the
// collection for a cluster reads this: clusterRegistry (registry.cue), the
// owner definitions below and so holos-authenticator's allowlist, Projects
// (components/project.cue) and AteGateway.claimed. So a claim leaves no trace
// on a cluster it does not select, and a username is per cluster, as a
// Keycloak is (Second_Cluster interview Q2).
//
// It is a map in the root, not a filter on Cluster, because the platform reads
// it through clusterRegistry (clusterRegistry says why). A claim without a
// selector is in no cluster's map, and claimClusters refuses it.
clusterProjects: {
	for CLUSTER, C in clusters {
		(CLUSTER): {
			for NAME, P in projects
			if P.clusterSelector != _|_
			if (#ClusterSelected & {selector: P.clusterSelector, labels: C.metadata.labels}).selected {
				(NAME): P
			}
		}
	}
}

// claimClusters are the clusters each claim lands on, by project name, and
// there is at least one: a claim on no cluster, for want of a selector or
// because its selector selects none, fails cue vet here, with the claim's name
// in the error. holos render platform does not report it: it drops the claim
// and exits 0. A selector left incomplete, such as an expression with no
// operator, leaves all of clusterProjects incomplete, so every claim fails here
// with the same error and the cause goes unnamed.
claimClusters: {
	for NAME, _ in projects {
		(NAME): [for CLUSTER, P in clusterProjects if P[NAME] != _|_ {CLUSTER}] & [_, ...]
	}
}

// claimSandboxClasses checks the sandbox class each claim's runtime asks for
// (#Project.runtime) against each cluster the claim lands on, by cluster and
// then project name: the claim's name where the cluster runs the class
// (#Cluster.sandboxClasses), and otherwise also a sentence naming the claim,
// the class and the cluster, which conflicts with the name and fails cue vet.
// A class is a worker pool's in Substrate, so only a binding's render reads
// it, but the check is here, where claims meet clusters, so a claim fails
// whether or not it has a binding. The project component folds the entry into
// the claim's name, which everything it renders reads (components/project), so
// holos render platform fails on it too, where it passes over a root field
// alone, such as claimClusters: every project-* on the cluster fails with the
// message, not only the claim's own. A binding's component folds it into the
// claim's name as well (components/product-planboard), so a render of that
// component alone fails too. The sentence is the message, since the
// module's language version, v0.11.1, predates CUE's error builtin, and cue
// vet and the render print it as one of the two conflicting values:
//
//	claimSandboxClasses.treasury.choria: conflicting values "claim choria asks
//	for sandbox class microvm, which cluster treasury does not run: its
//	sandboxClasses are gvisor (clusters.cue)" and "choria"
claimSandboxClasses: {
	for CLUSTER, PROJECTS in clusterProjects {
		(CLUSTER): {
			for NAME, P in PROJECTS {
				let CLASSES = clusters[CLUSTER].sandboxClasses
				let CLASS = P.runtime.sandboxClass
				(NAME): NAME
				if !list.Contains(CLASSES, CLASS) {
					(NAME): "claim \(NAME) asks for sandbox class \(CLASS), which cluster \(CLUSTER) does not run: its sandboxClasses are \(strings.Join(CLASSES, ", ")) (clusters.cue)"
				}
			}
		}
	}
}

// claimClaudeAgents checks that each claim binds at most one product that
// runs a Claude agent on kagent (#Product.claudeAgent), by project name, as
// claimSandboxClasses checks a sandbox class: the claim's name, and where its
// bindings name two or more such products also a sentence naming the claim
// and the products, which conflicts with the name and fails cue vet. Such a
// product renders #ClaudeAgent (components/claude-agent.cue), whose Harness and
// pools have the same names for every product in the claim's namespace, so two
// would fight over them from two Applications. It reads every binding of the
// claim, whichever clusters take them, since the names collide wherever two
// land together. Each such product's component folds the entry into the
// claim's name (components/product-planboard, components/product-item-agent),
// so its render fails too.
claimClaudeAgents: {
	for NAME, _ in projects {
		let AGENTS = list.SortStrings([
			for B in bindings if B.project == NAME
			for R in B.productRefs
			if products[R.name] != _|_
			if products[R.name].claudeAgent {R.name},
		])
		(NAME): NAME
		if len(AGENTS) > 1 {
			(NAME): "claim \(NAME) binds \(strings.Join(AGENTS, " and ")), which each run a Claude agent on kagent under the same names in the claim's namespace (#ClaudeAgent, components/claude-agent.cue): bind one of them"
		}
	}
}

// claimQuotas checks the figures each claim asks for (#Project.quota) against
// the cap of each cluster the claim lands on (#Cluster.claimQuota.max), by
// cluster and then project name, as claimSandboxClasses checks a sandbox
// class: the claim's name where every figure it asks for is at most the cap,
// and otherwise also a sentence naming the claim, the figures, the cluster and
// whom to ask, which conflicts with the name and fails cue vet. A claim whose
// figures, its own with the default for the rest, would allow more memory
// requested than limited fails the same way. The project
// component folds the entry into the claim's name (components/project), so
// the render fails on it too.
//
//	claimQuotas.treasury.checkout: conflicting values "claim checkout asks
//	for limits.memory 64Gi, above the 16Gi cluster treasury allows a claim
//	(claimQuota.max, clusters.cue): ask the owners of site garage,
//	jeff@bank.internal, to raise it" and "checkout"
claimQuotas: {
	for CLUSTER, PROJECTS in clusterProjects {
		(CLUSTER): {
			for NAME, P in PROJECTS {
				let C = clusters[CLUSTER]
				let MAX = C.claimQuota.max
				let OVER = [
					for K, V in P.quota
					if (#QuotaQuantity & {figure: K, in: V}).out > (#QuotaQuantity & {figure: K, in: MAX[K]}).out {
						"\(K) \(V), above the \(MAX[K])"
					},
				]
				let F = claimQuotaFigures[CLUSTER][NAME]
				let REQ = (#QuotaQuantity & {figure: "requests.memory", in: F["requests.memory"]}).out
				let LIM = (#QuotaQuantity & {figure: "limits.memory", in: F["limits.memory"]}).out
				(NAME): NAME
				if len(OVER) > 0 {
					(NAME): "claim \(NAME) asks for \(strings.Join(OVER, ", and ")) cluster \(CLUSTER) allows a claim (claimQuota.max, clusters.cue): ask the owners of site \(C.site.name), \(strings.Join([for E, _ in C.site.owners {E}], ", ")), to raise it"
				}
				if len(OVER) == 0 && REQ > LIM {
					(NAME): "claim \(NAME)'s quota on cluster \(CLUSTER) would allow requests.memory \(F["requests.memory"]), above its limits.memory \(F["limits.memory"]), which no pod could use, since a container's request is at most its limit: ask for limits.memory at least as high, or requests.memory no higher (quota, projects/\(NAME).cue; claimQuota.default, clusters.cue)"
				}
			}
		}
	}
}

// claimQuotaFigures are each claim's ResourceQuota figures on each cluster it
// lands on, by cluster and then project name: what the claim asks for
// (#Project.quota), and the cluster's default for each figure it leaves out
// (#Cluster.claimQuota.default). claimQuotas caps them.
claimQuotaFigures: {
	for CLUSTER, PROJECTS in clusterProjects {
		(CLUSTER): {
			for NAME, P in PROJECTS {
				(NAME): {
					for K, V in clusters[CLUSTER].claimQuota.default {
						if P.quota[K] != _|_ {(K): P.quota[K]}
						if P.quota[K] == _|_ {(K): V}
					}
				}
			}
		}
	}
}

// claimMachinesAPI checks each claim that opts in to the Machines API
// (#Project.machinesAPI) against each cluster the claim lands on, by cluster
// and then project name, as claimSandboxClasses checks a sandbox class: the
// claim's name where the claim and the cluster have what the opt-in needs, and
// otherwise also a sentence naming the claim, the cluster and what is wrong,
// which conflicts with the name and fails cue vet. It needs:
//
//   - substrate and substrate-shim on the cluster, which give a claim an
//     atespace (AteGateway.servesClaims), since each Machine is an actor in it;
//   - machines-api on the cluster, the server itself;
//   - Quay on the cluster (#Cluster.registry), since the app's repository is a
//     Quay Repository in the claim's organization;
//   - ownerAccess admin on the claim, since minting the app's token is what
//     deploys it, which a claim whose owners only view or edit would not give
//     them.
//
// The project component folds the entry into the claim's name
// (components/project), so the render fails on it too. A claim that does not
// opt in is its name on every cluster.
//
//	claimMachinesAPI.treasury.checkout: conflicting values "claim checkout opts
//	in to the Machines API, which needs ownerAccess admin and Substrate, the
//	shim, machines-api and Quay on each of its clusters: cluster treasury does
//	not take machines-api (clusters.cue)" and "checkout"
claimMachinesAPI: {
	for CLUSTER, PROJECTS in clusterProjects {
		(CLUSTER): {
			for NAME, P in PROJECTS {
				(NAME): (#ClaimMachinesAPI & {cluster: CLUSTER, name: NAME, claim: P}).out
			}
		}
	}
}

// #ClaimMachinesAPI is claimMachinesAPI's entry for one claim on one cluster,
// out: the claim's name, or also the sentence that conflicts with it. The
// placeholder's render folds it into the placeholder's name
// (#ClaimPlaceholderRender, components/project/claim.cue), so the placeholder,
// which opts in, refuses to render on a cluster that cannot run it.
#ClaimMachinesAPI: {
	cluster: string
	name:    string
	claim: {
		ownerAccess: string
		machinesAPI: bool
		...
	}
	let C = clusters[cluster]
	let MISSING = [for X in ["substrate", "substrate-shim", "machines-api"] if !list.Contains(C.components, X) {X}]
	let PROBLEMS = [
		if claim.ownerAccess != "admin" {"its ownerAccess is \(claim.ownerAccess), not admin"},
		if len(MISSING) > 0 {"cluster \(cluster) does not take \(strings.Join(MISSING, ", "))"},
		if C.variant.registry != "quay" {"cluster \(cluster) runs no Quay, its registry is \(C.variant.registry)"},
	]
	out: name
	if claim.machinesAPI && len(PROBLEMS) > 0 {
		out: "claim \(name) opts in to the Machines API, which needs ownerAccess admin and Substrate, the shim, machines-api and Quay on each of its clusters: \(strings.Join(PROBLEMS, "; ")) (clusters.cue, projects/)"
	}
}

// claimHolosAPI checks each claim that opts in to the Holos API's stacks
// (#Project.holosAPI) against each cluster the claim lands on, as
// claimMachinesAPI does: the claim's name, and otherwise also a sentence
// naming the claim, the cluster and what is wrong. It needs substrate and
// substrate-shim, which give a claim an atespace, holos-api, and the claims'
// atespaces made by Atespace records alone (holosController.atespacesOnly),
// since only the record names holos-api as editor: the older hook Job
// replaces a policy that disagrees with it and knows nothing of holos-api.
// The project component folds the entry into the claim's name
// (components/project).
claimHolosAPI: {
	for CLUSTER, PROJECTS in clusterProjects {
		(CLUSTER): {
			for NAME, P in PROJECTS {
				let C = clusters[CLUSTER]
				let MISSING = [for X in ["substrate", "substrate-shim", "holos-api"] if !list.Contains(C.components, X) {X}]
				let ONLY = [if C.pins.holosController.atespacesOnly != _|_ {C.pins.holosController.atespacesOnly}, false][0]
				let PROBLEMS = [
					if len(MISSING) > 0 {"cluster \(CLUSTER) does not take \(strings.Join(MISSING, ", "))"},
					if !ONLY {"cluster \(CLUSTER) does not set holosController.atespacesOnly"},
				]
				(NAME): NAME
				if P.holosAPI && len(PROBLEMS) > 0 {
					(NAME): "claim \(NAME) opts in to the Holos API, which needs Substrate, the shim and holos-api on each of its clusters, with the claims' atespaces made by Atespace records alone: \(strings.Join(PROBLEMS, "; ")) (clusters.cue, pins/, projects/)"
				}
			}
		}
	}
}

// claimTemporal checks each claim that opts in to Temporal (#Project.temporal)
// against each cluster the claim lands on, by cluster and then project name, as
// claimMachinesAPI checks the Machines API: the claim's name where the cluster
// takes temporal and the name fits, and otherwise also a sentence naming the
// claim, the cluster and what is wrong, which conflicts with the name and fails
// cue vet. It needs:
//
//   - temporal on the cluster, which makes the claim's Temporal namespace and
//     whose server checks the tokens the claim's roles and worker carry;
//   - a name of at most 46 characters: the namespace Job (components/temporal)
//     makes each namespace in an init container named
//     create-<claim>-namespace, and a container's name is a DNS label of at
//     most 63.
//
// The project component folds the entry into the claim's name
// (components/project), so the render fails on it too. A claim that does not
// opt in is its name on every cluster.
//
//	claimTemporal.treasury.checkout: conflicting values "claim checkout opts
//	in to Temporal, which needs temporal on each of its clusters and a name of
//	at most 46 characters: cluster treasury does not take temporal
//	(clusters.cue, projects/)" and "checkout"
claimTemporal: {
	for CLUSTER, PROJECTS in clusterProjects {
		(CLUSTER): {
			for NAME, P in PROJECTS {
				let C = clusters[CLUSTER]
				let PROBLEMS = [
					if !list.Contains(C.components, "temporal") {"cluster \(CLUSTER) does not take temporal"},
					if len(NAME) > #TemporalClaimNameMax {"its name is \(len(NAME)) characters"},
				]
				(NAME): NAME
				if P.temporal && len(PROBLEMS) > 0 {
					(NAME): "claim \(NAME) opts in to Temporal, which needs temporal on each of its clusters and a name of at most \(#TemporalClaimNameMax) characters: \(strings.Join(PROBLEMS, "; ")) (clusters.cue, projects/)"
				}
			}
		}
	}
}

// #TemporalClaimNameMax is the longest name of a claim that opts in to
// Temporal (claimTemporal): 63 less create- and -namespace.
#TemporalClaimNameMax: 46

// #MachinesAPISecret is the name of the one Secret that holds an opted-in
// claim's app secrets (MachinesAPI.appSecret, components/machines-api.cue).
// It is here, in the root, because the claim's registry entry
// (#ProjectRegistrations, below) names it too, for the field Argo CD ignores,
// and the platform, which renders the registry, does not load components/.
#MachinesAPISecret: "machines-api-secrets"

// clusterPeople are the people each cluster has by themselves, by cluster name
// and then email: the ones whose clusterSelector selects it, evaluated as a
// claim's is and a map in the root for the same reason (clusterProjects).
// Projects (components/project.cue) reads it, for the checks and the name
// reservations a person takes part in, and through Projects.collected
// keycloak-realm, for the Users. A person a claim names is on the claim's
// clusters too, through the claim (Projects.accounts), whether or not this
// map has them there. So a person leaves no trace on a cluster neither
// selects. The owner definitions below do not read it: a person is on
// holos-authenticator's allowlist only as an owner, through a claim.
clusterPeople: {
	for CLUSTER, C in clusters {
		(CLUSTER): {
			for EMAIL, P in people
			if P.clusterSelector != _|_
			if (#ClusterSelected & {selector: P.clusterSelector, labels: C.metadata.labels}).selected {
				(EMAIL): P
			}
		}
	}
}

// personClusters are the clusters each person exists on, by email, through
// their own selector or a claim that names them, and there is at least one, as
// claimClusters requires of a claim and for the same reason: a person on no
// cluster, with no selector or one that selects none and in no claim, fails
// cue vet here, with the email in the error. holos render platform would drop
// them and exit 0.
personClusters: {
	for EMAIL, _ in people {
		(EMAIL): list.Concat([
			[for CLUSTER, P in clusterPeople if P[EMAIL] != _|_ {CLUSTER}],
			[for CLUSTER, PROJECTS in clusterProjects
				if len([for P in PROJECTS for M in [P.owners, P.editors, P.viewers] if M[EMAIL] != _|_ {EMAIL}]) > 0 {CLUSTER}],
		]) & [_, ...]
	}
}

// claimMembers checks that each claim names only people, by cluster, then
// project name, then email: every owner, editor and viewer of a claim is in
// the people collection (people/), which holds the name their User sets, or is
// one of the site's owners on that cluster (#Site.owners, clusters.cue), who
// have a name already. The entry is the email, and otherwise also a sentence
// naming the claim, the role and the email, which conflicts with it and fails
// cue vet, as claimSandboxClasses does and for the same reason:
//
//	claimMembers.treasury.checkout."eve@bank.internal": conflicting values
//	"claim checkout names eve@bank.internal as owner, who is not in the people
//	collection (people/) nor an owner of site garage" and "eve@bank.internal"
//
// The project component folds the entry into each member's email
// (components/project), so holos render platform fails on it too.
claimMembers: {
	for CLUSTER, PROJECTS in clusterProjects {
		(CLUSTER): {
			for NAME, P in PROJECTS {
				(NAME): {
					for ROLE, MEMBERS in {owner: P.owners, editor: P.editors, viewer: P.viewers}
					for EMAIL, _ in MEMBERS {
						(EMAIL): EMAIL
						if strings.HasSuffix(EMAIL, "@\(#ClaimPlaceholder.domain)") || strings.HasSuffix(EMAIL, ".\(#ClaimPlaceholder.domain)") {
							(EMAIL): "claim \(NAME) names \(EMAIL) as \(ROLE), whose domain is the placeholder claim's, \(#ClaimPlaceholder.domain), or under it (#ClaimPlaceholder, collections.cue), which no claim may name"
						}
						if people[EMAIL] == _|_ if clusters[CLUSTER].site.owners[EMAIL] == _|_ {
							(EMAIL): "claim \(NAME) names \(EMAIL) as \(ROLE), who is not in the people collection (people/) nor an owner of site \(clusters[CLUSTER].site.name)"
						}
					}
				}
			}
		}
	}
}

// claimNames checks each claim's name against the usernames of the people on
// each cluster the claim lands on, by cluster and then project name: the
// site's owners, the people the cluster has by their own selector
// (clusterPeople) and every member of every claim the cluster takes. The entry
// is the claim's name, and where a person there has it as their username, also
// a sentence that says so and why, which conflicts with the name and fails cue
// vet, as claimSandboxClasses does and for the same reason:
//
//	claimNames.tidepool.rosa: conflicting values "claim rosa is named after a
//	person: rosa is the username of rosa@example.com on cluster tidepool, and
//	no claim may take a person's username on any cluster, since wherever a
//	cluster runs Quay a claim's name is its Quay organization, which shares
//	one namespace with Quay's users; name the claim for what it holds, such
//	as rosa-app (projects/)" and "rosa"
//
// The reservation holds on a cluster without Quay too, such as tidepool, as
// Projects.reserved's does, so a claim keeps its name when it moves to a
// cluster that runs Quay.
//
// Projects.reserved (components/project.cue) reserves the same usernames, with
// the platform's service users, and the project component folds this entry
// into the claim's name ahead of that check (components/project), so the
// render fails with the sentence too, rather than with a bare bound. A newcomer
// reaches for their own username first, which is why this one is said in
// words.
claimNames: {
	for CLUSTER, PROJECTS in clusterProjects {
		(CLUSTER): {
			let USERS = {
				for EMAIL, O in clusters[CLUSTER].site.owners {(O.username): (EMAIL): true}
				for EMAIL, P in clusterPeople[CLUSTER] {(P.username): (EMAIL): true}
				for P in PROJECTS
				for MEMBERS in [P.owners, P.editors, P.viewers]
				for EMAIL, O in MEMBERS {(O.username): (EMAIL): true}
			}
			for NAME, _ in PROJECTS {
				(NAME): NAME
				if USERS[NAME] != _|_ {
					let EMAILS = list.SortStrings([for EMAIL, _ in USERS[NAME] {EMAIL}])
					(NAME): "claim \(NAME) is named after a person: \(NAME) is the username of \(strings.Join(EMAILS, " and ")) on cluster \(CLUSTER), and no claim may take a person's username on any cluster, since wherever a cluster runs Quay a claim's name is its Quay organization, which shares one namespace with Quay's users; name the claim for what it holds, such as \(NAME)-app (projects/)"
				}
			}
		}
	}
}

// productComponents checks the products' components, by product and then
// component name: each is an optional entry of the registry, since that is all
// a cluster can name (#Cluster.components), and anything else, whether a typo,
// an entry further down the stack or a claim, would keep the product off every
// cluster with every other check passing. products/ cannot see the registry, so
// the check is here, and fails cue vet with both names in the error.
productComponents: {
	for NAME, P in products {
		(NAME): {
			for COMPONENT in P.components {
				(COMPONENT): true & list.Contains(#OptionalComponents, COMPONENT)
			}
		}
	}
}

// bindingRefs checks what each binding refers to, by binding name, and fails
// cue vet with the binding and the offending name in the error: project is a
// claim, each of productRefs is a product, once, and each key of values is one
// of productRefs. A claim or product that does not exist would otherwise only
// leave a reference incomplete, which plain cue vet passes, and a key of values
// naming no product of the binding's, a typo, would do nothing at all.
// bindings/ cannot see either collection, so the checks are here.
bindingRefs: {
	for NAME, B in bindings {
		(NAME): {
			project: (B.project): true & projects[B.project] != _|_
			productRefs: {
				for INDEX, R in B.productRefs {
					(R.name): {
						exists: true & products[R.name] != _|_
						index:  INDEX
					}
				}
			}
			values: {
				for PRODUCT, _ in B.values {
					(PRODUCT): true & list.Contains([for R in B.productRefs {R.name}], PRODUCT)
				}
			}
		}
	}
}

// productBindings are the bindings by registry name, product-<product>-<claim>,
// one per binding and product, with the names of the binding, the product and
// the claim. It holds no more than the names, because the registry reads it and
// every component and the platform read the registry: a mistake in one
// binding's values fails only bindingValues, below, where an error here would
// leave the platform with no components at all, and holos render platform would
// exit 0 with nothing rendered.
//
// Two bindings that come to one name conflict here, and fail cue vet with the
// name in the error: the same claim and product bound twice, or a name that two
// pairs spell, as product a-b with claim c and product a with claim b-c both
// spell product-a-b-c. The registry would otherwise have two entries with one
// name, and only one would render.
productBindings: {
	for BINDING, B in bindings for R in B.productRefs {
		"product-\(R.name)-\(B.project)": {
			binding: BINDING
			product: R.name
			project: B.project
		}
	}
}

// bindingValues are each binding's values for a product, by registry name,
// resolved: a product's #Values is closed and parameterised on the claim's
// name, so this is where a binding's values are refused, failing cue vet with
// the registry name in the error, and where a default that depends on the claim
// gets its value. The product's component reads this (#ProductComponent,
// components/product.cue).
//
// It is written as one expression, not through an embedding of #Values, which
// would reopen the schema, and not with a default of {} for a product the
// binding has no key for, which would drop values the schema refuses instead of
// failing.
bindingValues: {
	for ENTRY, E in productBindings
	let VALUES = bindings[E.binding].values {
		(ENTRY): products[E.product].#Values & {
			#project: E.project
			if VALUES[E.product] != _|_ {VALUES[E.product]}
		}
	}
}

// #BindingMissing are the components each binding lacks on each cluster its
// claim lands on, by cluster and then binding name: the components of the
// binding's products that the cluster does not name, and for a binding the
// cluster can take, none. A binding on no claim or a product that does not
// exist has nothing to look up here, and bindingRefs refuses it.
#BindingMissing: {
	for CLUSTER, C in clusters {
		(CLUSTER): {
			for NAME, B in bindings
			if clusterProjects[CLUSTER][B.project] != _|_ {
				(NAME): [
					for R in B.productRefs
					if products[R.name] != _|_
					for COMPONENT in products[R.name].components
					if !list.Contains(C.components, COMPONENT) {COMPONENT},
				]
			}
		}
	}
}

// clusterBindings are the bindings each cluster takes, by cluster and then
// binding name: the ones whose claim lands on it and whose products' components
// it names, all of them, so a binding of two products lands whole or not at
// all. Whatever reads the collection for a cluster reads this, clusterRegistry
// first, so a binding leaves no trace on a cluster that does not take it. It is
// a map in the root for the reason clusterProjects is.
clusterBindings: {
	for CLUSTER, MISSING in #BindingMissing {
		(CLUSTER): {
			for NAME, COMPONENTS in MISSING
			if len(COMPONENTS) == 0 {
				(NAME): bindings[NAME]
			}
		}
	}
}

// productVariants checks the arms each product requires (#Product.requires)
// against each cluster that takes a binding of it, by cluster and then registry
// name, product-<product>-<claim>: the claim's name where the cluster is on
// every arm the product requires (#Cluster.variant), and otherwise also a
// sentence naming the product, the claim and the cluster, which conflicts with
// the name and fails cue vet, as claimSandboxClasses does. A product's
// component folds its entry into the claim's name (components/product-planboard),
// so its render fails with the sentence too:
//
//	productVariants.tidepool."product-planboard-choria": conflicting values
//	"product planboard, bound to claim choria, requires registry quay, which
//	cluster tidepool is not on: its registry is plain (clusters.cue)" and
//	"choria"
productVariants: {
	for CLUSTER, BINDINGS in clusterBindings {
		(CLUSTER): {
			for ENTRY, E in productBindings
			if BINDINGS[E.binding] != _|_ {
				let VARIANT = clusters[CLUSTER].variant
				(ENTRY): E.project
				for UNION, ARM in products[E.product].requires
				if VARIANT[UNION] != ARM {
					(ENTRY): "product \(E.product), bound to claim \(E.project), requires \(UNION) \(ARM), which cluster \(CLUSTER) is not on: its \(UNION) is \(VARIANT[UNION]) (clusters.cue)"
				}
			}
		}
	}
}

// bindingGaps reports a binding that does not land on a cluster its claim lands
// on, by cluster, binding and missing component, each a required field nothing
// sets. So it fails cue vet the way a registry entry without a priority does:
// plain cue vet says only that some instances are incomplete, and cue vet -c
// names the cluster, the binding and the component. It does not stop a render:
// holos render platform reads platform, not this, and clusterBindings has left
// the binding out, so the cluster renders nothing for it and the claim's other
// clusters render as they would.
bindingGaps: {
	for CLUSTER, MISSING in #BindingMissing
	for NAME, COMPONENTS in MISSING
	for COMPONENT in COMPONENTS {
		(CLUSTER): (NAME): (COMPONENT)!: string
	}
}

// #ClaimPlaceholder is the placeholder claim: a name and an owner that pass
// every check a claim's render makes of its name and its members, and that no
// claim of the collection can take. The name is reserved
// (Projects.#Unreserved, components/project.cue), the owner's username is
// refused as anyone else's (Projects.#Person), and the owner's email is in
// domain, which, with its subdomains, claimMembers refuses in a claim and
// Projects.collected in the people collection. domain is under .invalid, which RFC 2606 reserves, so no
// realm user has it.
//
// It is shaped as an App of machines.holos.run is (the Claim_Records_On_KRO
// planning project): one owner, the creator, opted in to the Machines API,
// with ownerAccess admin and no editors or viewers. Its render
// (#ClaimPlaceholderRender, components/project/claim.cue) runs only in a test
// (holos/rendertest, TestClaimPlaceholder), and the registry has no entry for
// it, so it is in no cluster's deploy/ tree. The next step renders it into a
// ResourceGraphDefinition and replaces name and the owner's username and
// email with KRO expressions, so each is a string that occurs nowhere else in
// the render, and none is a substring of another.
#ClaimPlaceholder: {
	name:   "app-placeholder"
	domain: "placeholder.invalid"
	owner: {
		email:     "creator@\(domain)"
		username:  "placeholder-creator"
		firstName: "Placeholder"
		lastName:  "Creator"
	}
	// #Outside is an email outside domain and its subdomains.
	#Outside: !~"[@.]placeholder\\.invalid$"
}

// #ProjectRoles are the roles every project has a Keycloak group and a Quay
// team for, in that order.
#ProjectRoles: ["owner", "editor", "viewer"]

// #ProjectBoundRoles are the roles whose group a project binds in Kubernetes,
// each to a ClusterRole in the project's namespace (#ProjectRoleAccess), in
// the order of #ProjectRoles: owner and editor. viewer is bound to nothing.
// These are the roles whose group and members reach holos-authenticator's
// allowlist (#ProjectBoundGroupClaims, #ProjectBoundMembers).
#ProjectBoundRoles: ["owner", "editor"]

// #ProjectRoleAccess is the built-in ClusterRole each bound role's group holds
// in the project's namespace, by a RoleBinding <project>-<role>s there
// (components/project): the claim's ownerAccess, admin by default, for the
// owners, and for the editors the most of edit and ownerAccess, so an editor
// never holds more than an owner: edit where the owners hold admin or edit,
// view where they hold view. edit writes the namespace's workloads,
// Services, ConfigMaps and Secrets and nothing of its RBAC, its quota or the
// Namespace. On these clusters edit also aggregates cert-manager's,
// External Secrets' and, where it runs, KRO's edit roles, whose namespaced
// kinds an editor may then write.
//
// edit, like admin, reads the namespace's Secrets, creates pods as any of its
// ServiceAccounts and mints their tokens, so an editor with edit acts as each
// of them: ate-client, so the claim's atespace is theirs as its owners'
// (AteGateway.#Claimed admits the editor group), and, on a claim that opts
// in to the Machines API, machines-api-app, so they deploy its app.
#ProjectRoleAccess: {
	ownerAccess: "admin" | "edit" | "view"
	owner:       ownerAccess
	editor: {admin: "edit", edit: "edit", view: "view"}[ownerAccess]
}

// #ProjectRoleGroupPath is the one spelling of a project role's Keycloak
// group, which three places must agree on character for character: the
// Group resource that makes it in the realm (components/project), the
// Group subject of the owners' RoleBinding, which the API server compares
// an impersonated group against, and holos-authenticator's allowlist, which
// drops a group in a token that is not on it. Disagreement fails silently:
// a RoleBinding whose subject matches no group grants nothing and reports
// nothing, and an allowlist without the group drops it with an Info log.
// A subject or allowlist entry written without the claim's leading
// slash, below, is the easy way to make that mistake.
//
// The realm's groups client scope writes full paths, with a leading slash,
// into the groups claim (Keycloak.groupsClaim), so a group is called
// /projects/<project>/roles/<role> once it reaches a token. Hence two
// fields: path, the Group resource's spec.path, written without the slash,
// as holos-controller's API documents it; and claim, the form every
// consumer that compares against a token uses. The platform's own group
// follows the same rule: Keycloak.groups.owners.path is its claim,
// /platform/owners, which a binding or an allowlist names as it is, and
// keycloak-realm trims the slash for its Group. Reach for claim.
#ProjectRoleGroupPath: {
	project: string
	role:    string

	path:  "projects/\(project)/roles/\(role)"
	claim: "/\(path)"
}

// #ProjectBoundGroupClaims are the claims of the bound groups
// (#ProjectBoundRoles), owner and editor, of every project a cluster takes, by
// cluster name, sorted, which holos-authenticator adds to the groups it
// forwards and may impersonate. Not the viewer group: nothing in the cluster
// binds it, and an allowlist entry for a group nothing binds would only widen
// what the impersonator may assert. Add a role to #ProjectBoundRoles when
// something binds it.
#ProjectBoundGroupClaims: {
	for CLUSTER, PROJECTS in clusterProjects {
		(CLUSTER): list.SortStrings([
			for NAME, _ in PROJECTS for ROLE in #ProjectBoundRoles {
				(#ProjectRoleGroupPath & {project: NAME, role: ROLE}).claim
			},
		])
	}
}

// #ProjectBoundMembers are the owners and editors (#ProjectBoundRoles) of
// every project a cluster takes, by cluster name, each once however many
// projects or roles they are in, as their Keycloak username and their email,
// from which holos-authenticator makes the users it may impersonate
// (PlatformAuthenticator.#User). Without it a member's token would be
// verified and the impersonation refused. Not the viewers: their group is
// bound to nothing.
#ProjectBoundMembers: {
	for CLUSTER, PROJECTS in clusterProjects {
		(CLUSTER): {
			for P in PROJECTS for ROLE in #ProjectBoundRoles for O in P[ROLE+"s"] {(O.username): O.email}
		}
	}
}

// #ProjectRegistrations are the registry's entries for the collection, one
// per claim, which registry.cue puts after the components they need. Each is
// the component project-<name>, rendered from the one directory
// components/project with the parameter project, so a claim adds a
// component and an Argo CD Application of its own: between Applications
// that already exist a broken claim holds back only its own (interview Q66),
// though a root sync, which walks the waves, waits on it as on any component.
// They are in name order,
// whatever order CUE loads the claims' files in, so a sync wave, which is
// the index in the cluster's own list (clusterRegistry, registry.cue), moves
// only when an entry ahead of it comes or goes: a claim that selects the
// cluster, or a component the cluster starts or stops naming. Each is
// optional, at the top of the stack, but no cluster names one: a claim names
// its clusters instead, and this list is every claim, whichever clusters it
// selects (#OptionalComponents, registry.cue). It reads projects, not
// clusterProjects, since #Cluster.components reads it.
//
// Each entry is a #Registration here, not only in registry: an entry of a
// list in a definition is closed to the fields it declares, so registry's
// #Registration could not add requires and the rest to it. CUE before
// v0.18.0 left the entry open where registry embeds it in a for body
// (cue-lang/cue d39753ad0f61); v0.18.0 closes it, as it always did for a
// direct reference.
#ProjectRegistrations: [...#Registration]
#ProjectRegistrations: [
	for NAME in list.SortStrings([for NAME, _ in projects {NAME}]) {
		name:      "project-\(NAME)"
		component: "project"
		priority:  "optional"
		parameters: project: NAME
		// A claim that opts in to the Machines API renders the app's Secret
		// with no data, and machines-api writes the data (components/project),
		// with the two annotations where it keeps the secrets' version and
		// each value's digest and times, so Argo CD neither reports them as a
		// difference nor heals them away.
		if projects[NAME].machinesAPI {
			ignoreDifferences: [{
				group:     ""
				kind:      "Secret"
				name:      #MachinesAPISecret
				namespace: NAME
				jsonPointers: [
					"/data",
					"/stringData",
					"/metadata/annotations/machines.holos.run~1secrets-version",
					"/metadata/annotations/machines.holos.run~1secrets",
				]
			}]
			syncOptions: ["RespectIgnoreDifferences=true"]
		}
	},
]

// #BindingRegistrations are the registry's entries for the bindings, one per
// binding and product (productBindings), which registry.cue puts after every
// claim's own entry and after the components a product can name. Each is the
// component product-<product>-<claim>, rendered from the directory
// components/product-<product> with the parameters project and product, so a
// binding adds a component and an Argo CD Application of its own, as a claim
// does and for the same reason. They are in name order, and optional, and no
// cluster names one, for the reasons #ProjectRegistrations gives: this list is
// every binding, whichever clusters take it (#OptionalComponents,
// registry.cue). Like that list it reads neither clusters nor anything that
// does, clusterProjects and clusterBindings among them, since
// #Cluster.components reads it. Each entry is a #Registration, as in
// #ProjectRegistrations and for the same reason.
#BindingRegistrations: [...#Registration]
#BindingRegistrations: [
	for NAME in list.SortStrings([for NAME, _ in productBindings {NAME}]) {
		name:      NAME
		component: "product-\(productBindings[NAME].product)"
		priority:  "optional"
		parameters: {
			project: productBindings[NAME].project
			product: productBindings[NAME].product
		}
	},
]
