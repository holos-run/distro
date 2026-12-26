@extern(embed)

// Package projects is the ProjectClaim collection (overview §4): one small
// file per project, which a product engineer adds in a pull request with
// the manifests it renders. A claim is
//
//	// holos/projects/my-project.cue
//	package projects
//
//	projects: "my-project": {
//		clusterSelector: matchLabels: "holos.run/cluster-name": "estuary"
//		owners: "alice@example.internal": _
//		viewers: "carol@example.internal": _
//	}
//
// and renders, on each cluster its selector selects, through the project
// component (components/project), the project's namespace, its owner, editor
// and viewer groups, the Keycloak users of its owners, editors and viewers and
// their membership in those groups, its Quay organization with a team synced
// from each group, its Argo CD AppProject and Application, the RoleBinding that
// makes its owners admins of its namespace, its owner group's entry in
// holos-authenticator's allowlist, and on a cluster that names substrate and
// substrate-shim, its Substrate atespace, with the atespace's route through the
// Substrate shim; its zone on the ingress Gateway; where it declares a
// route, the route behind sign-in (route, below); and, where it opts in to
// Temporal, its Temporal namespace, roles and worker identity (temporal,
// below). Everything past Quay is the
// owners': an editor or a viewer
// gets the Quay team of their role and nothing else, though an editor is admin
// of any repository they create there (README.md, Editors and viewers).
//
// A claim is a tenant choosing where it lands, so it names its clusters by
// label, and a selector may name several, which matchLabels cannot:
//
//	clusterSelector: matchExpressions: [{
//		key:      "holos.run/cluster-name"
//		operator: "In"
//		values: ["estuary", "tidepool"]
//	}]
//
// Every cluster carries holos.run/cluster-name and holos.run/site from its
// data (#Cluster.metadata, clusters.cue). README.md, Projects, is the
// walk-through.
//
// Its ProjectClaim and Project follow an earlier Project collection of the
// same names (interview Q6), without what this distro has no use for yet:
// Kargo, OCI config bundles, release control, the production admission gate,
// site-local fields, custodian groups and the apps collection.
//
// It is a package of its own because CUE loads only the root-level holos/*.cue
// files of package holos as ancestors of a component: a package holos file
// in this directory would be visible to no component. holos/collections.cue
// imports this package and binds projects into the root, where the registry,
// the project component and holos-authenticator read it. For the same reason
// the schemas of a label and of a selector are here and the evaluation is in
// the root (clusterProjects, collections.cue): this package can see no
// cluster, and #Cluster takes its labels from #Labels through the same import.
package projects

import (
	"regexp"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// #Name is what a project's name may be. The name is used unchanged as its
// namespace, its Argo CD AppProject and Application, its Quay organization,
// the segment of its Keycloak group paths, its atespace and the label of its
// actors' hosts, so it must suit them all: a DNS label, as a namespace is,
// without the consecutive dashes Quay refuses in an organization name, and at
// least two characters, Quay's minimum. At most 54, not a label's 63: the Job
// that makes the atespace is atespace-<name>, and Kubernetes refuses a Job
// whose name would not fit the 63 characters of the label it puts on its
// pods, at the sync rather than at the render.
// Which names are taken is not a matter of shape: Projects.#Unreserved
// (components/project.cue) checks that, when the project component renders
// the claim.
#Name: =~"^[a-z0-9]+(-[a-z0-9]+)*$" & strings.MinRunes(2) & strings.MaxRunes(54)

// #HostLabel is a DNS label, as a hostname's labels are: lower case letters,
// digits and dashes, starting and ending with a letter or a digit, at most 63.
#HostLabel: =~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" & strings.MaxRunes(63)

// #ServiceName is a Service's name, an RFC 1035 label, as the API server
// requires: starting with a letter, at most 63.
#ServiceName: =~"^[a-z]([-a-z0-9]*[a-z0-9])?$" & strings.MaxRunes(63)

// #Text is one line of words.
#Text: =~"^[^[:cntrl:]]+$"

// #Email is the shape of a member's key: a non-empty local part, an @ and a
// dotted domain, in lower case. It is not RFC 5322; it exists to refuse an
// empty key or a bare username at render, before it becomes a Keycloak
// user's email. Lower case, because Keycloak keeps every email in lower
// case, and two spellings of one address would otherwise pass for two
// people.
#Email: =~"^[^@[:space:]A-Z]+@[^@[:space:]A-Z]+\\.[^@[:space:]A-Z]+$"

// #Username is the shape of a Keycloak username a claim may give: lower case,
// since Keycloak lower-cases every username, and a valid name for the User
// resource the project component makes for the member, which is a DNS
// subdomain: runs of letters and digits joined by single dashes or dots, so
// neither a.b. nor a..b nor a-.b, whose dot-separated parts would begin or
// end with a dash or be empty.
#Username: =~"^[a-z0-9]+([-.][a-z0-9]+)*$" & strings.MaxRunes(253)

// #Owner is one member of a project, an owner, an editor or a viewer, keyed by
// email in the map of their role: the three differ in what they are granted,
// not in shape.
#Owner: {
	// email is the map's key. It is the Keycloak user's email and what
	// holos-controller finds the user by when it adds them to the role's
	// group.
	email: #Email

	// username is the member's Keycloak username, which their tokens carry
	// as preferred_username, and so the name Quay knows them by and, for an
	// owner or an editor, the user holos-authenticator impersonates them as,
	// oidc:<username>, before its 0.25.0, which impersonates them as
	// oidc:<email> (PlatformAuthenticator.#User, components/holos-authenticator.cue).
	// It defaults to the email's local part, lower-cased, with
	// each run of anything outside [a-z0-9] turned to a dash and the dashes at
	// either end trimmed: alice.smith@example.internal is alice-smith. A member whose username is
	// something else sets it here. A member who is already one of the realm's
	// people (Keycloak.users) must have the username they have there, and no
	// member may be one of the platform's service users, which Projects
	// (components/project.cue) checks when the project component renders the
	// claim. holos/people embeds this definition, so a person's username is
	// derived as a member's is.
	let Local = strings.ToLower(strings.SplitN(email, "@", 2)[0])
	let Derived = regexp.ReplaceAll("^-+|-+$", regexp.ReplaceAll("[^a-z0-9]+", Local, "-"), "")
	username: #Username & (*Derived | string)
}

