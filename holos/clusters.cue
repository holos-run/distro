package holos

import (
	"list"
	"math"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
	"struct"

	pin "go.holos.run/distro/holos/pins"
	proj "go.holos.run/distro/holos/projects"
)

// #Capability is something a cluster offers to its projects
// (providers.holosAPI.capabilities), with the fields of the spec of
// holos-api's Capability. The API server checks the same rules again.
//
//   - access says which projects it is available to: every one, those in
//     projects, or none. An empty projects is no project, never every one.
//   - enabledByDefault says whether those projects have it with no step of
//     their own. When it is false, enabledProjects are the ones the
//     platform's owner turns it on for.
//   - instructions are one SKILL.md, with its name and description in the
//     header, that says how to use it with kubectl.
//   - resources are the kinds it offers, which are what is limited and
//     counted. They are custom resources in a project's namespace, or
//     Kubernetes' own CronJob, and no other kind of Kubernetes.
//   - lists and forms say how the Holos console shows what a project made with
//     it, and how a person makes or changes such an object. Each names one of
//     resources. A path is the names of the fields to one field, with a dot
//     between them. A form has no rule for a value: the API server decides
//     whether one is right.
#Capability: {
	_id:          #ID
	displayName?: strings.MaxRunes(63)
	description?: strings.MaxRunes(1024)
	category?:    strings.MaxRunes(63)
	contact?:     strings.MaxRunes(253)

	access: *"Open" | "Limited" | "Withdrawn"
	if access == "Limited" {
		projects: [...#ID]
	}
	enabledByDefault: bool | *true
	if !enabledByDefault {
		enabledProjects: [...#ID]
	}

	instructions?: strings.MaxRunes(8192) & =~"^---\n"
	if _id != "static-sites" && _id != "telemetry" {
		instructions!: _
	}
	resources?: [...{
		group:    "batch" | =~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)+$" & !~"(^|[.])k8s[.]io$"
		resource: =~"^[a-z]([-a-z0-9]*[a-z0-9])?$"
		if group == "batch" {
			resource: "cronjobs"
		}
	}]
	lists?: [...{
		group!:    string
		resource!: string
		columns!: [_, ...] & [...{
			label!: strings.MinRunes(1) & strings.MaxRunes(63)
			path!:  =~"^(metadata[.](name|creationTimestamp)|(spec|status)([.]\(Field))+)$"
			// linkPath is the field with the https address the value links to.
			linkPath?: =~"^(spec|status)([.]\(Field))+$"
			// Time is for a field with a time, and Count for one with a list,
			// whose number of entries is shown.
			format: *"Text" | "Time" | "Count"
		}]
	}]
	forms?: [...{
		name!:     ID
		title!:    strings.MinRunes(1) & strings.MaxRunes(63)
		group!:    string
		resource!: string
		action!:   "Create" | "Change"
		fields!: [_, ...] & [...{
			label!: strings.MinRunes(1) & strings.MaxRunes(63)
			help?:  strings.MaxRunes(512)
			input!: "Text" | "Choice" | "Number" | "YesNo" | "EmailList"
			path!:  =~"^(metadata[.]name|spec([.]\(Field))+)$"
			if input == "Choice" {
				choices!: [_, ...] & [...{value!: string | int, label?: strings.MaxRunes(63)}]
			}
		}]
	}]

	let Field = "[A-Za-z][A-Za-z0-9_-]*"
	let ID = =~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" & strings.MaxRunes(63)
	#ID: ID
}

