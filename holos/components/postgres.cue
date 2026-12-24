package holos

// Postgres is the capability postgres: a project writes CloudNativePG's Cluster,
// a PostgreSQL server, and DatabaseRole, a login on it, in its own namespace
// (docs/upstream-kinds.md). Every component's package has this file, so it holds
// only what more than one of them reads. The rules of what a project may write
// are in the package of the component that installs the kinds
// (cloudnative-pg/postgres.cue): here, each package would evaluate them again,
// and the vet of them all would need gigabytes more. What the capability is, for
// people and for Claude, is postgres.cue of the module's root with its SKILL.md.
Postgres: {
	// enabled is where the cluster offers the capability. Without the offer the
	// kinds have no rules, so no project may write them, from Git neither
	// (#ProjectKinds, manifests.cue).
	enabled: Cluster.providers.holosAPI.capabilities[capability] != _|_

	capability: "postgres"
	group:      "postgresql.cnpg.io"

	// editRole is the ClusterRole of the kinds for a project's owners and editors.
	editRole: "capability-\(capability)-edit"
}

// Both are contract kinds (Contracts, components/console-project-root.cue): in a
// project of the console its owners write them, also from a repository of theirs.
// Argo CD may, since the rules of the kinds hold it as they hold a person.
if Postgres.enabled {
	Contracts: {
		for KIND, R in {Cluster: "clusters", DatabaseRole: "databaseroles"} {
			(KIND): {
				group:     Postgres.group
				resource:  R
				adminRole: Postgres.editRole
				git:       true
			}
		}
	}
}