// #LabelKey and #LabelValue are Kubernetes' rules for a label: a key is a name
// of at most 63 characters beginning and ending with a letter or digit, under
// an optional DNS subdomain prefix of at most 253, and a value is such a name
// or empty.
let LabelName = "[A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?"
let DNSLabel = "[a-z0-9]([-a-z0-9]*[a-z0-9])?"

#LabelKey:   =~"^(\(DNSLabel)(\\.\(DNSLabel))*/)?\(LabelName)$" & !~"^[^/]{254,}/"
#LabelValue: =~"^(\(LabelName))?$"

// #Labels is a metadata.labels map. It is closed by being a definition, so a
// key outside the pattern is refused, where an open struct would only skip
// the pattern and keep the key.
#Labels: [#LabelKey]: #LabelValue

// #ClusterSelector is Kubernetes' LabelSelector over clusters' labels:
// matchLabels and matchExpressions, every requirement of both ANDed, and {}
// selecting every cluster. Unlike the vendored type's, its two fields always
// exist, so what evaluates a selector need not ask.
#ClusterSelector: metav1.#LabelSelector & {
	matchLabels: #Labels
	matchExpressions: [...metav1.#LabelSelectorRequirement & {
		key: #LabelKey
		// The vendored type is a plain string, so a misspelled operator would
		// otherwise reach #ClusterSelected (collections.cue).
		operator: "In" | "NotIn" | "Exists" | "DoesNotExist"
		values?: [...#LabelValue]

		// In and NotIn take at least one value, and Exists and DoesNotExist
		// none, as the API server requires of any LabelSelector. An empty
		// NotIn would select every cluster.
		let Values = *values | []
		if len(Values) > 0 {operator: "In" | "NotIn"}
		if len(Values) == 0 {operator: "Exists" | "DoesNotExist"}
	}]
}

// #CPUQuantity is a CPU quantity as a quota's figures are written: whole cores,
// such as 2, or millicores, such as 500m.
#CPUQuantity: =~"^[1-9][0-9]*m?$"

// #MemoryQuantity is a quantity of memory or storage as a quota's figures are
// written, in MiB or GiB, such as 512Mi or 4Gi.
#MemoryQuantity: =~"^[1-9][0-9]*(Mi|Gi)$"

