package holos

import "strings"

// #SnapshotsKeyTasks copy the key that lists Agent Substrate's bucket, for the sizes of
// the static sites, and reads no object. The component rustfs makes the key in its own
// namespace (Substrate.snapshots.lister), and the package actors reads the copy, which
// has the same name (Packages.actors.substrate.storage). The component that takes the
// package adds them beside the package's own tasks:
//
//	holos: spec: tasks: {
//		_Artifacts.taskSets.actors.spec.tasks
//		(#SnapshotsKeyTasks & {namespace: "actors"}).tasks
//	}
//
// Each object is a file of its own in the component's directory, beside the files of
// the package: Argo CD reads no directory below it.
#SnapshotsKeyTasks: {
	// namespace is the program's.
	namespace: string

	let Namespace = namespace
	let Store = "rustfs"
	let Key = "rustfs-\(Substrate.snapshots.lister)"

	resources: (#ScopedSecretStore & {
		name:      Store
		namespace: Namespace
		source:    "rustfs"
		secrets:   [Key]
	}).resources
	resources: ExternalSecret: (Key): {
		metadata: namespace: Namespace
		spec: {
			refreshInterval: "1h"
			secretStoreRef:  {kind: "SecretStore", name: Store}
			target: creationPolicy: "Owner"
			dataFrom: [{extract: key: Key}]
		}
	}

	let Resources = resources
	tasks: {
		for K, Objects in Resources for N, Object in Objects {
			let Task = "snapshots-key-\(strings.ToLower(K))-\(N)"
			(Task): {
				kind:   "Resources"
				output: "\(Task).yaml"
				"resources": (K): (N): Object
			}
			"\(Task)-deploy": {
				kind:   "Artifact"
				inputs: ["\(Task).yaml"]
				artifact: path: "\(OutputDir)/\(Task).yaml"
			}
		}
	}
}
