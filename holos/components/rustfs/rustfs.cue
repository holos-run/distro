package holos

import (
	"list"

	server "go.holos.run/distro/holos/rustfs"
)

// rustfs is RustFS standalone, one pod and one volume, the S3 store of the
// platform itself (interview Q12): Substrate's snapshots and Quay's blobs. Its S3 endpoint is the ClusterIP Service
// rustfs-svc.rustfs.svc:9000, path-style, region us-east-1; no route reaches
// it, or its console, from outside the cluster.
//
// RustFS is the rustfs chart at https://charts.rustfs.com, of the server's own
// version (Cluster.pins.rustfs), with the image pinned by tag on docker.io. The
// chart's standalone mode is a Deployment and one PersistentVolumeClaim; the
// Deployment tolerates no taint, so the control plane's NoSchedule taint keeps
// it on the workers. The namespace is in the mesh, like hello's: clients reach
// it through ztunnel, over HBONE from the mesh and in plaintext from outside.
//
// Every credential is generated in the cluster (#GeneratedSecret): rustfs-root,
// the root user RustFS starts with, and, on a cluster whose registry is quay,
// rustfs-quay, on one that names substrate, rustfs-substrate, and on one that
// runs the microVM class, rustfs-substrate-assets, an access key and a secret
// key for each consumer.
// The rustfs-register Job reads them all and registers the consumers' buckets,
// users and policies; it mints nothing. The consumers' copies, in
// their own namespaces, are made by the per-namespace stores, not here.
let Pins = Cluster.pins.rustfs

// Name is the namespace and the Helm release, so the chart names its objects
// rustfs, rustfs-svc and rustfs-data.
let Name = "rustfs"

// Endpoint is the S3 endpoint, the chart's Service: the release's full name,
// then -svc.
let Endpoint = "http://rustfs-svc.\(Name).svc:9000"

// Consumers are the buckets the Job registers, one per consumer, each with a
// user whose keys are Secret rustfs-<bucket> and a policy of the same name
// that allows that user to list, read, write and delete objects in that
// bucket and nothing else. quay is one on a cluster whose registry is quay
// (Quay.enabled), substrate one on a cluster that names it, and
// substrate-assets, the microVM class's assets, on a cluster that runs the
// class (Substrate.microvm): its key is the operator's, who stages the files
// from outside the cluster with it, and nothing in the cluster reads it.
// Projects' data and the backups of databases are not here, but in a store of
// their own (ObjectStorage, components/object-storage.cue).
let MicroVM = Substrate.microvm
let Consumers = [
	if Takes.substrate {"substrate"},
	if Quay.enabled {"quay"},
	if MicroVM.enabled {MicroVM.assets.bucket},
]

// ReadGrants are, for a bucket, the consumers whose users may list and read
// it too, and not write it: the substrate key reads the microVM assets, since
// atelet fetches them with it.
let ReadGrants = {
	if MicroVM.enabled {(MicroVM.assets.bucket): ["substrate"]}
}

// Listers are, for a bucket, the users that may list it and no more. The program
// of the static sites tells how much room a site takes in Substrate's bucket
// (Packages.actors, components/packages.cue).
let Listers = {
	if Takes.substrate && HolosAPI.staticSites.installed {(Substrate.snapshots.bucket): [Substrate.snapshots.lister]}
}

holos: spec: tasks: (#HelmTasks & {
	namespace: Name
	chart: {
		name:    "rustfs"
		version: Pins.version
		release: Name
		repository: {
			name: "rustfs"
			url:  "https://charts.rustfs.com"
		}
	}
	values: {
		// One pod, one volume. The chart's default is distributed, a
		// StatefulSet of four.
		mode: {
			standalone: enabled:  true
			distributed: enabled: false
		}
		replicaCount: 1

		image: {
			rustfs: {
				repository: "docker.io/rustfs/rustfs"
				tag:        Pins.version
			}
			// The init container only creates /data; its default tag is
			// stable, which moves.
			initImage: {
				repository: "docker.io/library/busybox"
				tag:        Pins.busybox
			}
		}

		// The root user is rustfs-root, below. Without existingSecret the
		// chart renders the keys into a Secret from its values, which would
		// put them in git.
		secret: existingSecret: "rustfs-root"

		config: rustfs: {
			// Logs go to stdout, not to a second volume. The chart's default,
			// /logs, claims one and sends the logs only there. RustFS treats
			// production as a reason to turn stdout off, so the environment
			// stays the chart's default, development.
			obs_log_directory: ""
			obs_environment:   "development"
			// Path-style requests only; the chart's default, stated.
			domains: ""
			region:  "us-east-1"
		}

		// RustFS checks GitHub for a newer release at startup and logs the
		// result. The version is pinned here, so it is off.
		extraEnv: [{name: "RUSTFS_CHECK_UPDATE", value: "false"}]

		// No Ingress: the cluster has none, and nothing outside it needs S3
		// yet. A route would go on the ingress Gateway.
		ingress: enabled: false

		// The volume is on the cluster's default class (Storage,
		// components/storage.cue), which the chart must be told by name:
		// ceph-rbd, replicated across the hosts and expandable in place,
		// where the cluster's storage is ceph. Argo CD neither prunes nor
		// deletes it: both classes reclaim with Delete, so removing or
		// renaming this component would otherwise drop every bucket. The
		// chart's helm.sh/resource-policy: keep only Helm reads.
		storageclass: {
			name:            Storage.defaultClass
			dataStorageSize: "50Gi"
			pvcAnnotations: data: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
		}

		// RustFS does not call the Kubernetes API.
		serviceAccount: automount: false

		podSecurityContext: seccompProfile: type: "RuntimeDefault"
		resources: {
			requests: {cpu: "100m", memory: "256Mi"}
			limits: memory: "2Gi"
		}
	}

	resources: #Resources & {
		Namespace: (Name): metadata: labels: Istio.ambient
	}

	// The consumers' buckets, users and policies (package rustfs).
	resources: (server.#Register & {
		name:       "rustfs-register"
		namespace:  Name
		endpoint:   Endpoint
		root:       "rustfs-root"
		image:      "docker.io/rustfs/rc:\(Pins.rc)"
		consumers:  Consumers
		prefix:     "rustfs-"
		readGrants: ReadGrants
		listers:    Listers
	}).resources

	// The root user, under the names RustFS reads.
	resources: (#GeneratedSecret & {
		name:      "rustfs-root"
		namespace: Name
		generator: spec: secretKeys: server.RootKeys
	}).resources

	// Each consumer's and each lister's access key and secret key. Both are 32
	// letters and digits; the access key is the user's name in RustFS.
	for C in list.Concat([Consumers, [for _, L in Listers for U in L {U}]]) {
		resources: (#GeneratedSecret & {
			name:      "rustfs-\(C)"
			namespace: Name
			generator: spec: secretKeys: ["access-key", "secret-key"]
		}).resources
	}
}).tasks
