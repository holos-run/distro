package holos

import "list"

// Warnings are the sentences that the render prints (render.sh, cmd/render) and goes
// on: what the platform allows and a person should know of.
Warnings: list.Concat([Harnesses.warnings, ClusterWarnings])

// ClusterWarnings are those of the clusters' data (clusters.cue).
ClusterWarnings: [
	// A production cluster of this kind is refused (#Cluster._objectStorage).
	for NAME, C in clusters if C._ownBackups {
		"\(NAME) keeps its backups in the cluster itself, in data-store, so they are lost with it. That is for development. A production cluster names a store somewhere else in objectStorage.backups (clusters.cue)."
	},
]
