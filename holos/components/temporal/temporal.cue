package holos

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/yaml"
	"strings"
)

// temporal is the Temporal server (Temporal, components/temporal.cue):
// temporalio's temporal chart with the server's five services, the internal
// frontend among them, and the admin tools, and beside it the namespace, the
// ServiceAccounts, the CloudNativePG cluster with its two databases and its
// generated password, the mesh policies of the server's pods, and the
// GroupAttribute that grants the platform's owners Temporal's system role.
//
// The chart bundles no database in 1.8.0: every store is the platform's. The
// web UI is off; a later part turns it on with its Keycloak client and route.
//
// holos renders the chart with no hooks (#HelmArtifact), so nothing here is a
// hook: schema.useHelmHooks is off, which makes the schema Job an ordinary
// object, and the chart's ServiceAccounts, which it renders only as hooks,
// are rendered here instead. Argo CD orders the sync by waves: the namespace
// (-3), the password (-2), the database (-1), the schema Job (0) and then the
// Deployments (1). Argo CD waits for the Job to complete before it starts the
// next wave. It has no health check for a CloudNativePG Cluster, so the Job
// may start before the database answers: its init containers fail and are
// restarted (restartPolicy OnFailure, backoffLimit 100) until it does.
let K = Temporal
let NS = K.namespace
let DB = K.database
let SA = K.serviceAccounts
let Auth = K.authorization

// Restricted are the security contexts every pod and container here runs
// with, the restricted Pod Security standard's: both images run as the
// temporal user, 1000, with nothing that needs a capability.
let RestrictedPod = {
	runAsUser:    1000
	runAsGroup:   1000
	fsGroup:      1000
	runAsNonRoot: true
	seccompProfile: type: "RuntimeDefault"
}
let Restricted = {
	allowPrivilegeEscalation: false
	capabilities: drop: ["ALL"]
}

// CAMount is where the private root is mounted, beside the image's own
// public roots in /etc/ssl/certs. With SSL_CERT_DIR naming both, Go reads
// every file in each, so the server trusts the certificate the ingress
// gateway serves keycloak.<ingressDomain> with, from which it fetches the
// realm's keys, as well as every public root. Go reads them once, at start,
// so a new root needs a restart.
let CAMount = "/etc/ssl/private-ca"

// Store is one SQL store's settings, as the chart's
// server.config.persistence.datastores take them. CloudNativePG creates both
// databases (createDatabase off), and the schema Job sets up and updates
// their schemas (manageSchema). The password is the generated Secret's; the
// chart reads it from there and never writes a Secret of its own. The
// connection is plain PostgreSQL inside the mesh, which ztunnel carries
// with mutual TLS, as Keycloak's is.
let Store = {
	database: string
	let Name = database
	out: sql: {
		pluginName:      "postgres12"
		driverName:      "postgres12"
		databaseName:    Name
		connectAddr:     "\(DB.host):\(DB.port)"
		connectProtocol: "tcp"
		user:            DB.owner
		existingSecret:  DB.secret
		secretKey:       "password"
		createDatabase:  false
		manageSchema:    true
		// The database's max_connections is set above the pools' total
		// (the Cluster, below).
		maxConns:        MaxConns
		maxIdleConns:    MaxConns
		maxConnLifetime: "1h"
	}
}

// MaxConns is each service's pool size for each store. Every one of the five
// services opens a pool to both stores, so the server may hold 5 x 2 x 20 =
// 200 connections; the database's max_connections is 250 (the Cluster,
// below), which leaves room for the schema Job, CloudNativePG's own
// connections and its superuser reserve. Lowering the pools to fit the
// default of 100 instead would leave history, which holds the shards and
// most of the load, with fewer than ten.
let MaxConns = 20

// Wave is the annotation that puts an object in an Argo CD sync wave.
let Wave = "argocd.argoproj.io/sync-wave"

