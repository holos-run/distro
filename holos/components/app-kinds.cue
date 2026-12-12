package holos

import (
	"list"
	"strings"

	"go.holos.run/distro/holos/providers/apps"
)

// AppKinds are the kinds of app the platform registers (the
// Preview_Environments planning project, interview Q11 and Q15, the item
// appkind-records-register-kinds), by name, each in the split form of the
// provider interface (providers/apps, the Deployment_Provider_Interface
// planning project, interview Q7): a neutral apps.#AppKind that names its
// provider, its description, the KRO ResourceGraphDefinition that makes its
// records and the record kind, the parameters a request may set, its
// creators and its labels, with the provider's own part under
// providers.<provider>, which the provider's #Kind closes. Every kind is
// machines-api's today, provider machinesAPI, and its part,
// providers.machinesAPI, is #MachinesAPI.#Kind, below.
//
// The machines-api component renders each of machines-api's kinds as an
// AppKind record of machines.holos.run, in machines-api's own namespace from
// 0.44.0 and cluster-scoped before it (MachinesAPI.appKinds.namespaced), whose
// kind and CRD are holos-run/machines-api's (api/v1alpha1, vendored with the
// release's CRDs in components/machines-api/vendor), from the release that
// reads them (MachinesAPI.appKinds), beside its CRD: the core and the part
// together, in
// the AppKind's spec as before the split (MachinesAPIKinds, below), and the
// kind's labels on its metadata. Only Argo CD writes one (app-kind-writers,
// components/project/app_admission.cue), and the server writes its status
// alone, the Ready condition, true once the definition the kind names exists
// and KRO reports it Active.
//
// A kind's labels are its capability labels, each a key with the domain
// prefix capability.holos.run/ whose value is "true" (interview Q10, Q10a),
// and its provider label, provider.holos.run/name (apps.#ProviderLabel,
// interview Q10c), which apps.#AppKind sets from its provider. A consumer
// selects kinds on a key existing (apps.#Select). machines-api's kinds carry,
// each only where the kind supports it:
//
//   - sets: the kind can be a set's root, or joins one (sets);
//   - sleep-wake: its Machines are suspended when idle and woken by a
//     request, where machines-api is on the apps' request path
//     (MachinesAPI.requestPath);
//   - creator-clients: a named platform client creates its records
//     (creators);
//   - compose-containers: its Machine runs a compose file's containers, whose
//     images are copied from its registries (registries);
//   - egress-credentials: the egress gateway puts a credential into its
//     Machines' requests (credentials).
//
// The machines-api part of a kind names its Machine caps and the rest, and
// caps the kind's records:
//
//   - machines: one Machine's CPUs and memory, and an app's Machine count.
//     machines-api holds an app made from the kind to these in place of the
//     cluster's maxCPUs, maxMemoryMB and maxMachines (MachinesAPI.rules),
//     which are the default kind's, for a CUE claim's app and for a release
//     that reads no kinds.
//   - records: the records of the kind on the cluster, and whether one
//     counts toward its creator's maxAppsPerMember. Every record of every
//     kind counts toward the organization's maxApps.
//   - quota: the ResourceQuota of a record's namespace, which the Claim
//     composition the kind nests renders from its spec (components/project/
//     app.cue, the Claim's spec.quota). A Machine runs in a worker pool's
//     namespace, not the record's, so the quota bounds the kind's own pods
//     there, such as a database's; it must admit one Machine of the kind's
//     size, so the two caps never disagree (checks, below), and stays under
//     the cluster's claimQuota.max, as a claim's does.
//
// It also maps each parameter of the core to a field of the record's spec
// (fields), never its root, namespace, creator, organization or an image
// (the CRD's rules); says whether a record can be a set's root and which
// roots it may join (sets); and names the registries its images may be copied
// from. fly's --kind (fly-chooses-a-kind) and sets (sets-of-related-claims)
// read these.
//
// app is machines-api's default kind: the App definition (KRO.app), with the
// caps every app had before kinds. onyx-standalone, where a cluster can run
// it, is the first kind of a definition of its own (OnyxStandalone,
// components/onyx-standalone.cue), and the first that lists a credential;
// onyx-standalone-v2 is its second version, on a Managed Postgres.
AppKinds: [NAME=string]: apps.#AppKind & {
	name: NAME
	// A kind's provider is one the distro defines, enabled here or not, so
	// a misspelled provider fails cue vet on every cluster, and its part is
	// that provider's #Kind; apps.#Check holds the kinds of the cluster's
	// enabled providers to the same (Providers, components/providers.cue).
	provider: or([for N, _ in AllProviders {N}])
	providers: (provider): AllProviders[provider].#Kind
}

