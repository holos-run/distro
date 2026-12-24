package holos

// restore-room is the admission policies that keep the room in each project's
// quota that is for one restore of a database (#RestoreRoom,
// components/restore-room.cue). The quotas themselves are the project's, of
// the project and the console-project-root components.
holos: spec: tasks: (#ResourcesTasks & {
	resources: (#RestoreRoom & {containerDefaults: Cluster.claimQuota.containerDefaults}).out
}).tasks
