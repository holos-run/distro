package holos

// Postgres here has the rules of what a project may write in CloudNativePG's
// Cluster and DatabaseRole, the kinds of the capability postgres
// (components/postgres.cue, docs/upstream-kinds.md). What the capability is, for
// people and for Claude, is postgres.cue of the module's root with its SKILL.md,
// which names the same fields: change them together.
//
// No other kind of the group is handed over: not Pooler, whose pods take a
// template and are not in the network rule of databases (ProjectCallers); nor
// ImageCatalog, Backup, ScheduledBackup, or the backup plugin's ObjectStore,
// which are the platform's: it backs up the servers of production projects
// (project-backups.cue). A project may read the last one, to name the one that it
// restores from. CloudNativePG's own role for editors has them all, and is bound
// to nobody.
//
// Who may connect needs no rule here: ProjectCallers.databases holds every pod of
// a Cluster, whoever wrote it.
Postgres: {
	// rules are what a project may write in each kind (#KindRules), by its
	// <resource>.<group>.
	rules: [string]: #KindRules

	// The rest is only where it is enabled, since it reads the cluster's pin.
	if Postgres.enabled {
		// image is the one image that a project's server may have. A new one in the
		// pin is what a new Cluster gets. One that is there keeps its own until
		// somebody writes this one in it.
		image: "ghcr.io/cloudnative-pg/postgresql:\(Cluster.pins.cloudNativePG.postgresql)"

		// size is the most storage of one server. A restore makes a second one
		// beside the first, so it is the room that the quota keeps for that.
		size: Cluster.claimQuota.restore."requests.storage"

		// parameters are the settings of the server that a project may change, by
		// name, or by the start of the name. Off the list are those that name a
		// file, a program or a library, those of the archive, of TLS and of the log's place,
		// which are the operator's, and those that can break the data at a
		// crash, such as fsync. The webhook refuses many of these too, but
		// an annotation turns the webhook off.
		parameters: [
			// Memory and the planner.
			"effective_cache_size", "effective_io_concurrency", "enable_hashjoin", "enable_mergejoin", "enable_nestloop",
			"enable_seqscan", "default_statistics_target", "from_collapse_limit", "hash_mem_multiplier", "jit",
			"join_collapse_limit", "logical_decoding_work_mem", "maintenance_io_concurrency", "maintenance_work_mem",
			"plan_cache_mode", "random_page_cost", "seq_page_cost", "shared_buffers", "temp_buffers", "temp_file_limit", "work_mem",
			// Connections, locks and time limits.
			"deadlock_timeout", "idle_in_transaction_session_timeout", "idle_session_timeout", "lock_timeout", "max_connections",
			"max_locks_per_transaction", "max_prepared_transactions", "statement_timeout", "transaction_timeout",
			// Workers and vacuum.
			"autovacuum",
			for F in ["analyze_scale_factor", "analyze_threshold", "freeze_max_age", "max_workers", "naptime", "vacuum_cost_delay", "vacuum_cost_limit", "vacuum_insert_scale_factor", "vacuum_insert_threshold", "vacuum_scale_factor", "vacuum_threshold", "work_mem"] {"autovacuum_\(F)"},
			"max_parallel_maintenance_workers", "max_parallel_workers", "max_parallel_workers_per_gather",
			"max_worker_processes", "vacuum_cost_delay", "vacuum_cost_limit",
			// The write-ahead log and replication.
			"checkpoint_completion_target", "checkpoint_timeout", "max_replication_slots", "max_slot_wal_keep_size", "max_wal_senders",
			"max_wal_size", "min_wal_size", "synchronous_commit", "wal_buffers", "wal_compression", "wal_keep_size",
			// What is logged, to the pod's log alone.
			"log_autovacuum_min_duration", "log_checkpoints", "log_connections", "log_disconnections", "log_lock_waits",
			"log_min_duration_statement", "log_statement", "log_temp_files", "track_activity_query_size", "track_functions",
			"track_io_timing",
			// The defaults of a session.
			"DateStyle", "IntervalStyle", "TimeZone", "datestyle", "default_text_search_config", "default_transaction_isolation",
			"intervalstyle", "timezone",
			// The extensions that the operator loads when a setting of theirs is there.
			"auto_explain.", "pg_stat_statements.",
		]

		// fixed are the settings that the webhook writes in each Cluster, with
		// its values (CloudNativePG 1.30.1), but for those of parameters. The webhook
		// keeps what a Cluster has, so when a release changes one of these,
		// each server that is there still has the old value: allow both.
		fixed: {
			archive_mode:               "on"
			archive_timeout:            "5min"
			dynamic_shared_memory_type: "posix"
			full_page_writes:           "on"
			log_destination:            "csvlog"
			log_directory:              "/controller/log"
			log_filename:               "postgres"
			log_rotation_age:           "0"
			log_rotation_size:          "0"
			log_truncate_on_rotation:   "false"
			logging_collector:          "on"
			shared_memory_type:         "mmap"
			shared_preload_libraries:   ""
			ssl_max_protocol_version:   "TLSv1.3"
			ssl_min_protocol_version:   "TLSv1.3"
			wal_level:                  "logical"
			wal_log_hints:              "on"
			wal_receiver_timeout:       "5s"
			wal_sender_timeout:         "5s"
		}

		rules: "clusters.\(Postgres.group)": Server
		rules: "databaseroles.\(Postgres.group)": Login

		let SPEC = "dyn(object).spec"
		let OLD = "dyn(oldObject).spec"

		// A name that is the superuser's, PostgreSQL's or the operator's.
		let Reserved = {of: string, out: "(\(of) in ['postgres', 'streaming_replica'] || \(of).startsWith('pg_') || \(of).startsWith('cnpg_'))"}

		// Saves is whether the servers of production projects are backed up.
		let Saves = Capabilities.backups.enabled
		let Server = #KindRules & {
			version: "v1"
			required: ["spec.storage.size", "spec.externalClusters[].plugin.name", "spec.externalClusters[].plugin.parameters.barmanObjectName", "spec.externalClusters[].plugin.parameters.serverName"]
			allowed: [
				"spec.description",
				"spec.enablePDB",
				"spec.imageName",
				"spec.primaryUpdateMethod",
				"spec.resources.limits.cpu",
				"spec.resources.limits.memory",
				"spec.resources.requests.cpu",
				"spec.resources.requests.memory",
				// A new, empty server.
				for F in ["builtinLocale", "dataChecksums", "database", "encoding", "icuLocale", "icuRules", "locale", "localeCType", "localeCollate", "localeProvider", "owner", "secret.name", "walSegmentSize"] {"spec.bootstrap.initdb.\(F)"},
				// One from a backup.
				for F in ["database", "owner", "secret.name", "source", "recoveryTarget"] {"spec.bootstrap.recovery.\(F)"},
				"spec.externalClusters[].name",
				if Saves for F in ["barmanObjectName", "serverName"] {"spec.plugins[].parameters.\(F)"},
				for F in ["dataDurability", "failoverQuorum", "maxStandbyNamesFromCluster", "method", "number"] {"spec.postgresql.synchronous.\(F)"},
			]
			keys: "spec.postgresql.parameters": parameters
			values: {
				"spec.logLevel": ["error", "warning", "info", "debug"]
				"spec.externalClusters[].plugin.name": [Backups.plugin]
				"spec.externalClusters[].plugin.enabled": [true]
				"spec.externalClusters[].plugin.isWALArchiver": [false]
				// The platform adds it in production (project-backups.cue).
				if Saves {
					"spec.plugins[].name": [Backups.plugin]
					"spec.plugins[].enabled": [true]
					// The definition fills in false, which the check below refuses.
					"spec.plugins[].isWALArchiver": [true, false]
				}
				// Without it a client may connect with no TLS. Each other line could
				// let one in with no password, as the superuser too.
				"spec.postgresql.pg_hba[]": ["hostnossl all all all reject"]

				// What the definition and the webhook fill in.
				"spec.affinity.podAntiAffinityType": ["preferred"]
				"spec.enableSuperuserAccess": [false]
				"spec.maxSyncReplicas": [0]
				"spec.minSyncReplicas": [0]
				"spec.monitoring.customQueriesConfigMap[].name": ["cnpg-default-monitoring"]
				"spec.monitoring.customQueriesConfigMap[].key": ["queries"]
				"spec.monitoring.disableDefaultQueries": [false]
				"spec.monitoring.enablePodMonitor": [false]
				"spec.postgresGID": [26]
				"spec.postgresUID": [26]
				"spec.postgresql.syncReplicaElectionConstraint.enabled": [false]
				for K, V in fixed {"spec.postgresql.parameters.\(K)": [V]}
				"spec.primaryUpdateStrategy": ["unsupervised"]
				"spec.probes.liveness.isolationCheck.connectionTimeout": [1000]
				"spec.probes.liveness.isolationCheck.enabled": [true]
				"spec.probes.liveness.isolationCheck.requestTimeout": [1000]
				"spec.replicationSlots.highAvailability.enabled": [true]
				"spec.replicationSlots.highAvailability.slotPrefix": ["_cnpg_"]
				"spec.replicationSlots.synchronizeReplicas.enabled": [true]
				"spec.replicationSlots.updateInterval": [30]
				"spec.storage.resizeInUseVolumes": [true]
			}
			most: {
				"spec.instances":    3
				"spec.storage.size": size
				// How long an instance may take to start, to stop and to be
				// replaced, in seconds. A stop can hold a node's drain.
				"spec.failoverDelay":        3600
				"spec.smartShutdownTimeout": 180
				"spec.startDelay":           3600
				"spec.stopDelay":            1800
				"spec.switchoverDelay":      3600
			}
			// hibernation stops the server and keeps its data. reloadedAt has it
			// read its settings again.
			annotations: "cnpg.io": ["cnpg.io/hibernation", "cnpg.io/reloadedAt"]
			// The operator copies these to its pods, and one takes AppArmor's
			// profile off a container (pkg/specs/pods.go).
			annotations: "container.apparmor.security.beta.kubernetes.io": []
			labels: "cnpg.io": []
			// By this one the platform knows the server behind a Database.
			labels: "kro.run": []
			checks: [
				if Saves {_ProjectBackups.check},
				{
					let New = "\(SPEC).?imageName.orValue('')"
					expression: "\(New) == '\(image)' || (request.operation == 'UPDATE' && \(New) == \(OLD).?imageName.orValue(''))"
					message:    "spec.imageName is the platform's to choose: take it out, or write \(image)"
				},
				{
					// The budget keeps the one primary, so the drain of its node
					// would never end.
					expression: "\(SPEC).?instances.orValue(1) > 1 || !\(SPEC).?enablePDB.orValue(true)"
					message:    "spec.enablePDB has to be false with one instance, since the platform could not restart its node"
				},
				{
					let Owners = "['initdb', 'recovery'].map(b, \(SPEC).?bootstrap[?b][?'owner'].orValue(''))"
					expression: "!\(Owners).exists(o, \((Reserved & {of: "o"}).out))"
					message:    "the owner in spec.bootstrap may not be postgres, streaming_replica, or a name that begins with pg_ or cnpg_"
				},
				{
					let Names = "['initdb', 'recovery'].map(b, \(SPEC).?bootstrap[?b][?'database'].orValue(''))"
					expression: "!\(Names).exists(d, d in ['postgres', 'template0', 'template1'])"
					message:    "the database in spec.bootstrap may not be postgres, template0 or template1, which are the server's own"
				},
				{
					let From = "\(SPEC).?externalClusters.orValue([])"
					let Source = "\(SPEC).?bootstrap.?recovery.?source.orValue('')"
					expression: "\(SPEC).?bootstrap.?recovery.hasValue() ? (size(\(From)) == 1 && \(Source) != '' && \(From)[0].name == \(Source)) : size(\(From)) == 0"
					message:    "spec.externalClusters is for a restore alone: one entry, which spec.bootstrap.recovery.source names"
				},
				if Saves {_ProjectBackups.known},
				if Saves {_ProjectBackups.reached},
				{
					let Moment = "string(\(SPEC).?bootstrap.?recovery.?recoveryTarget.?targetTime.orValue(''))"
					expression: "\(Moment) == '' || \(Moment).matches('^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}([.][0-9]+)?(Z|[+-][0-9]{2}:[0-9]{2})$')"
					message:    "write spec.bootstrap.recovery.recoveryTarget.targetTime with its zone, such as 2026-12-24T09:30:00Z or 2026-12-24T01:30:00-08:00: without one it counts as UTC"
				},
				{
					expression: "!\(SPEC).?managed.hasValue()"
					message:    "take out spec.managed: write a DatabaseRole for each login"
				},
				{
					expression: "!\(SPEC).?bootstrap.?initdb.orValue({}).exists(k, k.startsWith('postInit'))"
					message:    "take out the SQL that runs after the start: your app makes its schema as the owner of the database"
				},
			]
			// The operator writes only the defaults of a new release, the platform's
			// kinds make their servers through KRO, and the program of the backups
			// has a policy of its own.
			exempt: [KRO.username, operator, if Saves {Capabilities.backups.user}]
		}

		let Login = #KindRules & {
			version: "v1"
			required: ["spec.cluster.name", "spec.name"]
			allowed: [
				"spec.cluster.name",
				"spec.comment",
				"spec.connectionLimit",
				"spec.createdb",
				"spec.databaseRoleReclaimPolicy",
				"spec.disablePassword",
				"spec.inherit",
				"spec.login",
				"spec.name",
				"spec.passwordSecret.name",
				"spec.validUntil",
			]
			values: {
				// Every other role of PostgreSQL's own reads the server's settings and
				// files, runs programs or ends another's sessions, and one of the
				// project's own could be the owner of the schema.
				"spec.inRoles[]": ["pg_read_all_data", "pg_write_all_data"]
				"spec.ensure": ["present"]
				"spec.superuser": [false]
				"spec.createrole": [false]
				"spec.replication": [false]
				"spec.bypassrls": [false]
			}
			annotations: "cnpg.io": []
			labels: "cnpg.io": []
			checks: [{
				// The definition says so too. This one holds if a release drops it.
				expression: "!\((Reserved & {of: "string(\(SPEC).?name.orValue(''))"}).out)"
				message:    "spec.name may not be postgres, streaming_replica, or a name that begins with pg_ or cnpg_"
			}]
		}
	}

	let O = ProjectCallers.operator
	operator: "system:serviceaccount:\(O.namespace):\(O.serviceAccount)"

	// objects are what the component adds: the rules and the roles.
	objects: #Resources
	if Postgres.enabled {
		let RULES = rules
		let ID = Postgres.capability
		let Offer = Cluster.providers.holosAPI.capabilities[ID]
		let Admission = #CapabilityAdmission & {
			"capability": ID
			contact:      Offer.contact
			resources:    Offer.resources
			"rules":      RULES
			exempt: [operator, if Capabilities.backups.enabled {Capabilities.backups.user}]
			makers: [KRO.username]
		}

		// The contract kinds name it too.
		editRole: Admission.roles.edit
		objects:  Admission.out

		// A project reads the backup plugin's stores, whose names a restore needs.
		// They name the Secret with the store's key, and do not have it.
		if Backups.enabled {
			objects: ClusterRole: "capability-\(Postgres.capability)-stores-view": {
				metadata: labels: {for K in ["admin", "edit", "view"] {"rbac.authorization.k8s.io/aggregate-to-\(K)": "true"}}
				rules: [{
					apiGroups: ["barmancloud.cnpg.io"]
					resources: ["objectstores"]
					verbs: ["get", "list", "watch"]
				}]
			}
		}
	}
}