AppKinds: app: {
	provider:    "machinesAPI"
	default:     true
	description: "An app of one image from its own repository in the cluster's registry, deployed with fly deploy."
	definition:  KRO.app.definition
	record: {
		apiVersion: "\(KRO.app.group)/\(KRO.app.version)"
		kind:       KRO.app.kind
		plural:     KRO.app.plural
	}
	if MachinesAPI.requestPath {
		labels: "capability.holos.run/sleep-wake": "true"
	}
	providers: machinesAPI: {
		// The caps of every app before kinds (Machines_Service_On_Marina,
		// interview Q13): 2 CPUs and 2048 MB a Machine, 4 Machines an app,
		// where the cluster states none smaller (providers.machinesAPI.apps.machines,
		// clusters.cue), as tidepool does, whose claims are too small for
		// one.
		machines: Cluster.providers.machinesAPI.apps.machines
		records: countsTowardMember: true
		// A claim's default, as an App's Claim had before kinds.
		quota: {
			requestsCPU:    Cluster.claimQuota.default["requests.cpu"]
			requestsMemory: Cluster.claimQuota.default["requests.memory"]
			limitsMemory:   Cluster.claimQuota.default["limits.memory"]
		}
	}
}

// onyx-standalone is an Onyx preview that holds its own data (OnyxStandalone,
// components/onyx-standalone.cue), where a cluster can run it: the
// OnyxStandalone definition, which nests the Claim and the MachinesAPI and
// adds the database and the fly secrets.
if OnyxStandalone.enabled {
	AppKinds: "onyx-standalone": {
		provider:    "machinesAPI"
		description: "An Onyx preview on its own PostgreSQL, from the holos-run/onyx-foss fork's fly.standalone.toml. It runs one Machine: deploy with --ha=false, since two would race alembic on the one database."
		definition:  OnyxStandalone.definition
		record: {
			apiVersion: "\(KRO.app.group)/\(KRO.app.version)"
			kind:       OnyxStandalone.kind
			plural:     OnyxStandalone.plural
		}
		labels: {
			if MachinesAPI.requestPath {"capability.holos.run/sleep-wake": "true"}
			"capability.holos.run/compose-containers": "true"
			"capability.holos.run/egress-credentials": "true"
		}
		providers: machinesAPI: {
			// One Machine runs Onyx's containers, app (nginx), api, mcp and
			// web, which share its size (machines-api-runs-compose-containers).
			// 3 CPUs, not the plan's 4: a Machine runs on the platform's
			// gVisor pool, whose workers are the general nodes, each with
			// 3950m allocatable on marina, and Substrate refuses an actor
			// larger than every eligible worker ("the actor is larger than
			// every eligible worker", a 4-CPU Machine on marina,
			// appkind-records-register-kinds). 6144 MB, as the fork's
			// fly.standalone.toml asks. The count cap is two, the least a
			// kind may have, but a standalone preview runs one Machine,
			// deployed with --ha=false: two would both run alembic upgrade
			// head on the app's one database. The description says so.
			machines: {
				cpus:     3
				memoryMB: 6144
				count:    2
			}
			// One on the cluster at once: a Machine of three CPUs fits on
			// one of marina's general workers alone, and two of the three
			// are already heavily requested. It counts toward its creator's
			// cap.
			records: {
				max:                1
				countsTowardMember: true
			}
			// The namespace runs the database, not the Machine, which runs
			// in a worker pool's namespace, nor the sign-in proxy, which runs
			// in machines-api's; the quota still admits one Machine of the
			// kind's size, as every kind's does (checks). requests.cpu is the
			// Machine's 3 CPUs, which holds the database's 250m with room,
			// and leaves the owner, admin of the namespace, about 2.75 CPUs
			// of their own pods; the memory figures are the claim's default,
			// whose limits.memory, 8Gi, holds the Machine's 6144 MB.
			quota: {
				requestsCPU:    "3"
				requestsMemory: Cluster.claimQuota.default["requests.memory"]
				limitsMemory:   Cluster.claimQuota.default["limits.memory"]
			}
			// The fork's compose copies its images from these (holos-run's
			// nginx and model server, DanswerAI's web image), which the
			// cluster's imageCopy.from may also list.
			registries: ["ghcr.io/holos-run", "docker.io/onyxdotapp"]
			credentials: [{
				OnyxStandalone.credential
				key: MachinesAPI.credentials.platformSecrets[OnyxStandalone.credential.secret].key
			}]
		}
	}
}