let Values = {
	// No Helm-managed ServiceAccount: the chart's are hooks. Each component
	// names its own, rendered below.
	serviceAccount: create: false

	server: {
		image: K.images.server & {pullPolicy: "IfNotPresent"}

		securityContext: RestrictedPod
		deploymentAnnotations: (Wave): "1"

		// The private root, for the realm's keys (CAMount).
		additionalVolumes: [{name: "private-ca", configMap: name: PrivateCA.bundle}]
		additionalVolumeMounts: [{name: "private-ca", mountPath: CAMount, readOnly: true}]
		additionalEnv: [{name: "SSL_CERT_DIR", value: "/etc/ssl/certs:\(CAMount)"}]

		config: {
			logLevel: "info"

			persistence: {
				defaultStore:    "default"
				visibilityStore: "visibility"
				// It cannot change once the cluster has started: 512, the
				// chart's default, Temporal's own advice for a small cluster.
				numHistoryShards: 512
				datastores: {
					default: (Store & {database: DB.default}).out
					visibility: (Store & {database: DB.visibility}).out
				}
			}

			// Temporal's default Authorizer and ClaimMapper
			// (global.authorization in the server's config). The ClaimMapper
			// checks a bearer token's signature against the realm's keys,
			// which it fetches from the JWKS URI and refreshes every minute,
			// and its aud against audience, and reads permissionsClaim, a
			// list of <namespace>:<role> entries; the Authorizer grants each
			// call by them, and refuses a call with no token but the health
			// check. The internal frontend has no Authorizer (internalFrontend
			// policy, below).
			authorization: {
				jwtKeyProvider: {
					keySourceURIs: [Auth.jwks]
					refreshInterval: "1m"
				}
				permissionsClaimName: Auth.permissionsClaim
				authorizer:           "default"
				claimMapper:          "default"
				audience:             Auth.audience
			}

			// The namespace Job is a later part's (SA.namespaces).
			namespaces: create: false
		}

		// Worker Deployment versioning, which temporal-worker-controller
		// drives: the deployment versions of versioning v3 in every service,
		// and the versioning workflow APIs at the frontend. Both are on by
		// default in 1.32 (common/dynamicconfig/constants.go); stated, so a
		// later release that changes a default does not turn them off. The
		// worker controller's own test server sets exactly these two
		// (temporal-worker-controller's Makefile, start-temporal-server).
		dynamicConfig: {
			"system.enableDeploymentVersions": [{value: true}]
			"frontend.workerVersioningWorkflowAPIs": [{value: true}]
		}

		// Each service with its own ServiceAccount, the mesh identity the
		// internal frontend's policy admits, the restricted container
		// context and its resources.
		for S in K.services {
			(S): {
				serviceAccount: name: SA[S]
				containerSecurityContext: Restricted
				resources:                Resources[S]
			}
		}

		// The internal frontend, which the server's worker service calls in
		// place of the frontend, and which a later namespace Job and the
		// admin tools use for admin calls with no token.
		"internal-frontend": enabled: true
	}

	// The admin tools, a pod a platform owner execs into for repair work,
	// which the chart points at the internal frontend.
	admintools: {
		enabled: true
		image: K.images.adminTools & {pullPolicy: "IfNotPresent"}
		serviceAccount: name:          SA.admintools
		deploymentAnnotations: (Wave): "1"
		securityContext:          RestrictedPod
		containerSecurityContext: Restricted
		resources: {
			requests: {cpu: "10m", memory: "32Mi"}
			limits: memory: "256Mi"
		}
	}

	// The web UI is a later part's.
	web: enabled: false

	// The schema Job, an ordinary object (no hooks), in the wave between the
	// database and the Deployments. Its name and TTL are patched below.
	schema: {
		useHelmHooks: false
		serviceAccount: name:   SA.schema
		jobAnnotations: (Wave): "0"
		securityContext:          RestrictedPod
		containerSecurityContext: Restricted
		resources: {
			requests: {cpu: "50m", memory: "64Mi"}
			limits: memory: "256Mi"
		}
	}
}

// Resources are each service's requests and memory limit. History holds the
// shards' caches, and takes the most.
let Resources = {
	[string]: {
		requests: {cpu: "100m", memory: *"128Mi" | string}
		limits: memory: *"512Mi" | string
	}
	frontend:            _
	"internal-frontend": _
	history: {
		requests: memory: "512Mi"
		limits: memory:   "2Gi"
	}
	matching: requests: memory: "256Mi"
	matching: limits: memory:   "1Gi"
	worker: _
}

