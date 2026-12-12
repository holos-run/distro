package holos

import (
	"list"
	"strconv"
	"strings"
)

// DataServices are the managed data services machines-api offers through
// stock flyctl (the Bigger changes to the preview environments demo planning
// project, interview Q5 and Q23): Fly Managed Postgres, which fly mpg reaches
// on /v1/postgres, and the managed Redis of fly redis, which Valkey serves
// here. Each is a DataServiceKind of holos-run/machines-api (api/v1alpha1,
// from 0.45.0), which the machines-api component renders in the server's own
// namespace beside the AppKinds, and a KRO ResourceGraphDefinition, which the
// app-definition component renders from components/project/data_services.cue.
//
// A managed service is a record of the kind's record kind, ManagedPostgres or
// ManagedValkey: cluster-scoped, group machines.holos.run, named for the
// service's id, which machines-api writes, and only machines-api, when a
// person or the creator client creates one (app-writers,
// components/project/app_admission.cue). Its spec holds the creator, the
// organization, the display name, the product, the plan, the plan's
// resources, the kind's defaults (postgres.majorVersion or
// valkey.maxmemoryPolicy) and, for a service of a set, its root. KRO expands
// it into a namespace of the same name, the service's own project, which
// holds:
//
//   - the namespace itself, labelled machines.holos.run/managed-service with
//     the product, istio.io/dataplane-mode ambient and holos.run/project with
//     the service's id, and never machines.holos.run/app, with a
//     ResourceQuota of the kind's quota and the claim's LimitRange;
//   - the data-port DENY, the AuthorizationPolicy data-services an opted-in
//     claim's namespace has (MachinesAPI.dataServices.policy), so only the
//     egress gateway and the namespace's own pods reach the data port;
//   - machines-api's Role there: get and list on Services, get on the
//     AuthorizationPolicy data-services, and get on the service's
//     credentials and CA Secrets, by name, and for postgres on each spec
//     user's Secret, by name, which KRO keeps in step with the spec;
//   - a CA of the service's own: a self-signed Issuer makes a CA
//     certificate whose name constraints permit the service's one host
//     alone, a CA Issuer signs the server certificate for that host, and two
//     platform CertificateRequestPolicies approve exactly those two requests
//     in a namespace of the kind (components/private-ca);
//   - the credentials, from External Secrets Password generators, written
//     once (refreshPolicy CreatedOnce), so they never rotate under the apps
//     attached to the service;
//   - the data service: a CloudNativePG Cluster of one instance, or a
//     Valkey StatefulSet of one replica on a volume of the plan's size, each
//     serving TLS alone on its data port, behind a Service labelled for TLS
//     passthrough (MachinesAPI.dataServices.label), so machines-api writes
//     the egress rule that lets an attached app's Machines reach it.
//
// The Secrets a later item reads, in the service's namespace, each named the
// same for every service of the kind (secrets, below):
//
//   - <product>-credentials: username, password, host, port and uri, and
//     for postgres database. host is the full name of the data Service,
//     which the server certificate names and the egress rule matches. uri is
//     postgresql://fly-user:<password>@<host>/fly-db, as flyctl builds it,
//     or rediss://default:<password>@<host>:6379. Its type is basic-auth,
//     which CloudNativePG reads the owner's password from.
//   - <product>-server-ca: ca.crt, the service's CA certificate, the
//     DATABASE_CA_PEM or REDIS_CA_PEM an attached app trusts. The CA's key
//     stays in <product>-signing-ca, which only cert-manager reads.
//   - postgres-user-<user>: the same keys for each user of
//     spec.postgres.users, whose password is a generator's too, made
//     again at each raise of the user's passwordGeneration alone, and
//     annotated with that generation.
//
// enabled is where a cluster can run them: KRO's App definitions, a
// machines-api that reads DataServiceKinds (0.45.0) from its namespace, its
// data services in the mesh, and the pinned PostgreSQL and Valkey images the
// services run.
DataServices: {
	enabled: *false | bool
	if KRO.app.enabled && Cluster.pins.machinesAPI.postgresql != _|_ && Cluster.pins.machinesAPI.valkey != _|_ {
		let MA = MachinesAPI
		enabled: MA.dataServiceKinds.enabled && MA.dataServices.enabled
	}

	// label is the label of a service's namespace that names its product
	// (machines-api's ManagedServiceLabel), which machines-api waits for and
	// the certificate policies select on.
	label: "machines.holos.run/managed-service"
	// kindLabel is the label machines-api puts on a record, the name of its
	// DataServiceKind.
	kindLabel: "machines.holos.run/data-service-kind"

	// kinds are the kinds, by the DataServiceKind's name.
	kinds: [NAME=string]: #DataServiceKind & {name: NAME}

	if enabled {
		kinds: postgres: {
			product:     "postgres"
			description: "Managed PostgreSQL for fly mpg: one CloudNativePG instance of the plan's size, with TLS alone and a CA of its own."
			definition:  "managed-postgres"
			record: {
				kind:   "ManagedPostgres"
				plural: "managedpostgreses"
			}
			// The plan ids are keys of flyctl's MPGPlans; basic is the one
			// fly mpg create sends with no --plan. Sizes for marina, whose
			// data services run on its general nodes beside the gVisor
			// workers, which book half of each node's memory: three small
			// plans, and none of launch, scale or Performance. memoryMB is
			// the instance's memory request and limit, in MiB, and a
			// quarter of it its shared_buffers.
			plans: [
				{id: "dev-256", displayName: "Development, 256 MB", cpu: "250m", memoryMB: 256, diskGB: 1},
				{id: "basic", displayName: "Basic, 1 GB", cpu: "500m", memoryMB: 1024, diskGB: 10, default: true},
				{id: "starter", displayName: "Starter, 2 GB", cpu: "1", memoryMB: 2048, diskGB: 20},
			]
			// Holds the largest plan, with CloudNativePG's bootstrap Job,
			// which runs before the instance with the same resources.
			quota: {
				requestsCPU:     "2"
				requestsMemory:  "4Gi"
				limitsMemory:    "4Gi"
				requestsStorage: "25Gi"
			}
			records: {
				max:           4
				maxPerCreator: 2
			}
			// The pinned image's major version: the definition runs no other.
			defaults: postgresMajorVersion: majorVersion
		}
		kinds: valkey: {
			product:     "valkey"
			description: "Managed Valkey for fly redis: one replica with TLS alone, append-only persistence and a CA of its own."
			definition:  "managed-valkey"
			record: {
				kind:   "ManagedValkey"
				plural: "managedvalkeys"
			}
			// The default plan's id is the one fly redis create sends with
			// no --plan. memoryMB is the pod's memory request and limit, in
			// MiB; maxmemory is two thirds of it, which leaves room for the
			// fork of an append-only rewrite. The display name gives
			// maxmemory.
			plans: [
				{id: "ekQ85Yjkw155ohQ5ALYq0M", displayName: "Valkey on Holos, 256 MB", cpu: "100m", memoryMB: 384, diskGB: 1, default: true},
				{id: "valkey-1gb", displayName: "Valkey on Holos, 1 GB", cpu: "250m", memoryMB: 1536, diskGB: 4},
			]
			quota: {
				requestsCPU:     "1"
				requestsMemory:  "2Gi"
				limitsMemory:    "2Gi"
				requestsStorage: "5Gi"
			}
			records: {
				max:           4
				maxPerCreator: 2
			}
			// noeviction keeps queued tasks rather than evict them.
			defaults: maxmemoryPolicy: "noeviction"
		}
	}

	// majorVersion is the PostgreSQL major version of the pinned image.
	majorVersion: [
		if Cluster.pins.machinesAPI.postgresql != _|_ {strconv.Atoi(strings.Split(Cluster.pins.machinesAPI.postgresql, ".")[0])},
		0,
	][0]

	// postgres and valkey are the names of each service's objects in its
	// namespace, the same for every service of the product, so the Secrets
	// a later item reads have names it can know.
	postgres: #DataServiceNames & {
		product: "postgres"
		// cluster is the CloudNativePG Cluster, whose -rw Service is the data
		// Service: the r and ro Services are not made.
		cluster: "postgres"
		service: "\(cluster)-rw"
		port:    5432
		if Cluster.pins.machinesAPI.postgresql != _|_ {
			image: "ghcr.io/cloudnative-pg/postgresql:\(Cluster.pins.machinesAPI.postgresql)"
		}
		// owner and database are what flyctl names in the URL it builds on
		// fly mpg create and fly launch --db=mpg:
		// postgresql://fly-user:<password>@<host>/fly-db.
		owner:    "fly-user"
		database: "fly-db"
		// roles are the group roles of Fly's user roles: a user of
		// spec.postgres.users is a member of the one its role names.
		// schema_admin creates in the databases' public schema; writer gets
		// DML on the tables fly-user makes, and reader SELECT, by fly-user's
		// default privileges in fly-db.
		roles: {
			schema_admin: "schema_admin"
			writer:       "writer"
			reader:       "reader"
		}
		// userSecretPrefix and databasePrefix name the objects of each user
		// and database of the record's spec: the Secret postgres-user-<user>
		// and the CloudNativePG Database postgres-db-<database>. A user's
		// ExternalSecret is postgres-user-<user>-<generation>, one for each
		// passwordGeneration (#DataServiceCredentials).
		userSecretPrefix: "postgres-user-"
		databasePrefix:   "postgres-db-"
		// passwordGenerationAnnotation is the annotation of a user's Secret
		// that holds the passwordGeneration its password was made for,
		// which machines-api reads (PasswordGenerationAnnotation,
		// holos-run/machines-api 0.47.0).
		passwordGenerationAnnotation: "machines.holos.run/password-generation"
		// reserved are the names no user or database of the spec may take:
		// the owner's, the database's, the group roles', and
		// PostgreSQL's own. PostgreSQL refuses a role named public or none,
		// quoted or not, so CloudNativePG would never make such a user.
		reservedUsers: list.Concat([[owner, "postgres", "streaming_replica", "public", "none"], [for _, R in roles {R}]])
		reservedDatabases: [database, "postgres", "template0", "template1"]
		// maxUsers and maxDatabases cap the lists.
		maxUsers:     16
		maxDatabases: 16
	}
	valkey: #DataServiceNames & {
		product: "valkey"
		service: "valkey"
		port:    6379
		if Cluster.pins.machinesAPI.valkey != _|_ {
			image: "docker.io/valkey/valkey:\(Cluster.pins.machinesAPI.valkey.version)@\(Cluster.pins.machinesAPI.valkey.digest)"
		}
		// username is Valkey's one user, held to acl.
		username: "default"
		// The valkey user of the alpine image.
		uid: 999
		// acl is the ACL of username, which every app attached to the
		// service uses, since Onyx sends no user name: every command but
		// the server's administration (@admin: CONFIG, SHUTDOWN, ACL
		// SETUSER, REPLICAOF, CLIENT KILL, DEBUG, MONITOR and the rest),
		// the three that empty a database at once, KEYS, which blocks the
		// server on a large keyspace, RESTORE and MIGRATE, which take or
		// send a serialized key, and the subcommands that flush, delete,
		// kill or restore scripts and functions. Valkey also checks the
		// payload of any DUMP format it reads (sanitize-dump-payload).
		acl: "~* &* +@all -@admin -flushall -flushdb -swapdb -keys -restore -restore-asking -migrate -script|flush -script|kill -function|flush -function|delete -function|kill -function|restore"
	}
}

