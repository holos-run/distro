package holos

// static-sites is the kind StaticSite, from the call of the metapackage in
// components/artifacts.cue.
if Takes["static-sites"] {
	holos: spec: tasks: _Artifacts.taskSets."static-sites".spec.tasks
}