// onyx-standalone-v2 is the kind's second version (OnyxStandalone.managed,
// components/onyx-standalone.cue): an Onyx preview on a Managed Postgres
// that fly launch --db=mpg makes, as on Fly.io. It is onyx-standalone's but
// for the definition, the record and the description, which tells a person
// how to launch it: its Machine, quota, registries and credential are the
// same. Its namespace runs no pod, and the quota still admits one of its
// Machines, as every kind's must.
if OnyxStandalone.managed.enabled {
	let M = OnyxStandalone.managed
	AppKinds: (M.name): {
		let Old = AppKinds["onyx-standalone"]
		provider:    "machinesAPI"
		description: "An Onyx preview on a Managed Postgres, from the holos-run/onyx-foss fork's fly.standalone.toml. Launch it with fly launch --kind \(M.name) --db=mpg --ha=false: it runs one Machine, since two would race alembic on the one database."
		definition:  M.definition
		record: {
			apiVersion: "\(KRO.app.group)/\(KRO.app.version)"
			kind:       M.kind
			plural:     M.plural
		}
		labels: Old.labels
		providers: machinesAPI: Old.providers.machinesAPI
	}
}

// MachinesAPIKinds are machines-api's kinds as its AppKind writes them: each
// kind of AppKinds whose provider is machinesAPI, its core and its part in
// one struct, #MachinesAPIKind, with each parameter's field from the part's
// fields. The machines-api component renders each one's object, and the
// app-definition component reads a root kind's quota, sets and parameters.
MachinesAPIKinds: {
	for N, K in AppKinds if K.provider == "machinesAPI" {
		let P = K.providers.machinesAPI
		(N): #MachinesAPIKind & {
			P
			name:        K.name
			description: K.description
			default:     K.default
			definition:  K.definition
			record:      K.record
			creators:    K.creators
			labels:      K.labels
			parameters: [for PA in K.parameters {
				name:        PA.name
				type:        PA.type
				description: PA.description
				if PA.default != _|_ {default: PA.default}
				required: PA.required
				if PA.enum != _|_ {enum: PA.enum}
				field: P.fields[PA.name]
			}]
			// Every pattern is a string parameter's.
			checks: patterns: [
				for F, _ in P.patterns if len([for PA in K.parameters if PA.name == F && PA.type == "string" {F}]) == 0 {
					"kind \(N) has a pattern for \(F), which is none of its string parameters (AppKinds, components/app-kinds.cue)"
				},
				true,
			][0]
			// Every field the part maps is a parameter's.
			checks: fields: [
				for F, _ in P.fields if len([for PA in K.parameters if PA.name == F {F}]) == 0 {
					"kind \(N) maps a field for \(F), which is none of its parameters (AppKinds, components/app-kinds.cue)"
				},
				true,
			][0]
		}
	}
}

// AppKindDefault is the name of machines-api's default kind, the one fly
// makes when it names none. Exactly one of its kinds is; apps.#Check holds
// every provider to at most one (interview Q16).
AppKindDefault: [for N, K in MachinesAPIKinds if K.default {N}][0] & string
_appKindOneDefault: len([for _, K in MachinesAPIKinds if K.default {K}]) & 1