// #DataServiceNames are the names of a service's objects in its namespace,
// by product.
#DataServiceNames: {
	product: "postgres" | "valkey"
	service: string
	port:    int
	image?:  string
	// host is the data Service's full name, as an expression of the
	// definition: the one name the server certificate holds, the CA permits
	// and machines-api's egress rule matches.
	host: "\(service).${schema.metadata.name}.svc.\(Cluster.network.dnsDomain)"
	secrets: {
		// credentials and ca are the Secrets a later item reads. ca is
		// <product>-server-ca, not <product>-ca: CloudNativePG makes the
		// client CA of a Cluster that names no clientCASecret as
		// <cluster>-ca, with its key, which is postgres-ca here.
		credentials: "\(product)-credentials"
		ca:          "\(product)-server-ca"
		// tls is the server certificate's, signingCA the CA's, with its
		// key, which only cert-manager reads.
		tls:       "\(product)-tls"
		signingCA: "\(product)-signing-ca"
	}
	issuers: {
		selfSigned: "\(product)-selfsigned"
		ca:         "\(product)-ca-issuer"
	}
	// commonName is the CA certificate's.
	commonName: "\(product)-ca"
	// policies are the platform CertificateRequestPolicies that approve the
	// CA's and the server certificate's requests (components/private-ca).
	policies: {
		ca:     "managed-\(product)-ca"
		server: "managed-\(product)-server"
	}
	// generator is the Password generator every credential of the service
	// is made from, and reader, store the ServiceAccount, Role, binding and
	// SecretStore through which the CA certificate is copied.
	generator: "\(product)-password"
	reader:    "\(product)-ca-reader"
	store:     "\(product)-server-ca"
	// grant is machines-api's Role and RoleBinding in the namespace.
	grant: "machines-api-data-service"
	// Durations: the CA outlives the service, the server certificate is
	// renewed a month before its end, and a restart of the pod reads it.
	caDuration:     "87600h"
	tlsDuration:    "8760h"
	tlsRenewBefore: "720h"
	...
}

