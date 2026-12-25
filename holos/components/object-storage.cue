package holos

// ObjectStorage is where the buckets of projects' data and the backups of
// databases are (#Cluster.objectStorage, clusters.cue; the Open_The_First_Set
// planning project). On a cluster that names data-store each of the two is there,
// in a RustFS of its own, unless the cluster names an endpoint somewhere else for
// it. That RustFS is apart from the rustfs component's, which holds Quay's images
// and the saved apps of Agent Substrate: data that fills it stops neither.
//
// A reader takes the endpoint from buckets or from backups, and never from the
// component, since the two may be apart.
ObjectStorage: {
	// own is the cluster's own store (components/data-store).
	own: {
		enabled:   Takes["data-store"]
		namespace: "data-store"
		service:   "\(namespace)-svc"
		port:      9000
		region:    "us-east-1"
	}

	// #Secret is the Secret that holds the keys of a bucket's user, access-key and
	// secret-key, in the store's namespace. data-store makes those of the buckets in
	// it. For a store somewhere else the platform team makes the bucket and the
	// Secret.
	#Secret: {
		bucket: string
		out:    "bucket-\(bucket)"
	}

	buckets: #Store & {in: Cluster.objectStorage.buckets}
	backups: #Store & {in: Cluster.objectStorage.backups}

	// #Store is one of the two, as the cluster says it (in).
	#Store: {
		in: _
		// inCluster is whether it is the cluster's own store.
		inCluster: (in & string) != _|_

		// endpoint is its URL, region the region to sign for, and addressing where
		// the bucket's name goes: path, or virtual for a host of the bucket's.
		endpoint:   string
		region:     string
		addressing: "path" | "virtual"
		// namespace is where the Secrets of its buckets are.
		namespace: string

		if inCluster {
			endpoint:   "http://\(ObjectStorage.own.service).\(ObjectStorage.own.namespace).svc.\(Cluster.network.dnsDomain):\(ObjectStorage.own.port)"
			region:     ObjectStorage.own.region
			addressing: "path"
			namespace:  ObjectStorage.own.namespace
		}
		if !inCluster {
			endpoint:   in.endpoint
			region:     in.region
			addressing: in.addressing
			namespace:  SecretsManager.platform.namespace
		}
	}
}
