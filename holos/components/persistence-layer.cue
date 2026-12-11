package holos

import "list"

// PersistenceLayer is the shared model of Onyx previews (the
// Preview_Environments planning project, interview Q2 and Q18, the item
// the-persistence-layer-and-onyx-preview-kinds): three kinds that make a
// set of related claims (MachinesAPI.sets).
//
//   - onyx-root, a root kind the layer workflow alone creates
//     (MachinesAPI.creatorClient), one for each alembic revision, its
//     schema parameter, and named after it, such as onyx-3f9a. Its
//     record, a PersistenceLayer, nests the Claim and the MachinesAPI an App
//     nests (components/project/app.cue) and adds, in the Claim's namespace
//     (components/project/persistence_layer.cue): a CloudNativePG Cluster,
//     database, and a Valkey StatefulSet with TLS, valkey, each behind a
//     Service labelled for TLS passthrough (MachinesAPI.dataServices); the
//     generated credentials of the layer's services; and the set's secrets
//     (MachinesAPI.setApps.setSecret), which machines-api gives every live
//     member's Machines at boot, beside the member's own. It runs no
//     Machine of its own.
//   - onyx-data, a member kind the workflow alone creates, which joins a
//     persistence layer and serves its other members (sets.serves): the
//     layer's apps, <layer>-rustfs, <layer>-opensearch and
//     <layer>-background, deployed with fly deploy from the holos-run fork
//     of onyx-foss (deployment/fly/fly.layer-*.toml). A preview reaches
//     rustfs and opensearch at their own set names,
//     set-<layer>-<app>.<machines-api>.svc.<cluster domain>, on the app
//     plane's port, with its actor JWT, which machines-api checks.
//   - onyx-app, a member kind people create with fly launch --kind
//     onyx-app --root <layer>: an Onyx preview that holds no data. Its
//     record nests the Claim and the MachinesAPI and adds WEB_DOMAIN, its own
//     URL, to its own fly secrets.
//   - onyx-live, a member kind the workflow alone creates: the layer's live
//     app, <layer>-live, Onyx at the head of the fork's default branch,
//     which the previews come from. It is onyx-app made by the client:
//     machines-api lets a kind be created by people or by the clients its
//     AppKind names, never both, and people make onyx-app. Its record adds
//     WEB_DOMAIN as a preview's does.
//
// The set's secrets come in two (MachinesAPI.ownerSetSecrets, the item
// previews-get-scoped-credentials-to-their-layer). The layer's own apps,
// onyx-data, get its owner-level credentials: PostgreSQL's owner, RustFS's
// root key, OpenSearch's admin, and the members' passwords, from which the
// background makes the members' users at each start. Every other member, each
// preview, gets credentials scoped to the layer's data (members): DML on
// Onyx's tables and no DDL, the objects of Onyx's bucket alone, and the
// documents of Onyx's indexes with no index, cluster or security admin. A
// preview still shares, reads, changes and deletes the layer's data, by
// design; it can no longer drop the schema, the bucket or an index, or change
// who may reach them. Valkey has one user for every member, the owner's apps
// among them, whose ACL refuses the commands that would wipe, reconfigure or
// stop it, and USER_AUTH_SECRET stays shared: the previews share the layer's
// users, whose rows a preview can already change. Before ownerSetSecrets,
// every member gets the owner-level credentials.
//
// The kinds are four: onyx-root, onyx-data, onyx-app and onyx-live.
//
// What a member gets of its root is what membership gives
// (sets-of-related-claims) and the set's secrets: the connection to the
// layer's database, Valkey, RustFS and OpenSearch, which a preview must
// hold to use them, written by the platform into one Secret of the root's
// namespace that machines-api alone may read (setSecrets). It never reads
// the root's other Secrets, its database's superuser or its own fly
// secrets, and no person or member writes the set's secrets.
//
// Valkey's server certificate comes from a CA of the layer's own: a
// self-signed cert-manager Issuer makes the CA, a CA Issuer of the same
// namespace signs the server certificate for the valkey Service's full name
// alone, and two platform CertificateRequestPolicies approve exactly those
// two requests in a namespace of this kind (valkey.policies,
// components/private-ca). Only the layer's members trust that CA, through
// REDIS_CA_PEM, so the approval vouches for nothing else.
//
// enabled is where a cluster can run them: what onyx-standalone needs
// (OnyxStandalone.enabled), a machines-api with sets, the creator client
// and setApps, and the pinned Valkey.
PersistenceLayer: {
	enabled: *false | bool
	if KRO.app.enabled && Cluster.pins.machinesAPI.postgresql != _|_ && Cluster.pins.machinesAPI.valkey != _|_ {
		let MA = MachinesAPI
		enabled: MA.appKinds.writesRecords && MA.imageCopy.enabled && MA.dataServices.enabled && MA.credentials.enabled && MA.sets.enabled && MA.creatorClient.enabled && MA.setApps.enabled && list.Contains(Cluster.providers.machinesAPI.apps.platformSecrets, OnyxStandalone.credential.secret)
	}

	// The three kinds: the AppKind's name, the record's kind and plural,
	// and the definition, in KRO.app's group and version. The name is what
	// fly shows and takes (fly apps list, --kind). It differs from the
	// record's kind and the definition, which keep the names the live
	// records were made with: another record kind would replace every one
	// of them, and the layer's data with it.
	layer: {
		name:       "onyx-root"
		kind:       "PersistenceLayer"
		plural:     "persistencelayers"
		definition: "persistence-layer"
	}
	layerApp: {
		name:       "onyx-data"
		kind:       "LayerApp"
		plural:     "layerapps"
		definition: "layer-app"
	}
	preview: {
		name:       "onyx-app"
		kind:       "OnyxPreview"
		plural:     "onyxpreviews"
		definition: "onyx-preview"
	}
	// live is the layer's live app. Its record kind and definition are its
	// own, since machines-api tells an app's kind by its record's kind.
	live: {
		name:       "onyx-live"
		kind:       "OnyxLive"
		plural:     "onyxlives"
		definition: "onyx-live"
	}

	// roots are the root kinds a member joins: onyx-root, and onyx-root-v2
	// where a cluster runs it (managed).
	roots: [layer.name, if managed.enabled {managed.layer.name}]

	// apps are the layer's apps, each an onyx-data app named <layer>-<app>, which
	// the layer workflow creates and deploys, and the set's secrets name. The
	// live app, <layer>-live, is an onyx-live app, not one of them.
	apps: {
		rustfs:     "rustfs"
		opensearch: "opensearch"
		background: "background"
	}

	// setHost is the set name of the layer's app named <layer>-<app>, as an
	// expression of the layer's definition, on the app plane's port
	// (MachinesAPI.setApps).
	#SetHost: {
		app: string
		out: "\(MachinesAPI.sets.servicePrefix)${schema.metadata.name}-\(app).\(MachinesAPI.namespace).svc.\(Cluster.network.dnsDomain)"
	}
	setPort: MachinesAPI.appRoles.port

	// schema is the layer's parameter, its alembic revision, as Onyx's
	// migrations name one: twelve hex digits.
	schema: {
		name:    "schema"
		field:   "spec.schema"
		pattern: "^[0-9a-f]{12}$"
	}

	// database is the layer's PostgreSQL, as onyx-standalone's
	// (OnyxStandalone.database): the previews and the layer's background
	// share it, so it holds more.
	database: {
		for K, V in OnyxStandalone.database if K != "storage" {(K): V}
		storage: "10Gi"
	}

	// valkey is the layer's Valkey: one instance, TLS alone on port, the
	// password from valkey.password, no persistence, as Onyx's own compose
	// runs it, since it holds Celery's queues and Onyx's locks and caches.
	valkey: {
		name: "valkey"
		if Cluster.pins.machinesAPI.valkey != _|_ {
			image: "docker.io/valkey/valkey:\(Cluster.pins.machinesAPI.valkey.version)@\(Cluster.pins.machinesAPI.valkey.digest)"
		}
		port: 6379
		// The valkey user of the alpine image.
		uid:       999
		maxmemory: "256mb"
		resources: {
			requests: {cpu: "100m", memory: "128Mi"}
			limits: memory: "384Mi"
		}
		// The CA: a self-signed Issuer makes it, a CA Issuer signs the
		// server certificate with it.
		selfSigned: "valkey-selfsigned"
		ca: {
			issuer:     "valkey-ca"
			secret:     "valkey-ca"
			commonName: "valkey-ca"
			// Ten years: the CA outlives the layer, which lives for one
			// schema version.
			duration: "87600h"
		}
		// The server certificate, for the Service's full name alone. Valkey
		// reads it at start, so it is long, and renewed a month before
		// its end; a restart of the pod reads the renewed one.
		tls: {
			secret:      "valkey-tls"
			duration:    "8760h"
			renewBefore: "720h"
		}
		password: "valkey-password"
		policies: {
			ca:     "persistence-layer-valkey-ca"
			server: "persistence-layer-valkey-server"
		}
	}

	// generated are the credentials the layer makes, each once, from a
	// Password generator into a Secret of its own (as OnyxStandalone's
	// userAuth), whose key password holds it.
	generated: {
		(valkey.password): {length: 32, symbols: 0}
		"onyx-user-auth": {length: 32, symbols: 0}
		"layer-s3-access-key": {length: 20, symbols: 0}
		"layer-s3-secret-key": {length: 40, symbols: 0}
		// OpenSearch's security plugin refuses a weak initial admin
		// password; 32 letters and digits pass its check, and need no
		// quoting in the fork's shell.
		"layer-opensearch-admin": {length: 32, symbols: 0, digits: 6}
		if MachinesAPI.ownerSetSecrets.enabled {
			// The members' passwords. CloudNativePG reads a managed role's
			// from a basic-auth Secret that names the role.
			(members.postgresSecret): {length: 32, symbols: 0, username: members.postgres}
			(members.s3Secret): {length: 40, symbols: 0}
			(members.opensearchSecret): {length: 32, symbols: 0, digits: 6}
		}
	}

	// members are the users of the credentials scoped to the layer's data
	// that the layer gives its members but its own apps
	// (MachinesAPI.ownerSetSecrets). The platform makes the PostgreSQL role,
	// a CloudNativePG managed role with its password in the Secret
	// postgresSecret; the layer's background makes the RustFS and OpenSearch
	// users at each start, as its owner, from the passwords the owner set
	// secrets give it (the holos-run/onyx-foss fork's
	// onyx.holos_layer_members). The names are no secret; RustFS's key,
	// the access key, is the user's name.
	members: {
		postgres:         "onyx_member"
		postgresSecret:   "layer-pg-member"
		s3:               "onyx-member"
		s3Secret:         "layer-s3-member-secret-key"
		opensearch:       "onyx_member"
		opensearchSecret: "layer-opensearch-member"
		// valkeyACL is the ACL of Valkey's one user, default, which every
		// member uses, since Onyx sends no user name: every command but
		// the server's administration (@admin: CONFIG, SHUTDOWN, ACL
		// SETUSER, REPLICAOF, CLIENT KILL, DEBUG, MONITOR and the rest),
		// the three that empty a database at once, KEYS, which blocks the
		// server on a large keyspace, RESTORE and MIGRATE, which take or
		// send a serialized key, and the subcommands that flush, delete,
		// kill or restore scripts and functions. Valkey also checks the
		// payload of any DUMP format it reads (sanitize-dump-payload).
		valkeyACL: "~* &* +@all -@admin -flushall -flushdb -swapdb -keys -restore -restore-asking -migrate -script|flush -script|kill -function|flush -function|delete -function|kill -function|restore"
	}

	// reader is the ServiceAccount, Role and RoleBinding of the store the
	// set's secrets are read through, which may get the Secrets readable
	// lists, in the layer's namespace, and nothing else. store is the
	// SecretStore.
	reader: "layer-secrets-reader"
	store:  "layer-secrets"
	readable: list.Concat([[database.appSecret, database.caSecret, valkey.ca.secret], [for N, _ in generated {N}]])

	// setSecrets is the ExternalSecret that writes the set's secrets,
	// MachinesAPI.setApps.setSecret, which it owns: the keys of the
	// holos-run/onyx-foss fork's compose files for a layer's apps and its
	// previews (deployment/fly/README.md).
	setSecrets: "layer-set-secrets"
	// ownerSetSecrets is the ExternalSecret that writes the owner set
	// secrets, MachinesAPI.ownerSetSecrets.ownerSecret, which onyx-data's
	// members alone are given.
	ownerSetSecrets: "layer-set-owner-secrets"

	// grant is the Role and RoleBinding that let machines-api get the set's
	// secrets in the layer's namespace, and that one Secret alone.
	grant: "machines-api-set-secrets"

	// managed is the layer's second version (the Bigger changes to the
	// preview environments demo planning project, the item
	// the-onyx-root-layer-uses-managed-services, interview Q6, Q9 and Q25):
	// the root kind onyx-root-v2, whose record kind and definition are new,
	// so that the live layers of onyx-root keep the CloudNativePG Cluster,
	// the Valkey StatefulSet and the CA their definition makes. KRO would
	// prune them from every live layer if that definition dropped them. The
	// item remove-the-old-onyx-graph-versions removes onyx-root once no layer
	// of it is left.
	//
	// An onyx-root-v2 layer runs no data service of its own. The
	// previews-worker makes a ManagedPostgres and a ManagedValkey through the
	// Fly API, as a Fly customer would (DataServices,
	// components/data-services.cue), with the user memberUser in the
	// Postgres record's spec, of the role writer, waits for both, and then
	// makes the layer with their names, each a record's name and its
	// namespace's, as the parameters postgres and valkey. The worker never
	// reads a password: the layer's definition reads the services'
	// credentials and CA Secrets (references) and writes them into the set
	// secrets of the layer's own namespace, as the first version does from
	// its own:
	//
	//   - the members, each preview and the live app, get DATABASE_URL as
	//     memberUser, who reads and writes the tables fly-user makes and
	//     makes none, by fly-user's default privileges in fly-db;
	//   - onyx-data's apps, RustFS, OpenSearch and the background, get
	//     DATABASE_URL as fly-user, the database's owner, as which the
	//     background runs the migrations;
	//   - both get REDIS_URL, Valkey's one user default, held to
	//     members.valkeyACL by the service's own definition, and both CA
	//     PEMs, DATABASE_CA_PEM and REDIS_CA_PEM, which the holos-run/
	//     onyx-foss fork reads with a URL that carries no TLS settings
	//     (verify-full, direct TLS). machines-api writes no CA a set secret
	//     gives, and finds the service of each host the secrets name, so the
	//     members' Machines get the egress rule to it at their deploy
	//     (secrets-are-attachments).
	//
	// The owner set secrets hold no HOLOS_MEMBER_POSTGRES_*: the service
	// makes the members' Postgres user, and the fork's background refuses to
	// start with both DATABASE_URL and HOLOS_MEMBER_POSTGRES_USER. They hold
	// memberUser's URL as HOLOS_MEMBER_DATABASE_URL instead, so the
	// background runs its Celery workers, which take tasks from the Valkey
	// every member writes to, with the members' rights, not the owner's.
	// The background still makes the members' RustFS and OpenSearch users
	// from their passwords.
	//
	// The layer reads a service's Secrets only once KRO reports its record
	// Ready and the record says the layer's creator made it, by issuer and
	// subject, as machines-api's sameCreator does, and the Postgres user's
	// Secret only while the record's spec gives memberUser the role writer.
	// A layer that names a service of another creator gets no set secrets,
	// and its members no connection. A memberUser without the role writer
	// takes the members' set secrets away and leaves the owner's.
	//
	// enabled is where a cluster can run it: the first version's, the
	// managed data services, and the owner set secrets.
	managed: {
		enabled: *false | bool
		if PersistenceLayer.enabled && DataServices.enabled {
			enabled: MachinesAPI.ownerSetSecrets.enabled
		}
		layer: {
			name:       "onyx-root-v2"
			kind:       "PersistenceLayerV2"
			plural:     "persistencelayerv2s"
			definition: "persistence-layer-v2"
		}
		// The two parameters, each the name of a record of the kind's,
		// which is its namespace's: a Postgres id, 16 characters, or a
		// Valkey add-on's name, which is an app's. The pattern is a DNS
		// label of at most 54 characters, the longest name of a record
		// (#Name, projects/projects.cue); the record the name finds is the
		// real check.
		postgres: {
			name:    "postgres"
			field:   "spec.postgres"
			pattern: "^[a-z]([-a-z0-9]{0,52}[a-z0-9])?$"
		}
		valkey: {
			name:    "valkey"
			field:   "spec.valkey"
			pattern: postgres.pattern
		}
		// memberUser is the Postgres user of the members' DATABASE_URL, of
		// the role writer. writer itself is a name the service keeps
		// (DataServices.postgres.reservedUsers).
		memberUser: "member"
		memberRole: DataServices.postgres.roles.writer
		// copies are the Secrets of the layer's namespace that the
		// definition writes the services' URLs and CAs into, from the
		// references, and the set secrets are read from, through the
		// layer's store: owner, fly-user's and Valkey's URLs and both CAs,
		// which every set secret reads, and member, memberUser's URL, which
		// the members' alone read.
		copies: {
			owner:  "layer-managed-services"
			member: "layer-managed-member"
		}
		// generated are the credentials of the first version's the layer
		// still makes: those of RustFS, OpenSearch and Onyx's own.
		let P = PersistenceLayer
		generated: [for N, _ in P.generated if N != P.valkey.password && N != P.members.postgresSecret {N}]
		readable: list.Concat([[copies.owner, copies.member], generated])
	}

	// webDomain is the ExternalSecret that writes a preview's WEB_DOMAIN,
	// its own URL, into its own Secret, from a Password generator it
	// discards (a template of one key), since an ExternalSecret needs a
	// source.
	webDomain: "onyx-web-domain"
}