// #QuotaFigures are the figures of a claim's ResourceQuota, keyed as its
// spec.hard is: what the pods in the claim's namespace may request of CPU and
// memory in all, what they may be limited to of memory in all, how many
// may be running or pending at once, what the volumes may ask for of storage
// in all, and how many objects there may be of the kinds that take room: a
// Postgres (CloudNativePG's Cluster), a bucket (BucketClaim), an app on
// Agent Substrate (Workload) and an agent (kagent's Agent), whose pods are
// outside the namespace, and what
// asks for work of the Prometheus and of the Perses that the projects share
// (ServiceMonitor, PodMonitor, PrometheusRule and PersesDashboard, two of which the
// platform makes in each project) and of their Alertmanager (AlertmanagerConfig), and Kubernetes' CronJob. A claim
// (#Project.quota) and a cluster (#Cluster.claimQuota, clusters.cue) write
// them the same way, which is also the ResourceQuota's own shape.
#QuotaFigures: {
	"requests.cpu":                                #CPUQuantity
	"requests.memory":                             #MemoryQuantity
	"limits.memory":                               #MemoryQuantity
	pods:                                          int & >=1
	"requests.storage":                            #MemoryQuantity
	"count/clusters.postgresql.cnpg.io":           int & >=0
	"count/bucketclaims.objectstorage.k8s.io":     int & >=0
	"count/workloads.capabilities.holos.run":      int & >=0
	"count/agents.api.kagent.dev":                 int & >=0
	"count/servicemonitors.monitoring.coreos.com": int & >=0
	"count/podmonitors.monitoring.coreos.com":     int & >=0
	"count/prometheusrules.monitoring.coreos.com": int & >=0
	// On a cluster that has the projects' Alertmanager (#Cluster.components,
	// prometheus-projects).
	"count/alertmanagerconfigs.monitoring.coreos.com"?: int & >=0
	// On a cluster that has the dashboards (#Cluster.components, perses).
	"count/persesdashboards.perses.dev"?: int & >=0
	// Only a cluster that offers scheduled-jobs has this one.
	"count/cronjobs.batch"?: int & >=0
}

// #Quota is what a claim may ask for: any of #QuotaFigures, each optional.
#Quota: {
	"requests.cpu"?:                                #CPUQuantity
	"requests.memory"?:                             #MemoryQuantity
	"limits.memory"?:                               #MemoryQuantity
	pods?:                                          int & >=1
	"requests.storage"?:                            #MemoryQuantity
	"count/clusters.postgresql.cnpg.io"?:           int & >=0
	"count/bucketclaims.objectstorage.k8s.io"?:     int & >=0
	"count/workloads.capabilities.holos.run"?:      int & >=0
	"count/agents.api.kagent.dev"?:                 int & >=0
	"count/servicemonitors.monitoring.coreos.com"?: int & >=0
	"count/podmonitors.monitoring.coreos.com"?:     int & >=0
	"count/prometheusrules.monitoring.coreos.com"?: int & >=0
	// This one and the next have no effect on a cluster without the kind.
	"count/alertmanagerconfigs.monitoring.coreos.com"?: int & >=0
	"count/persesdashboards.perses.dev"?:               int & >=0
	// It has no effect on a cluster that does not offer scheduled-jobs.
	"count/cronjobs.batch"?: int & >=0
}