// ChartJob is the name the chart gives the schema Job without hooks,
// temporal-schema-<chart version>-<Release.Revision>, and helm template
// always renders the revision as 1. A Job's pod template is immutable, so
// Argo CD could never apply a changed Job of the same name; and with the
// chart's ttlSecondsAfterFinished the Job is deleted a day after it
// finishes, and Argo CD, finding it missing, creates and runs it again,
// every day. SchemaJob is the name instead: a hash of the chart's version
// and everything the Job runs from, so a change that would change the Job
// gives it a new name, and Argo CD prunes the old one and runs the new one
// once. The patch below renames it and removes the TTL, so a finished Job
// stays and does not run again.
let ChartJob = "\(K.release)-schema-\(strings.Replace(K.chart.version, ".", "-", -1))-1"
let SchemaInputs = {
	chart:       K.chart.version
	image:       Values.admintools.image
	persistence: Values.server.config.persistence
	schema:      Values.schema
}
let SchemaHash = strings.SliceRunes(hex.Encode(sha256.Sum256(json.Marshal(SchemaInputs))), 0, 10)
let SchemaJob = "\(K.release)-schema-\(SchemaHash)"

// Principal is the mesh identity of a ServiceAccount in the namespace.
let Principal = {
	sa:  string
	out: "\(Istio.trustDomain)/ns/\(NS)/sa/\(sa)"
}

// A cluster that names temporal sets its pin (clusters.cue); the component
// renders only where it is set, so cue vet, which evaluates it for marina,
// passes on a cluster that does not take it.
holos: spec: artifacts: [if Cluster.pins.temporal != _|_ {(#HelmArtifact & {
	namespace: NS
	chart:     K.chart
	values:    Values
	resources: _Resources

	patches: [{
		target: {
			group: "batch"
			kind:  "Job"
			name:  ChartJob
		}
		patch: yaml.Marshal([
			{op: "replace", path: "/metadata/name", value: SchemaJob},
			{op: "replace", path: "/spec/template/metadata/name", value: SchemaJob},
			{op: "remove", path: "/spec/ttlSecondsAfterFinished"},
			// The chart renders activeDeadlineSeconds null when it is unset:
			// no deadline, as the null says, without the null.
			{op: "remove", path: "/spec/activeDeadlineSeconds"},
		])
	}]
}).artifact
}]

