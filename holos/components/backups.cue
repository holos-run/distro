package holos

// Backups is how the platform backs up a PostgreSQL, of its own (the
// Temporal_And_Events planning project) and of a production project
// (project-backups.cue): the Barman Cloud plugin
// (components/barman-cloud) sends the log of the database all the time, and a
// full copy of it once a day, to a bucket. From the two, the database comes back
// as it was at any moment since the oldest full copy that is kept.
//
// A component renders #PostgresBackup beside its Cluster and puts cluster, below,
// into the Cluster's spec.
Backups: {
	enabled: Takes["barman-cloud"]

	// plugin is the plugin's name in a Cluster.
	plugin: "barman-cloud.cloudnative-pg.io"

	// store is where the buckets are (ObjectStorage, components/object-storage.cue):
	// the cluster's own data-store, or a store somewhere else. A copy in the same
	// cluster brings back what a person or a program broke, and is lost with the
	// cluster.
	store: ObjectStorage.backups

	// spec is what every ObjectStore has, but for its path, its keys and its days.
	spec: {
		configuration: {
			endpointURL:       store.endpoint
			s3AddressingStyle: store.addressing
			// One file at a time: data-store's volume is on the disks that also
			// hold the control plane's etcd, on a cluster whose storage is ceph.
			wal: {compression: "gzip", maxParallel: 1}
			data: {compression: "gzip", jobs: 1}
		}
		instanceSidecarConfiguration: {
			env: [{name: "AWS_DEFAULT_REGION", value: store.region}]
			resources: {
				requests: {cpu: "10m", memory: "64Mi"}
				limits: memory: "512Mi"
			}
		}
	}

	// buckets are those of the platform's own databases, each with a user that
	// opens it alone and whose keys are a Secret (ObjectStorage.#Secret). data-store
	// makes them where the backups are in it.
	buckets: [if enabled for _, T in Temporals if T.taken if T.projects {T.database.backup.bucket}]
}

// #PostgresBackup is what backs up one database: the bucket's keys, copied into
// its namespace, the ObjectStore, and the ScheduledBackup, which takes the first
// full copy at once.
//
// A Cluster writes to a path of the bucket that has its own name. The plugin
// refuses a path that another Cluster has written to, also one that had the same
// name, and says so only in the condition ContinuousArchiving. So a Cluster that
// takes the place of another has a new name.
#PostgresBackup: {
	namespace: string
	// store is the ObjectStore's name, bucket its bucket, and cluster the
	// Cluster's name.
	store:   string
	bucket:  string
	cluster: string
	// retentionDays is how far back the database can go. The plugin deletes what
	// is older, and only while a Cluster that wrote it runs.
	retentionDays: int & >=1
	// schedule is when the full copy is taken, as CloudNativePG writes it: with
	// the seconds first, in UTC.
	schedule: string | *"0 0 10 * * *"
	// restore is the Cluster that this one is made from, and the moment, or null.
	restore: *null | {cluster: string, moment?: string}

	let Namespace = namespace
	let Store = store
	let Keys = (ObjectStorage.#Secret & {"bucket": bucket}).out
	let SecretStoreName = "backup-store"
	let ClusterName = cluster
	let Restore = restore
	let Wave = "argocd.argoproj.io/sync-wave"
	let Keep = {
		"argocd.argoproj.io/sync-options":    "Prune=false,Delete=false"
		"argocd.argoproj.io/compare-options": "IgnoreExtraneous"
	}

	// plugins and externalClusters are for the Cluster's spec. enabled is the
	// kind's default, stated: Argo CD compares a list whole.
	plugins: [{
		name:          Backups.plugin
		enabled:       true
		isWALArchiver: true
		parameters: {barmanObjectName: Store, serverName: ClusterName}
	}]
	externalClusters: [if Restore != null {
		name: Restore.cluster
		plugin: {
			name:          Backups.plugin
			enabled:       true
			isWALArchiver: false
			parameters: {barmanObjectName: Store, serverName: Restore.cluster}
		}
	}]

	// The objects come before the Cluster, whose sync wave is -1: one whose
	// ObjectStore is missing waits, and is not tried again.
	resources: #Resources & {
		ExternalSecret: (Keys): {
			metadata: {
				namespace: Namespace
				annotations: (Wave): "-2"
			}
			spec: {
				refreshInterval: "1h"
				secretStoreRef: {kind: "SecretStore", name: SecretStoreName}
				target: creationPolicy: "Owner"
				dataFrom: [{extract: key: Keys}]
			}
		}
		ObjectStore: (Store): {
			metadata: {
				namespace: Namespace
				annotations: Keep & {(Wave): "-2"}
			}
			spec: Backups.spec & {
				retentionPolicy: "\(retentionDays)d"
				configuration: {
					destinationPath: "s3://\(bucket)/"
					s3Credentials: {
						accessKeyId: {name: Keys, key: "access-key"}
						secretAccessKey: {name: Keys, key: "secret-key"}
					}
				}
			}
		}
		ScheduledBackup: (ClusterName): {
			metadata: {
				namespace: Namespace
				annotations: (Wave): "0"
			}
			spec: {
				"schedule":           schedule
				immediate:            true
				backupOwnerReference: "cluster"
				cluster: name: ClusterName
				method: "plugin"
				pluginConfiguration: name: Backups.plugin
			}
		}
	}

	// The store the keys are copied through may read them alone.
	let Scoped = (#ScopedSecretStore & {
		name:        SecretStoreName
		"namespace": Namespace
		source:      Backups.store.namespace
		secrets: [Keys]
	}).resources
	resources: Scoped
	resources: {
		for KIND, OBJECTS in Scoped for NAME, _ in OBJECTS {
			(KIND): (NAME): metadata: annotations: (Wave): "-3"
		}
	}

	// alerts are the rules that say that the database could not be brought back.
	alerts: [{
		alert: "BackupOld"
		// 0 is a Cluster with no full copy.
		expr: "time() - max by (namespace) (barman_cloud_cloudnative_pg_io_last_available_backup_timestamp{namespace=\"\(Namespace)\"}) > 36 * 3600 or absent(barman_cloud_cloudnative_pg_io_last_available_backup_timestamp{namespace=\"\(Namespace)\"})"
		for:  "2h"
		labels: {severity: "warning", namespace: Namespace}
		annotations: {
			summary:     "A database has no full copy of the last 36 hours."
			description: "The database of \(Namespace) takes a full copy each day, and the last good one is older than 36 hours, or there is none. Read the Backup objects in the namespace."
		}
	}, {
		alert: "BackupLogNotArchived"
		expr:  "max by (namespace) (cnpg_pg_stat_archiver_last_failed_time{namespace=\"\(Namespace)\"} > cnpg_pg_stat_archiver_last_archived_time{namespace=\"\(Namespace)\"})"
		for:   "15m"
		labels: {severity: "critical", namespace: Namespace}
		annotations: {
			summary:     "The log of a database does not reach its bucket."
			description: "The database of \(Namespace) keeps its log on its own volume until the bucket takes it. What changes now cannot be restored, and the database stops when the volume is full. Read the Cluster's condition ContinuousArchiving."
		}
	}]
}
