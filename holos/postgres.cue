@extern(embed)
package holos

// _Postgres is what the capability postgres is, on every cluster that offers it:
// CloudNativePG's own Cluster and DatabaseRole, which a project writes itself
// (docs/upstream-kinds.md). It has the words that people and Claude read, the
// kinds, and how the Holos console lists them. A cluster adds who may use it
// (providers.holosAPI.capabilities, clusters.cue). What a project may write in
// each kind is in components/cloudnative-pg/postgres.cue: change the instructions with it.
//
// It has no form: both are contract kinds (Contracts), and the console has no
// form for one.
_Postgres: {
	displayName: "Postgres"
	description: "A PostgreSQL server of your own, with CloudNativePG's Cluster and DatabaseRole. A production project's is backed up. In any other project, keep only data that can be made again."
	category:    "data"

	instructions: _ @embed(file=postgres/SKILL.md, type=text)

	let GROUP = "postgresql.cnpg.io"
	resources: [
		{group: GROUP, resource: "clusters"},
		{group: GROUP, resource: "databaseroles"},
	]
	lists: [{
		group:    GROUP
		resource: "clusters"
		columns: [
			{label: "Name", path: "metadata.name"},
			{label: "State", path: "status.phase"},
			{label: "Instances", path: "spec.instances"},
			{label: "Ready", path: "status.readyInstances"},
			{label: "Size", path: "spec.storage.size"},
			{label: "Created", path: "metadata.creationTimestamp", format: "Time"},
		]
	}, {
		group:    GROUP
		resource: "databaseroles"
		columns: [
			{label: "Name", path: "metadata.name"},
			{label: "Login", path: "spec.name"},
			{label: "Server", path: "spec.cluster.name"},
			{label: "Applied", path: "status.applied"},
			{label: "Created", path: "metadata.creationTimestamp", format: "Time"},
		]
	}]
}

// _PostgresRestore is what the capability postgres-restore is: how a project brings
// its data back from the backups of _Postgres. It is words alone, and an entry of its own since
// the instructions of one capability have a limit, and since a program reads both the
// same way, over the connector too. A cluster offers it to the projects that have postgres, and
// only where it backs up the servers of production projects (#Cluster._postgresRestore). What
// admission refuses of a restore is in components/cloudnative-pg/project-backups.cue: change
// the instructions with it.
_PostgresRestore: {
	displayName: "Restore a Postgres"
	description: "Bring back a dropped table, deleted rows or a deleted server of a production project, from the backups of its PostgreSQL servers."
	category:    "data"

	instructions: _ @embed(file=postgres-restore/SKILL.md, type=text)
}