_Resources: #Resources & {
	// In the mesh, and restricted: every pod here, the database's included,
	// meets the restricted standard.
	Namespace: (NS): metadata: {
		labels: Istio.ambient & {"pod-security.kubernetes.io/enforce": "restricted"}
		annotations: (Wave): "-3"
	}

	// Every ServiceAccount the chart's pods and the later namespace Job run
	// as. None calls the Kubernetes API, so no token is mounted; the mesh
	// identity does not need one.
	for _, N in SA {
		ServiceAccount: (N): {
			metadata: namespace: NS
			automountServiceAccountToken: false
		}
	}

	// The database: one instance, one volume on the default class, and a
	// bootstrap initdb that creates the default store's database owned by
	// temporal, with the password from temporal-db, as Keycloak's. Argo CD
	// does not prune it: the Cluster owns its volume, which the class
	// reclaims with Delete, and the database holds every workflow's history.
	// No PodDisruptionBudget, for the reason keycloak-db has none: with one
	// instance it allows no disruption, and a drain would hang.
	Cluster: (DB.cluster): {
		metadata: {
			namespace: NS
			annotations: {
				"argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
				(Wave):                            "-1"
			}
		}
		spec: {
			instances: 1
			enablePDB: false
			imageName: DB.postgresql
			storage: size: "10Gi"
			bootstrap: initdb: {
				database: DB.default
				owner:    DB.owner
				secret: name: DB.secret
			}
			// Above the pools' total (MaxConns). An idle backend holds a
			// few MiB beside shared_buffers, so 200 of them take more
			// memory than Keycloak's database needs: 512Mi requested and a
			// 2Gi limit.
			postgresql: parameters: max_connections: "250"
			resources: {
				requests: {cpu: "100m", memory: "512Mi"}
				limits: memory: "2Gi"
			}
		}
	}

	// The visibility store's database, owned by temporal too, with
	// btree_gin, which Temporal's PostgreSQL visibility schema creates if it
	// is missing: CloudNativePG creates it as the superuser, so the schema
	// Job, as the owner, finds it. Retained if the Database is deleted (the
	// default reclaim policy), and Argo CD does not prune it either.
	Database: (strings.Replace(DB.visibility, "_", "-", -1)): {
		metadata: {
			namespace: NS
			annotations: {
				"argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
				(Wave):                            "-1"
			}
		}
		spec: {
			cluster: name: DB.cluster
			name:  DB.visibility
			owner: DB.owner
			extensions: [{name: "btree_gin"}]
		}
	}

	// The mesh policy of every server pod, one ALLOW policy a service,
	// which ztunnel enforces at L4, since each selects ambient pods by
	// labels. Once a policy with ALLOW selects a pod, a connection that no
	// rule of any policy on it admits is refused, and one from a pod outside
	// the mesh carries no identity. Every service's pods admit the server's
	// own five services on every port: gRPC between the services and the
	// membership ring, 6933 to 6939. The frontend's admit any source on its
	// gRPC and HTTP API ports alone, 7233 and 7243, where every call needs a
	// token (Values.server.config.authorization): the ingress gateway and a
	// claim's workers reach it there in later parts. The internal frontend
	// gives admin to every call, with no Authorizer, so its pods admit
	// beside the server only the namespace Job and the admin tools, on its
	// gRPC port, 7236, alone. Nothing admits the metrics port, 9090: no
	// scraper runs on the cluster, and one that comes needs a rule here.
	// The kubelet's probes do not pass through ztunnel.
	for S in K.services {
		AuthorizationPolicy: "\(K.release)-\(S)": {
			metadata: namespace: NS
			spec: {
				selector: matchLabels: {
					"app.kubernetes.io/name":      K.chart.name
					"app.kubernetes.io/instance":  K.release
					"app.kubernetes.io/component": S
				}
				action: "ALLOW"
				rules: [
					{from: [{source: principals: [for X in K.services {(Principal & {sa: SA[X]}).out}]}]},
					if S == "frontend" {
						to: [{operation: ports: ["\(K.frontend.port)", "\(K.frontend.httpPort)"]}]
					},
					if S == "internal-frontend" {
						from: [{source: principals: [for X in [SA.namespaces, SA.admintools] {(Principal & {sa: X}).out}]}]
						to: [{operation: ports: ["\(K.internalFrontend.port)"]}]
					},
				]
			}
		}
	}

	// Temporal's system read role for the platform's owners: the value
	// temporal-system:read in the temporal-permissions attribute of
	// /platform/owners, which the realm maps into the permissions claim.
	// The Group and the Instance are in keycloak, so the ReferenceGrant
	// there lets this GroupAttribute name them.
	GroupAttribute: "platform-owners-system-read": {
		metadata: namespace: NS
		spec: {
			groupRef: {
				name:      Keycloak.groups.owners.name
				namespace: Keycloak.namespace
			}
			instanceRef: PlatformController.instance
			key:         Auth.attribute
			value:       K.owners.permission
		}
	}

	ReferenceGrant: "\(K.release)-groupattributes": {
		apiVersion: "security.holos.run/v1alpha1"
		metadata: namespace: Keycloak.namespace
		spec: {
			from: [{
				group:     "keycloak.holos.run"
				kind:      "GroupAttribute"
				namespace: NS
			}]
			to: [
				{
					group: "keycloak.holos.run"
					kind:  "Group"
					name:  Keycloak.groups.owners.name
				},
				{
					group: "keycloak.holos.run"
					kind:  "Instance"
					name:  PlatformController.instance.name
				},
			]
		}
	}
}

// The database owner's password, generated in the cluster, in the wave
// before the database, whose initdb reads it.
_Resources: (#GeneratedSecret & {
	name:      DB.secret
	namespace: NS
	username:  DB.owner
}).resources

_Resources: {
	ExternalSecret: (DB.secret): metadata: annotations: (Wave): "-2"
	Password: (DB.secret): metadata: annotations: (Wave):       "-2"
}