if PersistenceLayer.enabled {
	// onyx-root: the root. Its records are the workflow's, one for
	// each schema revision, and count toward no member's cap, so the
	// kind's own cap bounds them: two layers at once, the newest and the
	// one its last previews still use.
	AppKinds: (PersistenceLayer.layer.name): {
		provider:    "machinesAPI"
		description: "Root container for a set of applications that share a schema version. Runs PostgreSQL and Valkey as pods, since Substrate does not support TCP well."
		definition:  PersistenceLayer.layer.definition
		record: {
			apiVersion: "\(KRO.app.group)/\(KRO.app.version)"
			kind:       PersistenceLayer.layer.kind
			plural:     PersistenceLayer.layer.plural
		}
		parameters: [{
			name:        PersistenceLayer.schema.name
			type:        "string"
			description: "The alembic revision whose schema the layer holds, twelve hex digits, such as 6fb778103ec0."
			required:    true
		}]
		creators: [MachinesAPI.creatorClient.name]
		// It runs no Machine of its own, so it neither sleeps nor wakes.
		labels: {
			"capability.holos.run/sets":            "true"
			"capability.holos.run/creator-clients": "true"
		}
		providers: machinesAPI: {
			// It runs no Machine: its apps are onyx-data members. The caps
			// are the least a kind may have.
			runsMachines: false
			machines: {
				cpus:     1
				memoryMB: 256
				count:    2
			}
			records: {
				max:                2
				countsTowardMember: false
			}
			// The namespace runs the database and Valkey: 350m and 640Mi of
			// requests, and 1408Mi of limits, with CNPG's bootstrap Job
			// beside the instance at first. The claim's default holds them.
			quota: {
				requestsCPU:    Cluster.claimQuota.default["requests.cpu"]
				requestsMemory: Cluster.claimQuota.default["requests.memory"]
				limitsMemory:   Cluster.claimQuota.default["limits.memory"]
			}
			fields: (PersistenceLayer.schema.name): PersistenceLayer.schema.field
			sets: root:                             true
		}
	}

	// onyx-root-v2: the root of the layer's second version
	// (PersistenceLayer.managed), whose data services are a ManagedPostgres
	// and a ManagedValkey the workflow makes through the Fly API and names
	// as parameters. It is onyx-root's but for the parameters and the
	// quota: the namespace runs no pod, so the quota is the least that
	// admits one of the kind's Machines, as every kind's must.
	if PersistenceLayer.managed.enabled {
		let M = PersistenceLayer.managed
		AppKinds: (M.layer.name): {
			let Old = AppKinds[PersistenceLayer.layer.name]
			provider:    "machinesAPI"
			description: "Root container for a set of applications that share a schema version, on a managed Postgres and a managed Valkey made with the Fly API."
			definition:  M.layer.definition
			record: {
				apiVersion: "\(KRO.app.group)/\(KRO.app.version)"
				kind:       M.layer.kind
				plural:     M.layer.plural
			}
			parameters: [
				Old.parameters[0],
				{
					name:        M.postgres.name
					type:        "string"
					description: "The id of the layer's ManagedPostgres, which the layer's creator made with a user \(M.memberUser) of the role \(M.memberRole)."
					required:    true
				},
				{
					name:        M.valkey.name
					type:        "string"
					description: "The name of the layer's ManagedValkey, which the layer's creator made."
					required:    true
				},
			]
			creators: Old.creators
			labels:   Old.labels
			providers: machinesAPI: {
				runsMachines: false
				machines:     Old.providers.machinesAPI.machines
				records:      Old.providers.machinesAPI.records
				quota: {
					requestsCPU:    "1"
					requestsMemory: "256Mi"
					limitsMemory:   "256Mi"
				}
				fields: {
					Old.providers.machinesAPI.fields
					(M.postgres.name): M.postgres.field
					(M.valkey.name):   M.valkey.field
				}
				patterns: {
					(PersistenceLayer.schema.name): PersistenceLayer.schema.pattern
					(M.postgres.name):              M.postgres.pattern
					(M.valkey.name):                M.valkey.pattern
				}
				sets: root: true
			}
		}
	}

	// onyx-data: the layer's apps, which serve the layer's other members.
	// RustFS and OpenSearch each keep their data on a DurableDir, which
	// under gVisor is a tmpfs counted against the Machine's memory
	// (mounts-as-durabledir), so each fork toml sizes its Machine for the
	// process and the data it holds, and sets the mount's initial_size:
	// opensearch 2 CPUs and 5120 MB with a 2 GB heap and 1 GB of data,
	// rustfs 1 CPU and 2048 MB with 1 GB of data, background 3 CPUs and
	// 6144 MB for the Celery workers and the indexing model server, with no
	// mount. The cap is the largest, on the 3 CPUs a marina
	// general worker holds (OnyxStandalone).
	AppKinds: (PersistenceLayer.layerApp.name): {
		provider:    "machinesAPI"
		description: "Stateful HTTP app or background worker that serves a root layer, which it joins."
		definition:  PersistenceLayer.layerApp.definition
		record: {
			apiVersion: "\(KRO.app.group)/\(KRO.app.version)"
			kind:       PersistenceLayer.layerApp.kind
			plural:     PersistenceLayer.layerApp.plural
		}
		creators: [MachinesAPI.creatorClient.name]
		labels: {
			"capability.holos.run/sets":            "true"
			"capability.holos.run/creator-clients": "true"
			if MachinesAPI.requestPath {"capability.holos.run/sleep-wake": "true"}
			"capability.holos.run/compose-containers": "true"
			"capability.holos.run/egress-credentials": "true"
		}
		providers: machinesAPI: {
			machines: {
				cpus:     3
				memoryMB: 6144
				count:    2
			}
			// Three for each of two layers.
			records: {
				max:                6
				countsTowardMember: false
			}
			// The namespace runs nothing of its own; it still admits one
			// Machine of the kind's size, as every kind's does.
			quota: {
				requestsCPU:    "3"
				requestsMemory: Cluster.claimQuota.default["requests.memory"]
				limitsMemory:   Cluster.claimQuota.default["limits.memory"]
			}
			sets: {
				joins:  PersistenceLayer.roots
				serves: true
				// The background does the indexing and scheduled work of
				// every preview of the layer and answers no request, so
				// machines-api runs it exactly while the layer has previews
				// (MachinesAPI.memberWorkers): it frees a worker's 3 CPUs
				// while there are none. RustFS and OpenSearch wake on their
				// requests.
				if MachinesAPI.memberWorkers.enabled {
					runsWithMembers: [PersistenceLayer.apps.background]
				}

				// The layer's own apps hold its owner-level credentials:
				// RustFS's root key and OpenSearch's admin are theirs, and
				// the background migrates the database and makes the
				// members' users. Every other kind that joins a layer gets
				// the scoped ones.
				if MachinesAPI.ownerSetSecrets.enabled {
					secrets: "owner"
				}
			}
			// The images the fork's layer composes copy: holos-run's model
			// server, RustFS and OpenSearch. The nginx in front of RustFS
			// and OpenSearch, since OpenSearch will not run as root and the
			// router sends port 80 alone, and the background, are built by
			// fly deploy.
			registries: ["ghcr.io/holos-run", "docker.io/rustfs", "docker.io/opensearchproject"]
			credentials: [{
				OnyxStandalone.credential
				key: MachinesAPI.credentials.platformSecrets[OnyxStandalone.credential.secret].key
			}]
			// The holos.run docs, which the layer's background indexes.
			egress: ["holos.run"]
		}
	}

	// onyx-app: a preview that holds no data, which joins a layer.
	// People make it; it counts toward its creator's cap.
	AppKinds: (PersistenceLayer.preview.name): {
		provider:    "machinesAPI"
		description: "Stateless HTTP app, joins a root layer. Substrate supports HTTP well."
		definition:  PersistenceLayer.preview.definition
		record: {
			apiVersion: "\(KRO.app.group)/\(KRO.app.version)"
			kind:       PersistenceLayer.preview.kind
			plural:     PersistenceLayer.preview.plural
		}
		labels: {
			"capability.holos.run/sets": "true"
			if MachinesAPI.requestPath {"capability.holos.run/sleep-wake": "true"}
			"capability.holos.run/compose-containers": "true"
			"capability.holos.run/egress-credentials": "true"
		}
		providers: machinesAPI: {
			// Six containers, api, web, mcp, the inference model server,
			// nginx and, later, gutenberg-mcp, in one Machine: 3 CPUs, which
			// a marina general worker holds, and 8192 MB, as the fork's
			// fly.preview.toml asks.
			machines: {
				cpus:     3
				memoryMB: 8192
				count:    2
			}
			records: {
				max:                4
				countsTowardMember: true
			}
			quota: {
				requestsCPU:    "3"
				requestsMemory: Cluster.claimQuota.default["requests.memory"]
				limitsMemory:   Cluster.claimQuota.default["limits.memory"]
			}
			sets: joins: PersistenceLayer.roots
			registries: ["ghcr.io/holos-run", "docker.io/onyxdotapp"]
			credentials: [{
				OnyxStandalone.credential
				key: MachinesAPI.credentials.platformSecrets[OnyxStandalone.credential.secret].key
			}]
		}
	}
	// onyx-live: the layer's live app, <layer>-live, which the layer
	// workflow creates and deploys at the head of the fork's default branch
	// (holos-run/previews, DeployLive), so the demo shows the version the
	// previews come from beside them. It is onyx-app's Machine, quota,
	// registries and credential, made by the client in place of people: a
	// person's apps would count toward their cap of 3, which a run of the
	// demo's previews fills. It sleeps when idle, as a preview does. A
	// client's records count toward no member's cap, so the kind's own cap
	// bounds them: two, so that a new layer's live app is made beside the
	// old layer's until that layer is retired. As a member of a kind that
	// does not serve, it keeps the layer's background running
	// (MachinesAPI.memberWorkers), which does its indexing.
	AppKinds: (PersistenceLayer.live.name): {
		let Preview = AppKinds[PersistenceLayer.preview.name]
		provider:    "machinesAPI"
		description: "Stateless HTTP app at the head of a root layer's branch, joins a root layer. Made by the layer workflow."
		definition:  PersistenceLayer.live.definition
		record: {
			apiVersion: "\(KRO.app.group)/\(KRO.app.version)"
			kind:       PersistenceLayer.live.kind
			plural:     PersistenceLayer.live.plural
		}
		creators: [MachinesAPI.creatorClient.name]
		labels: {
			Preview.labels
			"capability.holos.run/creator-clients": "true"
		}
		providers: machinesAPI: {
			machines: Preview.providers.machinesAPI.machines
			records: {
				max:                2
				countsTowardMember: false
			}
			quota:       Preview.providers.machinesAPI.quota
			sets: joins: Preview.providers.machinesAPI.sets.joins
			registries:  Preview.providers.machinesAPI.registries
			credentials: Preview.providers.machinesAPI.credentials
		}
	}
}