// AppKindsChecked are the checks of every machines-api kind, and that no two
// kinds name one record kind, each true, or else a sentence that conflicts
// with true. AppKindsOK reads every one of them, so a failed check fails it.
// The machines-api component and the app-definition component fold
// AppKindsOK into what they render (MachinesAPI.rulesConfigMap, and the App's
// definition's labels), as a claim's checks fold into its name, and
// TestAppKindsChecked (holos/rendertest) evaluates it for every cluster.
AppKindsChecked: {
	for N, K in MachinesAPIKinds for C, V in K.checks {"\(N).\(C)": V}
	for N, K in AppKinds if K.record != _|_ for M, O in AppKinds if O.record != _|_ if N < M && O.record.apiVersion == K.record.apiVersion && O.record.kind == K.record.kind {
		"\(N)+\(M)": "kinds \(N) and \(M) both name the record kind \(K.record.kind): each kind's records are a kind of their own, which machines-api tells the kind of an app by (AppKinds, components/app-kinds.cue)"
	}
	[string]: true
}
// AppKindsOK is true once every check of AppKindsChecked is.
AppKindsOK: len([for _, V in AppKindsChecked if V {V}]) == len(AppKindsChecked)

// AppKindOf is the kind each definition makes, by the definition's name:
// one kind a definition.
AppKindOf: {for N, K in AppKinds if K.definition != _|_ {(K.definition): N}}
_appKindOneDefinition: len(AppKindOf) & len([for _, K in AppKinds if K.definition != _|_ {K}])