// #Project is one claim.
#Project: {
	// name is the projects key, the project's one name: its namespace,
	// AppProject, Application, Quay organization and group paths are all
	// named exactly this, with nothing added or derived.
	name: #Name

	// displayName and description say what the project is for, in plain
	// words: the platform writes them to the project's namespace as the
	// annotations holos.run/display-name and holos.run/description, as KRO
	// does for a project claimed in the console, and the platform broker
	// reports them to the console (HolosBroker.gitProjects,
	// components/holos-broker.cue). One line each, no longer than the console
	// takes.
	displayName?: #Text & strings.MaxRunes(63)
	description?: #Text & strings.MaxRunes(500)

	// metadata.labels are the claim's labels, under Kubernetes' rules for a
	// label, for what comes to select claims. holos.run/project-name is set from
	// name, as #Cluster sets holos.run/cluster-name, so any claim can be named
	// without declaring anything; a claim adds its own here. Nothing reads them
	// yet, and they render nowhere.
	metadata: labels: #Labels & {
		"holos.run/project-name": name
	}

	// clusterSelector selects the clusters the claim lands on, by their
	// labels. It is required: a field with a default would make a forgotten
	// selector {} and land the claim on every cluster. A claim without one,
	// or whose selector selects no cluster, fails cue vet (claimClusters,
	// collections.cue). Nothing yet lets a cluster refuse a claim that
	// selects it.
	clusterSelector!: #ClusterSelector

	// ownerAccess is the built-in ClusterRole the project's owner group is
	// bound to in the project's namespace: admin by default, to create,
	// change and delete anything namespaced, including RBAC within the
	// namespace; edit, the same without RBAC; or view, read only. It is
	// Kubernetes' own vocabulary, so a claim chooses among roles every
	// cluster has.
	ownerAccess: *"admin" | "edit" | "view"

	// runtime is what runs the claim's actors. name is the runtime, Agent
	// Substrate, the one there is: a closed list of one, which is where a
	// vendor's runtime would be added. sandboxClass is Substrate's own term,
	// and so the field's, for what isolates an actor from its node: gvisor, a
	// gVisor sandbox, by default, or microvm, a Kata guest on Cloud Hypervisor
	// with a kernel of its own (README.md, Substrate, The microVM class).
	//
	// In Substrate a class is a worker pool's, and an atespace has no default
	// one. The platform renders no worker pool for a claim today, so nothing
	// reads the class beyond its check: a claim may ask only for a class each
	// of its clusters runs (#Cluster.sandboxClasses), and one that asks for
	// microvm on a cluster that runs only gVisor fails cue vet and the render,
	// with the claim, the class and the cluster in the error
	// (claimSandboxClasses, collections.cue).
	runtime: {
		name:         *"substrate" | "substrate"
		sandboxClass: *"gvisor" | "microvm"
	}

	// kagent opts the claim in to kagent's agents in its namespace
	// (components/kagent.cue, Kagent.claims): kagent's controller watches the
	// namespace, its authorizer lets the claim's owners and editors use the
	// agents there, Substrate's credential provider may resolve the
	// agents' Secrets there through a Role the agent names, and the platform
	// renders the claim's worker pool, of its runtime's sandbox class, that
	// the agents' actors run on. False by default.
	// docs/item-agent.md is an example of an agent. Each cluster the claim lands on must take
	// kagent with its authorizer, since a claim's agents are kagent's
	// tenants; otherwise it fails cue vet and the render with a sentence naming the
	// claim, the cluster and what is wrong (claimKagent, collections.cue).
	kagent: *false | true

	// temporal opts the claim in to Temporal, the server the temporal
	// component runs (the Temporal planning project): a Temporal namespace
	// named for the claim, roles in it for the claim's owners, editors and
	// viewers, and a machine identity for its workers. False by default, so
	// a claim that says nothing renders as before. Each cluster it lands on
	// must take temporal, and its name must leave room for the namespace
	// Job's container, create-<claim>-namespace, in 63 characters, so at most
	// 46; otherwise it fails cue vet and the render with a sentence naming
	// the claim, the cluster and what is wrong (claimTemporal,
	// collections.cue). The temporal component makes the namespace, and the
	// project component renders the rest (components/project, README.md, A
	// claim opts in to Temporal): the temporal-permissions attribute of the
	// role groups, <claim>:admin, <claim>:write and <claim>:read; the
	// confidential Keycloak client temporal-worker-<claim>, whose service account is
	// in the group /projects/<claim>/temporal/workers, <claim>:worker and
	// <claim>:write; its access token, refreshed into the Secret
	// <claim>-temporal-token; and the ConfigMap temporal that says where the
	// server is.
	temporal: *false | true

	// production makes the project production: only a change that is merged in
	// Git changes what it runs (docs/production.md). The platform sets the mark once
	// everything the project runs is in Git, and says on the namespace what is not.
	// Take the field away to end it. Each cluster the claim lands on must mark
	// projects, or the render fails (claimProduction, collections.cue).
	production?: #Production

	// quota asks for other figures than the platform's default for the
	// claim's ResourceQuota (#Quota). A claim that says nothing gets each
	// cluster's default (#Cluster.claimQuota, clusters.cue); one that asks
	// gets what it asks for each figure it names and the default for the
	// rest, up to the cap of each cluster it lands on, and a figure above a
	// cap fails cue vet and the render with a sentence naming the claim, the
	// figure, the cluster and whom to ask (claimQuotas, collections.cue).
	quota: #Quota

	// route is the claim's hostname on the ingress Gateway, behind Keycloak
	// sign-in from the start: host, a DNS label, which makes the hostname
	// <host>.<project>.<ingressDomain>, one label under the claim's zone
	// (IngressGateway.#Claim); service, a Service of the claim's own
	// manifests (projects/<project>/), whose selector picks the workload's
	// pods; and port, one of that Service's ports. A claim with no route
	// renders none, as before.
	//
	// The platform renders the rest in the claim's platform Application,
	// project-<project> (components/project): the route, from the hostname
	// to an oauth2-proxy of the claim's own, which sends a request with no
	// session to Keycloak, admits only the claim's owners, editors and
	// viewers, and passes the person's identity to the workload; the
	// proxy's public Keycloak client, project-<project>; and the mesh
	// policy that keeps every other caller off the workload's pods. The
	// claim's own name, <project>.<ingressDomain>, is not offered as a
	// hostname: the zone's listener is a one-label wildcard, and that name
	// is on the shared listener, beside the platform's hosts. The render
	// checks the route against the claim's manifests (ClaimRoute.check,
	// components/project.cue).
	route?: {
		host:    #HostLabel
		service: #ServiceName
		port:    int & >=1 & <=65535
	}

	// owners are the project's owners by email, at least one, which the
	// project component checks (components/project): a constraint here
	// would make the schema itself unsatisfiable, since its owners are
	// empty until a claim fills them. A pattern constraint alone does not
	// reject a key that does not match it, so the key is unified into
	// email, where #Email does.
	owners: [EMAIL=string]: #Owner & {email: EMAIL}

	// editors and viewers are the rest of the project's members by email,
	// written as owners are and for the same reason. Either may be empty,
	// unlike owners: a project needs someone to own it and no one to read it.
	// Each is a membership of the role's group and so of its Quay team, and
	// Quay makes an editor admin of any repository they create. The editor
	// group is also bound to the edit ClusterRole in the project's namespace,
	// so editors and their group reach holos-authenticator's allowlist
	// (#ProjectBoundRoles, #ProjectBoundGroupClaims and
	// #ProjectBoundMembers, collections.cue). Nothing in Kubernetes binds
	// the viewer group, so viewers do not.
	editors: [EMAIL=string]: #Owner & {email: EMAIL}
	viewers: [EMAIL=string]: #Owner & {email: EMAIL}
}

