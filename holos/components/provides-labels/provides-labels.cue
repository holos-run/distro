package holos

// provides-labels is the admission policies that label what a project makes
// with what it provides, such as provides.holos.run/postgres, and protect the
// labels (Provides, components/provides.cue). They are for the kinds of the map
// whose component the cluster takes. The labels on the kinds' definitions are
// in the components that install them.
holos: spec: tasks: (#ResourcesTasks & {
	resources: (#ProvidesPolicies & {kinds: Provides.taken}).out
}).tasks
