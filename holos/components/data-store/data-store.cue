package holos

import server "go.holos.run/distro/holos/rustfs"

// data-store is the object store of projects' data, on a cluster that names it: a
// second RustFS, one pod and one volume, for the buckets of the projects and the
// backups of databases (ObjectStorage, components/object-storage.cue). The rustfs
// component's store is apart from it, and keeps Quay's images and the saved apps of
// Agent Substrate. So data that fills this store stops no push and no app, and
// whoever holds this store's root user cannot open those.
//
// It is a release of its own too (Cluster.pins.dataStore): a size limit on a bucket
// needs RustFS 1.1.0 or later.
//
// The volume is on the cluster's default class. That is Ceph on a garage cluster: a
// volume has three copies, on the disks of three hosts, so the loss of a node or of
// one host's disk loses nothing, and the pod starts again on another node. A
// node's own disk would spare the disks that etcd is on, but a bucket would be
// lost with it, and local-path does not hold a volume to its size.
//
// The S3 endpoint is the ClusterIP Service, path-style, in plain HTTP, which the
// mesh encrypts between two meshed pods. No route leads to it. Every call needs a
// key, and the root user's also calls RustFS's admin API, on the same port. The
// web console is off.
//
// Every credential is generated in the cluster (#GeneratedSecret): data-store-root,
// and bucket-<bucket> for each bucket of a backup of the platform's own databases
// (Backups), which the Job data-store-register registers. The buckets of projects
// are not in Git: a controller makes them.
//
// To bump it, set the version and the digests of the pin, re-read the chart's
// values.yaml against the values here, and re-render.
let P = Cluster.pins.dataStore
let Own = ObjectStorage.own
let S = Cluster.objectStorage
let NS = Own.namespace
let Root = "\(NS)-root"

// Buckets are those that the Job registers.
let Buckets = [if ObjectStorage.backups.inCluster for B in Backups.buckets {B}]

// A cluster that names the component sets its pin (clusters.cue).
holos: spec: tasks: {if P != _|_ {(#HelmTasks & {
	namespace: NS
	chart: {
		name:    "rustfs"
		version: P.version
		release: NS
		repository: {
			name: "rustfs"
			url:  "https://charts.rustfs.com"
		}
	}
	values: {
		// The chart names every object after it: <name>, <name>-svc, <name>-data.
		fullnameOverride: NS

		mode: {
			standalone: enabled:  true
			distributed: enabled: false
		}
		replicaCount: 1

		image: {
			rustfs: {
				repository: "docker.io/rustfs/rustfs"
				tag:        "\(P.version)@\(P.digest)"
			}
			initImage: {
				repository: "docker.io/library/busybox"
				tag:        "\(P.busybox.version)@\(P.busybox.digest)"
			}
		}

		secret: existingSecret: Root

		// As the rustfs component's, which says why, but for the console.
		config: rustfs: {
			obs_log_directory: ""
			obs_environment:   "development"
			domains:           ""
			region:            Own.region
			console_enable:    "false"
		}
		extraEnv: [{name: "RUSTFS_CHECK_UPDATE", value: "false"}]
		ingress: enabled: false

		// Argo CD neither prunes nor deletes the volume, which holds every bucket.
		storageclass: {
			name:            Storage.defaultClass
			dataStorageSize: S.volumeSize
			pvcAnnotations: data: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
		}

		serviceAccount: automount: false
		podSecurityContext: seccompProfile: type: "RuntimeDefault"
		resources: {
			requests: {cpu: "100m", memory: "256Mi"}
			limits: memory: S.memory
		}
	}

	resources: #Resources & {
		Namespace: (NS): metadata: labels: Istio.ambient

		// The two alerts come long before the volume is full. A full store refuses
		// every write, and then a database that cannot send its log keeps it on its
		// own volume, and stops when that is full.
		if Monitoring.enabled {
			PrometheusRule: (NS): {
				metadata: namespace: NS
				spec: groups: [{
					name: NS
					let Volume = "{namespace=\"\(NS)\",persistentvolumeclaim=\"\(NS)-data\"}"
					let Used = "max(kubelet_volume_stats_used_bytes\(Volume) / kubelet_volume_stats_capacity_bytes\(Volume))"
					let What = "It holds projects' buckets and the backups of databases, and refuses every write when it is full. A database that cannot send its log then fills its own volume and stops. Find the bucket that keeps the most, or raise objectStorage.volumeSize (README.md, The store of projects' data)."
					rules: [{
						alert: "DataStoreFilling"
						expr:  "\(Used) > 0.7"
						for:   "15m"
						labels: {severity: "warning", namespace: NS}
						annotations: {
							summary:     "The store of projects' data fills."
							description: "The volume is {{ $value | humanizePercentage }} full. \(What)"
						}
					}, {
						alert: "DataStoreNearlyFull"
						expr:  "\(Used) > 0.85"
						for:   "5m"
						labels: {severity: "critical", namespace: NS}
						annotations: {
							summary:     "The store of projects' data is nearly full."
							description: "The volume is {{ $value | humanizePercentage }} full. \(What)"
						}
					}, {
						// The kubelet reports on a volume only while a pod uses it.
						alert: "DataStoreDown"
						expr:  "kube_deployment_status_replicas_available{namespace=\"\(NS)\",deployment=\"\(NS)\"} < 1 or absent(kubelet_volume_stats_used_bytes\(Volume))"
						for:   "10m"
						labels: {severity: "critical", namespace: NS}
						annotations: {
							summary:     "The store of projects' data is down."
							description: "It has no pod that is ready, or nothing says how full its volume is. Buckets cannot be read or written, and no backup is taken. A database keeps its log on its own volume until the store is back."
						}
					}]
				}]
			}
		}
	}

	if len(Buckets) > 0 {
		resources: (server.#Register & {
			name:      "\(NS)-register"
			namespace: NS
			endpoint:  "http://\(Own.service).\(NS).svc.\(Cluster.network.dnsDomain):\(Own.port)"
			root:      Root
			image:     "docker.io/rustfs/rc:\(P.rc.version)@\(P.rc.digest)"
			consumers: Buckets
			prefix: (ObjectStorage.#Secret & {bucket: ""}).out
		}).resources
	}

	// The root user, under the names RustFS reads.
	resources: (#GeneratedSecret & {
		name:      Root
		namespace: NS
		generator: spec: secretKeys: server.RootKeys
	}).resources

	// The keys of each bucket's user.
	for B in Buckets {
		resources: (#GeneratedSecret & {
			name: (ObjectStorage.#Secret & {bucket: B}).out
			namespace: NS
			generator: spec: secretKeys: ["access-key", "secret-key"]
		}).resources
	}
}).tasks
}}
