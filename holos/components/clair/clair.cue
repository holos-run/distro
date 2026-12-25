package holos

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/yaml"
	"list"
	"strings"
)

// clair scans the images in Quay for known flaws (Clair, components/clair.cue):
// one Clair, which indexes an image, imports what is known of flaws and matches
// the two, and its own one-instance CloudNativePG cluster. Quay sends it each
// image and asks it for the report (components/quay).
//
// Clair rebuilds its data from its sources and the images in Quay, so nothing
// here is backed up. For that reason its volume is on a node's own disk,
// local-path, on every cluster, and not on the default class: its first import
// writes gigabytes for a quarter of an hour, and on the Ceph disks that also hold
// the control plane's etcd it held etcd's writes up for seconds. When the node is
// lost, so is the volume, and README.md, Clair, says how to start again.
//
// Quay's ServiceAccount alone reaches it, by mesh identity. It needs the
// internet for the sources of its data, unless the cluster imports them from a
// file (Cluster.clair.updates).
let C = Clair
let NS = C.namespace
let DB = C.database
let S = Cluster.clair
let Offline = S.updates == "import"

// CAMount is where Clair's image looks for more roots, in SSL_CERT_DIR. It
// fetches an image's layers from Quay's public name, whose certificate may be
// the private CA's.
let CAMount = "/var/run/certs"

// Conn is the database without the password, which pgx reads from PGPASSWORD. A
// pool is as big as the node's CPU count unless told, and the import stops for
// good with a pool of four.
let Conn = "host=\(DB.cluster)-rw port=5432 dbname=\(DB.name) user=\(DB.owner) sslmode=require pool_max_conns=20"
let Self = "localhost:\(C.port)"

// NoRedHat is an empty map of Red Hat's repositories. Clair fetches the map at
// its start and cannot index any image without one, Red Hat's or not. Only
// Red Hat's own source, rhel-vex, has a use for the real one.
let NoRedHat = "/config/no-red-hat.json"
let RedHat = list.Contains(S.sources, "rhel-vex")

let Config = yaml.Marshal({
	http_listen_addr:   ":\(C.port)"
	introspection_addr: ":8089"
	// An import logs thousands of warnings.
	log_level: "error"
	indexer: {
		connstring:             Conn
		migrations:             true
		scanlock_retry:         10
		layer_scan_concurrency: 5
		// Clair asks Maven Central about each jar that does not say what it is,
		// by its hash. What is in an image is nobody else's to know.
		scanner: package: java: disable_api: true
		if !RedHat {
			scanner: repo: "rhel-repository-scanner": repo2cpe_mapping_file:  NoRedHat
			scanner: package: rhel_containerscanner: name2repos_mapping_file: NoRedHat
		}

		// No call to a public address.
		if Offline {
			airgap: true
		}
	}
	matcher: {
		connstring:   Conn
		migrations:   true
		indexer_addr: Self
		// It keeps the last two imports of each source, the least it can.
		update_retention: 2
		if Offline {
			disable_updaters: true
		}
	}
	// Clair does not run without the notifier's settings. Quay takes no
	// notification from it (FEATURE_SECURITY_NOTIFICATIONS).
	notifier: {
		connstring:   Conn
		migrations:   true
		indexer_addr: Self
		matcher_addr: Self
	}
	updaters: sets: S.sources
	metrics: name:  "prometheus"
})

// Queries is what the database's exporter reads for Clair.metric. The table is
// Clair's, which makes it at its first start.
let Queries = yaml.Marshal({
	(C.query): {
		query: """
			SELECT updater_name AS updater,
			  coalesce(extract(epoch FROM last_success), 0) AS last_success_timestamp_seconds,
			  coalesce(last_run_succeeded, false)::int AS last_run_succeeded
			FROM public.updater_status
			"""
		predicate_query: "SELECT to_regclass('public.updater_status') IS NOT NULL"
		target_databases: [DB.name]
		metrics: [
			{updater: {usage: "LABEL", description: "The source of the data"}},
			{last_success_timestamp_seconds: {usage: "GAUGE", description: "When the source was last good, as a Unix time, or 0"}},
			{last_run_succeeded: {usage: "GAUGE", description: "Whether the last import of the source ended well"}},
		]
	}
})

