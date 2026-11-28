package holos

// Storage names the cluster's StorageClasses and which is the default, by the
// arm its storage union takes (#Cluster.storage, clusters.cue): ceph-rbd,
// ceph-csi-rbd's, on a cluster whose storage is ceph, and local-path,
// local-path's, on one whose storage is localPath. Every component claims its
// volumes on the default class: most leave a claim's class out, and the API
// server fills in the default, and a chart that must name a class, as rustfs's
// does, names defaultClass, never a class of its own choosing.
Storage: {
	// classes are the StorageClasses' names, by the storage arm whose default
	// each is. local-path is on every cluster; ceph-rbd only where storage is
	// ceph, which alone takes ceph-csi-rbd (registry.cue).
	classes: {
		ceph:      "ceph-rbd"
		localPath: "local-path"
	}
	// defaultClass is the class annotated storageclass.kubernetes.io/is-default-class.
	defaultClass: classes[Cluster.variant.storage]
}
