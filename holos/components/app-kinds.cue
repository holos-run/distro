package holos

import (
	"list"
	"strings"
)

// AppKinds are the kinds of app the platform registers (the
// Preview_Environments planning project, interview Q11 and Q15, the item
// appkind-records-register-kinds), by name: each an AppKind record of
// machines.holos.run, cluster-scoped, whose kind and CRD are
// holos-run/machines-api's (api/v1alpha1, vendored with the release's CRDs in
// components/machines-api/vendor). The machines-api component renders one
// AppKind for each, from the release that reads them (MachinesAPI.appKinds),
// beside its CRD; only Argo CD writes one (app-kind-writers,
// components/project/app_admission.cue), and the server writes its status
// alone, the Ready condition, true once the definition the kind names exists
// and KRO reports it Active.
//
// A kind names the KRO ResourceGraphDefinition that makes its records and
// the record kind, and caps them:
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
// It also names the parameters fly may set on a record, each mapped to a
// field of the record's spec, never its root, namespace, creator,
// organization or an image (the CRD's rules); whether a record can be a
// set's root and which roots it may join; and the registries its images may
// be copied from. fly's --kind (fly-chooses-a-kind) and sets
// (sets-of-related-claims) read these; no kind sets them yet.
//
// app is the default kind: the App definition (KRO.app), with the caps
// every app had before kinds. onyx-standalone, where a cluster can run it,
// is the first kind of a definition of its own (OnyxStandalone,
// components/onyx-standalone.cue), and the first that lists a credential.
AppKinds: [NAME=string]: #AppKind & {name: NAME}

AppKinds: app: {
	default:     true
	description: "An app of one image from its own repository in the cluster's registry, deployed with fly deploy."
	definition:  KRO.app.definition
	record: {
		apiVersion: "\(KRO.app.group)/\(KRO.app.version)"
		kind:       KRO.app.kind
		plural:     KRO.app.plural
	}
	// The caps of every app before kinds (Machines_Service_On_Marina,
	// interview Q13): 2 CPUs and 2048 MB a Machine, 4 Machines an app, where
	// the cluster states none smaller (machinesAPIApps.machines,
	// clusters.cue), as tidepool does, whose claims are too small for one.
	machines: Cluster.machinesAPIApps.machines
	records: countsTowardMember: true
	// A claim's default, as an App's Claim had before kinds.
	quota: {
		requestsCPU:    Cluster.claimQuota.default["requests.cpu"]
		requestsMemory: Cluster.claimQuota.default["requests.memory"]
		limitsMemory:   Cluster.claimQuota.default["limits.memory"]
	}
}