// #DataServiceKind is one of the kinds, in the CUE form of its
// DataServiceKind's spec (holos-run/machines-api,
// api/v1alpha1/dataservicekind_types.go), with the checks of its CEL rules
// and of the cluster's caps, and the object the machines-api component
// renders.
#DataServiceKind: {
	name:        =~"^[a-z]([-a-z0-9]{0,61}[a-z0-9])?$"
	product:     "postgres" | "valkey"
	description: string & strings.MaxRunes(256)
	definition:  =~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" & strings.MaxRunes(253)
	record: {
		apiVersion: "\(KRO.app.group)/\(KRO.app.version)"
		kind:       =~"^[A-Z][A-Za-z0-9]*$"
		plural:     =~"^[a-z][a-z0-9]*$"
	}
	plans: [...{
		id:          =~"^[A-Za-z0-9]([-A-Za-z0-9]*[A-Za-z0-9])?$" & strings.MaxRunes(63)
		displayName: =~"^[ -~]+$" & strings.MinRunes(1) & strings.MaxRunes(64)
		cpu:         =~"^[1-9][0-9]*m?$"
		memoryMB:    int & >=64 & <=262144
		diskGB:      int & >=1 & <=4096
		default:     bool | *false
	}]
	records: {
		max?:           int & >=0
		maxPerCreator?: int & >=0
	}
	quota: {
		requestsCPU:      =~"^[1-9][0-9]*m?$"
		requestsMemory:   =~"^[1-9][0-9]*(Mi|Gi)$"
		limitsMemory:     =~"^[1-9][0-9]*(Mi|Gi)$"
		requestsStorage?: =~"^[1-9][0-9]*(Mi|Gi|Ti)$"
	}
	// creators are the named clients that create the kind beside people:
	// the creator client, where machines-api takes it, so the layer
	// workflow may make a layer's database too.
	creators: [...string] | *[if MachinesAPI.creatorClient.enabled {MachinesAPI.creatorClient.name}]
	defaults: {
		postgresMajorVersion?: int & >=14 & <=18
		maxmemoryPolicy?:      "noeviction" | "allkeys-lru" | "allkeys-lfu" | "allkeys-random" | "volatile-lru" | "volatile-lfu" | "volatile-random" | "volatile-ttl"
	}

	let Plans = plans
	let Defaults = defaults
	let Name = name
	let Product = product
	let Quota = quota

	// checks are the CRD's CEL rules and the cluster's caps, each true or a
	// sentence that conflicts with true and fails the render
	// (DataServicesOK).
	checks: {
		let Ids = [for P in Plans {P.id}]
		postgresPlans: true
		if Product == "postgres" {
			for P in Plans if !list.Contains(["dev-256", "basic", "starter", "launch", "scale", "Performance"], P.id) {
				postgresPlans: "kind \(Name)'s plan \(P.id) is no key of flyctl's MPGPlans (DataServices, components/data-services.cue)"
			}
			if !list.Contains(Ids, "basic") {
				postgresPlans: "kind \(Name) does not offer basic, which fly mpg create sends with no --plan (DataServices, components/data-services.cue)"
			}
		}
		valkeyPlans: true
		if Product == "valkey" {
			if len([for P in Plans if P.id == "ekQ85Yjkw155ohQ5ALYq0M" && P.default {P}]) != 1 {
				valkeyPlans: "kind \(Name)'s default plan is not ekQ85Yjkw155ohQ5ALYq0M, which fly redis create sends with no --plan (DataServices, components/data-services.cue)"
			}
			for P in Plans if !strings.Contains(P.displayName, "Valkey on Holos") {
				valkeyPlans: "kind \(Name)'s plan \(P.id) has a display name without Valkey on Holos (DataServices, components/data-services.cue)"
			}
		}
		onePlan: true
		if len(Plans) < 1 || len(Plans) > 16 {
			onePlan: "kind \(Name) offers \(len(Plans)) plans, and a kind offers 1 to 16 (DataServices, components/data-services.cue)"
		}
		oneDefault: true
		if len([for P in Plans if P.default {P}]) > 1 {
			oneDefault: "kind \(Name) has more than one default plan (DataServices, components/data-services.cue)"
		}
		uniqueIds: true
		uniqueNames: true
		for I, A in Plans for J, B in Plans if I < J {
			if A.id == B.id {
				uniqueIds: "kind \(Name) offers the plan \(A.id) twice (DataServices, components/data-services.cue)"
			}
			if A.displayName == B.displayName {
				uniqueNames: "kind \(Name)'s plans \(A.id) and \(B.id) share a display name (DataServices, components/data-services.cue)"
			}
		}
		for A in Plans for B in Plans if A.id != B.id && A.displayName == B.id {
			uniqueNames: "kind \(Name)'s plan \(A.id) has the display name \(A.displayName), which is another plan's id (DataServices, components/data-services.cue)"
		}
		productDefaults: true
		if Product != "postgres" && Defaults.postgresMajorVersion != _|_ {
			productDefaults: "kind \(Name) is not postgres and has a Postgres major version (DataServices, components/data-services.cue)"
		}
		if Product != "valkey" && Defaults.maxmemoryPolicy != _|_ {
			productDefaults: "kind \(Name) is not valkey and has a maxmemory-policy (DataServices, components/data-services.cue)"
		}
		if Product == "postgres" {
			if [if Defaults.postgresMajorVersion != _|_ {Defaults.postgresMajorVersion}, 0][0] != DataServices.majorVersion {
				productDefaults: "kind \(Name)'s postgresMajorVersion is not \(DataServices.majorVersion), the major version of the pinned image (DataServices, components/data-services.cue)"
			}
		}

		// The namespace's quota holds the largest plan's pod and volume,
		// and stays under the cluster's cap of a claim's.
		let C = Cluster.claimQuota
		let CPU = (#QuotaQuantity & {figure: "requests.cpu", in: Quota.requestsCPU}).out
		let RM = (#QuotaQuantity & {figure: "requests.memory", in: Quota.requestsMemory}).out
		let LM = (#QuotaQuantity & {figure: "limits.memory", in: Quota.limitsMemory}).out
		plansFit: true
		for P in Plans {
			let PCPU = (#QuotaQuantity & {figure: "requests.cpu", in: P.cpu}).out
			if PCPU > CPU || P.memoryMB > RM || P.memoryMB > LM {
				plansFit: "kind \(Name)'s plan \(P.id), \(P.cpu) CPU and \(P.memoryMB) MiB, does not fit its quota (DataServices, components/data-services.cue)"
			}
			if Quota.requestsStorage != _|_ {
				let S = strconv.Atoi(strings.TrimSuffix(strings.TrimSuffix(Quota.requestsStorage, "Gi"), "Ti"))
				if strings.HasSuffix(Quota.requestsStorage, "Gi") && P.diskGB > S {
					plansFit: "kind \(Name)'s plan \(P.id), \(P.diskGB) GB of disk, does not fit its quota's requests.storage \(Quota.requestsStorage) (DataServices, components/data-services.cue)"
				}
			}
		}
		max: true
		if CPU > (#QuotaQuantity & {figure: "requests.cpu", in: C.max["requests.cpu"]}).out ||
			RM > (#QuotaQuantity & {figure: "requests.memory", in: C.max["requests.memory"]}).out ||
			LM > (#QuotaQuantity & {figure: "limits.memory", in: C.max["limits.memory"]}).out {
			max: "kind \(Name)'s quota is above cluster \(Cluster.name)'s claimQuota.max (DataServices, components/data-services.cue; clusters.cue)"
		}
		memory: true
		if RM > LM {
			memory: "kind \(Name)'s quota requests.memory \(Quota.requestsMemory) is above its limits.memory \(Quota.limitsMemory) (DataServices, components/data-services.cue)"
		}
		// A client may create the kind only where machines-api takes it.
		creatorClient: true
		for CN in creators if CN != MachinesAPI.creatorClient.name || !MachinesAPI.creatorClient.enabled {
			creatorClient: "kind \(Name) names \(CN) among its creators, which is not the creator client machines-api takes on this cluster (MachinesAPI.creatorClient, components/machines-api.cue)"
		}
		// A record kind is an app's or a service's, never both, nor App.
		recordKind: true
		if record.kind == KRO.app.kind || len([for _, AK in AppKinds if AK.record != _|_ if AK.record.kind == record.kind {AK}]) > 0 {
			recordKind: "kind \(Name)'s record kind \(record.kind) is App or an AppKind's, and a record is either an app's or a service's (DataServices, components/data-services.cue)"
		}
	}
	checks: [string]: true

	// object is the DataServiceKind the machines-api component renders, in
	// the server's own namespace, the one it reads the kinds from.
	let K = {
		n:  name
		d:  description
		de: definition
		re: record
		pr: product
		pl: plans
		rs: records
		q:  quota
		cc: creators
		df: defaults
	}
	object: {
		apiVersion: "\(MachinesAPI.group)/v1alpha1"
		kind:       "DataServiceKind"
		metadata: {
			name:      K.n
			namespace: MachinesAPI.namespace
			// The CRD is in the same sync, the release's, and Argo CD
			// applies it first; the kind's dry run would fail before it.
			annotations: "argocd.argoproj.io/sync-options": "SkipDryRunOnMissingResource=true"
		}
		spec: {
			description: K.d
			definition:  K.de
			record:      K.re
			product:     K.pr
			plans: [for P in K.pl {
				id:          P.id
				displayName: P.displayName
				cpu:         P.cpu
				memoryMB:    P.memoryMB
				diskGB:      P.diskGB
				if P.default {default: true}
			}]
			if K.rs.max != _|_ || K.rs.maxPerCreator != _|_ {records: K.rs}
			quota: K.q
			if len(K.cc) > 0 {creators: K.cc}
			if len(K.df) > 0 {defaults: K.df}
		}
	}
}

// DataServicesChecked are the checks of every kind, and that no two kinds
// name one record kind or one definition, each true or a sentence.
// DataServicesOK reads them, and the machines-api and app-definition
// components fold it into what they render, as AppKindsOK.
DataServicesChecked: {
	for N, K in DataServices.kinds for C, V in K.checks {"\(N).\(C)": V}
	for N, K in DataServices.kinds for M, O in DataServices.kinds if N < M {
		if K.record.kind == O.record.kind || K.definition == O.definition {
			"\(N)+\(M)": "kinds \(N) and \(M) name one record kind or one definition (DataServices, components/data-services.cue)"
		}
		// Two kinds of one product never offer one plan id: a plan id
		// names its kind.
		if K.product == O.product if len([for A in K.plans for B in O.plans if A.id == B.id {A}]) > 0 {
			"\(N)+\(M)+plans": "kinds \(N) and \(M) are both \(K.product) and offer one plan id (DataServices, components/data-services.cue)"
		}
	}
	[string]: true
}
DataServicesOK: len([for _, V in DataServicesChecked if V {V}]) == len(DataServicesChecked)
