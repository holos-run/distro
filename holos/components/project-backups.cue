package holos

// Capabilities.backups is the program capabilities-backups of
// holos-run/capabilities. It backs up each PostgreSQL server that a production
// project writes, with nothing for the project to set up (docs/production.md): a
// bucket and a login for each project, an ObjectStore and a daily copy for each
// Cluster, and the end of the backups of a server that is gone.
//
//   - namespace is its own, which no project may take (Projects.reserved). Nobody
//     reaches the program there: it serves its health and its metrics. Its Secrets
//     are the keys of the projects' buckets.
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
		resources: {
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