// projects is the collection, keyed by name. The key is unified into name,
// where #Name refuses a malformed one: a pattern constraint on the key alone
// would skip it rather than fail.
projects: [NAME=string]: #Project & {name: NAME}

// manifests are the claims' own manifests, the plain YAML files in
// projects/<name>/ beside projects/<name>.cue, by their path from this
// directory, <name>/<file>: a file may hold several documents. They are read
// here, with CUE's @embed, because an embedded file's path is relative to the
// file that embeds it, so this directory and not a component's; the root
// checks them and the project component renders them into the claim's own
// directory in deploy/ (claimManifests and projectManifests, manifests.cue).
// An empty glob is no error, so a clone with no claim directory renders.
manifests: {
	// yaml and yml are the manifests' text, the files whose names end .yaml
	// or .yml directly in a claim's directory. A glob matches no name that
	// starts with a dot unless it says so, so a dotfile is not among them.
	yaml: _ @embed(glob="*/*.yaml", type=text, allowEmptyGlob)
	yml:  _ @embed(glob="*/*.yml", type=text, allowEmptyGlob)

	// files are every file under projects/<name>/ the globs below can see, by
	// path, for the root to refuse each that is not <name>/<file>.yaml or
	// .yml (claimManifests): a dotfile, a .YAML, a .json, a README, a file in
	// a directory below the claim's. A glob has no recursive **, so these name
	// each depth: every file in a claim's directory and in the three levels of
	// directories below it, and the dotfiles and hidden directories of the
	// first two levels. A file deeper than that, or below a hidden directory
	// deeper down, is not seen, and not read either.
	files: {
		for F, _ in _depth2 {(F): true}
		for F, _ in _dot2 {(F): true}
		for F, _ in _depth3 {(F): true}
		for F, _ in _dot3 {(F): true}
		for F, _ in _dotdir3 {(F): true}
		for F, _ in _depth4 {(F): true}
		for F, _ in _depth5 {(F): true}
	}
	_depth2:  _ @embed(glob="*/*", type=binary, allowEmptyGlob)
	_dot2:    _ @embed(glob="*/.*", type=binary, allowEmptyGlob)
	_depth3:  _ @embed(glob="*/*/*", type=binary, allowEmptyGlob)
	_dot3:    _ @embed(glob="*/*/.*", type=binary, allowEmptyGlob)
	_dotdir3: _ @embed(glob="*/.*/*", type=binary, allowEmptyGlob)
	_depth4:  _ @embed(glob="*/*/*/*", type=binary, allowEmptyGlob)
	_depth5:  _ @embed(glob="*/*/*/*/*", type=binary, allowEmptyGlob)
}

// #Production is where the objects of a production project come from: a
// connected repository of the project's own, its main branch and a path, which
// one Application of the project syncs (docs/project-git.md); or platform, for a
// claim whose manifests are all in this repository (projects/<name>/).
#Production: {
	repository!: =~"^https://github[.]com/[-A-Za-z0-9]+/[-A-Za-z0-9._]+$"
	branch:      =~"^[-A-Za-z0-9._/]+$" | *"main"
	path!:       =~"^[-A-Za-z0-9._/]+$"
} | {
	platform!: true
}