// onyx-standalone is an Onyx preview that holds its own data (OnyxStandalone,
// components/onyx-standalone.cue), where a cluster can run it: the
// OnyxStandalone definition, which nests the Claim and the MachinesAPI and
// adds the database and the fly secrets.
if OnyxStandalone.enabled {
	AppKinds: "onyx-standalone": {
		description: "An Onyx preview on its own PostgreSQL, from the holos-run/onyx-foss fork's fly.standalone.toml. It runs one Machine: deploy with --ha=false, since two would race alembic on the one database."
		definition:  OnyxStandalone.definition
		record: {
			apiVersion: "\(KRO.app.group)/\(KRO.app.version)"
			kind:       OnyxStandalone.kind
			plural:     OnyxStandalone.plural
		}
		// One Machine runs Onyx's containers, app (nginx), api, mcp and web,
		// which share its size (machines-api-runs-compose-containers). 3
		// CPUs, not the plan's 4: a Machine runs on the platform's gVisor
		// pool, whose workers are the general nodes, each with 3950m
		// allocatable on marina, and Substrate refuses an actor larger than
		// every eligible worker ("the actor is larger than every eligible
		// worker", a 4-CPU Machine on marina, appkind-records-register-kinds).
		// 6144 MB, as the fork's fly.standalone.toml asks. The count cap is
		// two, the least a kind may have, but a standalone preview runs one
		// Machine, deployed with --ha=false: two would both run alembic
		// upgrade head on the app's one database. The description says so.
		machines: {
			cpus:     3
			memoryMB: 6144
			count:    2
		}
		// One on the cluster at once: a Machine of three CPUs fits on one
		// of marina's general workers alone, and two of the three are
		// already heavily requested. It counts toward its creator's cap.
		records: {
			max:                1
			countsTowardMember: true
		}
		// The namespace runs the database, not the Machine, which runs in
		// a worker pool's namespace, nor the sign-in proxy, which runs in
		// machines-api's; the quota still admits one Machine of the kind's
		// size, as every kind's does (checks). requests.cpu is the
		// Machine's 3 CPUs, which holds the database's 250m with room, and
		// leaves the owner, admin of the namespace, about 2.75 CPUs of
		// their own pods; the memory figures are the claim's default,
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

// AppKindDefault is the name of the kind marked default, the one fly makes
// when it names none. Exactly one is.
AppKindDefault: [for N, K in AppKinds if K.default {N}][0] & string
_appKindOneDefault: len([for _, K in AppKinds if K.default {K}]) & 1

// AppKindsChecked are the checks of every kind, and that no two kinds name
// one record kind, each true, or else a sentence that conflicts with true.
// AppKindsOK reads every one of them, so a failed check fails it. The
// machines-api component and the app-definition component fold AppKindsOK
// into what they render (MachinesAPI.rulesConfigMap, and the App's definition's
// labels), as a claim's checks fold into its name, and TestAppKindsChecked
// (holos/rendertest) evaluates it for every cluster.
AppKindsChecked: {
	for N, K in AppKinds for C, V in K.checks {"\(N).\(C)": V}
	for N, K in AppKinds for M, O in AppKinds if N < M && O.record.apiVersion == K.record.apiVersion && O.record.kind == K.record.kind {
		"\(N)+\(M)": "kinds \(N) and \(M) both name the record kind \(K.record.kind): each kind's records are a kind of their own, which machines-api tells the kind of an app by (AppKinds, components/app-kinds.cue)"
	}
	[string]: true
}
// AppKindsOK is true once every check of AppKindsChecked is.
AppKindsOK: len([for _, V in AppKindsChecked if V {V}]) == len(AppKindsChecked)

// AppKindOf is the kind each definition makes, by the definition's name:
// one kind a definition.
AppKindOf: {for N, K in AppKinds {(K.definition): N}}
_appKindOneDefinition: len(AppKindOf) & len(AppKinds)

// #AppKind is a kind of app as the platform writes it, in the CUE form of
// the AppKind's spec (holos-run/machines-api, api/v1alpha1/appkind_types.go).
#AppKind: {
	name:        =~"^[a-z]([-a-z0-9]{0,61}[a-z0-9])?$"
	description: string & strings.MaxRunes(256)
	default:     bool | *false
	definition:  string & !=""
	record: {
		apiVersion: =~"^machines[.]holos[.]run/v[1-9][0-9]*((alpha|beta)[1-9][0-9]*)?$"
		kind:       =~"^[A-Z][A-Za-z0-9]*$"
		plural:     =~"^[a-z][a-z0-9]*$"
	}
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
		_rootOrMember: !(root && len(joins) > 0) & true
		_servesAMember: !(serves && len(joins) == 0) & true
		_workersServe: !(len(runsWithMembers) > 0 && !serves) & true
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
	// creators are the named platform clients that create the kind's
	// records in place of people (MachinesAPI.creatorClient, the
	// previews-worker creator): empty, people create them; set, only the
	// clients named do, and machines-api refuses a person. Only the
	// cluster's creator client may be named, and a default kind names
	// none, since people make it with fly launch. No kind names one yet:
	// persistence-layer is the first (the-persistence-layer-and-onyx-preview-kinds).
	creators: [...string]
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

	let Credentials = credentials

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
		// A kind with members that run with their root's members needs
		// the release that keeps them so.
		memberWorkers: true
		if len(sets.runsWithMembers) > 0 && !MachinesAPI.memberWorkers.enabled {
			memberWorkers: "kind \(name) names members that run with their root's members, which need machines-api 0.36.0 or later with memberWorkers (MachinesAPI.memberWorkers, components/machines-api.cue)"
		}
		for H in egress for CR in Credentials if CR.host == H {
			setApps: "kind \(name) lists \(H) in egress and has a credential for it, whose rule already reaches it (AppKinds, components/app-kinds.cue)"
		}
		joins: true
		for J in sets.joins if AppKinds[J] == _|_ || !AppKinds[J].sets.root {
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
	}
	object: {
		apiVersion: "\(MachinesAPI.group)/v1alpha1"
		kind:       "AppKind"
		metadata: {
			name: K.n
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
