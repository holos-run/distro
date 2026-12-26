package holos

// Capabilities.backups is the program capabilities-backups of
// holos-run/capabilities. It backs up each PostgreSQL server that a production
// project writes, with nothing for the project to set up (docs/production.md): a
// bucket and a login for each project, an ObjectStore and a daily copy for each
// Cluster, and the end of the backups of a server that is gone.
//
//   - namespace is its own, which no project may take (Projects.reserved). The
//     platform's Prometheus alone reaches the program there, for its metrics. Its
//     Secrets are the keys of the projects' buckets.
//   - state is what the metrics say of each server, and wrong are the two things that
//     an alert is for. The platform team has them (resources, below) and so has the
//     project (components/prometheus-projects/alerts.cue).
//   - settings is the file that it reads on each look, so a change needs no restart.
//   - resources are its rights. The site's own component capabilities renders them
//     beside the program (docs/sites.md). What RBAC cannot say, and the plugin in each
//     Cluster, are admission policies of components/cloudnative-pg/project-backups.cue.
//
// The server behind a Database is not backed up.
Capabilities: {
	let Enabled = Capabilities.enabled
	let Registry = Capabilities.registry
	backups: {
		// needed is whether a project could have a server that has to be backed up.
		// The component cloudnative-pg refuses a cluster where it is true and enabled
		// is not.
		needed: Production.enabled && Postgres.enabled
		enabled: [if Enabled if needed if Backups.enabled {Cluster.pins.capabilities.backups != _|_}, false][0]

		name:      "capabilities-backups"
		namespace: name
		user:      "system:serviceaccount:\(namespace):\(name)"
		// labels are its pods'.
		labels: app: name
		metricsPort: 9090

		if enabled {
			let B = Cluster.pins.capabilities.backups
			image: "\(Quay.host)/\(Registry.org)/\(Registry.repositories.backups):\(B.version)@\(B.digest)"
		}

		// login is the Secret of the bucket's keys in each project, and annotation what
		// the program writes on a Cluster, or the start of it. storeSuffix comes after a
		// Cluster's name in the name of its ObjectStore.
		login:       "postgres-backups"
		annotation:  "holos.run/backup"
		storeSuffix: "-backup"

		// state are the program's metrics, by what they say: since when a server should
		// be backed up, when the last full copy ended well that is in the bucket, or 0,
		// whether its log gets there, and whether the last look at a project failed. All
		// but the last have a series for each server of a production project, also for
		// one whose backup never started.
		state: {
			since:    "postgres_backup_due_since_timestamp_seconds"
			copied:   "postgres_backup_last_full_copy_timestamp_seconds"
			archived: "postgres_backup_log_archived"
			failed:   "postgres_backup_look_failed"
		}

		// wrong are the expressions of the alerts, by the label that has the project. A
		// copy is made each day, at a minute of its own, so the next one may be an hour
		// or two late. A new server has its first one within minutes.
		wrong: {
			by: string | *"namespace"
			let Of = {in: string, is: string, out: "\(is) by (\(by), server) (\(in))"}
			let Last = (Of & {in: state.copied, is: "max"}).out
			let Since = (Of & {in: state.since, is: "max"}).out
			noCopy: "time() - (\(Last) > 0) > \(copyHours) * 3600 or time() - \(Since) > 3600 and \(Last) == 0"
			noLog:  "\((Of & {in: state.archived, is: "min"}).out) == 0"
		}
		copyHours: 26

		// root is the Secret with the root user of the cluster's own store.
		root: {
			namespace: ObjectStorage.own.namespace
			"name":    "\(namespace)-root"
			accessKey: "RUSTFS_ACCESS_KEY"
			secretKey: "RUSTFS_SECRET_KEY"
		}

		settings: {
			Cluster.databaseBackups
			productionLabel: Production.label
			plugin:          Backups.plugin
			region:          Backups.store.region
			store:           Backups.spec
			if Backups.store.inCluster {"root": root}
		}

		let NAME = name
		let NAMESPACE = namespace
		let LOGIN = login
		let ROOT = root
		let STATE = state
		let WRONG = wrong & {by: "namespace"}
		let HOURS = copyHours
		resources: {
			if Monitoring.enabled {
				// Prometheus is outside the mesh and has no name there, so the
				// NetworkPolicy says which pods it is.
				AuthorizationPolicy: (NAME): {
					metadata: "namespace": NAMESPACE
					spec: {
						action: "ALLOW"
						rules: [{
							from: [{source: notPrincipals: ["*"]}]
							to: [{operation: ports: ["\(metricsPort)"]}]
						}]
					}
				}
				NetworkPolicy: (NAME): {
					metadata: "namespace": NAMESPACE
					spec: {
						podSelector: matchLabels: labels
						policyTypes: ["Ingress"]
						ingress: [{
							from: [{
								namespaceSelector: matchLabels: "kubernetes.io/metadata.name": Monitoring.namespace
								podSelector: matchLabels: "app.kubernetes.io/name":            "prometheus"
							}]
							ports: [{protocol: "TCP", port: metricsPort}]
						}]
					}
				}
				PodMonitor: (NAME): {
					metadata: "namespace": NAMESPACE
					spec: {
						selector: matchLabels: labels
						// The namespace in the program's own series is the project.
						podMetricsEndpoints: [{port: "metrics", interval: "60s", honorLabels: true}]
					}
				}
				PrometheusRule: (NAME): {
					metadata: "namespace": NAMESPACE
					spec: groups: [{
						"name": NAME
						rules: [{
							alert: "ProjectBackupMissing"
							expr:  WRONG.noCopy
							for:   "10m"
							"labels": severity: "warning"
							annotations: {
								summary:     "A production database has no new full copy."
								description: "The server {{ $labels.server }} of the project {{ $labels.namespace }} has no full copy of the last \(HOURS) hours in its bucket, or never had one. Read the events and the Backup objects of the project, and the log of \(NAME)."
							}
						}, {
							alert: "ProjectBackupLogNotArchived"
							expr:  WRONG.noLog
							for:   "15m"
							"labels": severity: "critical"
							annotations: {
								summary:     "The log of a production database does not reach its bucket."
								description: "The server {{ $labels.server }} of the project {{ $labels.namespace }} keeps its log on its own volume until the bucket takes it. What changes now cannot be restored, and the server stops when the volume is full. Read the condition ContinuousArchiving of the Cluster."
							}
						}, {
							alert: "ProjectBackupLookFailed"
							expr:  "max by (namespace) (\(STATE.failed)) == 1"
							for:   "30m"
							"labels": severity: "warning"
							annotations: {
								summary:     "The backups of a project are not in order."
								description: "\(NAME) could not look after the backups of the project {{ $labels.namespace }} for 30 minutes. Its log says why."
							}
						}, {
							// Without it no other alert here can fire.
							alert: "ProjectBackupsDown"
							expr:  "absent(up{job=\"\(NAMESPACE)/\(NAME)\"} == 1)"
							for:   "15m"
							"labels": severity: "warning"
							annotations: {
								summary:     "Nobody looks after the backups of the projects."
								description: "\(NAME) has not answered for 15 minutes. Databases that are backed up go on, but a new one is not, and no alert on a backup can fire."
							}
						}]
					}]
				}
			}

			let RBAC = "rbac.authorization.k8s.io"
			let Subjects = [{kind: "ServiceAccount", "name": NAME, "namespace": NAMESPACE}]

			ClusterRole: (NAME): rules: [
				{apiGroups: [""], "resources": ["namespaces"], verbs: ["get", "list", "watch"]},
				{apiGroups: [""], "resources": ["pods", "resourcequotas"], verbs: ["list"]},
				// It writes the login by a patch that names it, and cannot read it.
				{apiGroups: [""], "resources": ["secrets"], resourceNames: [LOGIN], verbs: ["create", "patch", "delete"]},
				{apiGroups: ["postgresql.cnpg.io"], "resources": ["clusters"], verbs: ["get", "list", "watch", "patch"]},
				{apiGroups: ["postgresql.cnpg.io"], "resources": ["scheduledbackups"], verbs: ["create", "patch", "delete"]},
				{apiGroups: ["postgresql.cnpg.io"], "resources": ["backups"], verbs: ["list", "create", "delete"]},
				{apiGroups: ["barmancloud.cnpg.io"], "resources": ["objectstores"], verbs: ["get", "list", "watch", "create", "patch", "delete"]},
				{apiGroups: ["barmancloud.cnpg.io"], "resources": ["objectstores/status"], verbs: ["patch"]},
				{apiGroups: ["", "events.k8s.io"], "resources": ["events"], verbs: ["create", "patch"]},
			]
			ClusterRoleBinding: (NAME): {
				roleRef: {apiGroup: RBAC, kind: "ClusterRole", "name": NAME}
				subjects: Subjects
			}
			Role: (NAME): {
				metadata: "namespace": NAMESPACE
				rules: [
					{apiGroups: [""], "resources": ["secrets"], verbs: ["get", "list", "watch", "create", "patch", "delete"]},
					{apiGroups: ["coordination.k8s.io"], "resources": ["leases"], verbs: ["get", "create", "update"]},
				]
			}
			RoleBinding: (NAME): {
				metadata: "namespace": NAMESPACE
				roleRef: {apiGroup: RBAC, kind: "Role", "name": NAME}
				subjects: Subjects
			}
			if Backups.store.inCluster {
				Role: "\(NAME)-root": {
					metadata: "namespace": ROOT.namespace
					rules: [{apiGroups: [""], "resources": ["secrets"], resourceNames: [ROOT.name], verbs: ["get"]}]
				}
				RoleBinding: "\(NAME)-root": {
					metadata: "namespace": ROOT.namespace
					roleRef: {apiGroup: RBAC, kind: "Role", "name": "\(NAME)-root"}
					subjects: Subjects
				}
			}
		}
	}
}
