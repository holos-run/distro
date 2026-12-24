package holos

// Clair is the scanner of the images in Quay, on a cluster that names clair
// (the From_Test_To_Production planning project): the names that the clair
// component shares with Quay, which sends it each image that is pushed and shows
// what it finds. Where its data comes from and how old it may be is
// #Cluster.clair (clusters.cue).
//
// Quay asks it over plain HTTP in the mesh, and Clair admits Quay's
// ServiceAccount alone, since a report says what is wrong with a private image.
// Everything else reads a scan from Quay, which shows it to whoever may read the
// image.
Clair: {
	enabled: Takes.clair

	namespace: "clair"
	name:      "clair"
	port:      6060
	url:       "http://\(name).\(namespace).svc.cluster.local:\(port)"
	labels: "app.kubernetes.io/name": name

	// database is its CloudNativePG cluster, database, owner and the owner's
	// Secret.
	database: {
		cluster: "clair-db"
		name:    "clair"
		owner:   "clair"
	}

	// The image and the database's, from the cluster's pin, which only a cluster
	// that names the component sets (clusters.cue): elsewhere they are left open,
	// and the component renders nothing.
	image?:      string
	postgresql?: string
	let P = Cluster.pins.clair
	if P != _|_ {
		image:      "quay.io/projectquay/clair:\(P.version)@\(P.digest)"
		postgresql: "ghcr.io/cloudnative-pg/postgresql:\(P.postgresql)"
	}

	// metric is when each source of its data was last good, as a Unix time, with
	// the source in the label updater. It is 0 for a source that never was. The
	// database serves it, from Clair's own table updater_status
	// (components/clair).
	metric: "cnpg_\(query)_last_success_timestamp_seconds"
	query:  "clair_updater"
}
