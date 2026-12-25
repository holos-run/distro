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
