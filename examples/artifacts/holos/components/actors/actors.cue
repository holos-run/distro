package holos

// actors is the program that runs the static sites, from the call of the metapackage in
// components/artifacts.cue.
if Takes.actors {
	holos: spec: tasks: {
		_Artifacts.taskSets.actors.spec.tasks

		// The key for the sizes of the saved sites.
		(#SnapshotsKeyTasks & {namespace: "actors"}).tasks
	}
}