// AwayFromQuay keeps a pod off Quay's node where another has room, since an
// import takes two CPUs for a quarter of an hour.
let AwayFromQuay = [{
	weight: 100
	podAffinityTerm: {
		topologyKey: "kubernetes.io/hostname"
		namespaces: [Quay.namespace]
		labelSelector: matchLabels: "app.kubernetes.io/name": Quay.name
	}
}]

// A cluster that names the component sets its pin (clusters.cue).
holos: spec: tasks: {if Cluster.pins.clair != _|_ {(#ResourcesTasks & {
	resources: {
		Namespace: (NS): metadata: labels: Istio.ambient & {"pod-security.kubernetes.io/enforce": "restricted"}

		ServiceAccount: (C.name): metadata: namespace: NS

		Cluster: (DB.cluster): {
			metadata: namespace: NS
			spec: {
				instances: 1
				enablePDB: false
				imageName: C.postgresql
				storage: {
					size:         S.volumeSize
					storageClass: Storage.classes.localPath
				}
				affinity: additionalPodAntiAffinity: preferredDuringSchedulingIgnoredDuringExecution: AwayFromQuay
				postgresql: parameters: {
					// A report on a large image took 214 s with the default, 4,
					// and 29 s with this. Quay gives up after 30 s.
					random_page_cost: "1.1"
					shared_buffers:   "512MB"
					jit:              "off"
				}
				bootstrap: initdb: {
					database: DB.name
					owner:    DB.owner
					secret: name: DB.cluster
					postInitApplicationSQL: [
						"CREATE EXTENSION IF NOT EXISTS \"uuid-ossp\"",
						// The exporter reads Clair's tables as this role.
						"ALTER DEFAULT PRIVILEGES FOR ROLE \(DB.owner) IN SCHEMA public GRANT SELECT ON TABLES TO pg_monitor",
					]
				}
				monitoring: customQueriesConfigMap: [{name: "\(DB.cluster)-queries", key: "queries"}]
				resources: {
					requests: {cpu: "100m", memory: "1Gi"}
					limits: memory: "2Gi"
				}
			}
		}

		ConfigMap: "\(DB.cluster)-queries": {
			metadata: {
				namespace: NS
				// The operator reads the ConfigMap again when it changes.
				labels: "cnpg.io/reload": ""
			}
			data: queries: Queries
		}

		ConfigMap: (C.name): {
			metadata: namespace:     NS
			data: "config.yaml":     Config
			data: "no-red-hat.json": "{\"data\":{}}"
		}

		Deployment: (C.name): {
			metadata: {
				namespace: NS
				labels:    C.labels
				// After the database, without which Clair ends at once.
				annotations: "argocd.argoproj.io/sync-wave": "1"
			}
			spec: {
				replicas: 1
				// Two at once would take twice the memory.
				strategy: type:        "Recreate"
				selector: matchLabels: C.labels
				template: {
					metadata: {
						labels: C.labels
						annotations: "holos.run/config-hash": strings.SliceRunes(hex.Encode(sha256.Sum256(Config)), 0, 8)
					}
					spec: {
						serviceAccountName:           C.name
						automountServiceAccountToken: false
						affinity: podAntiAffinity: preferredDuringSchedulingIgnoredDuringExecution: AwayFromQuay
						securityContext: {
							runAsNonRoot: true
							runAsUser:    65532
							runAsGroup:   65532
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  C.name
							image: C.image
							// It ends every six hours, and the kubelet starts it
							// again. Clair reads the languages' sources once in its
							// life, as long as OSV's list of them stays the same, and
							// one that fails then, as Python's did in marina's first
							// import, is not tried again.
							if !Offline {
								command: ["/usr/bin/timeout", "--preserve-status", "6h", "/usr/bin/clair"]
							}
							env: [
								{name: "CLAIR_CONF", value: "/config/config.yaml"},
								{name: "CLAIR_MODE", value: "combo"},
								// Clair sizes its work from it. It sets no
								// GOMEMLIMIT: Clair writes over it with 95% of the
								// container's limit.
								{name: "GOMAXPROCS", value: "2"},
								// It writes layers to /var/tmp unless told.
								{name: "TMPDIR", value: "/tmp"},
								{name: "PGPASSWORD", valueFrom: secretKeyRef: {name: DB.cluster, key: "password"}},
							]
							ports: [
								{name: "http", containerPort: C.port},
								{name: "introspection", containerPort: 8089},
							]
							// It is ready once it has migrated its database.
							startupProbe: {
								httpGet: {path: "/readyz", port: "introspection"}
								periodSeconds:    10
								failureThreshold: 60
								timeoutSeconds:   5
							}
							readinessProbe: {
								httpGet: {path: "/readyz", port: "introspection"}
								timeoutSeconds: 5
							}
							// An import can keep it from answering for a while.
							livenessProbe: {
								httpGet: {path: "/healthz", port: "introspection"}
								timeoutSeconds:   10
								failureThreshold: 12
							}
							resources: {
								requests: {cpu: "250m", memory: S.memory.request}
								limits: memory: S.memory.limit
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
							volumeMounts: [
								{name: "config", mountPath: "/config", readOnly: true},
								{name: "private-ca", mountPath: CAMount, readOnly: true},
								{name: "tmp", mountPath: "/tmp"},
							]
						}]
						volumes: [
							{name: "config", configMap: name: C.name},
							{name: "private-ca", configMap: {
								name: PrivateCA.bundle
								items: [{key: PrivateCA.bundleKey, path: "private-ca.crt"}]
							}},
							// The layers of the images it indexes, and the sources
							// it imports.
							{name: "tmp", emptyDir: {}},
						]
					}
				}
			}
		}

		Service: (C.name): {
			metadata: {
				namespace: NS
				labels:    C.labels
			}
			spec: {
				selector: C.labels
				ports: [{name: "http", port: C.port, targetPort: "http"}]
			}
		}

		// How old the data of each source is, for the program that decides if a scan
		// can be believed (Capabilities.signer). It says nothing about an image.
		if Capabilities.signer.enabled {
			let A = Capabilities.signer.ages
			Service: (A.service): {
				metadata: {
					namespace: NS
					labels: C.labels & {"app.kubernetes.io/component": "ages"}
				}
				spec: {
					selector: {"cnpg.io/cluster": DB.cluster, "cnpg.io/podRole": "instance"}
					ports: [{name: "metrics", port: A.port, targetPort: "metrics"}]
				}
			}
		}

		// ztunnel checks it. The kubelet's probes bypass ztunnel.
		AuthorizationPolicy: (C.name): {
			metadata: namespace: NS
			spec: {
				selector: matchLabels: C.labels
				action: "ALLOW"
				rules: [{
					from: [{source: principals: ["\(Istio.trustDomain)/ns/\(Quay.namespace)/sa/\(Quay.name)"]}]
					to: [{operation: ports: ["\(C.port)"]}]
				}]
			}
		}

		if Monitoring.enabled {
			PrometheusRule: (C.name): {
				metadata: namespace: NS
				spec: groups: [{
					name: C.name
					rules: list.Concat([[{
						// Clair tries a source again when it starts, every six hours.
						alert: "ClairDataOld"
						expr:  "time() - \(C.metric){namespace=\"\(NS)\"} > \(S.maxAgeDays) * 86400"
						for:   "7h"
						labels: severity: "warning"
						annotations: {
							summary:     "Clair's data of one source is old."
							description: "The source {{ $labels.updater }} was last good more than \(S.maxAgeDays) days ago, or never. A scan does not find what the source has learned since."
						}
					}], [for source in S.sources {
						// A source whose list Clair could not read has no row at all.
						// The rows of a source start with its name.
						alert: "ClairDataUnknown"
						expr:  "absent(\(C.metric){namespace=\"\(NS)\",updater=~\"\(source).*\"})"
						for:   "2h"
						labels: {severity: "warning", "source": source}
						annotations: {
							summary:     "The age of Clair's data of a source is not known."
							description: "Clair has nothing from the source \(source), or its database does not say how old it is. Do not take a scan for clean."
						}
					}]])
				}]
			}
		}
	}

	resources: (#GeneratedSecret & {
		name:      DB.cluster
		namespace: NS
		username:  DB.owner
	}).resources
}).tasks
}}