// #MachinesAPI.#Kind is machines-api's part of each of its app kinds
// (providers.machinesAPI, apps.#Provider): what its AppKind's spec carries
// beside the neutral core, in the CUE form of the AppKind's spec
// (holos-run/machines-api, api/v1alpha1/appkind_types.go). fields maps each
// of the core's parameters, by name, to the field of the record's spec it
// sets.
#MachinesAPI: #Kind: {
	machines: {
		cpus:     int & >=1 & <=64
		memoryMB: int & >=256 & <=262144
		count:    int & >=2 & <=100
	}
	records: {
		max?:               int & >=0
		countsTowardMember: bool | *true
	}
	quota: {
		requestsCPU:    =~"^[1-9][0-9]*m?$"
		requestsMemory: =~"^[1-9][0-9]*(Mi|Gi)$"
		limitsMemory:   =~"^[1-9][0-9]*(Mi|Gi)$"
	}
	fields: [string]: =~"^spec(\\.[a-z][a-zA-Z0-9]*)+$"
	// patterns are the RE2 patterns of string parameters, by name, that the
	// record's schema holds each value to, so the API server refuses a
	// create whose value does not match before KRO reads it, and
	// machines-api answers with its refusal. They are read in CUE alone, as
	// runsMachines is, for the record's schema in the kind's definition
	// (components/project/app.cue): the AppKind does not carry them.
	patterns: [string]: string
	// runsMachines is whether a record of the kind runs Machines of its
	// own, which machines-api suspends when idle and wakes on a request
	// where it is on the apps' request path: false for a kind whose apps
	// are other kinds' records, such as onyx-root's. It is read in
	// CUE alone, for the kind's sleep-wake label, and is not in the AppKind.
	runsMachines: bool | *true
	sets: {
		root: bool | *false
		joins: [...string]
		// serves is whether a member of the kind answers its root's other
		// members on a set name of its own, set-<member>, which needs a
		// name <root>-<suffix> (MachinesAPI.setApps): only a member kind
		// serves.
		serves: bool | *false
		// runsWithMembers are the suffixes of the kind's members,
		// <root>-<suffix>, that run exactly while their root has members
		// of a kind that does not serve, such as a persistence layer's
		// background (MachinesAPI.memberWorkers): only a kind that serves
		// names them, since only its members are named for their root.
		runsWithMembers: [...(=~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" & strings.MaxRunes(63))]
		// secrets is which of its root's set secrets a member of the kind is
		// given at boot (MachinesAPI.ownerSetSecrets): member, the default,
		// the credentials scoped to what any member may do, or owner, the
		// root's owner-level ones, for the kind of the root's own apps
		// alone. Only a member kind says owner.
		secrets:        *"member" | "owner"
		_ownerAMember:  !(secrets == "owner" && len(joins) == 0) & true
		_rootOrMember:  !(root && len(joins) > 0) & true
		_servesAMember: !(serves && len(joins) == 0) & true
		_workersServe:  !(len(runsWithMembers) > 0 && !serves) & true
	}
	// egress are the public hosts the kind's Machines reach on 443 by TLS
	// passthrough, with no credential (MachinesAPI.setApps): never a name
	// of the cluster's own network, nor a host the kind has a credential
	// for, whose rule already reaches it. Only the platform writes an
	// AppKind. The refusal of the cluster's names guards against a
	// mistaken name alone: a public name that resolves to a private
	// address is not refused.
	egress: [...(=~"^([a-z0-9]([-a-z0-9]*[a-z0-9])?\\.)+[a-z]([-a-z0-9]*[a-z0-9])?$" & !~"[.](svc|cluster[.]local|internal|local)$")]
	registries: [...#CopySource]
	// credentials are what the egress gateway puts into the kind's
	// Machines' requests (MachinesAPI.credentials): each to one host, over
	// HTTPS, in one header, from a platform secret listed in
	// MachinesAPI.credentials.platformSecrets, at that secret's key. An app never
	// names the Secret: the server reads the one the kind names, in its own
	// namespace.
	credentials: [...{
		name:   =~"^[a-z]([-a-z0-9]*[a-z0-9])?$" & strings.MaxRunes(63)
		host:   =~"^([a-z0-9]([-a-z0-9]*[a-z0-9])?\\.)+[a-z]([-a-z0-9]*[a-z0-9])?$" & !~"[.](svc|cluster[.]local|internal|local)$"
		header: =~"^[A-Za-z0-9!#$%&'*+.^_|~-]+$"
		prefix: =~"^[ -~]*$" | *""
		secret: string
		key:    MachinesAPI.credentials.platformSecrets[secret].key
	}]
}

// #MachinesAPIKind is one of machines-api's kinds as its AppKind writes it:
// the neutral core of the kind, each parameter with the field of the record's
// spec it sets, and machines-api's part (#MachinesAPI.#Kind), in one struct,
// with the checks of the two together and the AppKind the machines-api
// component renders (object).
#MachinesAPIKind: {
	#MachinesAPI.#Kind

	// The part's fields, declared here so the checks and the object below
	// can name them.
	machines:     _
	records:      _
	quota:        _
	sets:         _
	egress:       _
	registries:   _
	credentials:  _
	runsMachines: _
	name:         =~"^[a-z]([-a-z0-9]{0,61}[a-z0-9])?$"
	description:  string & strings.MaxRunes(256)
	default:      bool | *false
	definition:   string & !=""
	record: {
		apiVersion: =~"^machines[.]holos[.]run/v[1-9][0-9]*((alpha|beta)[1-9][0-9]*)?$"
		kind:       =~"^[A-Z][A-Za-z0-9]*$"
		plural:     =~"^[a-z][a-z0-9]*$"
	}
	parameters: [...{
		name:        =~"^[a-z][a-zA-Z0-9]*$"
		type:        "string" | "integer" | "boolean"
		description: string & !=""
		default?:    string
		required:    bool | *false
		enum?: [...string]
		field: =~"^spec(\\.[a-z][a-zA-Z0-9]*)+$"
		_neverTheRoot: [for P in strings.Split(field, ".") if strings.Contains(strings.ToLower(P), "image") || list.Contains(["creator", "org", "root", "namespace", "kind"], P) {P}] & []
	}]
	// creators are the named platform clients that create the kind's
	// records in place of people (MachinesAPI.creatorClient, the
	// previews-worker creator): empty, people create them; set, only the
	// clients named do, and machines-api refuses a person. Only the
	// cluster's creator client may be named, and a default kind names
	// none, since people make it with fly launch.
	creators: [...string]
	// labels are the kind's capability labels and its provider label
	// (AppKinds), which its AppKind carries on its metadata.
	labels: apps.#Labels

	let Credentials = credentials
	let Labels = labels

	// checks holds the namespace's quota to admit one Machine of the kind's
	// size, and under the cluster's cap of a claim's, the record's plural to
	// its kind's, and the roots it joins to kinds that can be one, or else a
	// sentence that conflicts with true and fails the render (AppKindsOK).
	checks: {
		let C = Cluster.claimQuota
		let CPU = (#QuotaQuantity & {figure: "requests.cpu", in: quota.requestsCPU}).out
		let RM = (#QuotaQuantity & {figure: "requests.memory", in: quota.requestsMemory}).out
		let LM = (#QuotaQuantity & {figure: "limits.memory", in: quota.limitsMemory}).out
		machine: true
		if CPU < machines.cpus*1000 || LM < machines.memoryMB {
			machine: "kind \(name)'s quota, requests.cpu \(quota.requestsCPU) and limits.memory \(quota.limitsMemory), does not admit one of its Machines, \(machines.cpus) CPUs and \(machines.memoryMB) MB (AppKinds, components/app-kinds.cue)"
		}
		memory: true
		if RM > LM {
			memory: "kind \(name)'s quota requests.memory \(quota.requestsMemory) is above its limits.memory \(quota.limitsMemory) (AppKinds, components/app-kinds.cue)"
		}
		max: true
		if CPU > (#QuotaQuantity & {figure: "requests.cpu", in: C.max["requests.cpu"]}).out ||
			RM > (#QuotaQuantity & {figure: "requests.memory", in: C.max["requests.memory"]}).out ||
			LM > (#QuotaQuantity & {figure: "limits.memory", in: C.max["limits.memory"]}).out {
			max: "kind \(name)'s quota is above cluster \(Cluster.name)'s claimQuota.max (AppKinds, components/app-kinds.cue; clusters.cue)"
		}

		// The record's plural is its kind's, in lower case with an s, as
		// the platform's definitions name it: the grant machines-api counts
		// the records with names the plural.
		plural: true
		if record.plural != strings.ToLower(record.kind)+"s" {
			plural: "kind \(name)'s record plural \(record.plural) is not its kind \(record.kind) in lower case with an s, \(strings.ToLower(record.kind))s (AppKinds, components/app-kinds.cue)"
		}

		// A kind with credentials needs the release that writes and
		// resolves them, with the store that copies their secrets.
		credentialsReleased: true
		if len(Credentials) > 0 && !MachinesAPI.credentials.enabled {
			credentialsReleased: "kind \(name) has credentials, which need machines-api 0.29.0 or later with secrets on (MachinesAPI.credentials, components/machines-api.cue)"
		}

		// A kind a client creates needs the release that takes the
		// client's token, with the client on, and is never the default.
		creatorClient: true
		for CN in creators if CN != MachinesAPI.creatorClient.name || !MachinesAPI.creatorClient.enabled {
			creatorClient: "kind \(name) names \(CN) among its creators, which is not the creator client machines-api takes on this cluster: it needs machinesAPI.creatorClient, 0.34.0 or later, and names \(MachinesAPI.creatorClient.name) alone (MachinesAPI.creatorClient, components/machines-api.cue)"
		}
		if len(creators) > 0 && default {
			creatorClient: "kind \(name) is the default kind and has creators: people make the default kind with fly launch (AppKinds, components/app-kinds.cue)"
		}

		// A client's records count toward no member's cap, so the kind's
		// own cap is the one that bounds them.
		if len(creators) > 0 && records.max == _|_ {
			creatorClient: "kind \(name) has creators and no records.max: a client's records count toward no member's cap, so the kind's own cap bounds them (AppKinds, components/app-kinds.cue)"
		}

		// A kind that serves, or lists egress, needs the release that
		// reads both.
		setApps: true
		if sets.serves || len(egress) > 0 if !MachinesAPI.setApps.enabled {
			setApps: "kind \(name) serves its root's members or lists egress, which need machines-api 0.35.0 or later with setApps (MachinesAPI.setApps, components/machines-api.cue)"
		}

		// A kind whose members get their root's owner set secrets needs
		// the release that gives them.
		ownerSetSecrets: true
		if sets.secrets == "owner" && !MachinesAPI.ownerSetSecrets.enabled {
			ownerSetSecrets: "kind \(name) gets its root's owner set secrets, which need machines-api 0.42.0 or later with ownerSetSecrets (MachinesAPI.ownerSetSecrets, components/machines-api.cue)"
		}

		// A kind with members that run with their root's members needs
		// the release that keeps them so.
		memberWorkers: true
		if len(sets.runsWithMembers) > 0 && !MachinesAPI.memberWorkers.enabled {
			memberWorkers: "kind \(name) names members that run with their root's members, which need machines-api 0.36.0 or later with memberWorkers (MachinesAPI.memberWorkers, components/machines-api.cue)"
		}
		for H in egress for CR in Credentials if CR.host == H {
			setApps: "kind \(name) lists \(H) in egress and has a credential for it, whose rule already reaches it (AppKinds, components/app-kinds.cue)"
		}

		// The capability labels a kind's part says it supports are on the
		// kind, and on no kind whose part does not (AppKinds): sets where
		// it can be a set's root or joins one, sleep-wake where its records
		// run Machines and machines-api is on the apps' request path,
		// creator-clients where a client creates its records,
		// compose-containers where its compose images are copied from
		// registries of its own, and egress-credentials where it has
		// credentials.
		capabilityLabels: true
		for L, HAS in {
			"capability.holos.run/sets":               sets.root || len(sets.joins) > 0
			"capability.holos.run/sleep-wake":         runsMachines && MachinesAPI.requestPath
			"capability.holos.run/creator-clients":    len(creators) > 0
			"capability.holos.run/compose-containers": len(registries) > 0
			"capability.holos.run/egress-credentials": len(Credentials) > 0
		} if (Labels[L] != _|_) != HAS {
			capabilityLabels: "kind \(name)'s label \(L) does not agree with its machines-api part: a kind carries it exactly where the part supports it (AppKinds, components/app-kinds.cue)"
		}
		joins: true
		for J in sets.joins if MachinesAPIKinds[J] == _|_ || !MachinesAPIKinds[J].sets.root {
			joins: "kind \(name) joins \(J), which is no kind that can be a set's root (AppKinds, components/app-kinds.cue)"
		}
	}
	checks: [string]: true

	// claimQuota is quota as the Claim's spec takes it, each figure
	// written as the API server writes it back.
	claimQuota: {
		requestsCPU: (#QuotaQuantity & {figure: "requests.cpu", in: quota.requestsCPU}).canonical
		requestsMemory: (#QuotaQuantity & {figure: "requests.memory", in: quota.requestsMemory}).canonical
		limitsMemory: (#QuotaQuantity & {figure: "limits.memory", in: quota.limitsMemory}).canonical
	}

	// object is the AppKind the machines-api component renders.
	let K = {
		n:  name
		d:  description
		df: default
		de: definition
		re: record
		m:  machines
		rs: records
		q:  claimQuota
		p:  parameters
		st: sets
		rg: registries
		cr: credentials
		cc: creators
		eg: egress
		l:  labels
	}
	object: {
		apiVersion: "\(MachinesAPI.group)/v1alpha1"
		kind:       "AppKind"
		metadata: {
			name: K.n
			// The server's own namespace, the one it reads them from, where
			// the release's AppKind is namespaced.
			if MachinesAPI.appKinds.namespaced {namespace: MachinesAPI.namespace}

			// The kind's capability labels and its provider label
			// (interview Q10c): machines-api lists every AppKind with no
			// selector, and Argo CD tracks the object by annotation, so
			// they change nothing the server or the sync does.
			labels: K.l
			// The CRD is in the same sync, the release's, and Argo CD
			// applies it first; the AppKind's dry run would fail before it.
			annotations: "argocd.argoproj.io/sync-options": "SkipDryRunOnMissingResource=true"
		}
		spec: {
			description: K.d
			if K.df {default: true}
			definition: K.de
			record:     K.re
			machines:   K.m
			records: {
				if K.rs.max != _|_ {max: K.rs.max}
				countsTowardMember: K.rs.countsTowardMember
			}
			quota: K.q
			if len(K.p) > 0 {
				parameters: [for P in K.p {
					name:        P.name
					type:        P.type
					description: P.description
					if P.default != _|_ {default: P.default}
					if P.required {required: true}
					if P.enum != _|_ {enum: P.enum}
					field: P.field
				}]
			}
			if K.st.root || len(K.st.joins) > 0 {
				sets: {
					if K.st.root {root: true}
					if len(K.st.joins) > 0 {joins: K.st.joins}
					if K.st.serves {serves: true}
					if len(K.st.runsWithMembers) > 0 {runsWithMembers: K.st.runsWithMembers}
					if K.st.secrets == "owner" {secrets: "owner"}
				}
			}
			if len(K.eg) > 0 {egress: K.eg}
			if len(K.rg) > 0 {registries: K.rg}
			if len(K.cc) > 0 {creators: K.cc}
			if len(K.cr) > 0 {
				credentials: [for C in K.cr {
					name:   C.name
					host:   C.host
					header: C.header
					if C.prefix != "" {prefix: C.prefix}
					secret: C.secret
					key:    C.key
				}]
			}
		}
	}
}
