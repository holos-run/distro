package holos

// holos-api is the Holos API, from the call of the metapackage in
// components/artifacts.cue.
if HolosAPI.enabled {
	holos: spec: tasks: _Artifacts.taskSets.api.spec.tasks
}