// #ProjectCapabilities are the capabilities that a project uses with an object
// of its own (Capabilities, components/capabilities.cue), as a cluster has them.
//
//   - offered are the ones that the platform's owner offers, by ID, each with
//     who may use it and whom to ask. What it is comes from its definition. One
//     that is not offered can be made by nobody.
//   - limits are the most that one object may ask for, and hold for everyone
//     who writes one, with kubectl, in Git or through a controller.
#ProjectCapabilities: {
	offered: [ID=or(#CapabilityIDs)]: {
		// provider is what makes the objects real on the cluster. This is the
		// place where a platform engineer picks one. none makes nothing: an
		// object is checked and kept, and no more. The item that brings a
		// provider adds its name here.
		//
		//   - workloads: agent-substrate runs each Workload as one actor
		//     (Capabilities.controller), and needs pins.capabilities.controller.
		//   - pull-request-previews: temporal runs each Preview as a workflow of
		//     the Temporal worker (Capabilities.previews). It needs
		//     pins.capabilities.worker, workloads with a provider, and previews,
		//     below.
		//   - databases, caches: in-cluster gives each a server of its own in the
		//     project's namespace, with no backup (Capabilities.data). It needs
		//     pins.capabilities.controller, kro, and the image of the server,
		//     pins.capabilities.postgresql or valkey.
		//   - buckets: in-cluster gives each project one store for its buckets, an
		//     actor on Agent Substrate, with no backup (Capabilities.buckets). It
		//     needs pins.capabilities.controller and rustfs.
		//   - search-indexes: in-cluster gives each an OpenSearch of its own, an
		//     actor on Agent Substrate, with no backup (Capabilities.search). It
		//     needs pins.capabilities.controller and opensearch.
		//   - model-access: agentgateway gives a project the use of a model through
		//     a gateway that holds the key (AgentGateway). It needs the component
		//     agentgateway, pins.capabilities.controller, and models, below.
		//   - temporal: temporal gives a project a namespace on the cluster's
		//     Temporal for tests (Capabilities.temporal). It needs the components
		//     temporal-test and temporal-worker-controller, pins.capabilities.temporal,
		//     temporalWorkers and projects.
		provider: *"none" | "agent-substrate" | "temporal" | "in-cluster" | "agentgateway"
		if ID == "workloads" {
			provider: "none" | "agent-substrate"
		}
		if list.Contains(["pull-request-previews", "temporal"], ID) {
			provider: "none" | "temporal"
		}
		if list.Contains(["databases", "caches", "buckets", "search-indexes"], ID) {
			provider: "none" | "in-cluster"
		}
		if ID == "model-access" {
			provider: "none" | "agentgateway"
		}

		// access is Limited unless it is set, so that a capability is offered to
		// nobody by mistake. The rest means what it does in #Capability.
		access: *"Limited" | "Open" | "Withdrawn"
		if access == "Limited" {
			projects: [...#DNSLabel]
		}
		enabledByDefault: bool | *true
		if !enabledByDefault {
			enabledProjects: [...#DNSLabel]
		}
		contact!: strings.MaxRunes(253)
	}

	// previews connect repositories to projects, for pull-request-previews: by
	// the project's name, and then by the source's, each PreviewSource that the
	// cluster has (docs/pull-request-previews-sources.md). To end a source, take
	// it out first and leave the project, whose entry is the worker's right to
	// clean up there. Take the project out when it has no Preview left.
	previews: {
		// app is the slug of the GitHub App that the worker acts as, which is
		// installed on each repository. No other system uses it.
		app: #DNSLabel | *"holos-capability-previews"
		projects: [#DNSLabel]: [strings.MaxRunes(40) & #DNSLabel]: {
			repository!: =~"^https://github[.]com/[-A-Za-z0-9]+/[-A-Za-z0-9_.]+$"
			baseBranch!: strings.MaxRunes(255) & =~"^[A-Za-z0-9_][-A-Za-z0-9_./]*$"
			recipe:      =~"[.]ya?ml$" | *".holos/preview.yaml"
			eligible?: {
				authors?: [...string]
				label?: strings.MinRunes(1) & strings.MaxRunes(50)
			}
			secrets?: [...{name!: #DNSLabel, secretRef!: name!: string}]
			limits: {
				previews!: int & >=1 & <=100
				// sharedSets is the most sets of shared data at one time, and none
				// unless set. sharedIdle is how long one stays that no preview uses,
				// 1h unless set.
				sharedSets?: int & >=0 & <=20
				sharedIdle?: =~"^[1-9][0-9]*(s|m|h)$"
				imagePrefixes!: [_, ...] & [...=~"/$"]
				hosts?: [...string]
			}
		}

		// connect lets the owners of a project connect a repository themselves,
		// with a PreviewRepository, and no change in Git
		// (Capabilities.repositories). Unset, only projects, above, connects one.
		// These are the limits: a request may ask for less, and never for more.
		connect?: {
			// clientID is the App's client ID, which GitHub shows to everyone who
			// signs in.
			clientID!: =~"^[A-Za-z0-9.]+$"
			// owners are the organizations and the accounts of GitHub whose
			// repositories may be connected, with what a recipe there may name. Someone
			// who administers one of these repositories can run what they like as a
			// preview, so list only those that the platform trusts so far.
			owners!: [=~"^[A-Za-z0-9][-A-Za-z0-9]{0,38}$"]: {
				imagePrefixes!: [_, ...] & [...=~"/$"]
				hosts?: [...string]
			}
			// The most repositories of one project, and the most previews and sets of
			// shared data of all of them together.
			repositories: int & >=1 & <=100 | *3
			previews:     int & >=1 & <=100 | *5
			sharedSets:   int & >=0 & <=20 | *3
			// label gives a preview to a pull request of someone who may not push.
			label: strings.MinRunes(1) & strings.MaxRunes(50) | *"preview"
		}
	}

	// programPaths are what the platform says of the paths of a Workload that
	// programs may call (docs/project-capabilities.md, Programs). A path that is in none
	// of these lists waits for an owner of its project. deny wins over allow, and both
	// win over an owner.
	programPaths: #ProgramPaths

	// models are the model providers of model-access, by name, and the projects
	// that may use each, with the models that each may use. The key of a provider is a
	// Secret of the platform's (AgentGateway.providers), and no project gets it.
	models: {
		providers: [or(#ModelProviders)]: projects: [#DNSLabel]: [_, ...] & [...=~"^[a-z0-9][-.a-z0-9]*$"]

		// limits are what one project may use in a minute, of all its models
		// together, and are the same for every project. The gateway counts them,
		// and answers 429 over a limit. An answer's tokens are counted after it, so
		// one long answer can go over.
		limits: {
			requestsPerMinute: int & >=1 | *60
			tokensPerMinute:   int & >=1 | *200000
		}

		// budgets are what one project may spend on models in a day, in dollars, of all its
		// apps and agents together (ModelBudgets): default for each project, and projects
		// for one that has another amount, by its name. A spent budget refuses until
		// midnight UTC, with 429. They hold on a cluster that names model-budgets, and a
		// change needs no restart.
		budgets: {
			#Dollars: number & >0 & <=40000 & math.MultipleOf(0.01)
			default:  #Dollars | *10
			projects: [#DNSLabel]: #Dollars
		}

		// prices are the list prices of models that the gateway has no price for yet, in
		// dollars for a million tokens, by the provider and the model. The gateway has those
		// in ModelBudgets.priced, and a price here goes before its own. cacheWrite1h is that of
		// a cache that is kept for an hour.
		prices: [or(#ModelProviders)]: [=~"^[a-z0-9][-.a-z0-9]*$"]: close({
			input!:        number & >0
			output!:       number & >0
			cacheRead!:    number & >0
			cacheWrite!:   number & >0
			cacheWrite1h!: number & >0
		})

		// masks are the bank's own numbers that the gateway masks in every prompt,
		// beside cards, social security numbers, IBANs and account numbers
		// (ModelMasks): a name, which the log has, and a regular expression in the
		// syntax that Go and Rust share. The whole match is masked.
		masks: [#DNSLabel & !~"^(card|ssn|iban|account)$"]: regexp.Valid

		// unread lets a project send what the gateway's checks cannot read, by the
		// project's name. Both are off unless set (ModelReads).
		unread: [#DNSLabel]: {
			// files are images, PDFs and other files.
			files: bool | *false
			// providerTools are the tools that the model provider runs, such as its web
			// search, web fetch and code execution, the MCP servers that a call asks the
			// provider to use, and links that it opens. They reach the internet from the
			// provider's side, where no list of hosts holds.
			providerTools: bool | *false
		}
	}

	let Models = models
	limits: {
		// workload are the limits of one Workload: the containers, and their CPU
		// and memory together; and the starts of the images that they may run, each up
		// to a slash.
		workload: {
			containers: int & >=1 & <=16
			cpu:        =~"^[1-9][0-9]*m?$"
			memory:     #Quantity
			imagePrefixes: [...=~"^[a-z0-9][-.a-z0-9]*(:[0-9]+)?/([a-z0-9][-._a-z0-9]*/)*$"]
		}
		// The most storage of one Database and of one SearchIndex, and the most
		// memory of one Cache. A SearchIndex holds its storage in memory, and takes
		// 4Gi more, which must fit one of Substrate's workers.
		database: size:    #Quantity
		searchIndex: size: #Quantity
		cache: memory:     #Quantity
		// The room of all the buckets of one project together. Their store holds it
		// in memory, and takes 512Mi more.
		bucketStore: size: #Quantity | *"1Gi"
		// modelAccess are the model providers that a ModelAccess may name: those
		// that a project may use (models).
		modelAccess: modelProviders: [for P, V in Models.providers if len(V.projects) > 0 {P}]
		// retentionDays is the longest that a TemporalNamespace may keep the history of
		// a closed workflow. The histories of all projects are in one database.
		temporalNamespace: retentionDays: int & >=1 & <=365 | *30
	}

	#DNSLabel: strings.MaxRunes(63) & =~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$"
	#Quantity: =~"^[1-9][0-9]*(Mi|Gi|Ti)$"
	#CapabilityIDs: ["workloads", "databases", "caches", "buckets", "search-indexes", "model-access", "pull-request-previews", "temporal"]
	#ModelProviders: ["anthropic"]
}

// #ProgramPaths are the lists of #Cluster.capabilities.programPaths.
#ProgramPaths: {
	#DNSLabel: strings.MaxRunes(63) & =~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$"

	#Issuer: =~"^https://[a-z0-9][-.a-z0-9]*(:[0-9]+)?(/[-A-Za-z0-9._~/]*)?$"

	// #Path is a whole path, and #Start that or the start of one and a *. Neither is
	// the whole app, and neither has a segment that starts with a dot.
	#Path:  strings.MaxRunes(200) & =~"^(/[A-Za-z0-9_~-][A-Za-z0-9._~-]*)+/?$" & !~"^/oauth2(/|$)"
	#Start: strings.MaxRunes(200) & =~"^/[A-Za-z0-9._~/-]*[*]?$"

	// issuers are those whose tokens a path may take, such as
	// https://token.actions.githubusercontent.com. An issuer here opens nothing. The
	// cluster's own is not in the list: a token of it counts in the project of its
	// pod alone.
	issuers: [...#Issuer]

	// allow are open with no approval of an owner. Each is as whole as an approval: a
	// change of the way or of what it needs in the Workload is another path, which waits.
	allow: [...{
		project!: #DNSLabel
		kind:     "Workload"
		name!:    #DNSLabel
		path!:    #Path
		{
			way!:    "github" | "standard-webhooks"
			secret!: strings.MinRunes(1)
			key!:    strings.MinRunes(1)
		} | {
			way!:    "token"
			issuer!: or(issuers)
			subjects!: [=~"^[A-Za-z0-9][-A-Za-z0-9:/@._+=|~]*[*]?$", ...]
		} | {
			way!: "cluster-token"
		}
	}]

	// deny stay closed, whoever approved them. A field that is not there stands for
	// any, and an entry with none closes every path to programs. The people of the
	// project read the reason.
	deny: [...{
		project?: #DNSLabel
		name?:    #DNSLabel
		path?:    #Start
		way?:     "github" | "standard-webhooks" | "token" | "cluster-token"
		reason!:  strings.MinRunes(1) & strings.MaxRunes(300)
	}]

	// addresses are the only blocks that may call a path from outside the cluster, such
	// as those of the webhooks of GitHub (https://api.github.com/meta). A caller has to
	// be in each entry that picks the path. A call from inside the cluster has no such
	// address, and only a pod of the project itself can make one.
	addresses: [...{
		project?: #DNSLabel
		name?:    #DNSLabel
		path?:    #Start
		from!: [net.IPCIDR, ...net.IPCIDR]
	}]
}

// #OutsideHosts are the lists of the hosts outside the cluster that the objects
// of its projects may name (#Cluster.outsideHosts, clusters.cue;
// docs/outside-hosts.md).
//
//   - allow are the hosts that every project may use, and deny those that none
//     may. A deny wins over each allow, whoever wrote it.
//   - projects are the same for one project, added to those of the cluster.
//     stillUses are hosts that the deny list names and that the project used
//     before it did. They stay open for that project until it has moved.
//   - watched are the projects whose pods can still call every host, on a cluster
//     that holds the pods too (pins.capabilities.hosts), and watchedGateway is the
//     same for Substrate's egress gateway. List the projects that exist when a
//     cluster takes this rule, read what they call, allow what has to stay, and
//     take each off the list. It ends empty (docs/outside-hosts.md, Hold a
//     project).
//
// A * in deny stands for any characters of a name, dots too, and in allow for
// characters of one label.
#OutsideHosts: {
	allow: [...#AllowedHost]
	deny: [...#DeniedHost]
	projects: [=~"^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$"]: {
		allow: [...#AllowedHost]
		deny: [...#DeniedHost]
		stillUses: [...#HostName]
	}
	watched: [...=~"^[a-z][a-z0-9]*(-[a-z0-9]+)*$"]
	watchedGateway: bool | *false
}

// #HostName is a host's name in lower case, with a dot in it and with no
// scheme, port or dot at the end. The last label starts with a letter, so it is
// never an address.
#HostName: strings.MaxRunes(253) & =~"^([a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?[.])+[a-z]([-a-z0-9]{0,61}[a-z0-9])?$"

// #AllowedHost has at least two whole labels at its end, so that no entry
// allows a whole top-level domain.
#AllowedHost: strings.MaxRunes(253) & =~"^([-*a-z0-9]{1,63}[.])*[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?[.][a-z]([-a-z0-9]{0,61}[a-z0-9])?$"

#DeniedHost: strings.MaxRunes(253) & =~"^([-*a-z0-9]{1,63}[.])+[a-z]([-a-z0-9]{0,61}[a-z0-9])?$"

// #ProjectAccess is who may call the projects of a cluster, and from which
// addresses their names can be reached (#Cluster.projectAccess, clusters.cue;
// docs/project-access.md). The lists of the cluster hold for every project, and
// projects adds those of one. capabilities-access writes them as policies of the
// mesh, so a cluster with a list pins its image (pins.capabilities.access).
//
//   - callers are apps of other projects. A denied one is refused whatever an
//     owner of the called project allows. An allowed one may call one service.
//   - addresses are blocks of the addresses of clients at the ingress Gateway. A
//     project with an allow list is closed to every other address, and one with no
//     list is open to all that can reach the Gateway.
//   - widest is the widest block that an owner may allow in a policy of their own, as
//     the least length of its prefix (components/ingress-gateway/access-rules.cue).
#ProjectAccess: {
	#AccessLists
	widest: {
		ipv4: int & >=1 & <=32 | *20
		ipv6: int & >=1 & <=128 | *48
	}
	projects: [_#ProjectName]: {
		#AccessLists
		widest?: {
			ipv4?: int & >=1 & <=32
			ipv6?: int & >=1 & <=128
		}
	}
}

#AccessLists: {
	callers: {
		allow: [...#AllowedCaller]
		deny: [...#DeniedCaller]
	}
	addresses: {
		allow: [...#AddressBlock]
		deny: [...#AddressBlock]
	}
}

_#ProjectName: =~"^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$"
_#AccountName: strings.MaxRunes(253) & =~"^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?([.][a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?)*$"

// #AllowedCaller is one app and one service. The pods that name no ServiceAccount
// share default, so it stands for no app.
#AllowedCaller: {
	project!:        _#ProjectName
	serviceAccount!: _#AccountName & !="default"
	service!:        _#ProjectName
}

// #DeniedCaller is every app of the project without a ServiceAccount, and is
// refused at the whole called project without a service.
#DeniedCaller: {
	project!:        _#ProjectName
	serviceAccount?: _#AccountName
	service?:        _#ProjectName
}

// #AddressBlock is a block of IPv4 or IPv6 addresses, such as 192.0.2.0/24.
#AddressBlock: net.IPCIDR & string

// Sites and clusters are the platform's per-site and per-cluster data. A
// component reads its cluster as Cluster (components/component.cue), so
// adding a cluster starts with a new entry here (README.md, "Adding a
// cluster"); platform/platform.cue renders each cluster's own list of
// components, clusterRegistry (registry.cue).

// #Site is a place clusters run: the people who own the platform there, the
// domains its hostnames and its emails are in, and the network services its
// clusters share.
#Site: {
	name: string
	// privateDomain is the site's private DNS zone. Every platform hostname
	// is under it, in its cluster's ingressDomain (#Cluster), and dns, below,
	// is how a pod resolves one. Email addresses are identities, not
	// hostnames, and are no part of it: they are in emailDomain.
	privateDomain: string

	// emailDomain is the domain of the email addresses the platform derives
	// on every cluster of the site, <user>@<emailDomain>: Quay's controller
	// user's (components/quay.cue), each Quay organization's,
	// quay+<organization>@<emailDomain> (components/quay, components/project),
	// the automation organization's, which cmd/quay-bootstrap is given as
	// -email-domain. It is
	// required and has no default, privateDomain least of all: a zone need
	// not be a domain anyone has mail in, as localhost is not. It is the
	// domain half of an email (proj.#Email), in lower case and dotted. A
	// person's email is their own, an owner's below as a claim's member's,
	// and need not be in it.
	emailDomain!: =~"^[^@[:space:]A-Z]+\\.[^@[:space:]A-Z]+$"

	// owners are the platform's people on the site, keyed by email, at least
	// one. On every cluster of the site keycloak-realm renders a User for
	// each, with their name and a password generated in the cluster, and the
	// platform controller makes them in the realm and puts them in the
	// platform's owner group
	// (Keycloak.users and Keycloak.groups.owners, components/keycloak.cue),
	// whose members are Argo CD admins and cluster admins;
	// holos-authenticator lets each use kubectl
	// (PlatformAuthenticator.users), and Quay makes each a superuser
	// (Quay.superUsers). No component names a person: an owner is here, and
	// anyone else is in the people collection or a claim.
	owners: [EMAIL=string]: #SiteOwner & {email: EMAIL}
	owners: struct.MinFields(1)

	// credentialHost, if set, is the ssh host whose ~/.config/holos holds
	// the site's cluster state, each cluster's kubeconfig in
	// talos/<cluster>/. The start page shows the rsync that copies it,
	// before the command that gets an owner's password (components/start).
	credentialHost?: =~"^[A-Za-z0-9]([-A-Za-z0-9.@]*[A-Za-z0-9])?$"

	// dns is how a pod resolves the names under privateDomain, where the
	// ingress Gateway's hostnames are, and a site states which of the two: it
	// has no default.
	//
	// forward is for a site whose own resolvers serve the zone, as the
	// garage's router does. They hold a *.<ingressDomain> record for each
	// cluster, pointing at its ingress Gateway, and one for the name of a
	// named API endpoint (serviceAccountIssuer), pointing at the control
	// plane, and CoreDNS forwards privateDomain to them (components/coredns).
	//
	// rewrite is for a site with no resolver to forward to, such as a laptop.
	// CoreDNS answers every name under the cluster's ingressDomain itself,
	// with the address of the ingress Gateway's Service. It is scoped to
	// ingressDomain and never to privateDomain: with a zone of localhost it
	// would otherwise answer for localhost. itself, and for every other
	// cluster's names. It serves pods alone, so whatever else must resolve a
	// name, a browser or kubectl on the host, does so by its own means. It
	// has no exception for a named API endpoint: a serviceAccountIssuer under
	// ingressDomain would resolve, for a pod, to the ingress Gateway and not
	// the control plane, so a cluster on such a site names its API endpoint
	// outside ingressDomain or by address.
	dns!: {
		forward!: {
			// resolvers serve privateDomain.
			resolvers!: [...net.IPv4 & string] & [_, ...]
		}
	} | {
		rewrite!: {}
	}

	// ceph is the Ceph cluster the site's hosts run, which ceph-csi-rbd
	// provisions volumes from. The driver creates no pool and no user. A site
	// with no Ceph cluster leaves it out, and a cluster whose storage is ceph
	// cannot run there (#Cluster.cephCluster).
	ceph?: {
		// fsid names the Ceph cluster; ceph-csi calls it the clusterID.
		fsid: =~"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"
		// monitors are the monitors' v1 addresses, port 6789. The kernel
		// RBD client maps an image with the msgr1 protocol unless told
		// otherwise, so these work for the provisioner and the node plugin.
		monitors: [...string] & [_, ...]
	}
}

// #SiteOwner is one of a site's owners (#Site.owners): the email and the
// username a claim's member has, with the same derivation (proj.#Owner), so
// the username is the email's local part unless set, and the name the realm
// import gives the user. The name is required because the realm requires it:
// Keycloak's VERIFY_PROFILE form stops a user with no name at first login.
#SiteOwner: {
	proj.#Owner

	firstName!: strings.MinRunes(1)
	lastName!:  strings.MinRunes(1)
}

#Cluster: {
	name: =~"^[a-z][a-z0-9-]{0,30}$"
	site: #Site

	// autoSync is whether the cluster's Applications, the platform's and the
	// claims', sync automatically, with prune and selfHeal. Set it false to
	// hand a cluster to someone who works on it live: each Application then
	// has no spec.syncPolicy.automated, so Argo CD syncs only when asked, and
	// a change made by hand stays. The manifests in holos/deploy stay what the
	// cluster is rendered from, and a manual sync makes the cluster match them.
	autoSync: bool | *true

	// metadata.labels are what a ProjectClaim's clusterSelector selects on,
	// under Kubernetes' rules for a label. Two are set from the data, as
	// Kubernetes sets kubernetes.io/metadata.name, so any cluster can be named
	// without declaring anything; a cluster adds its own here. name stays a
	// top-level field: it is the label's source, and moving it would rewrite
	// every reader for no gain (Second_Cluster interview Q12).
	metadata: labels: proj.#Labels & {
		"holos.run/cluster-name": name
		"holos.run/site":         site.name
	}

	// components names the optional entries of the registry the cluster
	// takes, beside the stack up to standard, which every cluster takes but
	// for the entries that require an arm of a union it is not on
	// (#Registration.priority and requires). A name outside #OptionalComponents, whether a
	// typo, an entry further down the stack or a claim, fails cue
	// vet. The order here does not matter: a cluster syncs them in the registry's
	// order (clusterRegistry, registry.cue).
	components: [...or(#OptionalComponents)]

	// promotion.enforce is whether the check before the sync refuses on a
	// cluster that promotes (Promotion.policy, components/promotion.cue), or
	// only warns and records. It defaults to refusing, so the check is never
	// loosened by leaving the field out, and that default is wrong for a
	// cluster that starts to promote: the policy renders as soon as the
	// cluster takes kyverno and kargo with Quay (Promotion.enabled), while
	// its Applications still sync git, whose sources the shape rule refuses.
	// Such a cluster must set enforce false on purpose, in the same change
	// that adds kyverno and kargo, so neither the promotion that delivers the
	// check nor the cutover from git is refused by it; a later change removes
	// the setting once a promotion has passed the check, as marina did with
	// distro #365 and #367 and shipyard with #373 and #376. It has no effect
	// on a cluster that does not promote.
	promotion: enforce: bool | *true

	// promotion.floor is the commit count, cmd/render's 8-digit tag prefix,
	// of the first render on which the cluster's check before the sync
	// refused: the change that turned enforce on. A render below it was
	// made with the check warning only, or with no check, and is attested
	// all the same, so promoting it again would turn the check off without
	// a word. The cluster's Warehouse ignores every tag below it, and its
	// Freight is deleted (docs/bootstrap-and-break-glass.md, Rollback:
	// never below the Deny floor). Set it in the change that removes
	// enforce false, to that change's own commit count plus one, the
	// count of its merge commit.
	promotion: floor?: =~"^[0-9]{8}$"

	// promotion.autoPromote is whether the cluster's Kargo Stage promotes
	// each new Freight into the root on its own (the ProjectConfig's
	// autoPromotionEnabled, components/kargo), or only when someone asks,
	// with a Promotion made by hand. It defaults to promoting on its own,
	// as every cluster that promotes did first. A cluster handed to someone
	// who works on it live, one with autoSync false, sets it false too, so
	// no merge reaches it unasked. The kargo registry entry's
	// ignoreDifferences (registry.cue) keeps the live value of a
	// ProjectConfig that exists, so the setting takes effect when the
	// ProjectConfig is created, and a change to it later is applied by hand
	// (docs/bootstrap-and-break-glass.md, Rollback, Freeze). It has no
	// effect on a cluster that does not promote. A cluster with autoSync
	// false must set it false: a promotion syncs the root, which such a
	// cluster does only when someone asks.
	promotion: autoPromote: bool | *true
	if !autoSync {
		promotion: autoPromote: false
	}

	// providers are the cluster's settings of each deployment provider the
	// distro defines, by the provider's name (AllProviders,
	// components/providers.cue; providers/apps), each read by that provider
	// alone. A provider is enabled on a cluster that names its component.
	//
	// providers.holosAPI.capabilities are the capabilities the platform's
	// owner offers to projects on this cluster (the Capability_Catalog
	// planning project), by ID, each rendered as a Capability of
	// api.holos.run in holos-api's namespace (#Capability, below). {} offers
	// one to every project, on by default. Registering one installs nothing.
	//
	// static-sites lets a project's owners and editors publish static sites.
	// It needs the pin that installs them (holosAPI.staticSites,
	// pins/<cluster>.cue), and has a name, a description, a category and its
	// resource already (HolosAPI.capabilities, components/holos-api.cue).
	// Any other ID is the platform team's own, which people use with kubectl,
	// so it needs instructions.
	//
	// To take one away, set access to "Withdrawn" and keep the entry: what
	// projects made stays, and can be read and deleted, and nobody makes or
	// changes one. Remove the entry when no project uses it.
	providers: holosAPI: capabilities: [ID=_]: #Capability
	providers: holosAPI: capabilities: [ID=_]: _id: ID

	// capabilities are the capabilities that a project uses with an object of
	// its own, such as a Database (#ProjectCapabilities, above). A cluster whose
	// pin enables the component capabilities sets them.
	capabilities?: #ProjectCapabilities

	// outsideHosts are the hosts outside the cluster that the objects of its
	// projects may and may not name (docs/outside-hosts.md). Every cluster denies
	// the hosts of the model providers too (ModelProviderHosts,
	// components/outside-hosts.cue).
	outsideHosts: #OutsideHosts

	// projectAccess are the apps that may and may not call a project's services,
	// and the addresses from which a project's names can be reached
	// (docs/project-access.md).
	projectAccess: #ProjectAccess

	// providers.holosAPI.sitePageData are the projects, claimed in Git or in
	// the console, whose static sites' pages may keep data in the browser of
	// the person who reads them, or "*" alone for every project
	// (docs/static-sites.md, Let pages keep data). The pages of every other
	// project keep none.
	providers: holosAPI: sitePageData: *[] | ["*"] | [...=~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$"]

	// sandboxClasses are the Substrate sandbox classes the cluster runs, ate-setup's
	// --sandbox-classes, on a cluster that names substrate. gvisor is always one:
	// the platform's pool is gVisor (Substrate.workerPool), and so is every
	// claim's that does not ask otherwise. microvm adds the class's
	// SandboxConfig and its test pool to the substrate component, and its asset
	// bucket to rustfs (Substrate.microvm), and lets a claim's runtime ask for
	// it (#Project.runtime), which a cluster without it refuses
	// (claimSandboxClasses, collections.cue). It needs nodes with /dev/kvm that
	// carry the admin label the pool selects, and the assets staged by hand
	// (README.md, Substrate, The microVM class).
	sandboxClasses: *["gvisor"] | ["gvisor", "microvm"]
	// agents are the agents of the projects whose owners turned the capability
	// agents on (Kagent.projects, components/kagent-projects.cue), on a cluster
	// that pins kagent.liveNamespaces. Each such project has workers of its own, of
	// one of the cluster's sandbox classes. count is how many, and so how many of
	// its agents work at the same time; projects is another count, by project. A
	// microvm worker reports its whole node as its capacity, so a count is a limit
	// for the project and no reservation on the node. The workers of a claim with
	// kagent: true are not here (Kagent.pools).
	agents?: workers: {
		sandboxClass: "gvisor" | "microvm"
		sandboxClass: or(sandboxClasses)
		count:        int & >=1 | *1
		projects: [=~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$"]: int & >=1
		if sandboxClass == "gvisor" && sizing.gvisorWorkerMemory != _|_ {
			gvisorClaimPoolCopiesPlatformWorkerMemory: true & false
		}
	}
	// limits are how large an agent may be, in each project of the cluster
	// (components/kagent/agents.cue): the characters of its instructions and of a
	// description, and the entries of its list of tools. All of them go to the model
	// at each step, and kagent's one controller holds them for every project. How many
	// agents a project may have is in claimQuota. gitSources are the starts of the
	// addresses of the Git repositories that skills and plugins may come from: what is
	// there tells an agent what to do, so name only owners whom the platform team
	// trusts. With none, a skill comes from an image alone, whose starts are a
	// Workload's (capabilities.limits.workload). The host has to be open for the
	// project too (outsideHosts).
	agents?: limits: {
		systemPrompt: int & >=1 | *32768
		description:  int & >=1 | *1024
		tools:        int & >=1 & <=50 | *20
		gitSources: *[] | [...=~"^https://[a-z0-9][-.a-z0-9]*(:[0-9]+)?/([A-Za-z0-9][-_.A-Za-z0-9]*/)+$"]
	}

	// scheduledJobs.limits are what a project may ask for in a CronJob, on a
	// cluster that offers scheduled-jobs (components/provides-labels/scheduled-jobs.cue): how many
	// times in an hour one may start, the seconds that one run may take, and how
	// many finished runs it keeps of each result. Each start makes a Job and a pod,
	// which is work for the control plane, so the starts in an hour are the limit
	// that protects the cluster. How many a project may have is in claimQuota.
	scheduledJobs: limits: {
		startsPerHour: int & >=1 & <=60 | *12
		seconds:       int & >=60 | *21600
		history:       int & >=1 | *3
	}

	if list.Contains(sandboxClasses, "microvm") {
		_microvmNeedsSubstrate: true & list.Contains(components, "substrate")
	}

	// A cluster that names kro sets the pin it runs, pins.kro, a platform
	// pin of its own, not a provider's: without it the component has no
	// image to run. KRO is never in the platform base, so a cluster takes it
	// by naming it. A pin with no component is only a version, as every pin
	// of an optional component is on a cluster that does not name it.
	_kroPinned: "names kro with its pin"
	if list.Contains(components, "kro") && pins.kro == _|_ {
		_kroPinned: "\(name) names kro but sets no pins.kro (pins/\(name).cue)"
	}

	// A cluster names agentgateway exactly where it sets its pin, and then the
	// gateway serves the capability model-access and nothing else
	// (components/agentgateway.cue).
	_agentgateway: "names agentgateway exactly where it sets its pin, with capabilities"
	if list.Contains(components, "agentgateway") != (pins.agentgateway != _|_) {
		_agentgateway: "\(name) names agentgateway, or sets pins.agentgateway, but not both (clusters.cue, pins/\(name).cue)"
	}
	if list.Contains(components, "agentgateway") && !list.Contains(components, "capabilities") {
		_agentgateway: "\(name) names agentgateway, which serves the capability model-access: name capabilities too (clusters.cue)"
	}

	// A cluster that names caller-lookup sets its pin. The gateway asks it for the
	// names of its callers, and the image is in the capabilities' organization
	// (CallerLookup, components/caller-lookup.cue).
	_callerLookup: "names caller-lookup with its pin, agentgateway and capabilities"
	if list.Contains(components, "caller-lookup") && pins.callerLookup == _|_ {
		_callerLookup: "\(name) names caller-lookup but sets no pins.callerLookup (pins/\(name).cue)"
	}
	if list.Contains(components, "caller-lookup") for C in ["agentgateway", "capabilities"] if !list.Contains(components, C) {
		_callerLookup: "\(name) names caller-lookup but not \(C), which it needs (clusters.cue)"
	}

	// A cluster that names model-budgets sets its pin. It counts for the gateway, and
	// its program's image is in the capabilities' organization (ModelBudgets,
	// components/modelbudgets.cue).
	_modelBudgets: "names model-budgets with its pin, agentgateway and capabilities"
	if list.Contains(components, "model-budgets") && pins.modelBudgets == _|_ {
		_modelBudgets: "\(name) names model-budgets but sets no pins.modelBudgets (pins/\(name).cue)"
	}
	if list.Contains(components, "model-budgets") for C in ["agentgateway", "capabilities"] if !list.Contains(components, C) {
		_modelBudgets: "\(name) names model-budgets but not \(C), which it needs (clusters.cue)"
	}

	// A cluster that names coder sets the pin it runs, pins.coder
	// (components/coder.cue), and names kro, which expands its workspaces:
	// without it the component has no image, and a workspace no pod.
	_coderPinned: "names coder with its pin and kro"
	if list.Contains(components, "coder") && pins.coder == _|_ {
		_coderPinned: "\(name) names coder but sets no pins.coder (pins/\(name).cue)"
	}
	if list.Contains(components, "coder") && !list.Contains(components, "kro") {
		_coderPinned: "\(name) names coder but not kro, which expands its workspaces (components/coder.cue)"
	}

	// A cluster names holos-agent, the ResourceGraphDefinition of the
	// HolosAgent kind, only with kro, and sets its pin, pins.holosAgent
	// (components/holos-agent.cue): KRO serves the kind and expands each
	// instance, and the kro component admits the kind and its children where
	// the cluster names holos-agent (HolosAgent.enabled).
	_holosAgentPinned: "names holos-agent with its pin where it names kro"
	if list.Contains(components, "holos-agent") && pins.holosAgent == _|_ {
		_holosAgentPinned: "\(name) names holos-agent but sets no pins.holosAgent (pins/\(name).cue)"
	}
	if list.Contains(components, "holos-agent") && !list.Contains(components, "kro") {
		_holosAgentPinned: "\(name) names holos-agent but not kro, which serves and expands the HolosAgent kind (components/holos-agent.cue)"
	}

	// A cluster that names console-project-root, the
	// ResourceGraphDefinition of the ProjectRoot kind
	// (components/console-project-root.cue), names kro, which serves the kind
	// and expands each root, and whose component admits the kind and holds
	// its children where the cluster names console-project-root.
	_projectRootNeedsKRO: "names console-project-root with kro"
	if list.Contains(components, "console-project-root") && !list.Contains(components, "kro") {
		_projectRootNeedsKRO: "\(name) names console-project-root but not kro, which serves and expands the ProjectRoot kind (components/console-project-root.cue)"
	}

	// delegatedWrites are the cluster's settings of the two authenticator
	// Backends of delegated writes (PlatformAuthenticator.delegatedWrites,
	// components/holos-authenticator.cue), which take the delegation records
	// the Holos Console signs for this cluster.
	//
	//   - enabled renders the Backends. Off unless a cluster turns it on, and
	//     cue vet refuses it on an authenticator before 0.26.0, the first with
	//     oidc.requiredClaims, or with audience still the example.
	//   - issuer is the console's URL, the records' iss, from which the
	//     authenticator fetches the discovery document and the keys. The
	//     authenticator's pods must reach it on 443 (README.md,
	//     holos-authenticator, Delegated writes).
	//   - audience is the identifier the console issued for this cluster, the
	//     records' aud and each Backend's oidc.clientID:
	//     organizations/<organization>/clusters/<cluster>, as the console's
	//     Cluster page shows it. It is a site value: set it in the site
	//     directory (docs/sites.md). The default is an example, which no
	//     console issues.
	// constrainedImpersonation is whether the cluster's API server has
	// constrained impersonation (KEP-5284, the ConstrainedImpersonation
	// gate, on by default from Kubernetes 1.36). Where it is off, the
	// delegated writes' impersonators' constrained grants do nothing, so
	// the first write of a project, the creation of its ProjectRoot, falls
	// back to the platform broker creating it as itself, for the person it
	// records on the root (components/console-project-root.cue,
	// Delegated_Writes, the-first-write-for-a-new-person). Every garage
	// cluster runs 1.37.
	constrainedImpersonation: bool | *true

	delegatedWrites: {
		enabled:  bool | *false
		issuer:   =~"^https://[^/]+$" | *"https://console.holos.build"
		audience: =~"^organizations/[^/]+/clusters/[^/]+$" | *"organizations/example/clusters/\(name)"
	}
	_delegatedWrites: "turns on delegated writes with an authenticator that takes them and the console's audience"
	if delegatedWrites.enabled && !(strconv.Atoi(HAV[0]) > 0 || strconv.Atoi(HAV[1]) >= 26) {
		_delegatedWrites: "\(name) sets delegatedWrites.enabled but runs holos-authenticator \(pins.holosAuthenticator.version), which has no oidc.requiredClaims: pin 0.26.0 or later (pins/\(name).cue)"
	}
	if delegatedWrites.enabled && strings.HasPrefix(delegatedWrites.audience, "organizations/example/") {
		_delegatedWrites: "\(name) sets delegatedWrites.enabled with the example audience \(delegatedWrites.audience): set delegatedWrites.audience to the identifier the console's Cluster page shows (clusters.cue)"
	}
	let HAV = strings.Split(pins.holosAuthenticator.version, ".")

	// broker are the cluster's settings of the platform broker, the platform
	// team's agent on the cluster (HolosBroker, components/holos-broker.cue;
	// the Platform_Broker_Agent planning project). The console issues the
	// cluster's identifier and is the issuer the broker trusts: those are
	// delegatedWrites.audience and delegatedWrites.issuer, which the broker
	// shares with the authenticator's Backends.
	//
	//   - endpoints are the Holos hosts the broker reaches on 443 beside
	//     the console's: where it enrolls and the uplink it replicates to.
	//     Its egress policy allows these and no other host.
	//   - emergencyUpdate is whether the broker takes Holos's signed
	//     emergency update of its own image, outside GitOps, for a serious
	//     flaw in the broker (Platform_Broker_Agent interview Q10, Q15 and
	//     Q16). On unless the platform turns it off. Off, the cluster renders
	//     neither the broker's right to change its image, nor what holds that
	//     right, nor Argo CD's leave to keep the change, and the broker
	//     declines each update.
	//   - releaseKey is the public key the broker trusts to sign one, ed25519
	//     in its PKIX form in base64, in place of Holos's release key, which
	//     is compiled into the broker. Only a cluster that tests the path
	//     with a key of its own sets it.
	//   - claimPolicy is who may claim a project on the cluster, and how
	//     many (interview Q3, Q9 and Q12), which the platform team sets here
	//     and the broker enforces: the email domains and addresses that may
	//     claim, in lower case, the most projects one person and the whole
	//     cluster may hold, 0 for no cap, and how long a released project's
	//     namespace is kept before the broker deletes it, a Go duration of at
	//     least 1h, 30 days unless the platform sets another. The default
	//     names no domain and no address, so nobody may claim until the
	//     platform team says who.
	//   - publishRule is the platform's own rule of what the broker sends to
	//     the console, a CEL expression, from the broker's 0.16.0. The
	//     broker's own rules allow a message first, so it narrows them and
	//     never widens them. One that does not compile denies every message:
	//     try it with "holos-broker check-rule" (docs/platform-broker.md).
	//   - connector is the cluster's own connector, the MCP endpoint of its
	//     Holos API, which the broker names to the console with what the
	//     cluster offers its projects (HolosBroker.capabilities): url, the
	//     Holos API's own address unless the platform sets another, and
	//     cloudReachable, whether Claude's cloud can reach it. The console
	//     tells people to use Claude Code where it cannot.
	//   - reportGitProjects is whether the broker tells the console of the
	//     projects claimed in git on the cluster (holos/projects): their
	//     names, their descriptions and their members' email addresses,
	//     from the broker's 0.22.0 (HolosBroker.gitProjects), and how many
	//     objects each made, from its 0.27.0 (HolosBroker.usage). On unless
	//     the platform turns it off, and the console then drops the ones it had.
	broker: {
		reportGitProjects: bool | *true
		endpoints: [...=~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)+$"] | *["enroll.holos.build", "uplink.holos.build"]
		emergencyUpdate: bool | *true
		releaseKey?:     =~"^MCowBQYDK2VwAyEA[A-Za-z0-9+/]{43}=$"
		publishRule?:    string & strings.MinRunes(1)
		connector: {
			url?:           =~"^https://([a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?\\.)*[a-z]([-a-z0-9]{0,61}[a-z0-9])?(:[1-9][0-9]{0,4})?(/[A-Za-z0-9._~/-]*)?$" & strings.MaxRunes(512)
			cloudReachable: bool | *false
		}
		claimPolicy: {
			allowedDomains: [...=~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)+$"] | *[]
			allowedEmails: [...=~"^[^@[:space:]A-Z]+@[^@[:space:]A-Z]+[.][^@[:space:]A-Z]+$"] | *[]
			maxProjectsPerPerson: int & >=0 | *0
			maxProjects:          int & >=0 | *0
			hold:                 =~"^([0-9]+h)?([0-9]+m)?([0-9]+s)?$" | *"720h"
		}
	}

	// watchedProjects are the projects on the cluster that are not closed to the
	// other projects yet, claims and console projects alike, by name. Every other
	// project refuses the pods of every other namespace from the start
	// (ProjectCallers.others, components/project-callers.cue). List the ones that
	// exist when a cluster takes this rule, read who calls them with
	// cmd/project-callers, let in what has to stay (README.md, A project is
	// closed to the others), and take each off the list. It ends empty.
	watchedProjects: [...=~"^[a-z][a-z0-9]*(-[a-z0-9]+)*$"] | *[]

	// productionProjects are the projects claimed in the console that are
	// production, by name, each with the repository, branch and path that it
	// syncs from (docs/production.md). A claim in Git says it in its own file
	// (#Project.production). false says that the project is not production,
	// whatever its root says: that is how Git ends a mark that was set in the
	// console.
	productionProjects: [=~"^[a-z][a-z0-9]*(-[a-z0-9]+)*$"]: false | (proj.#Production & {repository: string, ...})
	_productionProjects: "marks projects, where it names production projects"
	if len(productionProjects) > 0 && (len(projectRepositories) == 0 || [if pins.capabilities != _|_ {pins.capabilities.projects == _|_}, true][0]) {
		_productionProjects: "\(name) names productionProjects, and marks no project: it needs projectRepositories and the pin capabilities.projects (pins/\(name).cue)"
	}

	// stops.projects is what the platform team stopped on the cluster in Git, by the
	// name of the project, whether Git or the console claimed it (Stops,
	// components/stops.cue; docs/stops.md). Each entry stops one agent or app by its
	// kind and name, or everything in the project with the kind Project and the
	// project's own name. Nobody lifts it in the console: take the entry off this
	// list. person is a name or a GitHub login, and no email, since this repository
	// is read by many. The people of the project read all of it when they meet the
	// stop.
	stops: projects: [PROJECT=(=~"^[a-z][a-z0-9]*(-[a-z0-9]+)*$")]: [...{
		kind!:   =~"^[A-Z][A-Za-z0-9]{0,62}$"
		name!:   =~"^[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?$"
		person!: =~"^[^@[:cntrl:]]{1,100}$"
		reason!: strings.MinRunes(1) & strings.MaxRunes(200) & !~"[[:cntrl:]]"
		// time is when, in UTC, such as 2026-12-25T18:00:00Z.
		time!: _UTC
		if kind == "Project" {name: PROJECT}
	}]

	// imageCheck is what the cluster asks of the images that a pull request brings to a
	// production project (Capabilities.signer, components/image-signer.cue;
	// docs/production-images.md). It has an effect only where the pin
	// capabilities.signer is set.
	//
	//   - app is the ID of the GitHub App that writes the status, a number that its page
	//     shows. The rules of a branch have to ask for the status from this App alone.
	//   - unknown says what a flaw does that has a fix and no severity: report names it in
	//     the comment, and refuse stops the change. Most flaws of a program in Go or in
	//     Python have none.
	//   - others are the images of somebody else that every production project may run, by
	//     the start of their names where they came from, such as
	//     "docker.io/library/nginx". One that ends with a slash names all below it.
	//   - contact is where a team asks for help.
	imageCheck?: {
		app!:    int & >0
		unknown: *"report" | "refuse"
		others: [...=~"^[a-z0-9][-.a-z0-9]*(:[0-9]+)?/[a-z0-9][-._/a-z0-9]*$"]
		contact: string | *"the platform team"
	}
	_imageCheck: "pins the image signer with what it needs"
	if [if pins.capabilities != _|_ {pins.capabilities.signer != _|_}, false][0] {
		if imageCheck == _|_ {
			_imageCheck: "\(name) pins capabilities.signer but sets no imageCheck (clusters.cue)"
		}
		if len(projectRepositories) == 0 || pins.capabilities.worker == _|_ || pins.capabilities.repositories == _|_ || pins.capabilities.projects == _|_ || !list.Contains(components, "clair") {
			_imageCheck: "\(name) pins capabilities.signer, which needs clair, projectRepositories and the pins capabilities.worker, repositories and projects (clusters.cue, pins/\(name).cue)"
		}
	}

	// projectRepositories are the GitHub repositories that the owners of a
	// project may connect, so that Argo CD syncs the project's resources from
	// them (ProjectRoot.git, components/console-project-root.cue;
	// docs/project-git.md). * matches any characters but a slash, so
	// https://github.com/acme/* is every repository of acme. A project gets none
	// of them by this list: an owner connects each with a PreviewRepository, and
	// somebody who administers it on GitHub agrees. Only its exact address
	// reaches the project's AppProject, with a token that reads it alone, so it
	// may be private. The program that does that has to be on the cluster
	// (pins.capabilities.repositories). With none, the default, no owner may.
	// What they hold is not the platform's: it is signed by nobody and
	// attested by nobody, and the owners may write the same kinds with
	// kubectl.
	projectRepositories: [...=~"^https://github[.]com/[-A-Za-z0-9]+/[-A-Za-z0-9._*]+$"] | *[]
	_projectRepositories: "names console-project-root, and connects repositories, where it names project repositories"
	if len(projectRepositories) > 0 && !list.Contains(components, "console-project-root") {
		_projectRepositories: "\(name) sets projectRepositories but does not name console-project-root, whose roots they are for (components/console-project-root.cue)"
	}
	if len(projectRepositories) > 0 && [if pins.capabilities != _|_ {pins.capabilities.repositories == _|_}, true][0] {
		_projectRepositories: "\(name) sets projectRepositories but does not pin capabilities.repositories, the program that connects them to projects (pins/\(name).cue)"
	}

	// A cluster that names holos-broker, the platform broker
	// (components/holos-broker.cue), sets its pin, pins.holosBroker, and
	// names what the broker needs before it can do anything: kro and the
	// root's definition, console-project-root, which make a claim's
	// namespace; the authenticator's Backends of delegated writes, through
	// which it writes as the person who claimed. Keycloak,
	// holos-controller and Argo CD are beneath standard, so every cluster
	// takes them, and they sync before the broker, which comes last of the
	// platform's definitions in the registry (registry.cue).
	_holosBroker: "names holos-broker with its pin and what it needs"
	if list.Contains(components, "holos-broker") && pins.holosBroker == _|_ {
		_holosBroker: "\(name) names holos-broker but sets no pins.holosBroker (pins/\(name).cue)"
	}
	if list.Contains(components, "holos-broker") for C in ["kro", "console-project-root"] if !list.Contains(components, C) {
		_holosBroker: "\(name) names holos-broker but not \(C), which the broker needs (components/holos-broker.cue)"
	}
	if list.Contains(components, "holos-broker") && !delegatedWrites.enabled {
		_holosBroker: "\(name) names holos-broker but does not set delegatedWrites.enabled: the broker writes as the person through the authenticator's Backends of delegated writes (components/holos-broker.cue)"
	}

	// A broker before 0.16.0 does not read broker.publishRule, and would send
	// what the platform meant to deny.
	_holosBrokerPublishRule: "sets broker.publishRule with a broker that applies it"
	if broker.publishRule != _|_ if pins.holosBroker != _|_ {
		let HBV = strings.Split(pins.holosBroker.version, ".")
		if !(strconv.Atoi(HBV[0]) > 0 || strconv.Atoi(HBV[1]) >= 16) {
			_holosBrokerPublishRule: "\(name) sets broker.publishRule but runs holos-broker \(pins.holosBroker.version), which does not read it: pin 0.16.0 or later (pins/\(name).cue)"
		}
	}

	// A cluster that names kargo sets the pin it runs, pins.kargo
	// (components/kargo.cue): without it the component has no chart or image.
	_kargoPinned: "names kargo with its pin"
	if list.Contains(components, "kargo") && pins.kargo == _|_ {
		_kargoPinned: "\(name) names kargo but sets no pins.kargo (pins/\(name).cue)"
	}

	// A cluster that names kyverno sets the pin it runs, pins.kyverno
	// (components/kyverno.cue), and a cluster that names kargo, which
	// promotes where it runs Quay, names kyverno too: the check before the
	// sync is Kyverno's (Promotion.policy, components/promotion.cue), and
	// without it anyone who can push to trusted could deploy to the cluster.
	_kyvernoPinned: "names kyverno with its pin"
	if list.Contains(components, "kyverno") && pins.kyverno == _|_ {
		_kyvernoPinned: "\(name) names kyverno but sets no pins.kyverno (pins/\(name).cue)"
	}
	_kyvernoWithKargo: "a cluster that names kargo names kyverno"
	if list.Contains(components, "kargo") && !list.Contains(components, "kyverno") {
		_kyvernoWithKargo: "\(name) names kargo but not kyverno, whose policy checks every Application's source before Kargo's promotions sync (components/promotion.cue)"
	}

	// A cluster that names temporal sets its pin, pins.temporal, and runs
	// holos-controller 0.29.0 or later, the first release with the
	// GroupAttribute kind, which grants the platform's owners Temporal's
	// system role (components/temporal).
	_temporal: "names temporal with its pin and a holos-controller that serves GroupAttribute"
	if list.Contains(components, "temporal") && pins.temporal == _|_ {
		_temporal: "\(name) names temporal but sets no pins.temporal (pins/\(name).cue)"
	}
	if list.Contains(components, "temporal") && !(strconv.Atoi(HCV[0]) > 0 || strconv.Atoi(HCV[1]) >= 29) {
		_temporal: "\(name) names temporal but runs holos-controller \(pins.holosController.version), which has no GroupAttribute: pin 0.29.0 or later (pins/\(name).cue)"
	}

	// temporal is what the cluster's Temporal is for (Temporal,
	// components/temporal.cue), where it names the component.
	//
	//   - shared serves the projects, each of which may opt in to a Temporal
	//     namespace of its own (#Project.temporal), and the platform's workers.
	//   - system is the system instance: the platform's workflows alone run in
	//     it, such as those of holos-run/capabilities (Capabilities_And_Controls).
	//     No project may opt in, and no project's people may call it. Its
	//     namespace, host names, clients, token audience and permissions
	//     attribute are its own, so the instances for projects stand beside it
	//     (below), and none accepts a token of another.
	//
	// It is chosen once: the two have different names, so a change makes a new,
	// empty server.
	temporal: instance: *"shared" | "system"
	if temporal.instance == "system" && !list.Contains(components, "temporal") {
		_temporal: "\(name) sets temporal.instance to system but does not name temporal (clusters.cue)"
	}

	// The two instances for projects, test and production, are components of
	// their own, temporal-test and temporal-production, beside temporal or
	// without it (Temporals, components/temporal.cue). Each sets its own pin,
	// with a server of 1.33.0 or later: the distro's build of that release is
	// the first that knows more than one issuer of tokens, and an older one
	// would refuse every worker and app.
	_temporalProjects: "names each Temporal instance for projects with its pin"
	for COMPONENT, PIN in {"temporal-test": "temporalTest", "temporal-production": "temporalProduction"} if list.Contains(components, COMPONENT) {
		if pins[PIN] == _|_ {
			_temporalProjects: "\(name) names \(COMPONENT) but sets no pins.\(PIN) (pins/\(name).cue)"
		}
		if pins[PIN] != _|_ {
			let TV = [for V in strings.Split(strings.Split(pins[PIN].server, "-")[0], ".") {strconv.Atoi(V)}]
			if TV[0] < 1 || (TV[0] == 1 && TV[1] < 33) {
				_temporalProjects: "\(name) names \(COMPONENT) with the server \(pins[PIN].server), which knows one issuer of tokens: pin 1.33.0-holos.1 or later (pins/\(name).cue)"
			}

			// The schema Job runs the admin tools of version.
			if strings.Split(pins[PIN].server, "-")[0] != pins[PIN].version {
				_temporalProjects: "\(name) names \(COMPONENT) with the server \(pins[PIN].server) and the version \(pins[PIN].version), which must be one release (pins/\(name).cue)"
			}
		}
		if !(strconv.Atoi(HCV[0]) > 0 || strconv.Atoi(HCV[1]) >= 29) {
			_temporalProjects: "\(name) names \(COMPONENT) but runs holos-controller \(pins.holosController.version), which has no GroupAttribute: pin 0.29.0 or later (pins/\(name).cue)"
		}
	}

	// The database of each of the two, by instance, on a cluster that names it.
	//
	//   - retentionDays is how far back it can be restored, on a cluster that
	//     names barman-cloud, which backs it up (Backups,
	//     components/backups.cue). Elsewhere it has no backup, which cue vet
	//     refuses for production.
	//   - generation is its number, and part of the name of every one but the
	//     first. A restore makes the next one, from the backup of the one that
	//     restore.generation says, as it was at restore.moment, a time in UTC
	//     such as 2026-12-24T18:30:00Z, or as late as the backup goes where moment
	//     is not set (README.md, Restoring a Temporal). Both of Temporal's
	//     databases, default and visibility, are in it, so they come back to the
	//     one moment. Keep restore after it: the database was made with it.
	temporal: databases: {
		test: #TemporalDatabase & {retentionDays: int | *7}
		production: #TemporalDatabase & {retentionDays: int | *30}
	}
	#TemporalDatabase: {
		// volumeSize can grow and not shrink.
		volumeSize:    =~"^[1-9][0-9]*Gi$" | *"10Gi"
		retentionDays: int & >=1
		generation:    int & >=1 | *1
		restore?: {
			generation: int & >=1
			moment?:    =~"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\\.[0-9]+)?Z$"
		}
	}
	for INSTANCE, D in temporal.databases {
		if D.generation == 1 && D.restore != _|_ {
			_temporalProjects: "\(name) restores Temporal's \(INSTANCE) database into generation 1, the first: set generation to the next number (clusters.cue)"
		}
		if D.generation > 1 {
			if D.restore == _|_ {
				_temporalProjects: "\(name) sets Temporal's \(INSTANCE) database to generation \(D.generation) with no restore, which would start it empty (clusters.cue)"
			}
			if D.restore != _|_ {
				if D.restore.generation >= D.generation {
					_temporalProjects: "\(name) restores Temporal's \(INSTANCE) database, generation \(D.generation), from generation \(D.restore.generation), which is not an older one (clusters.cue)"
				}
				if !list.Contains(components, "barman-cloud") {
					_temporalProjects: "\(name) restores Temporal's \(INSTANCE) database but does not name barman-cloud, which has its backup (clusters.cue)"
				}
			}
		}
	}
	if list.Contains(components, "temporal-production") && !list.Contains(components, "barman-cloud") {
		_temporalProjects: "\(name) names temporal-production but not barman-cloud, which backs up its database (clusters.cue)"
	}

	// A cluster that names barman-cloud sets its pin (components/barman-cloud).
	_barmanCloud: "names barman-cloud with its pin"
	if list.Contains(components, "barman-cloud") && pins.barmanCloud == _|_ {
		_barmanCloud: "\(name) names barman-cloud but sets no pins.barmanCloud (pins/\(name).cue)"
	}

	// production is whether the cluster runs what must outlive it: its backups are
	// then somewhere else (objectStorage, below). It is not the mark of a project
	// (productionProjects). A development cluster may run a project that is marked.
	production: bool | *false

	// objectStorage is where the buckets of projects' data are, and where the
	// backups of databases are (ObjectStorage, components/object-storage.cue). Each
	// is data-store, the cluster's own store, on one that names that component, or
	// an S3 or its like somewhere else.
	//
	//   - volumeSize is data-store's. It can grow and not shrink. A database that is
	//     backed up each day for 30 days takes about 17 times its size in full
	//     copies, and in the log about what is written to it and 60 MB a day when it
	//     is idle (README.md, The store of projects' data). An alert goes out when
	//     70% is used.
	//   - memory is data-store's limit.
	objectStorage: {
		volumeSize: =~"^[1-9][0-9]*Gi$" | *"100Gi"
		memory:     #MemoryQuantity | *"2Gi"
		buckets:    *"data-store" | #BucketEndpoint
		backups:    *"data-store" | #BucketEndpoint
	}

	// databaseBackups is how the PostgreSQL servers of production projects are backed
	// up (Capabilities.backups, components/project-backups.cue).
	//
	//   - retentionDays is how far back a server can be restored, and how long the
	//     backups of one that is gone stay.
	//   - versionDays is how long the store keeps what a project deleted, for the
	//     platform team to bring back.
	//   - night is when the daily full copies begin, in UTC: from an hour of the day,
	//     spread over the hours.
	databaseBackups: {
		retentionDays: int & >=1 | *30
		versionDays:   int & >=1 | *7
		night: {
			from:  int & >=0 & <=23 | *8
			hours: int & >=1 & <=24 | *5
		}
	}

	// #BucketEndpoint is an object store outside the cluster. The keys of each of
	// its buckets are in the Secret bucket-<bucket> of the platform's management
	// namespace, under access-key and secret-key.
	#BucketEndpoint: {
		endpoint!:  =~"^https://[^/]+$" & !~"[.]svc([.:]|$)"
		region!:    strings.MinRunes(1)
		addressing: *"virtual" | "path"
	}

	_objectStorage: "names data-store with its pin, and somewhere for its backups"
	if list.Contains(components, "data-store") && pins.dataStore == _|_ {
		_objectStorage: "\(name) names data-store but sets no pins.dataStore (pins/\(name).cue)"
	}
	if !list.Contains(components, "data-store") && list.Contains(components, "barman-cloud") && (objectStorage.backups & string) != _|_ {
		_objectStorage: "\(name) names barman-cloud, and has nowhere to keep a backup: name data-store or set objectStorage.backups (clusters.cue)"
	}
	if production && _ownBackups {
		_objectStorage: "\(name) is a production cluster and keeps its backups in its own data-store, which is lost with it: set objectStorage.backups to a store somewhere else (clusters.cue)"
	}

	// _ownBackups is whether its backups are in the cluster itself.
	_ownBackups: list.Contains(components, "data-store") && (objectStorage.backups & string) != _|_

	// A cluster that names render-worker names temporal, whose namespace Job
	// makes the worker's Temporal namespace, and sets pins.renderWorker
	// (components/render-worker.cue).
	_renderWorker: "names render-worker with temporal and its pin"
	if list.Contains(components, "render-worker") && !list.Contains(components, "temporal") {
		_renderWorker: "\(name) names render-worker but not temporal, which it runs on (clusters.cue)"
	}
	if list.Contains(components, "render-worker") && pins.renderWorker == _|_ {
		_renderWorker: "\(name) names render-worker but sets no pins.renderWorker (pins/\(name).cue)"
	}

	// A cluster that names temporal-worker-controller names its CRDs,
	// temporal-worker-controller-crds, and the other way round: the claims
	// that opt in to Temporal render a Connection where the cluster takes the
	// controller, and the CRDs come in a component of their own ahead of
	// them. It also names temporal, whose server the controller drives and
	// whose claims' tokens its Connections hold, runs a Temporal server of
	// 1.29.1 or later, the release the controller needs, and sets the pin,
	// pins.temporalWorkerController (components/temporal-worker-controller.cue).
	_temporalWorkerController: "names temporal-worker-controller with its CRDs, temporal and its pin"
	if list.Contains(components, "temporal-worker-controller") != list.Contains(components, "temporal-worker-controller-crds") {
		_temporalWorkerController: "\(name) names one of temporal-worker-controller and temporal-worker-controller-crds but not both (clusters.cue)"
	}
	if list.Contains(components, "temporal-worker-controller") && !list.Contains(components, "temporal") {
		_temporalWorkerController: "\(name) names temporal-worker-controller but not temporal, whose server it drives (clusters.cue)"
	}
	if (list.Contains(components, "temporal-worker-controller") || list.Contains(components, "temporal-worker-controller-crds")) && pins.temporalWorkerController == _|_ {
		_temporalWorkerController: "\(name) names temporal-worker-controller but sets no pins.temporalWorkerController (pins/\(name).cue)"
	}
	if list.Contains(components, "temporal-worker-controller") && pins.temporal != _|_ {
		let TV = [for V in strings.Split(pins.temporal.version, ".") {strconv.Atoi(V)}]
		if TV[0] < 1 || (TV[0] == 1 && (TV[1] < 29 || (TV[1] == 29 && TV[2] < 1))) {
			_temporalWorkerController: "\(name) names temporal-worker-controller but runs Temporal \(pins.temporal.version), older than the 1.29.1 it needs: pin 1.29.1 or later (pins/\(name).cue)"
		}
	}

	// A cluster that names kube-prometheus-stack names prometheus-operator-crds,
	// and the other way round: the CRDs come early, before the components that
	// render a ServiceMonitor or a PodMonitor, and nothing reads those without
	// the stack. It also sets the pin, pins.kubePrometheusStack
	// (components/monitoring.cue).
	_monitoring: "names kube-prometheus-stack with its CRDs and its pin"
	if list.Contains(components, "kube-prometheus-stack") != list.Contains(components, "prometheus-operator-crds") {
		_monitoring: "\(name) names one of kube-prometheus-stack and prometheus-operator-crds but not both (clusters.cue)"
	}
	if (list.Contains(components, "kube-prometheus-stack") || list.Contains(components, "prometheus-operator-crds")) && pins.kubePrometheusStack == _|_ {
		_monitoring: "\(name) names kube-prometheus-stack but sets no pins.kubePrometheusStack (pins/\(name).cue)"
	}

	// A cluster that names opentelemetry-collector names victoria-logs, and the
	// other way round: the one sends what the other keeps. It also sets the pin of
	// each (Monitoring.logs, components/monitoring.cue).
	_logs: "names opentelemetry-collector with victoria-logs and their pins"
	if list.Contains(components, "opentelemetry-collector") != list.Contains(components, "victoria-logs") {
		_logs: "\(name) names one of opentelemetry-collector and victoria-logs but not both (clusters.cue)"
	}
	if list.Contains(components, "victoria-logs") && pins.victoriaLogs == _|_ {
		_logs: "\(name) names victoria-logs but sets no pins.victoriaLogs (pins/\(name).cue)"
	}
	if list.Contains(components, "opentelemetry-collector") && pins.openTelemetryCollector == _|_ {
		_logs: "\(name) names opentelemetry-collector but sets no pins.openTelemetryCollector (pins/\(name).cue)"
	}

	// A cluster that names opentelemetry-gateway names telemetry-reader, which
	// writes the keys that it checks tokens with, and by that opentelemetry-collector,
	// whose namespace and pin it uses (Monitoring.gateway, components/monitoring.cue).
	_telemetryGateway: "names opentelemetry-gateway with telemetry-reader"
	if list.Contains(components, "opentelemetry-gateway") && !list.Contains(components, "telemetry-reader") {
		_telemetryGateway: "\(name) names opentelemetry-gateway but not telemetry-reader, whose keys it checks tokens with (clusters.cue)"
	}

	// A cluster that names prometheus-projects names kube-prometheus-stack, whose
	// operator runs it, and telemetry-reader, by which a project reads it, and with
	// that holos-api, whose Capability says who may write a monitor
	// (Monitoring.projects, components/monitoring.cue).
	_projectMetrics: "names prometheus-projects with kube-prometheus-stack and telemetry-reader"
	if list.Contains(components, "prometheus-projects") for C in ["kube-prometheus-stack", "telemetry-reader"] if !list.Contains(components, C) {
		_projectMetrics: "\(name) names prometheus-projects but not \(C), which it needs (clusters.cue)"
	}

	// A cluster names perses, the dashboards of the projects, together with its
	// operator, and sets their pin. It reads the metrics of the projects through
	// telemetry-reader, and the data sources and dashboards of each project come from
	// the program that sets up the projects (Perses, components/perses.cue).
	_perses: "names perses with perses-operator, prometheus-projects and their pins"
	let DASHBOARDS = list.Contains(components, "perses")
	if DASHBOARDS && !list.Contains(components, "perses-operator") {
		_perses: "\(name) names perses but not perses-operator, which runs it (clusters.cue)"
	}
	if list.Contains(components, "perses-operator") && pins.perses == _|_ {
		_perses: "\(name) names perses-operator but sets no pins.perses (pins/\(name).cue)"
	}
	if DASHBOARDS && !list.Contains(components, "prometheus-projects") {
		_perses: "\(name) names perses but not prometheus-projects, whose metrics it shows (clusters.cue)"
	}
	if DASHBOARDS && [if pins.capabilities != _|_ {pins.capabilities.projects == _|_}, true][0] {
		_perses: "\(name) names perses but sets no pins.capabilities.projects, whose program makes the data sources of each project (pins/\(name).cue)"
	}

	// How many AlertmanagerConfigs a project may have. Only this cluster reads them.
	if list.Contains(components, "prometheus-projects") {
		claimQuota: {
			default: "count/alertmanagerconfigs.monitoring.coreos.com": _ | *2
			max: "count/alertmanagerconfigs.monitoring.coreos.com":     _ | *5
		}
	}

	// How many dashboards a project may have. Only this cluster has the kind.
	if DASHBOARDS {
		claimQuota: {
			default: "count/persesdashboards.perses.dev": _ | *20
			max: "count/persesdashboards.perses.dev":     _ | *40
		}
	}

	// A cluster that names clair runs Quay, whose images Clair scans, and sets the
	// pin (Clair, components/clair.cue).
	_clair: "names clair with its pin and runs Quay"
	if list.Contains(components, "clair") && pins.clair == _|_ {
		_clair: "\(name) names clair but sets no pins.clair (pins/\(name).cue)"
	}
	if list.Contains(components, "clair") && registry.quay == _|_ {
		_clair: "\(name) names clair but runs no Quay, whose images it scans (clusters.cue)"
	}
	if clair.updates == "import" && list.Contains(clair.sources, "rhel-vex") {
		_clair: "\(name) imports rhel-vex from a file, which lacks Red Hat's map of its repositories (clusters.cue)"
	}

	// clair is how Clair knows of flaws on a cluster that names it (Clair,
	// components/clair.cue). On any other it has no effect.
	//
	//   - sources are Clair's names of the sources that it imports. An image of a
	//     distribution whose source is not among them is scanned without a word
	//     about its packages: Red Hat's, rhel-vex, is left out, since its import
	//     took more than 4Gi of memory, and so are aws, oracle, photon and suse.
	//     osv is the languages': Go, Java, JavaScript, Python, Ruby and more.
	//     clair.cvss adds the scores of the National Vulnerability Database.
	//   - updates is where they come from: the internet, every six hours, or a
	//     file that a person imports, on a cluster with no way to the internet
	//     (README.md, "Clair without the internet").
	//   - maxAgeDays is the age at which the data of a source is too old. An alert
	//     says so.
	//   - volumeSize is the database's, on a node's own disk, which does not hold
	//     it to the size: keep that much free on the workers.
	//   - memory is Clair's. It fills 95% of the limit while it imports, and then
	//     holds about 0.8Gi.
	clair: {
		sources: [string, ...string] | *["alpine", "debian", "ubuntu", "osv", "clair.cvss"]
		updates:    *"internet" | "import"
		maxAgeDays: int & >=1 | *3
		volumeSize: =~"^[1-9][0-9]*Gi$" | *"20Gi"
		memory: {
			request: #MemoryQuantity | *"1Gi"
			limit:   #MemoryQuantity | *"4Gi"
		}
	}

	// A cluster names telemetry-reader, by which a project reads its own telemetry,
	// exactly where it offers it, and sets its pin (TelemetryReader,
	// components/telemetry-reader.cue). The reader reads the stores' logs, holos-api
	// holds the offer, and the image is in the capabilities' organization.
	_telemetryReader: "names telemetry-reader exactly where it offers telemetry, with the logs, holos-api, capabilities and its pin"
	let READS = list.Contains(components, "telemetry-reader")
	if READS != (providers.holosAPI.capabilities["telemetry"] != _|_) {
		_telemetryReader: "\(name) names telemetry-reader or offers telemetry (providers.holosAPI.capabilities) but not both (clusters.cue)"
	}
	if READS && pins.telemetryReader == _|_ {
		_telemetryReader: "\(name) names telemetry-reader but sets no pins.telemetryReader (pins/\(name).cue)"
	}
	if READS for C in ["victoria-logs", "holos-api", "capabilities"] if !list.Contains(components, C) {
		_telemetryReader: "\(name) names telemetry-reader but not \(C), which it needs (clusters.cue)"
	}

	// The capability refused-calls is a way to read the project's logs, and sends its
	// reader to the capability access-rules (refused-calls.cue).
	_refusedCalls: "offers refused-calls only beside telemetry and access-rules"
	if providers.holosAPI.capabilities["refused-calls"] != _|_ for C in ["telemetry", "access-rules"] if providers.holosAPI.capabilities[C] == _|_ {
		_refusedCalls: "\(name) offers refused-calls but not \(C), which it needs (providers.holosAPI.capabilities, clusters.cue)"
	}

	// monitoring is what the cluster's monitoring keeps, for how long, and where
	// the platform's own alerts go (Monitoring, components/monitoring.cue).
	// metrics and alerts have an effect only on a cluster that names
	// kube-prometheus-stack, and logs on one that names victoria-logs.
	//
	//   - metrics is Prometheus: how many days of metrics it keeps, the size of
	//     its volume, on the default class, and its memory. It drops the oldest
	//     metrics before the days are up when they fill 85% of the volume, so a
	//     full volume never stops it.
	//   - alerts is Alertmanager: the size of its volume, which keeps the
	//     silences and what was already sent, and receiver, where the alerts of
	//     the platform go, which is a Slack channel or an email address. A
	//     receiver names the platform secret that holds its key, a Secret
	//     in the platform's management project, which the platform team makes
	//     through the secrets manager (SecretsManager.platform), and the key in
	//     it. With no receiver the alerts still fire, and Alertmanager lists
	//     them, but nobody is told (docs/foundation/monitoring.md).
	//   - logs is VictoriaLogs: how many days of logs it keeps, the size of its
	//     volume, on the default class, and its memory. It drops its oldest days
	//     before the days are up when they fill 80% of the volume. All projects
	//     share the volume, so one that writes far too much shortens what is kept
	//     of the others. It never drops the last two days, and stores nothing
	//     when those alone fill the volume.
	//   - projects is the Prometheus of the projects, on a cluster that names
	//     prometheus-projects, with the settings of metrics. All projects share it.
	//     An alert says when it holds more series than its memory is for
	//     (Monitoring.projects.many). stopped are projects whose metrics are not
	//     taken, scraped or sent, until the platform team takes them off the list:
	//     for one that sends so many that the others' would be lost. Its rules stop
	//     too, and what it wrote of its alerts.
	//   - projects.alerts is the Alertmanager of the projects. volumeSize and memory
	//     are as above. receivers are where a project may send its alerts
	//     (docs/project-alerts.md): the kinds, and for each the hosts, such as
	//     webhook: "hooks.example.com": {}. It can connect to these hosts and to no
	//     others. With none, which is what a cluster starts with, no alert leaves the
	//     cluster, and people see theirs on the project's dashboard.
	monitoring: {
		metrics: {
			retentionDays: int & >=1 | *15
			volumeSize:    =~"^[1-9][0-9]+Gi$" | *"50Gi"
			memory: {
				request: #MemoryQuantity | *"2Gi"
				limit:   #MemoryQuantity | *"4Gi"
			}
		}
		projects: {
			retentionDays: int & >=1 | *15
			volumeSize:    =~"^[1-9][0-9]+Gi$" | *"10Gi"
			memory: {
				request: #MemoryQuantity | *"512Mi"
				limit:   #MemoryQuantity | *"2Gi"
			}
			stopped: [...proj.#Name]
			alerts: {
				volumeSize: #MemoryQuantity | *"1Gi"
				memory: {
					request: #MemoryQuantity | *"64Mi"
					limit:   #MemoryQuantity | *"512Mi"
				}
				receivers: #ProjectReceivers
			}
		}
		alerts: {
			volumeSize: #MemoryQuantity | *"1Gi"
			receiver?:  #AlertReceiver
		}
		logs: {
			retentionDays: int & >=1 | *30
			volumeSize:    =~"^[1-9][0-9]*Gi$" | *"50Gi"
			memory: {
				request: #MemoryQuantity | *"512Mi"
				limit:   #MemoryQuantity | *"2Gi"
			}
		}
	}

	// The parts of the cluster's holos-controller version, for the checks below.
	let HCV = strings.Split(pins.holosController.version, ".")

	// A cluster names holos-api exactly where its pin enables it
	// (HolosAPI, components/holos-api.cue), so the pin is the one switch,
	// and then the pin names the image, the cluster runs Quay, which holds
	// the image, and holos-controller 0.29.0 or later, whose Client adds an audience
	// (spec.audiences), as the API's clients need.
	let HAP = [if pins.holosAPI != _|_ {pins.holosAPI.enabled}, false][0]
	_holosAPI: "names holos-api exactly where its pin enables it, with its image, Quay and a holos-controller that adds an audience"
	if list.Contains(components, "holos-api") != HAP {
		_holosAPI: "\(name) names holos-api, or its pin holosAPI.enabled is true, but not both: name it exactly where the pin enables it (clusters.cue, pins/\(name).cue)"
	}

	// A cluster names capabilities exactly where its pin enables it
	// (Capabilities, components/capabilities.cue), and then runs holos-api,
	// which has the Capability kind, and sets what it offers and its limits.
	let CAP = [if pins.capabilities != _|_ {pins.capabilities.enabled}, false][0]
	_capabilities: "names capabilities exactly where its pin enables it, with holos-api, an offer and limits"
	if list.Contains(components, "capabilities") != CAP {
		_capabilities: "\(name) names capabilities, or its pin capabilities.enabled is true, but not both: name it exactly where the pin enables it (clusters.cue, pins/\(name).cue)"
	}
	if CAP && !HAP {
		_capabilities: "\(name) enables capabilities, which needs holos-api, whose kind Capability says who may use one: enable it (pins/\(name).cue)"
	}
	if CAP != (capabilities != _|_) {
		_capabilities: "\(name) sets capabilities, what it offers and its limits, or its pin capabilities.enabled is true, but not both (clusters.cue, pins/\(name).cue)"
	}

	if CAP if pins.capabilities.worker != _|_ if temporal.instance != "system" || !list.Contains(components, "temporal-worker-controller") {
		_capabilities: "\(name) sets pins.capabilities.worker, which needs the system Temporal instance and temporal-worker-controller: set temporal.instance to system (clusters.cue)"
	}

	// The provider of workloads and its image go together, and the actors need
	// Substrate, its shim, whose rules keep a person from going around a
	// workload's sign-in, and claims whose atespace comes from an Atespace
	// record alone, since only the record names the controller as an editor.
	if CAP {
		let WP = [if capabilities.offered.workloads != _|_ {capabilities.offered.workloads.provider}, "none"][0]
		let ONLY = [if pins.holosController.atespacesOnly != _|_ {pins.holosController.atespacesOnly}, false][0]
		if (WP == "agent-substrate") != (pins.capabilities.controller != _|_) {
			_capabilities: "\(name) sets the provider of workloads to agent-substrate, or pins capabilities.controller, but not both (clusters.cue, pins/\(name).cue)"
		}
		if pins.capabilities.controller != _|_ if !ONLY || !list.Contains(components, "substrate") || !list.Contains(components, "substrate-shim") {
			_capabilities: "\(name) sets pins.capabilities.controller, which needs substrate, substrate-shim and holosController.atespacesOnly (clusters.cue, pins/\(name).cue)"
		}

		// The program that connects repositories, and its limits.
		let PP = [if capabilities.offered["pull-request-previews"] != _|_ {capabilities.offered["pull-request-previews"].provider}, "none"][0]
		if (capabilities.previews.connect != _|_) != (pins.capabilities.repositories != _|_) {
			_capabilities: "\(name) sets capabilities.previews.connect, or pins capabilities.repositories, but not both (clusters.cue, pins/\(name).cue)"
		}
		if pins.capabilities.repositories != _|_ if PP != "temporal" {
			_capabilities: "\(name) sets pins.capabilities.repositories, which needs temporal as the provider of pull-request-previews (clusters.cue)"
		}

		// The provider of the databases and of the caches, and the image of each.
		let Provider = {for ID in ["databases", "caches"] {
			(ID): [if capabilities.offered[ID] != _|_ {capabilities.offered[ID].provider}, "none"][0]
		}}
		if (Provider.databases == "in-cluster") != (pins.capabilities.postgresql != _|_) {
			_capabilities: "\(name) sets the provider of databases to in-cluster, or pins capabilities.postgresql, but not both (clusters.cue, pins/\(name).cue)"
		}
		if (Provider.caches == "in-cluster") != (pins.capabilities.valkey != _|_) {
			_capabilities: "\(name) sets the provider of caches to in-cluster, or pins capabilities.valkey, but not both (clusters.cue, pins/\(name).cue)"
		}
		if Provider.databases == "in-cluster" || Provider.caches == "in-cluster" if pins.capabilities.controller == _|_ || !list.Contains(components, "kro") {
			_capabilities: "\(name) sets the provider of databases or of caches to in-cluster, which needs pins.capabilities.controller and kro (clusters.cue, pins/\(name).cue)"
		}

		let BP = [if capabilities.offered.buckets != _|_ {capabilities.offered.buckets.provider}, "none"][0]
		if (BP == "in-cluster") != (pins.capabilities.rustfs != _|_) {
			_capabilities: "\(name) sets the provider of buckets to in-cluster, or pins capabilities.rustfs, but not both (clusters.cue, pins/\(name).cue)"
		}
		if BP == "in-cluster" if pins.capabilities.controller == _|_ {
			_capabilities: "\(name) sets the provider of buckets to in-cluster, which needs pins.capabilities.controller (clusters.cue, pins/\(name).cue)"
		}

		let SP = [if capabilities.offered["search-indexes"] != _|_ {capabilities.offered["search-indexes"].provider}, "none"][0]
		if (SP == "in-cluster") != (pins.capabilities.opensearch != _|_) {
			_capabilities: "\(name) sets the provider of search-indexes to in-cluster, or pins capabilities.opensearch, but not both (clusters.cue, pins/\(name).cue)"
		}
		if SP == "in-cluster" if pins.capabilities.controller == _|_ {
			_capabilities: "\(name) sets the provider of search-indexes to in-cluster, which needs pins.capabilities.controller (clusters.cue, pins/\(name).cue)"
		}

		let MP = [if capabilities.offered["model-access"] != _|_ {capabilities.offered["model-access"].provider}, "none"][0]
		if (MP == "agentgateway") != list.Contains(components, "agentgateway") {
			_capabilities: "\(name) sets the provider of model-access to agentgateway, or names the component agentgateway, but not both (clusters.cue)"
		}
		if MP == "agentgateway" if pins.capabilities.controller == _|_ || len(capabilities.limits.modelAccess.modelProviders) == 0 {
			_capabilities: "\(name) sets the provider of model-access to agentgateway, which needs pins.capabilities.controller and a project in capabilities.models (clusters.cue, pins/\(name).cue)"
		}

		let TP = [if capabilities.offered.temporal != _|_ {capabilities.offered.temporal.provider}, "none"][0]
		if (TP == "temporal") != (pins.capabilities.temporal != _|_) {
			_capabilities: "\(name) sets the provider of temporal to temporal, or pins capabilities.temporal, but not both (clusters.cue, pins/\(name).cue)"
		}
		if (pins.capabilities.temporal != _|_) != (pins.capabilities.temporalWorkers != _|_) {
			_capabilities: "\(name) pins capabilities.temporal, or capabilities.temporalWorkers, but not both (pins/\(name).cue)"
		}
		if TP == "temporal" if pins.capabilities.projects == _|_ || temporal.instance != "system" || !list.Contains(components, "temporal-test") || !list.Contains(components, "temporal-worker-controller") {
			_capabilities: "\(name) sets the provider of temporal to temporal, which needs pins.capabilities.projects, the system Temporal instance, temporal-test and temporal-worker-controller (clusters.cue, pins/\(name).cue)"
		}
	}

	// Each check below is under if HAP alone, not HAP && ...: CUE does not
	// short-circuit &&, so on a cluster that has not chosen a registry arm a
	// test of variant.registry would add an error to the cluster's own.
	if HAP {
		if pins.holosAPI.version == _|_ || pins.holosAPI.digest == _|_ {
			_holosAPI: "\(name) enables holos-api but its pin names no image: set holosAPI.version and holosAPI.digest (pins/\(name).cue)"
		}
		if variant.registry != "quay" {
			_holosAPI: "\(name) enables holos-api, which needs Quay, where its private image is (clusters.cue)"
		}
		if !(strconv.Atoi(HCV[0]) > 0 || strconv.Atoi(HCV[1]) >= 29) {
			_holosAPI: "\(name) enables holos-api but runs holos-controller \(pins.holosController.version), whose Client has no audiences: pin 0.29.0 or later (pins/\(name).cue)"
		}
	}

	// What static sites need of the cluster (HolosAPI.staticSites): holos-api
	// itself, an atespace for each claim, made by Atespace records
	// alone, since only the record names holos-api as editor, and, to offer
	// them, their image.
	let SITES = [if pins.holosAPI != _|_ {pins.holosAPI.staticSites != _|_}, false][0]
	if SITES {
		let ONLY = [if pins.holosController.atespacesOnly != _|_ {pins.holosController.atespacesOnly}, false][0]
		if !HAP || !ONLY || !list.Contains(components, "substrate") || !list.Contains(components, "substrate-shim") {
			_holosAPI: "\(name) pins holosAPI.staticSites, which needs holosAPI.enabled, holosController.atespacesOnly, substrate and substrate-shim (clusters.cue, pins/\(name).cue)"
		}
	}
	if !HAP && len(providers.holosAPI.capabilities) > 0 {
		_holosAPI: "\(name) offers capabilities (providers.holosAPI.capabilities), but does not run holos-api, which holds them: enable it (pins/\(name).cue)"
	}
	if HAP && !SITES && providers.holosAPI.capabilities["static-sites"] != _|_ {
		_holosAPI: "\(name) offers static-sites (providers.holosAPI.capabilities), but nothing installs them: set holosAPI.staticSites (pins/\(name).cue)"
	}
	if !SITES && len(providers.holosAPI.sitePageData) > 0 {
		_holosAPI: "\(name) lets the pages of static sites keep data (providers.holosAPI.sitePageData), but nothing installs static sites: set holosAPI.staticSites (pins/\(name).cue)"
	}

	// ingressDomain is the zone the cluster's hostnames are in: every
	// service is <service>.<ingressDomain>, by default
	// <service>.<cluster>.<privateDomain> (the Cluster_Qualified_Hostnames
	// planning project), so two clusters on one site never claim the same
	// name. The ingress Gateway's wildcard certificate is *.<ingressDomain>
	// (components/ingress.cue).
	ingressDomain: string | *"\(name).\(site.privateDomain)"

	// publicNames gives Keycloak and the Holos API names in a zone the
	// internet can resolve, keycloak.<domain> and holos-api.<domain>, with
	// certificates it trusts, so that a client which is not on the private
	// network, such as a Claude connector, can sign in and call the API
	// (PublicNames, components/public-names.cue; docs/public-names.md). It
	// is three steps, each a change of its own:
	//
	//   - domain alone makes the certificate and answers both names on the
	//     ingress Gateway, beside the private ones. Nothing is reachable
	//     from outside that was not before.
	//   - issuer moves Keycloak's one URL, and with it the issuer of every
	//     token, and the Holos API's own URL, to the public names. Every
	//     client of the cluster follows, and every person signs in again.
	//   - open makes a second Gateway, at the address after the ingress
	//     Gateway's, with routes for the few paths a connector needs and no
	//     other. The site's router decides who reaches it.
	publicNames?: {
		// domain must be under no private zone, and *.<domain> gets a
		// certificate from Let's Encrypt, so it is in public logs.
		domain!: =~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)+$"
		// zone is the DNS zone at Cloudflare that holds domain, where the
		// certificate's DNS-01 challenge is answered.
		zone!:  string
		issuer: bool | *false
		open:   bool | *false
		// proxyProtocol is whether the site's router or load balancer sends
		// the PROXY protocol header to the second Gateway. The Gateway then
		// takes the client's address from it, and refuses a connection that
		// has none. Without it the Gateway sees only the address of what
		// forwards to it.
		proxyProtocol: bool | *false
		// upload adds the name upload.<domain>, where a program sends the
		// files of a static site to the single-use URL that the Holos API
		// gave a person. The second Gateway serves nothing else there, and
		// logs each request with the client's address.
		upload?: {
			// sources are the only address blocks that may use the name from
			// outside, in CIDR form. Empty lets any address use it.
			sources: [...=~"^[0-9a-f.:]+/[0-9]{1,3}$"] | *[]
		}
		// The log and sources both need the client's own address.
		_uploadNeedsProxyProtocol: true & (!open || upload == _|_ || proxyProtocol)
		// A connector refuses an issuer whose metadata names another URL.
		_openNeedsIssuer: true & (!open || issuer)
	}

	// pins are the versions and digests of everything the cluster runs, from its
	// own file, pins/<cluster>.cue (package pins). They are required, closed and
	// without defaults, so no bump moves a cluster but the one whose file it
	// edits, and components read their cluster's as Cluster.pins.
	pins: pin.#Pins

	// kubernetesVersion is the version Talos runs: kubernetesVersion in the
	// cluster's talosvm.json, or else DefaultKubernetesVersion in
	// providers/talos/cluster.go. Charts see it as
	// Capabilities.KubeVersion.
	kubernetesVersion: string | *"1.37.1"

	// serviceAccountIssuer is the iss of the cluster's ServiceAccount tokens,
	// as the API server's discovery document (/.well-known/openid-configuration)
	// gives it. Talos sets it to the control plane endpoint, not the in-cluster
	// https://kubernetes.default.svc, so a component that verifies those
	// tokens itself, as Substrate's API server does, is told it here. Recorded,
	// not chosen: it is the endpoint talosvm gen (providers/talos) generates the
	// cluster with, https://<name>:6443 with the DNS name endpoint in the
	// cluster's talosvm.json gives, or else the control plane's address.
	serviceAccountIssuer: =~"^https://"

	// apiServer is the address and port the API server listens on, the
	// endpoints of the default/kubernetes Service, which a NetworkPolicy
	// admitting a pod's egress to the API server names: the API server is a
	// host-network static pod, so no pod selector reaches it, and Cilium
	// matches its node's address against an ipBlock under
	// policyCIDRMatchMode nodes (components/cilium). Recorded, not chosen,
	// as serviceAccountIssuer is, but always the control plane's address,
	// also where the issuer is a name.
	apiServer: {
		address: string
		port:    int | *6443
	}

	// The Kubernetes networks, as Talos configures them (KubeNetworkConfig
	// in the control plane's machine config). Recorded here, not chosen
	// here: Cilium allocates pod addresses from the node podCIDRs the
	// controller manager assigns (ipam.mode=kubernetes), and CoreDNS must
	// take the address the kubelets were given as clusterDNS.
	network: {
		dnsDomain:     string | *"cluster.local"
		podSubnet:     net.IPCIDR & string | *"10.244.0.0/16"
		serviceSubnet: net.IPCIDR & string | *"10.96.0.0/12"
		// dnsServiceIP is the tenth address of serviceSubnet, the address
		// Talos gives every kubelet as clusterDNS.
		dnsServiceIP: net.IPv4 & string | *"10.96.0.10"
		// nodeInterface is the node's uplink, the interface L2
		// announcements answer ARP on.
		nodeInterface: string | *"eth0"
	}

	// source is where the cluster's Argo CD syncs from, the repository and the
	// revision, and the keys a commit there must be signed with (#Source,
	// argocd.cue). Every Application and AppProject the platform renders on
	// the cluster reads it, the platform's (components/argocd-apps) and each
	// claim's (components/project), and the argocd component puts its keys
	// in Argo CD's keyring. It has no default, so a cluster states which
	// repository it follows and whether a commit must be signed, and nothing
	// is assumed of one that does not: the garage's clusters write upstream,
	// holos-run/distro's main with its two keys, and a cluster that follows a
	// newcomer's fork names fork.repoURL, from the generated fork.cue, with
	// signingKeys: {}, no signature check (README.md, Signed commits).
	source!: #Source

	// A cluster states three variants, each a union of which it writes
	// exactly one arm: storage, where its volumes are; registry, where its
	// images are; and ingress, how its ingress Gateway is reached. None has a
	// default, so a cluster that states none of a union, or both arms of one,
	// fails cue vet, and nothing a cluster lacks is assumed of it. The garage
	// has Ceph, Quay and a load balancer range; a laptop cluster, Talos in
	// Docker, has none of the three. A registry entry that works on one arm
	// alone says so (#Registration.requires, registry.cue), and a cluster on
	// the other arm does not take it; variant, below, is the arm each union
	// takes, by name, for an entry or a component to compare with.
	//
	// Each arm also rules the other out by name, as an optional field of
	// bottom. The arms are closed, which should rule out an arm that does not
	// have the field the cluster writes, but the evaluator leaves the plain
	// arm standing beside {quay: {}} in the platform instance, and the quay
	// arm beside {plain: ...}, and variant would then be ambiguous; cue vet
	// ./... fails with an unresolved disjunction, on the garage's clusters
	// and on a plain one, and holos/rendertest's TestClusterVariants with it.
	// The storage and ingress arms are ruled out without the guard today; they
	// carry it too, so that every union has one shape.

	// storage is where the cluster's volumes are, and which StorageClass is
	// the default (Storage, components/storage.cue). Every component claims
	// its volumes on the default class, so none names a class itself.
	//
	// ceph is the cluster's share of the site's Ceph cluster: the RBD pool its
	// volumes are images in and the Ceph client it authenticates as, whose
	// caps are profile rbd on that pool. The client's key is never in git. It
	// is a platform secret, <secret>, in the management namespace, put there
	// once per cluster at bootstrap from ceph auth get-key, and an
	// ExternalSecret copies it into the driver's namespace under the same name
	// (README.md, "Storage"). Each cluster on the site takes a pool and a user
	// of its own, <cluster>-rbd and <cluster>. The cluster takes ceph-csi-rbd, whose ceph-rbd is
	// the default class, and the site must have a Ceph cluster for the pool to
	// be in (cephCluster, below).
	//
	// localPath is a node's own disk: the cluster takes no ceph-csi-rbd, and
	// local-path, which every cluster takes, is the default class. A volume is
	// a directory on one worker and its pod is pinned there, so it does not
	// survive losing that worker.
	storage!: {
		localPath?: _|_
		ceph!: {
			pool!:  string
			user!:  string
			secret: string | *"ceph-client-\(user)"
		}
	} | {
		ceph?: _|_
		localPath!: {}
	}

	// cephCluster is the site's Ceph cluster, on a cluster whose storage is
	// ceph, which ceph-csi-rbd reads (components/ceph-csi-rbd). A site may
	// leave its ceph out (#Site.ceph), and a cluster that keeps its volumes in
	// Ceph cannot run there, so then it is also a sentence naming the cluster
	// and the site, which conflicts with the Ceph cluster's shape and fails
	// cue vet, as claimSandboxClasses does (collections.cue):
	//
	//	clusters.example.cephCluster: conflicting values
	//	{fsid:string,monitors:[...string]} and "cluster example provisions its
	//	volumes from Ceph, which its site lab does not have: sites.lab states
	//	no ceph (clusters.cue)"
	//
	// It is beside storage, not in its ceph arm: a conflict there would only
	// rule the arm out, and cue vet would report an empty disjunction instead
	// of the sentence. The render of ceph-csi-rbd fails with the sentence too.
	if storage.ceph != _|_ {
		cephCluster: {
			fsid: string
			monitors: [...string]
		}
		if site.ceph != _|_ {
			cephCluster: site.ceph
		}
		if site.ceph == _|_ {
			cephCluster: "cluster \(name) provisions its volumes from Ceph, which its site \(site.name) does not have: sites.\(site.name) states no ceph (clusters.cue)"
		}
	}

	// registry is where the images of the cluster's claims are.
	//
	// quay is the platform's own Quay on the cluster (Quay,
	// components/quay.cue): the cluster takes the quay entry, and with it
	// everything that couples to Quay renders, the realm's
	// svc-quay-controller, the platform controller's Quay credential, a
	// claim's Organization and the names Quay reserves.
	//
	// plain is a registry the platform does not run, at host, with no
	// authentication and no TLS, such as the registry:2 container beside a
	// laptop's Docker cluster that providers/plainregistry runs. The cluster
	// takes no Quay and none of what couples to it: a claim gets no
	// Organization and no credential, and its ConfigMap project names the
	// registry its images are under, <host>/<claim>/<image>
	// (components/project). Anything that reaches the registry can overwrite
	// a tag, so a claim deploys by digest.
	//
	// A host of localhost:<port> is a registry published on the host's
	// loopback, which address reaches from the cluster. One image name then
	// works from three places, each of which reaches a plain HTTP registry its
	// own way (README.md, "The plain registry"): docker push on the host uses
	// plain HTTP for localhost by default, with no configuration; containerd
	// on a node pulls through the cluster's Talos registry mirror, which sends
	// localhost:<port> to http://<address>:<port>; and atelet, which pulls
	// actor images itself and reads no containerd configuration, rewrites a
	// localhost reference to <address>:<port> and pulls it over plain HTTP,
	// by its --localhost-registry-replacement flag (components/substrate).
	registry!: {
		plain?: _|_
		quay!: {}
	} | {
		quay?: _|_
		plain!: {
			// host is the registry's name, with a port where it is not 443.
			host!: =~"^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]+)?$"
			// address is the registry's IPv4 address in the cluster's
			// network, where host is localhost, which on a node or in a pod
			// is that machine's own loopback (registryAddress, below).
			address?: net.IPv4 & string
		}
	}

	// A plain registry on the host's loopback is named localhost:<port>,
	// which the host's Docker pushes to over plain HTTP and for which the
	// platform renders atelet's rewrite (PlainRegistry,
	// components/plain-registry.cue), and states its address, at which the
	// cluster reaches it. One named by a loopback address, such as
	// 127.0.0.1:5001, or localhost with no port, gets no rewrite, and one
	// with no address has nowhere to rewrite to, so each fails cue vet with
	// a sentence naming the cluster and the registry, as cephCluster does:
	//
	//	clusters.example.registryAddress: conflicting values bool and
	//	"cluster example names its plain registry localhost:5001, which is a
	//	node's and a pod's own loopback: set registry.plain.address to the
	//	registry's address in the cluster's network (clusters.cue)"
	//
	// The checks are beside registry, not in its plain arm, so that cue vet
	// reports the sentence and not an empty disjunction, and they name no
	// let, which beside the lets of issuerOutsideIngressDomain turns cue
	// vet's "field is required but not present" for a cluster with no
	// registry into a cycle error.
	if registry.plain != _|_ {
		if strings.HasPrefix(registry.plain.host, "127.") {
			registryLoopback: bool & "cluster \(name) names its plain registry \(registry.plain.host) by a loopback address: name it localhost:<port>, which the platform rewrites for atelet (clusters.cue)"
		}
		if registry.plain.host == "localhost" {
			registryLoopback: bool & "cluster \(name) names its plain registry localhost with no port: name it localhost:<port>, the port it is published on (clusters.cue)"
		}
		if registry.plain.address == _|_ {
			if strings.Split(registry.plain.host, ":")[0] == "localhost" {
				registryAddress: bool & "cluster \(name) names its plain registry \(registry.plain.host), which is a node's and a pod's own loopback: set registry.plain.address to the registry's address in the cluster's network (clusters.cue)"
			}
		}
	}

	// ingress is how the ingress Gateway (components/ingress.cue) is reached
	// from outside the cluster.
	//
	// loadBalancer is the cluster's block of the site's ingress range
	// (five blocks of four addresses in the garage).
	// Cilium LB IPAM hands these out to LoadBalancer Services and announces
	// them with ARP (components/cilium-resources), and the gateway's Service
	// is a LoadBalancer at a reserved address.
	//
	// hostPort is for a cluster with no address range of its own, such as
	// Talos in Docker: no pool and no L2 announcement policy render, the
	// Gateway asks for no address, and its Service is a NodePort on pinned
	// ports, nodePorts. Publishing them on the host, so that
	// https://<service>.<ingressDomain> on the host's port 443 reaches the
	// gateway's HTTPS listener, is the provider's job: the Docker Compute
	// provider publishes the ports a cluster's talosvm.json lists
	// (providers/docker).
	ingress!: {
		hostPort?: _|_
		loadBalancer!: {
			start: net.IPv4 & string
			stop:  net.IPv4 & string
			// gateway is the ingress Gateway's address, the block's first
			// unless set. It is reserved, not left to LB IPAM:
			// cilium-resources gives it a pool of its own that only the
			// gateway's Service draws from, so the private zone's
			// *.<ingressDomain> record stays right across a recreate of the
			// Gateway or the cluster.
			gateway: net.IPv4 & string | *start

			// keepsClientAddress is whether the network keeps the client's
			// address up to the ingress Gateway: its Service then has
			// externalTrafficPolicy Local. Without it the Gateway sees the
			// address of the node that took the connection, unless a gateway
			// pod happens to run there. Rules on a client's address need it
			// (IngressGateway.addressRules).
			//
			// Cilium has to be 1.20.2 or later, the first whose L2
			// announcements follow the setting: before, a node with no gateway
			// pod can answer for the address, and drops what it gets. When the
			// gateway pod of the answering node goes, connections are refused
			// until another node answers, about 4 seconds, and until a router
			// in front learns of it, which took 27 seconds in the garage.
			//
			// There is no choice of the PROXY protocol here, as
			// publicNames.proxyProtocol is for the second Gateway. A Gateway
			// that takes the header refuses a connection without it, and the
			// cluster's own nodes and pods call this one directly, for images
			// and sign-in.
			keepsClientAddress: bool | *false

			// The block runs from start to stop and gateway lies in it, so a
			// bad value fails cue vet rather than leaving the gateway's
			// Service Pending. The addresses are compared as numbers.
			_n: {
				start: (#IPv4Number & {ip: loadBalancer.start}).n
				stop: (#IPv4Number & {ip: loadBalancer.stop}).n
				gateway: (#IPv4Number & {ip: loadBalancer.gateway}).n
			}
			_stopNotBeforeStart: true & _n.start <= _n.stop
			_gatewayInBlock:     true & _n.start <= _n.gateway && _n.gateway <= _n.stop
		}
	} | {
		loadBalancer?: _|_
		hostPort!: {
			// nodePorts are the gateway Service's node ports, by listener:
			// https for its HTTPS listeners on 443, the platform's and the
			// claims' alike, and http for the listener on 80 that redirects
			// to HTTPS. They are pinned, not left to the API server, so a
			// provider can publish them on the host, 443 to https and 80 to
			// http, before the cluster exists, as the Docker Compute provider
			// does (providers/docker). Each is in Kubernetes' default node
			// port range.
			nodePorts: {
				https: int & >=30000 & <=32767 | *30443
				http:  int & >=30000 & <=32767 | *30080
			}
		}
	}

	// On a site whose dns is rewrite, CoreDNS answers every name under
	// ingressDomain with the ingress Gateway's Service and has no exception
	// for the API endpoint (#Site.dns), so a serviceAccountIssuer named there
	// would resolve, for a pod such as Substrate's API server, which discovers
	// the issuer from inside the cluster, to the gateway and not the control
	// plane. Such a cluster names its endpoint by the control plane's address,
	// as tidepool does, or outside ingressDomain. One that does not fails cue
	// vet with a sentence naming the cluster, the issuer and the site, as
	// cephCluster does:
	//
	//	clusters.example.issuerOutsideIngressDomain: conflicting values bool
	//	and "cluster example names its API endpoint
	//	https://api.example.localhost:6443, under its ingressDomain
	//	example.localhost, where site lab's dns rewrite answers with the
	//	ingress Gateway, not the control plane: set serviceAccountIssuer to
	//	https://<control plane address>:6443 or a name outside
	//	example.localhost (clusters.cue)"
	//
	// The field is there only to carry the sentence, and only then.
	if site.dns.rewrite != _|_ {
		// The host is compared as DNS compares it: in lower case and
		// without a trailing dot, so API.Example.localhost. is refused too.
		let IssuerHost = strings.TrimSuffix(strings.ToLower(strings.Split(strings.Split(strings.TrimPrefix(serviceAccountIssuer, "https://"), "/")[0], ":")[0]), ".")
		let Domain = strings.TrimSuffix(strings.ToLower(ingressDomain), ".")
		if IssuerHost == Domain || strings.HasSuffix(IssuerHost, ".\(Domain)") {
			issuerOutsideIngressDomain: bool & "cluster \(name) names its API endpoint \(serviceAccountIssuer), under its ingressDomain \(ingressDomain), where site \(site.name)'s dns rewrite answers with the ingress Gateway, not the control plane: set serviceAccountIssuer to https://<control plane address>:6443 or a name outside \(ingressDomain) (clusters.cue)"
		}
	}

	// variant is the arm each union takes, by name: what a registry entry's
	// requires is compared with (clusterRegistry, registry.cue), and what a component reads where it
	// renders differently by arm. It follows the unions and is not set.
	let Unions = {"storage": storage, "registry": registry, "ingress": ingress}
	variant: #Variants & {
		for UNION, ARMS in Unions {
			(UNION): [for ARM, _ in ARMS {ARM}][0]
		}
	}

	// sizing is how many replicas of the platform's own pods run, and what
	// memory the ones that ask for far more than they use request, where a
	// cluster departs from the stack as the garage runs it. The scheduler
	// places a pod by its requests, not by what it uses, so a small cluster
	// whose pods ask for more than its workers' allocatable leaves some
	// Pending. A cluster that states nothing renders as the garage does.
	sizing: {
		// replicas are the counts of the platform's replicated pods. Two
		// is the stack's choice where draining a node must not drop the
		// service, the pods spread over two nodes when there are two; one
		// is for a cluster with a single worker, where a second copy buys
		// nothing but memory. Each one's PodDisruptionBudget, where it has
		// one, allows one pod unavailable, so a single replica never blocks
		// a drain.
		replicas: {
			// ingressGateway is the ingress Gateway's Deployment, which
			// istiod generates (components/ingress-gateway).
			ingressGateway: int & >=1 | *2
			// authenticator is the platform authenticator's manager, and
			// authenticatorGateway the Gateway in front of the API server
			// that calls it (components/holos-authenticator).
			authenticator:        int & >=1 | *2
			authenticatorGateway: int & >=1 | *2
			// secretsManagerController is the Secrets Manager's
			// controller, which elects a leader (components/secrets-manager).
			secretsManagerController: int & >=1 | *2
			// coredns is CoreDNS's Deployment (components/coredns).
			coredns: int & >=1 | *2
			// ciliumOperator is Cilium's operator, which keeps off the
			// control plane, one to a node (components/cilium). A second
			// on a cluster with one worker can run only on a control
			// plane its label has not reached yet, at bootstrap, and is
			// refused there when the node next starts, leaving the
			// Deployment one short for good.
			ciliumOperator: int & >=1 | *2
			// ateAPIServer and ateIDPServer are Substrate's API server
			// and IdP, and shimGateway the Gateway the Substrate shim
			// reaches actors through (components/substrate,
			// components/substrate-shim).
			ateAPIServer: int & >=1 | *2
			ateIDPServer: int & >=1 | *2
			shimGateway:  int & >=1 | *2
			// gvisorWorkers is the platform's gVisor WorkerPool's
			// workers, and every claim's copy of it
			// (Substrate.workerPool).
			gvisorWorkers: int & >=1 | *3
		}
		// waypoint is the size of a project's waypoint, the proxy in front of its
		// Services where a rule needs one (Capabilities.access.waypoint): how many
		// pods, each on its own node when there are two, and the memory at which one is
		// stopped, Istio's own figure unless the cluster is small. Twice that memory is
		// on top of each project's quota.
		waypoint: {
			replicas:    int & >=1 | *2
			memoryLimit: proj.#MemoryQuantity | *"1Gi"
		}
		// gvisorWorkerCPU is the CPU limit of each worker of the platform's
		// gVisor WorkerPool, and of every claim's copy of it
		// (Substrate.workerPool). A worker reports its pod's limits as its
		// capacity, and Substrate books each actor's limits against it.
		// Unset, the pod has no limit and reports its node's allocatable,
		// such as 3950m on a 4-CPU node, which two 2-CPU actors do not
		// fit. Set to the node's CPUs, a worker books them all, and the pod
		// requests 100m, since a limit above allocatable with no request is
		// a request of the limit, which the scheduler cannot place.
		gvisorWorkerCPU?: proj.#CPUQuantity
		// gvisorWorkerMemory is the memory request and limit of each
		// worker of the platform's gVisor WorkerPool, and of every claim's
		// copy of it (Substrate.workerPool). Unset, the pod has neither,
		// so a worker reports its node's whole allocatable memory as its
		// capacity, less the 64 MiB it keeps, and books actors into
		// memory other pods on the node already use; and with no request
		// it is the first pod the kubelet evicts under memory pressure,
		// with every actor on it. Set, the scheduler sets the memory aside
		// on the node, the worker reports the limit less 64 MiB, and it
		// can book no more than it was given. A request above half a
		// node's allocatable also keeps two workers off one node.
		gvisorWorkerMemory?: #MemoryQuantity
		// holosAPIWorkers is a gVisor WorkerPool of holos-api's own,
		// gvisor-holos-api (Substrate.holosAPIPool), on the nodes of a
		// talosvm pool of the cluster's own, which carry the admin label
		// node-restriction.kubernetes.io/workload=holos-api and the taint
		// holos.run/workload=holos-api:NoSchedule. holos-api's actors then
		// run there, apart from the platform's pool and what runs on it;
		// unset, they run on the platform's pool. replicas, cpu and memory
		// are its workers' count and each one's resources, as gvisorWorkers,
		// gvisorWorkerCPU and gvisorWorkerMemory are the platform pool's:
		// the pod requests 100m of CPU and is limited to cpu, and requests
		// and is limited to memory.
		holosAPIWorkers?: {
			replicas: int & >=1
			cpu:      proj.#CPUQuantity
			memory:   #MemoryQuantity
		}
		// quay is Quay's room (components/quay). Its registry's workers answer
		// the pushes, the pulls and Quay's own health check, which fails when
		// both of two are busy for two seconds.
		quay: {
			registryWorkers: int & >=1 | *2
			cpu:             proj.#CPUQuantity | *"500m"
			memory: {
				request: #MemoryQuantity | *"4Gi"
				limit:   #MemoryQuantity | *"6Gi"
			}
		}
		// memoryRequests replace the memory request of a container that
		// asks for far more than it uses. Each is left out unless set, and
		// the component then renders its chart's or upstream's request.
		memoryRequests: {
			// istiod, 2048Mi in Istio's chart (components/istiod).
			istiod?: #MemoryQuantity
			// ztunnel, 512Mi in Istio's chart, on every node
			// (components/ztunnel).
			ztunnel?: #MemoryQuantity
			// keycloakOperator, 450Mi in the release's Deployment
			// (components/keycloak-operator).
			keycloakOperator?: #MemoryQuantity
			// keycloakDatabase and substrateDatabase are the
			// CloudNativePG clusters' instances, 256Mi each
			// (components/keycloak, components/substrate).
			keycloakDatabase?:  #MemoryQuantity
			substrateDatabase?: #MemoryQuantity
			// ateEgressSDSMint is the sdsmint sidecar of Substrate's
			// egress gateway, atenet-egress, 512Mi upstream
			// (components/substrate).
			ateEgressSDSMint?: #MemoryQuantity
		}
	}

	// claimQuota is what every claim's namespace on the cluster may use, in
	// the ResourceQuota and the LimitRange the claim's platform Application,
	// project-<claim>, renders there (components/project), which an owner,
	// admin of the namespace, may read and not change. A cluster that states
	// nothing renders the garage's figures.
	//
	// A claim's actors run in a worker pool's namespace, ate-workers, not in
	// the claim's, so these bound what runs in the claim's namespace: its own
	// manifests and its route's sign-in proxy. An app on Agent Substrate runs
	// there too, so the number of Workload objects times the most that one may
	// ask for (capabilities.limits.workload) is what bounds those.
	claimQuota: {
		// default is the ResourceQuota's figures for a claim that asks for
		// none (#Project.quota), and for each figure a claim leaves out.
		default: proj.#QuotaFigures & {
			"requests.cpu":    _ | *"2"
			"requests.memory": _ | *"4Gi"
			"limits.memory":   _ | *"8Gi"
			pods:              _ | *20
			// Three databases of the largest size
			// (capabilities.limits.database).
			"requests.storage":                            _ | *"60Gi"
			"count/clusters.postgresql.cnpg.io":           _ | *3
			"count/bucketclaims.objectstorage.k8s.io":     _ | *5
			"count/workloads.capabilities.holos.run":      _ | *10
			"count/agents.api.kagent.dev":                 _ | *10
			"count/servicemonitors.monitoring.coreos.com": _ | *5
			"count/podmonitors.monitoring.coreos.com":     _ | *5
			"count/prometheusrules.monitoring.coreos.com": _ | *5
			// Only where the cluster offers it, since only there is a CronJob
			// held to a few starts in an hour (scheduledJobs.limits).
			if providers.holosAPI.capabilities["scheduled-jobs"] != _|_ {
				"count/cronjobs.batch": _ | *5
			}
		}
		// max is the cap on what a claim may ask for. A claim that asks
		// for more fails the render (claimQuotas, collections.cue), so a
		// claim's owner cannot raise their own figures past it in a pull
		// request: the site's owners raise the cap.
		max: proj.#QuotaFigures & {
			"requests.cpu":                                _ | *"4"
			"requests.memory":                             _ | *"8Gi"
			"limits.memory":                               _ | *"16Gi"
			pods:                                          _ | *50
			"requests.storage":                            _ | *"200Gi"
			"count/clusters.postgresql.cnpg.io":           _ | *10
			"count/bucketclaims.objectstorage.k8s.io":     _ | *20
			"count/workloads.capabilities.holos.run":      _ | *40
			"count/agents.api.kagent.dev":                 _ | *40
			"count/servicemonitors.monitoring.coreos.com": _ | *10
			"count/podmonitors.monitoring.coreos.com":     _ | *10
			"count/prometheusrules.monitoring.coreos.com": _ | *10
			if providers.holosAPI.capabilities["scheduled-jobs"] != _|_ {
				"count/cronjobs.batch": _ | *20
			}
		}
		// restore is the room for one restore of a database, on top of each
		// claim's figures: a restore makes a second Cluster beside the first, so
		// a claim at its limit could not make one. The ResourceQuota is the
		// figures and the room together, and says the room in its annotation
		// holos.run/restore-room. The policies of the restore-room
		// component keep it free: only a Cluster that recovers from a backup may
		// use it (components/restore-room.cue). It is the largest database
		// that a project may have (capabilities.limits.database), and a pod
		// beside it for the job that brings the data back.
		restore: proj.#Quota & {
			"requests.cpu":                      _ | *"500m"
			"requests.memory":                   _ | *"2Gi"
			"limits.memory":                     _ | *"2Gi"
			pods:                                _ | *2
			"requests.storage":                  _ | *"20Gi"
			"count/clusters.postgresql.cnpg.io": _ | *1
		}
		// containerDefaults are the LimitRange's defaults for a container
		// that states no requests or no memory limit: request its default
		// request of CPU and memory, and limit its memory to limit, so that
		// a pod with none is still admitted under a quota on
		// requests.cpu, requests.memory and limits.memory, which refuses a
		// pod whose containers do not state each. No CPU limit, which
		// would throttle; the quota bounds what the namespace requests.
		containerDefaults: {
			request: {
				cpu:    proj.#CPUQuantity | *"100m"
				memory: proj.#MemoryQuantity | *"128Mi"
			}
			limit: memory: proj.#MemoryQuantity | *"512Mi"
		}

		// checks holds each default under its cap, the requested memory of
		// the default and the cap under their limits, and the default
		// container's request under its limit, or else a sentence that
		// conflicts with true and fails cue vet.
		checks: {
			for K, V in default {
				let D = (#QuotaQuantity & {figure: K, in: V}).out
				let M = (#QuotaQuantity & {figure: K, in: max[K]}).out
				(K): true
				if D > M {
					(K): "cluster \(name)'s claimQuota.default \(K) is \(V), above its claimQuota.max \(max[K]) (clusters.cue)"
				}
			}
			for B in ["default", "max"] {
				let RQ = (#QuotaQuantity & {figure: "requests.memory", in: claimQuota[B]["requests.memory"]}).out
				let LQ = (#QuotaQuantity & {figure: "limits.memory", in: claimQuota[B]["limits.memory"]}).out
				"\(B)Memory": true
				if RQ > LQ {
					"\(B)Memory": "cluster \(name)'s claimQuota.\(B) requests.memory \(claimQuota[B]["requests.memory"]) is above its limits.memory \(claimQuota[B]["limits.memory"]) (clusters.cue)"
				}
			}
			let R = (#QuotaQuantity & {figure: "requests.memory", in: containerDefaults.request.memory}).out
			let L = (#QuotaQuantity & {figure: "limits.memory", in: containerDefaults.limit.memory}).out
			containerRequest: true
			if R > L {
				containerRequest: "cluster \(name)'s claimQuota.containerDefaults request memory \(containerDefaults.request.memory) is above its limit \(containerDefaults.limit.memory) (clusters.cue)"
			}
		}
		checks: [string]: true
	}
}

// #QuotaQuantity is a figure of a claim's quota as a number to compare by,
// out: millicores for requests.cpu, MiB for a figure of memory or storage, and the
// count for pods and for the objects of a kind. canonical is the figure as the API server writes it back, the largest
// unit that keeps it whole, 4 for 4000m and 1Gi for 1024Mi, which is what the
// render writes, so the object Argo CD applies is the object it reads back.
#QuotaQuantity: {
	figure: "requests.cpu" | "requests.memory" | "limits.memory" | "requests.storage" | "pods" | =~"^count/"
	in:     _
	let Bytes = figure == "requests.memory" || figure == "limits.memory" || figure == "requests.storage"
	let Count = figure == "pods" || strings.HasPrefix(figure, "count/")
	if Count {
		out: in
	}
	if figure == "requests.cpu" {
		if strings.HasSuffix(in, "m") {
			out: strconv.Atoi(strings.TrimSuffix(in, "m"))
		}
		if !strings.HasSuffix(in, "m") {
			out: strconv.Atoi(in) * 1000
		}
	}
	if Bytes {
		if strings.HasSuffix(in, "Gi") {
			out: strconv.Atoi(strings.TrimSuffix(in, "Gi")) * 1024
		}
		if strings.HasSuffix(in, "Mi") {
			out: strconv.Atoi(strings.TrimSuffix(in, "Mi"))
		}
	}
	out: int

	let F = figure
	let N = out
	canonical: (#QuotaCanonical & {figure: F, in: N}).out
}

// #QuotaCanonical writes a number of #QuotaQuantity, in, as the API server does.
#QuotaCanonical: {
	figure: string
	in:     int
	out:    string
	if figure == "pods" || strings.HasPrefix(figure, "count/") {
		out: "\(in)"
	}
	if figure == "requests.cpu" {
		if mod(in, 1000) == 0 {out: "\(div(in, 1000))"}
		if mod(in, 1000) != 0 {out: "\(in)m"}
	}
	if figure == "requests.memory" || figure == "limits.memory" || figure == "requests.storage" {
		if mod(in, 1024) == 0 {out: "\(div(in, 1024))Gi"}
		if mod(in, 1024) != 0 {out: "\(in)Mi"}
	}
}

// #QuotaHard is the spec.hard of a claim's or a project's ResourceQuota, and the
// value of its annotation holos.run/restore-room: figures, with the room for
// one restore on top (#Cluster.claimQuota.restore), and for the project's waypoint
// (Capabilities.access.waypoint.room), each as the API server writes it back.
// waypointRoom is the value of the annotation for the latter.
#QuotaHard: {
	figures: {...}
	restore: {...}
	waypoint: {...}
	let Rooms = [restore, waypoint]
	hard: {
		for K, V in figures {
			(K): (#QuotaCanonical & {figure: K, in: (#QuotaQuantity & {figure: K, in: V}).out + (#QuotaRoom & {figure: K, rooms: Rooms}).out}).out
		}
	}
	let Text = {of: {...}, out: strings.Join([for K, V in of {"\(K)=\((#QuotaQuantity & {figure: K, in: V}).canonical)"}], ",")}
	room: (Text & {of: restore}).out
	waypointRoom: (Text & {of: waypoint}).out
}

// #QuotaRoom is how much of a figure rooms hold together, as #QuotaQuantity's out.
#QuotaRoom: {
	figure: string
	rooms: [...{...}]
	let F = figure
	out: list.Sum([for R in rooms if R[F] != _|_ {(#QuotaQuantity & {figure: F, in: R[F]}).out}])
}

// #RaisedHard is the spec.hard of the ResourceQuota of a project claimed in the
// console, whose owners raise its limits: each figure of #QuotaHard as a CEL
// expression of KRO, for a map from the figure to a number as #QuotaQuantity's
// out. A figure that the map does not have is the default, and each is held
// between the default and the maximum here too, so a maximum that the site's
// owners lower counts on every root as soon as the definition is on the cluster.
#RaisedHard: {
	// limits is the CEL of the map, an optional.
	limits: string
	default: {...}
	max: {...}
	restore: {...}
	waypoint: {...}
	let Rooms = [restore, waypoint]
	hard: {
		for K, V in default {
			let D = (#QuotaQuantity & {figure: K, in: V}).out
			let M = (#QuotaQuantity & {figure: K, in: max[K]}).out
			let Room = (#QuotaRoom & {figure: K, rooms: Rooms}).out
			let Text = [
				if K == "requests.cpu" {"n % 1000 == 0 ? string(n / 1000) : string(n) + 'm'"},
				if K == "pods" || strings.HasPrefix(K, "count/") {"string(n)"},
				"n % 1024 == 0 ? string(n / 1024) + 'Gi' : string(n) + 'Mi'",
			][0]
			(K): "${[\(limits)[?'\(K)'].orValue(\(D))].map(n, (n < \(D) ? \(D) : n > \(M) ? \(M) : n) + \(Room)).map(n, \(Text))[0]}"
		}
	}
}

// #AlertReceiver is where the platform's alerts go (#Cluster.monitoring): slack,
// an incoming webhook of one Slack channel, whose URL is the key, or email,
// through an SMTP server that takes STARTTLS, whose password is the key. secret
// is the platform secret that holds the key and key its name in it.
#AlertReceiver: {
	slack!: {
		secret: string | *"alertmanager-receiver"
		key:    string | *"url"
	}
} | {
	email!: {
		to:        =~"^[^@[:space:]]+@[^@[:space:]]+$"
		from:      =~"^[^@[:space:]]+@[^@[:space:]]+$"
		smarthost: =~"^[a-z0-9.-]+:[0-9]+$"
		username:  string
		secret:    string | *"alertmanager-receiver"
		key:       string | *"password"
	}
}

// #ProjectReceivers are the hosts that a project's alerts may go to, by the kind of
// receiver (#Cluster.monitoring.projects.alerts). A host outside the cluster is a name
// in lower case, reached over TLS: on 443, or for email on 587 with STARTTLS, unless
// port says otherwise.
//
// A webhook may be a Service of a project too, by the name
// <service>.<project>.svc, over http, since the mesh encrypts it. port is then the
// Service's, and pods are the labels of the pods behind it, which are what the
// network opens.
#ProjectReceivers: {
	let Name = =~"^([a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?[.])+[a-z]([-a-z0-9]{0,61}[a-z0-9])?$"
	let Outside = Name & !~"[.](svc|local|internal)$"
	let Port = int & >=1 & <=65535

	webhook?: {
		[Outside]: port: Port | *443
		[=~"^[a-z]([-a-z0-9]*[a-z0-9])?[.][a-z0-9]([-a-z0-9]*[a-z0-9])?[.]svc$"]: {
			port!: Port
			pods!: {[string]: string}
		}
	}
	slack?: [Outside]: port:     Port | *443
	pagerduty?: [Outside]: port: Port | *443
	email?: [Outside]: port:     Port | *587
}

// #MemoryQuantity is a memory request in binary units, as the platform
// writes them.
#MemoryQuantity: =~"^[1-9][0-9]*(Ki|Mi|Gi)$"

// #Variants are the arms of #Cluster's unions, by union: the values a
// cluster's variant takes and a registry entry requires.
#Variants: {
	storage:  "ceph" | "localPath"
	registry: "quay" | "plain"
	ingress:  "loadBalancer" | "hostPort"
}

// #IPv4Number is an IPv4 address as a number, to compare addresses by: as
// strings, 192.0.2.4 sorts after 192.0.2.30. (net.CompareIP is newer than
// the CUE that holos v0.106.0 evaluates with.)
#IPv4Number: {
	ip: net.IPv4 & string
	let B = net.ToIP4(ip)
	n: ((B[0]*256+B[1])*256+B[2])*256 + B[3]
}

sites: [NAME=string]: #Site & {name: NAME}
clusters: [NAME=string]: #Cluster & {name: NAME, pins: pin.pins[NAME]}

// pinFiles is whether each cluster has a file of pins and each file is a
// cluster's, and every one has to: otherwise pinFiles.<name> conflicts here. A
// pin the file leaves out is refused in package pins.
pinFiles: [string]: true
pinFiles: {
	for NAME, _ in clusters {(NAME): pin.pins[NAME] != _|_}
	for NAME, _ in pin.pins {(NAME): clusters[NAME] != _|_}
}

sites: garage: {
	privateDomain: "bank.internal"
	emailDomain:   "bank.internal"
	owners: "jeff@bank.internal": {
		firstName: "Jeff"
		lastName:  "McCune"
	}
	credentialHost: "claude"
	// The router, an OpenWRT dnsmasq, serves the zone
	// (providers/proxmox/README.md, "DNS"), and the Proxmox hosts run Ceph,
	// its monitors on the hosts' Ceph mesh network, which the k8s vnet routes
	// to through the hosts. Their values here are RFC 5737 example defaults,
	// and the fsid a UUID of the module's examples (docs/sites.md): the
	// garage's site directory sets the real ones (cmd/render --site-dir).
	dns: forward: resolvers: *["192.0.2.53"] | [...string] // example; the garage sets it in holos-run/garage-site
	ceph: {
		fsid:                                                                              *"00000000-0000-0000-0000-000000000000" | string // example; the garage sets it in holos-run/garage-site
		monitors: *["192.0.2.61:6789", "192.0.2.62:6789", "192.0.2.63:6789"] | [...string] // example; the garage sets it in holos-run/garage-site
	}
}

// treasury is the first garage cluster, in slot 1, its nodes on the k8s vnet
// from its apiServer address, the slot's first: treasury-cp-1 there and
// treasury-general-1 to -3 on the next three, one worker on each R620. It
// takes the first block of the ingress range. It was rebuilt on 2026-12-12
// for the demos: its nodes' disks are on each host's SSD pool, not the
// spinning disks under every other cluster's (diskStorage in its
// talosvm.json), and it takes marina's demo stack, Substrate, kagent,
// ToolHive and KRO, and Kyverno and Kargo, through which it starts to promote
// from its own trusted organization, as marina and shipyard do (the
// Private_Site_Overlay planning project,
// cut-treasury-over-to-its-trusted-artifact).
clusters: treasury: {
	site: sites.garage
	components: [
		"provides-labels",
		"outside-hosts",
		"restore-room",
		"substrate",
		"substrate-shim",
		"kagent-crds",
		"kagent",
		"toolhive-crds",
		"toolhive-operator",
		"toolhive",
		"kro",
		// The HolosAgent kind's definition, wherever KRO runs
		// (components/holos-agent.cue).
		"holos-agent",
		"kyverno",
		"kargo",
	]
	// It promotes from its own trusted organization, the way marina and
	// shipyard do (the Private_Site_Overlay planning project,
	// cut-treasury-over-to-its-trusted-artifact). The check before the sync
	// warned only until its cutover on 2026-12-17 and a promotion had passed
	// it (distro #522), and refuses since: from 00001348, the merge of the
	// change that turned it on, its floor.
	promotion: floor: "00001348"
	// kubernetesVersion in its talosvm.json.
	kubernetesVersion: "1.37.2"
	// It syncs holos-run/distro's main, signed with either key.
	source: upstream
	// Its images are in its own Quay, and its ingress Gateway is at its
	// block's first address. Its addresses here are RFC 5737 example
	// defaults, apart from marina's and shipyard's: the garage's site
	// directory sets the real ones (cmd/render --site-dir, docs/sites.md).
	registry: quay: {}
	ingress: loadBalancer: {
		start:              *"203.0.113.40" | string // example; the garage sets it in holos-run/garage-site
		stop:               *"203.0.113.43" | string // example; the garage sets it in holos-run/garage-site
		keepsClientAddress: true
	}
	// The control plane endpoint, endpoint in its talosvm.json: a name, which
	// the router answers with treasury-cp-1's address. apiServer.address stays
	// the address, since ToolHive's NetworkPolicy takes an ipBlock.
	serviceAccountIssuer: "https://api.treasury.bank.internal:6443"
	apiServer: address: *"203.0.113.46" | string // example; the garage sets it in holos-run/garage-site
	// Volumes are images in treasury-rbd, as client.treasury, on Ceph's SSDs.
	storage: ceph: {
		pool: "treasury-rbd"
		user: "treasury"
	}
	// marina's sizing, on the same 4-CPU, 32 GiB general nodes: each gVisor
	// worker books its node's 4 CPUs and 16448Mi of its memory, so a
	// persistence layer and two Onyx previews fit the three workers.
	sizing: gvisorWorkerCPU:    "4"
	sizing: gvisorWorkerMemory: "16448Mi"
}

// marina is the third garage cluster, in slot 3, its nodes on the k8s vnet
// from its apiServer address, the slot's first: marina-cp-1 there,
// marina-general-1 to -3 on the next three, one worker on each R620, and the
// microvm pool's marina-microvm-1 and -2 on the two after those, on <proxmox
// host b> and <proxmox host c>, and the workspace pool's marina-workspace-1,
// 8 CPUs and 32 GiB on <proxmox host b>, on the next, tainted
// holos.run/workload=workspace:NoSchedule, which keeps all but the heavy
// development workspaces of the AI-native lifecycle demo, and the node agents
// that tolerate it, off it. It takes the third block of the ingress range and
// every optional component, and shares only the site with the other garage
// clusters. It is the first whose endpoint is a name. It takes Kargo first,
// where promotion by digest is proved before shipyard moves (the
// Attested_Promotion planning project).
clusters: marina: {
	site: sites.garage
	// The check before the sync refuses from 00000878, the merge of distro
	// #367, which turned it on.
	promotion: floor: "00000878"
	components: [
		"provides-labels",
		"outside-hosts",
		"restore-room",
		"substrate",
		"substrate-shim",
		"kagent-crds",
		"kagent",
		"toolhive-crds",
		"toolhive-operator",
		"toolhive",
		"kro",
		// The HolosAgent kind's definition, wherever KRO runs
		// (components/holos-agent.cue).
		"holos-agent",
		// The ProjectRoot kind of console projects
		// (components/console-project-root.cue).
		"console-project-root",
		// The platform broker (components/holos-broker.cue).
		"holos-broker",
		// The system Temporal instance, and the controller that releases the
		// platform's workers on it (temporal.instance, below).
		"temporal",
		"temporal-worker-controller-crds",
		"temporal-worker-controller",
		// The Temporal of the projects that are not marked as production, and
		// the plugin that backs up its database.
		"temporal-test",
		"barman-cloud",
		// The store of projects' buckets and of the backups, apart from the
		// RustFS of Quay and Agent Substrate (components/data-store).
		"data-store",
		"kyverno",
		"kargo",
		// Coder, whose workspaces run on the workspace pool
		// (components/coder.cue).
		"coder",
		// The Holos API, where its pin enables it (pins/marina.cue).
		if pin.pins.marina.holosAPI.enabled {"holos-api"},
		// What a project asks for with an object of its own, where its pin
		// enables it (components/capabilities.cue, pins/marina.cue).
		if pin.pins.marina.capabilities.enabled {"capabilities"},
		// The model gateway, which has the keys of the model providers
		// (components/agentgateway.cue).
		"agentgateway",
		// What says which agent called it (components/caller-lookup.cue).
		"caller-lookup",
		// What each project has spent on models today (components/modelbudgets.cue).
		"model-budgets",
		// The platform's monitoring, and its CRDs (components/monitoring.cue).
		"prometheus-operator-crds",
		"kube-prometheus-stack",
		// The logs of every pod and of every app on Agent Substrate, collected
		// and kept (Monitoring.logs, components/monitoring.cue).
		"victoria-logs",
		"opentelemetry-collector",
		// The example of a capability that a platform team builds
		// (docs/your-own-capability.md).
		"maintenance-windows",
		// The scanner of the images in its Quay, for the projects that run
		// production here (Clair, components/clair.cue).
		"clair",
		// How a project reads its own (components/telemetry-reader.cue).
		"telemetry-reader",
		// How a project's apps and agents send theirs
		// (components/opentelemetry-gateway).
		"opentelemetry-gateway",
		// The metrics of the projects (components/prometheus-projects).
		"prometheus-projects",
		// The dashboards of the projects, and of the platform
		// (components/perses.cue).
		"perses-operator",
		"perses",
	]
	// Its system Temporal runs the workflows of the platform's capabilities, and
	// serves no project (Capabilities_And_Controls,
	// the-platforms-own-temporal-on-marina).
	temporal: instance: "system"
	// The microvm pool's nodes run the microVM class beside gVisor.
	sandboxClasses: ["gvisor", "microvm"]
	// The delegated writes' Backends: marina is the cluster marina of the
	// test-data organization acme on the staging console, since the
	// garage clusters are for development (Console_Staging, marina and
	// shipyard enroll in staging). The console's scripts/staging-enroll
	// enrolls its broker again after a reset of staging.
	delegatedWrites: {
		enabled:  true
		issuer:   "https://console.stage.holos.run"
		audience: "organizations/acme/clusters/marina"
	}
	// Who may claim a project on marina, and how many, the example of a
	// claim policy: people of holos.run, three projects each and twenty in
	// all, each kept one hour after its release, the least hold, so that
	// the milestone "seeded, released and restored" can wait it out. Its
	// broker enrolls and replicates through the staging hosts, whose test
	// data has no holos.run member, so its members joe-member@aavis.dev and
	// kevin@aavis.dev may claim too.
	broker: {
		endpoints: ["enroll.stage.holos.run", "uplink.stage.holos.run"]
		// The test key of the staging console's emergency updates.
		releaseKey: "MCowBQYDK2VwAyEAmyvD8vSHQ2ii2PX0vQCaoDD3lYUQ8ZROLlDELRk0fHQ="
		claimPolicy: {
			allowedDomains: ["holos.run"]
			allowedEmails: ["joe-member@aavis.dev", "kevin@aavis.dev"]
			maxProjectsPerPerson: 3
			maxProjects:          20
			hold:                 "1h"
		}
		// The Holos API has a public name, which the router lets Claude's
		// cloud reach (publicNames, below).
		connector: cloudReachable: true
	}
	// A project's owners may keep its resources in a repository of holos-run
	// that they connect (docs/project-git.md).
	projectRepositories: ["https://github.com/holos-run/*"]
	// Keycloak's and the Holos API's names in a public zone, so that Cowork's
	// connector can reach them (Static_Sites, docs/public-names.md). Keycloak's
	// one issuer is the public name, and the second Gateway serves a connector
	// its few paths. The garage's router forwards the two to it from
	// Anthropic's connector addresses alone.
	publicNames: {
		domain: "marina.aavis.dev"
		zone:   "aavis.dev"
		issuer: true
		open:   true
		// The router sends the header to the second Gateway.
		proxyProtocol: true
		// The uploads of static sites, from the outbound addresses that
		// Anthropic publishes and no others
		// (https://platform.claude.com/docs/en/api/ip-addresses, read on
		// 2026-12-22). A program on a person's own computer uploads from
		// the private network, where this list does not apply.
		upload: sources: ["160.79.104.0/21", "153.61.208.0/20"]
	}
	// kubernetesVersion in its talosvm.json.
	kubernetesVersion: "1.37.2"
	// It syncs holos-run/distro's main, signed with either key.
	source: upstream
	// Every claim here may publish static sites (docs/static-sites.md).
	providers: holosAPI: capabilities: "static-sites": contact: "the platform team"
	// The example capability (docs/your-own-capability.md), limited to one
	// project of the console and off by default, so an owner of the project
	// enables it there.
	providers: holosAPI: capabilities: "maintenance-windows": _MaintenanceWindows & {
		access: "Limited"
		projects: ["static-site-testing"]
		enabledByDefault: false
		contact:          "the platform team"
	}
	// Postgres by CloudNativePG's own kinds (docs/upstream-kinds.md), limited to
	// the projects that it is tried in until it is open to every one. static-site-testing
	// is a project of the console, whose owner raises its limits there.
	providers: holosAPI: capabilities: postgres: _Postgres & {
		access: "Limited"
		projects: ["capability-lab", "static-site-testing"]
		contact: "the platform team"
	}
	// Every claim here reads its own logs (holos/README.md, Reading a project's
	// telemetry).
	providers: holosAPI: capabilities: telemetry: {
		contact: "the platform team"
	}
	// Kubernetes' own CronJob (README.md, The CronJobs of the projects), for every
	// project: each may write one with no step before it.
	providers: holosAPI: capabilities: "scheduled-jobs": _ScheduledJobs & {
		contact: "the platform team"
	}
	// Istio's AuthorizationPolicy, for the owners of every project
	// (docs/project-access.md, The policies of a project's owners). It costs nothing until
	// one is written, which makes the project's waypoint.
	providers: holosAPI: capabilities: "access-rules": _AccessRules & {
		contact: "the platform team"
	}
	// How a project reads the calls that were refused to it, for every project that
	// reads its logs.
	providers: holosAPI: capabilities: "refused-calls": _RefusedCalls & {
		contact: "the platform team"
	}
	// Agents (docs/project-agents.md), limited to the projects of the console that they
	// are tried in, and off by default, so an owner turns them on. agents-first-try is
	// claimed anew for each try of the instructions, and released after it. capability-lab
	// is the project from Git to try them in. tax-assistant has its agents from Git, and
	// needs the capability to change one.
	providers: holosAPI: capabilities: agents: _Agents & {
		access: "Limited"
		projects: ["agents-first-try", "capability-lab", "static-site-testing", "tax-assistant"]
		enabledByDefault: false
		enabledProjects: ["tax-assistant"]
		contact: "the platform team"
	}
	// Tool servers by ToolHive, limited to the projects that they are tried in, and off
	// by default, so an owner turns them on.
	providers: holosAPI: capabilities: "tool-servers": _ToolServers & {
		access: "Limited"
		projects: ["agents-first-try", "capability-lab", "static-site-testing"]
		enabledByDefault: false
		contact:          "the platform team"
	}
	// The general nodes have no room for more gVisor workers (sizing).
	agents: workers: sandboxClass: "microvm"
	agents: limits: gitSources: ["https://github.com/holos-run/"]
	// The capabilities that a project uses with an object of its own
	// (docs/project-capabilities.md). Each is limited to the project that they
	// are tried in, and to tax-assistant, whose previews of Onyx use them all
	// (Capabilities_And_Controls).
	// Workloads run on Agent Substrate, and so do the store of a project's
	// buckets and each search index. A database or a cache is a server in the
	// project's namespace. A model is used through agentgateway, and claude-haiku-5-5
	// is the least costly one.
	capabilities: {
		offered: {
			for ID in ["workloads", "databases", "caches", "buckets", "search-indexes", "model-access", "pull-request-previews", "temporal"] {
				(ID): {
					access: "Limited"
					// static-site-testing tries agents, which use a model. It is a project
					// of the console, so Temporal is tried there too, and so is Argo CD's
					// sync of a connected repository. It can run no preview
					// (Capabilities.repositories, projects).
					projects: ["capability-lab", if ID == "model-access" {"agents-first-try"}, if list.Contains(["model-access", "pull-request-previews", "temporal"], ID) {"static-site-testing"}, "tax-assistant"]
					contact: "the platform team"
				}
			}
			workloads: provider:               "agent-substrate"
			"pull-request-previews": provider: "temporal"
			databases: provider:               "in-cluster"
			caches: provider:                  "in-cluster"
			buckets: provider:                 "in-cluster"
			"search-indexes": provider:        "in-cluster"
			"model-access": provider:          "agentgateway"
			temporal: provider:                "temporal"
		}
		programPaths: {
			// The jobs of GitHub Actions. A path names the repositories that it takes.
			issuers: ["https://token.actions.githubusercontent.com"]
		}
		models: {
			providers: anthropic: projects: {
				"capability-lab": ["claude-haiku-5-5"]
				// The projects of the staging console that try agents.
				"agents-first-try": ["claude-haiku-5-5"]
				"static-site-testing": ["claude-haiku-5-5"]
				// The previews of Onyx, whose recipe names Haiku. And the Claude agents
				// that work its developers' items (docs/item-agent.md): kagent's Claude
				// harness calls no model but the one that its ModelConfig names.
				"tax-assistant": ["claude-haiku-5-5", "claude-sonnet-5-5"]
			}
			limits: {
				requestsPerMinute: 60
				tokensPerMinute:   200000
			}
			// In dollars for a day, for each project.
			budgets: default: 10
		}
		// The small app that the previews are tried with
		// (the-preview-workflow-for-a-small-app). A pull request to it gets a
		// running copy in capability-lab.
		previews: projects: "capability-lab": {
			test: {
				repository: "https://github.com/holos-run/preview-test"
				baseBranch: "main"
				eligible: label: "preview"
				limits: {
					previews: 5
					// One for the schema of main, and two for pull requests that
					// change it. They go soon, so that a test of that is short.
					sharedSets: 3
					sharedIdle: "10m"
					imagePrefixes: ["ghcr.io/holos-run/"]
				}
			}
		}
		// Onyx, the product of the AI-native lifecycle demo
		// (onyx-previews-move-to-the-workflow). Its recipe is .holos/preview.yaml in
		// the fork. The people of tax-assistant open the previews.
		previews: projects: "tax-assistant": {
			onyx: {
				repository: "https://github.com/holos-run/onyx-foss"
				baseBranch: "holos"
				eligible: {
					// The bot of the Claude agent that works on the developers' items
					// (docs/item-agent.md).
					authors: ["holos-lifecycle-demo[bot]"]
					label: "preview"
				}
				limits: {
					previews: 3
					// One for the schema of holos, one for a pull request with a
					// migration, and one spare. New data takes about 20 minutes, so a
					// set stays for a day after its last preview.
					sharedSets: 3
					sharedIdle: "24h"
					imagePrefixes: ["ghcr.io/holos-run/"]
					// The docs that the shared data indexes.
					hosts: ["holos.run"]
				}
			}
		}
		// An owner of a project connects the repositories of holos-run in the
		// console (connect-a-repository-from-the-console).
		previews: connect: {
			clientID: "Iv23liWrge3TokG7H5ao"
			owners: "holos-run": imagePrefixes: ["ghcr.io/holos-run/"]
		}
		// Room for Onyx, the largest app that they are written for: five
		// containers, 2 CPUs and 8 GiB in one workload.
		limits: {
			workload: {
				containers: 8
				cpu:        "4"
				memory:     "10Gi"
				imagePrefixes: ["ghcr.io/holos-run/", "docker.io/onyxdotapp/"]
			}
			database: size:    "20Gi"
			cache: memory:     "1Gi"
			bucketStore: size: "1Gi"
			searchIndex: size: "10Gi"
		}
	}
	// What a pull request to a production project must pass
	// (docs/production-images.md). The App is the one that connects the repositories.
	imageCheck: app: 6363061
	// The agents and workspaces of tax-assistant work on GitHub.
	outsideHosts: {
		allow: ["holos.run"]
		projects: {
			"tax-assistant": allow: ["github.com", "api.github.com"]
		}
		// The projects from before the cluster held the pods too. Each stays here
		// until its people know what the hold closes for it, which the ConfigMap
		// outside-hosts of its namespace says.
		watched: ["capability-lab", "choria", "hello-two", "m10-seed", "practice-manager", "tax-assistant"]
		watchedGateway: true
	}
	// The console project the page data is tried in (Static_Sites,
	// relax-page-isolation-by-policy).
	providers: holosAPI: sitePageData: ["m10-seed"]
	// Its images are in its own Quay, and its ingress Gateway is at its
	// block's first address. Its addresses here are RFC 5737 example
	// defaults: the garage's site directory sets the real ones
	// (cmd/render --site-dir, docs/sites.md).
	registry: quay: {}
	ingress: loadBalancer: {
		start:              *"192.0.2.10" | string // example; the garage sets it in holos-run/garage-site
		stop:               *"192.0.2.13" | string // example; the garage sets it in holos-run/garage-site
		keepsClientAddress: true
	}
	// The control plane endpoint, endpoint in its talosvm.json: a name, which the
	// router answers with marina-cp-1's address. apiServer.address stays the
	// address, since ToolHive's NetworkPolicy takes an ipBlock.
	serviceAccountIssuer: "https://api.marina.bank.internal:6443"
	apiServer: address: *"192.0.2.20" | string // example; the garage sets it in holos-run/garage-site
	// Volumes are images in marina-rbd, as client.marina.
	storage: ceph: {
		pool: "marina-rbd"
		user: "marina"
	}
	// Each gVisor worker books its general node's 4 CPUs, not the 3950m
	// allocatable, so a worker holds two 2-CPU actors.
	sizing: gvisorWorkerCPU: "4"
	// ORDER: resize marina's general nodes to 32 GiB (talosvm.json, then
	// talosvm resize and a power-cycle of each, providers/talos/README.md,
	// Resizing a pool) before this reaches main. On 16 GiB nodes no worker
	// fits, and the roll leaves one Pending.
	//
	// Each gVisor worker requests and is limited to 16448Mi of its general
	// node's 32 GiB, about 31 GiB allocatable, so it books only memory the
	// node has set aside for it, and no node takes two. It reports the
	// limit less the 64 MiB it keeps, 16384 MiB (Preview_Environments,
	// gvisor-workers-book-memory-their-node-does-not-have).
	sizing: gvisorWorkerMemory: "16448Mi"
	// Its Quay serves the promotions, the copies and Clair at once. With two
	// registry workers it failed its health check and restarted.
	sizing: quay: {
		registryWorkers: 4
		cpu:             "1"
		memory: {request: "5Gi", limit: "8Gi"}
	}
	// holos-api's actors, the static sites, and the workloads of the projects run on a
	// gVisor pool of their own, so neither they nor the actors on the
	// platform's pool take the other's room. Two workers on the holos-api
	// pool's two nodes, of 8 CPUs and 32 GiB, about 30.8 GiB allocatable:
	// each books its node's 8 CPUs and 24Gi, which leaves the node agents
	// their room, and no node takes two.
	sizing: holosAPIWorkers: {
		replicas: 2
		cpu:      "8"
		memory:   "24Gi"
	}
	// A claim may ask for more memory here than the garage's cap: one Coder
	// workspace, which runs in its claim's namespace on the workspace pool's
	// 32 GiB node, requests about 13.25 GiB and limits about 18.5 GiB
	// (components/coder, the AI_Native_Lifecycle_With_Coder planning
	// project). The CPU and pod caps stay the garage's, stated so the
	// figures keep their order in the quota's annotation.
	claimQuota: max: {
		"requests.cpu":    "4"
		"requests.memory": "16Gi"
		"limits.memory":   "24Gi"
		pods:              50
	}
}

// shipyard is the fourth garage cluster, in slot 4, its nodes on the k8s vnet
// from its apiServer address, the slot's first: shipyard-cp-1 there,
// shipyard-general-1 to -3 on the next three, one worker on each R620, and
// the microvm pool's shipyard-microvm-1 and -2 on the two after those, on
// <proxmox host b> and <proxmox host c>, where builds run in microVMs. It
// takes the fourth block of the ingress range. It is where the Holos software
// is built and deployed, apart from the KRO work on marina (the Build_Cluster
// planning project), so its pins follow marina's only after marina has run
// them (pins/shipyard.cue). It takes Substrate, KRO, Temporal and Temporal's
// worker controller, and the render worker, which renders and promotes
// marina's artifacts and its own (the Attested_Promotion planning project),
// with Kyverno and Kargo, through which it promotes its own, and no kagent
// and no ToolHive.
clusters: shipyard: {
	site: sites.garage
	components: [
		"provides-labels",
		"outside-hosts",
		"restore-room",
		"substrate",
		"substrate-shim",
		"kro",
		// The HolosAgent kind's definition, wherever KRO runs
		// (components/holos-agent.cue).
		"holos-agent",
		// The ProjectRoot kind of console projects, which the platform
		// broker makes (components/console-project-root.cue).
		"console-project-root",
		"temporal",
		"temporal-worker-controller-crds",
		"temporal-worker-controller",
		"render-worker",
		"kyverno",
		"kargo",
	]
	// It promotes from its own trusted organization, the way marina does
	// (Attested_Promotion, move-shipyard-the-way-marina-moved). The check
	// before the sync warned only until its cutover on 2026-12-09 and a
	// promotion had passed it (distro #373), and refuses since, as
	// promotion.enforce does unless a cluster says otherwise: from
	// 00000897, the merge of #376, its floor.
	promotion: floor: "00000897"
	// The microvm pool's nodes run the microVM class beside gVisor. A claim
	// that builds there names sandboxClass: microvm itself: the class is not
	// a cluster default.
	sandboxClasses: ["gvisor", "microvm"]
	// The delegated writes' Backends and the platform broker: shipyard is
	// the cluster shipyard of the test-data organization acme on the staging
	// console, as marina is its cluster marina (Console_Staging, marina and
	// shipyard enroll in staging).
	delegatedWrites: {
		enabled:  true
		issuer:   "https://console.stage.holos.run"
		audience: "organizations/acme/clusters/shipyard"
	}
	// Two members of the staging console's test data may claim. A released
	// project is kept one hour, the least hold.
	broker: {
		endpoints: ["enroll.stage.holos.run", "uplink.stage.holos.run"]
		// Opted out of the emergency update: git alone sets the broker's
		// image, and the broker declines each update.
		emergencyUpdate: false
		// The test key of the staging console's emergency updates.
		releaseKey: "MCowBQYDK2VwAyEAmyvD8vSHQ2ii2PX0vQCaoDD3lYUQ8ZROLlDELRk0fHQ="
		claimPolicy: {
			allowedEmails: ["joe-member@aavis.dev", "kevin@aavis.dev"]
			maxProjectsPerPerson: 3
			maxProjects:          10
			hold:                 "1h"
		}
	}
	// kubernetesVersion in its talosvm.json.
	kubernetesVersion: "1.37.3"
	// It syncs holos-run/distro's main, signed with either key.
	source: upstream
	// Its images are in its own Quay, and its ingress Gateway is at its
	// block's first address. Its addresses here are RFC 5737 example
	// defaults, apart from marina's: the garage's site directory sets the
	// real ones (cmd/render --site-dir, docs/sites.md).
	registry: quay: {}
	ingress: loadBalancer: {
		start:              *"198.51.100.30" | string // example; the garage sets it in holos-run/garage-site
		stop:               *"198.51.100.33" | string // example; the garage sets it in holos-run/garage-site
		keepsClientAddress: true
	}
	// The control plane endpoint, endpoint in its talosvm.json: a name, which the
	// router answers with shipyard-cp-1's address. apiServer.address stays the
	// address, for the NetworkPolicies that take an ipBlock.
	serviceAccountIssuer: "https://api.shipyard.bank.internal:6443"
	apiServer: address: *"198.51.100.36" | string // example; the garage sets it in holos-run/garage-site
	// Volumes are images in shipyard-rbd, as client.shipyard.
	storage: ceph: {
		pool: "shipyard-rbd"
		user: "shipyard"
	}
}

// ate1 is the fifth garage cluster, in slot 5, its nodes on the k8s vnet from
// its apiServer address, the slot's first: ate1-cp-1 there, on one of the
// R620s, and ate1-general-1 to -3 on the next three, one worker on each R620,
// each 32 GiB. It takes the fifth and last block of the ingress range. It is
// Evan's cluster for work on Substrate, so it takes Substrate and its shim and
// runs the gVisor class alone. It takes Kyverno and Kargo too, through which
// it starts to promote from its own trusted organization, as marina, shipyard
// and treasury do (the Private_Site_Overlay planning project,
// cut-ate1-over-to-its-trusted-artifact), but only by hand.
clusters: ate1: {
	site: sites.garage
	components: [
		"provides-labels",
		"outside-hosts",
		"restore-room",
		"substrate",
		"substrate-shim",
		"kyverno",
		"kargo",
	]
	// It promotes from its own trusted organization. The check before the
	// sync only warns, for good, so its owner can still point an Application
	// at a branch or a chart and change sync settings in Argo CD's UI (Jeff,
	// 2026-12-18; the Private_Site_Overlay planning project,
	// cut-ate1-over-to-its-trusted-artifact). Its Stage never promotes on its
	// own: each Promotion is a request made by hand, as each sync is
	// (autoSync, below).
	promotion: {
		enforce:     false
		autoPromote: false
	}
	// kubernetesVersion in its talosvm.json.
	kubernetesVersion: "1.37.3"
	// It syncs holos-run/distro's main, signed with either key.
	source: upstream
	// Evan works on it live, so no Application syncs on its own: a sync is a
	// request, of its trusted artifacts, rendered with the site directory.
	// The root stays so: Kargo's Promotion syncs it once, and each child
	// still syncs only when asked.
	autoSync: false
	// Its images are in its own Quay, and its ingress Gateway is at its
	// block's first address. Its addresses here are RFC 5737 example
	// defaults, apart from marina's, shipyard's and treasury's: the garage's
	// site directory sets the real ones (cmd/render --site-dir,
	// docs/sites.md).
	registry: quay: {}
	ingress: loadBalancer: {
		start:              *"203.0.113.80" | string // example; the garage sets it in holos-run/garage-site
		stop:               *"203.0.113.83" | string // example; the garage sets it in holos-run/garage-site
		keepsClientAddress: true
	}
	// The control plane endpoint, endpoint in its talosvm.json: a name, which the
	// router answers with ate1-cp-1's address. apiServer.address stays the
	// address, for the NetworkPolicies that take an ipBlock.
	serviceAccountIssuer: "https://api.ate1.bank.internal:6443"
	apiServer: address: *"203.0.113.86" | string // example; the garage sets it in holos-run/garage-site
	// Volumes are images in ate1-rbd, as client.ate1.
	storage: ceph: {
		pool: "ate1-rbd"
		user: "ate1"
	}
}

// laptop is the site of a newcomer's laptop cluster, tidepool: Talos in Docker
// on one machine, with no resolver, no Ceph and no mail. Its zone is
// localhost, which browsers and curl resolve to loopback themselves, and its
// email domain example.com, both reserved by RFC 2606, so the committed render
// serves every newcomer unchanged. Its one owner is a sample admin, whose
// password keycloak-realm generates in the cluster; a newcomer adds
// themselves as a person with their claim. admin is no name Keycloak reserves
// in a realm other than master, and Quay, which reserves names of its own, is
// not on tidepool.
sites: laptop: {
	privateDomain: "localhost"
	emailDomain:   "example.com"
	owners: "admin@example.com": {
		firstName: "Sample"
		lastName:  "Admin"
	}
	// No resolver serves localhost: CoreDNS answers every name under a
	// cluster's ingressDomain itself.
	dns: rewrite: {}
}

// tidepool is the laptop cluster: tidepool-cp-1 at 10.213.17.10 and
// tidepool-general-1 at .11, Talos containers on the Docker network
// 10.213.17.0/24, whose gateway is .1 (providers/talos/clusters/tidepool). The
// subnet is fixed, since the API server's address and the issuer are recorded
// here and baked into the render, and is in the middle of 10.0.0.0/8, clear of
// the 192.168.0.0/16 and 10.0.0.0/24 home networks use, of Docker's own
// default pools in 172.17.0.0/12 and 192.168.0.0/16, of Tailscale's
// 100.64.0.0/10, of talosctl cluster create's 10.5.0.0/24, and of the pod and
// Service networks, 10.244.0.0/16 and 10.96.0.0/12. It is subnet in tidepool's
// talosvm.json, and the Docker provider checks it against the host's routes and
// Docker's networks before it makes the network.
//
// It takes Substrate and its shim, which a claim's atespace needs, and no
// other optional component: kagent and ToolHive stay off a 16 GB machine.
// It runs the gVisor class alone. Its sizes, a 3.5 GiB control plane and a
// 7 GiB worker, are its talosvm.json's; its kubelet reservations are the
// patches beside it, and the eviction threshold that goes with them talosvm
// gen works out from the host and its talosvm.json's evictionMarginMiB. Its
// control plane keeps its NoSchedule taint, so every pod but a DaemonSet's is
// on the one worker, and sizing, below, makes their memory requests fit the
// worker's allocatable, which holos/rendertest's
// TestTidepoolWorkerMemoryRequests holds it to.
clusters: tidepool: {
	site: sites.laptop
	// A claim selects it by holos.run/cluster-name: tidepool, as every
	// sample does, or any laptop cluster by its tier.
	metadata: labels: "holos.run/tier": "laptop"
	components: [
		"provides-labels",
		"outside-hosts",
		"restore-room",
		"substrate",
		"substrate-shim",
	]
	// kubernetesVersion in its talosvm.json.
	kubernetesVersion: "1.37.2"
	// It syncs upstream, holos-run/distro's main signed with either key,
	// when there is no holos/fork.cue, and the newcomer's fork with no
	// signing keys when fork.cue names one, at fork.targetRevision, or main
	// when that is left out (README.md, Signed commits).
	// So the committed render, made upstream with no fork.cue, syncs
	// holos-run/distro under the garage's signature policy, which a newcomer
	// can boot but not push to, and a fork's render, once fork.cue is
	// written, follows the fork with no key to set up. fork is an optional
	// field (argocd.cue), so the reference is guarded: naming fork.repoURL
	// bare fails cue vet in a clone without the file.
	if fork.repoURL == _|_ {
		source: upstream
	}
	if fork.repoURL != _|_ {
		source: {
			repoURL:        fork.repoURL
			targetRevision: *fork.targetRevision | "main"
			signingKeys: {}
		}
	}

	// local-path is its default class, and its gateway is a NodePort the
	// Docker provider publishes on the host's loopback, 443 and 80.
	//
	// Its images are in the plain registry providers/plainregistry runs
	// beside it, a registry:2 container on the Docker network at
	// 10.213.17.5, clear of the gateway at .1 and the machines from .10,
	// listening on 5001 and published on the host's 127.0.0.1:5001. Docker
	// hands a container attached to the network without an address the next
	// free one from .2 up, so one attached by hand can take .5 while the
	// registry is not on the network, and plain-registry up then refuses,
	// naming it. It sets no restart policy, so after the host reboots
	// plain-registry up starts it again. 5001 and not
	// registry:2's 5000, which macOS's AirPlay receiver holds. The name is
	// localhost:5001, which the host's Docker pushes to over plain HTTP with
	// no configuration; the nodes' registry mirror,
	// providers/talos/clusters/tidepool/all.yaml, sends containerd to
	// http://10.213.17.5:5001 for it; and atelet rewrites it to that address
	// (README.md, "The plain registry").
	storage: localPath: {}
	registry: plain: {
		host:    "localhost:5001"
		address: "10.213.17.5"
	}
	ingress: hostPort: {}
	// The control plane endpoint, tidepool-cp-1, by address: Substrate
	// discovers the issuer from a pod, and on this site a name under
	// tidepool.localhost resolves to the gateway (issuerOutsideIngressDomain,
	// above).
	serviceAccountIssuer: "https://10.213.17.10:6443"
	apiServer: address: "10.213.17.10"
	// One worker, so one of each replicated pod and one gVisor worker, the
	// trims the gVisor spike measured (the Newcomer_Onboarding planning
	// project). The memory requests are the working sets the spike read on
	// marina, a mostly idle cluster of six nodes, with headroom: istiod,
	// Istio CNI and ztunnel came to 161 MiB together on a worker, the Keycloak
	// operator to 279 MiB, Keycloak's database to 121 MiB, and the whole of
	// ate-system, sdsmint among ten containers and its database, to 445 MiB.
	// Keycloak keeps its 1Gi, which its 752 MiB fills three quarters of.
	sizing: {
		replicas: {
			ingressGateway:           1
			authenticator:            1
			authenticatorGateway:     1
			secretsManagerController: 1
			coredns:                  1
			ciliumOperator:           1
			ateAPIServer:             1
			ateIDPServer:             1
			shimGateway:              1
			gvisorWorkers:            1
		}
		waypoint: {
			replicas:    1
			memoryLimit: "256Mi"
		}
		memoryRequests: {
			istiod:            "256Mi"
			ztunnel:           "128Mi"
			keycloakOperator:  "320Mi"
			keycloakDatabase:  "192Mi"
			substrateDatabase: "192Mi"
			ateEgressSDSMint:  "128Mi"
		}
	}
	// A claim's namespace may request the memory the gVisor spike set aside
	// for a newcomer's first claim beside the platform, 256 MiB: 128 MiB for
	// a waypoint's request and 128 MiB for its other pods, which
	// TestTidepoolWorkerMemoryRequests allows for (holos/rendertest,
	// claimPodsMiB). Its limit, 1 GiB, lets those pods use four times that,
	// and the cap, 1536 MiB, is about what the worker has left of its 7 GiB
	// once the platform runs (5.5 GiB used, README.md, One command), so a
	// claim cannot take the platform's memory. The sample claim requests
	// 64 MiB with limits of 384 MiB, and 640 MiB while its workload rolls. A
	// pod that states no requests gets 10m and 32 MiB, and is stopped at
	// 256 MiB.
	//
	// Where the cluster gives the projects waypoints, what one asks for is on top
	// of these figures (Capabilities.access.waypoint.room), and not a part of them.
	claimQuota: {
		default: {
			"requests.cpu":                                "1"
			"requests.memory":                             "256Mi"
			"limits.memory":                               "1Gi"
			pods:                                          10
			"requests.storage":                            "10Gi"
			"count/clusters.postgresql.cnpg.io":           1
			"count/bucketclaims.objectstorage.k8s.io":     2
			"count/workloads.capabilities.holos.run":      2
			"count/agents.api.kagent.dev":                 2
			"count/servicemonitors.monitoring.coreos.com": 2
			"count/podmonitors.monitoring.coreos.com":     2
			"count/prometheusrules.monitoring.coreos.com": 2
		}
		max: {
			"requests.cpu":                                "2"
			"requests.memory":                             "512Mi"
			"limits.memory":                               "1536Mi"
			pods:                                          20
			"requests.storage":                            "20Gi"
			"count/clusters.postgresql.cnpg.io":           2
			"count/bucketclaims.objectstorage.k8s.io":     5
			"count/workloads.capabilities.holos.run":      4
			"count/agents.api.kagent.dev":                 4
			"count/servicemonitors.monitoring.coreos.com": 5
			"count/podmonitors.monitoring.coreos.com":     5
			"count/prometheusrules.monitoring.coreos.com": 5
		}
		// A small database, since the worker has no room for more.
		restore: {
			"requests.cpu":     "100m"
			"requests.memory":  "128Mi"
			"limits.memory":    "512Mi"
			"requests.storage": "5Gi"
		}
		containerDefaults: {
			request: {cpu: "10m", memory: "32Mi"}
			limit: memory: "256Mi"
		}
	}
}

// coast is the site of estuary, the example cluster. Nobody runs it: its zone is
// a name that no resolver serves, its addresses are RFC 5737's documentation
// addresses, and its owner is a person who does not exist. It has what a site of
// the garage's kind has, a resolver and Ceph, so that estuary renders what they
// change. A site directory sets the values that are marked as examples
// (examples/site, docs/sites.md).
sites: coast: {
	privateDomain: "example.internal"
	emailDomain:   "example.internal"
	owners: "pat@example.internal": {
		firstName: "Pat"
		lastName:  "Rivers"
	}
	dns: forward: resolvers: *["203.0.113.53"] | [...string] // example; a site directory sets it
	ceph: {
		fsid:                                                                                    *"00000000-0000-4000-8000-000000000001" | string // example; a site directory sets it
		monitors: *["203.0.113.61:6789", "203.0.113.62:6789", "203.0.113.63:6789"] | [...string] // example; a site directory sets it
	}
}

// estuary is the example cluster: the foundation (foundation/foundation.cue), but
// for the components that serve the projects of the console, on a cluster that
// nobody runs. The tests of the foundation read its render (rendertest), so a
// change that breaks the foundation fails there, and not first on a cluster that
// people use. tidepool stays the cluster to run on one machine, with the few
// components that fit there.
//
// A new component of the foundation is named here in the change that adds it.
clusters: estuary: {
	site: sites.coast
	components: [
		"substrate",
		"substrate-shim",
		"kagent-crds",
		"kagent",
		"toolhive-crds",
		"toolhive-operator",
		"toolhive",
		"kro",
		"temporal",
		"temporal-worker-controller-crds",
		"temporal-worker-controller",
		"render-worker",
		"barman-cloud",
		"data-store",
		"kyverno",
		"kargo",
		"clair",
		"prometheus-operator-crds",
		"kube-prometheus-stack",
		"victoria-logs",
		"opentelemetry-collector",
		"perses-operator",
	]
	// It would refuse from the first artifact that it renders.
	promotion: floor: "00000001"
	// Both classes, so that the render has the workers of each.
	sandboxClasses: ["gvisor", "microvm"]
	kubernetesVersion: "1.37.3"
	source:            upstream
	registry: quay: {}
	ingress: loadBalancer: {
		start:              *"203.0.113.10" | string // example; a site directory sets it
		stop:               *"203.0.113.13" | string // example; a site directory sets it
		keepsClientAddress: true
	}
	serviceAccountIssuer: "https://api.estuary.example.internal:6443"
	apiServer: address: *"203.0.113.16" | string // example; a site directory sets it
	storage: ceph: {
		pool: "estuary-rbd"
		user: "estuary"
	}
}

// _UTC is a time that exists, in UTC and to the second. A reader refuses a whole
// list with a date such as 2026-02-30.
_UTC: time.Time & =~"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$"
