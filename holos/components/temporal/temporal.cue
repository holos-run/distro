package holos

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/yaml"
	"list"
	"strings"
)

// temporal is the Temporal server (Temporal, components/temporal.cue):
// temporalio's temporal chart with the server's five services, the internal
// frontend among them, the web UI and the admin tools, and beside it the
// namespace, the ServiceAccounts, the CloudNativePG cluster with its two
// databases and its generated password, the mesh policies of the server's
// pods and the UI's, the GroupAttribute that grants the platform's owners
// Temporal's system role, the two Keycloak clients, the CLI's and the UI's,
// and the two routes on the ingress gateway, the UI's HTTPRoute and the
// frontend's GRPCRoute.
//
// The registry entries temporal-test and temporal-production render it too,
// each for the instance its parameter names (Temporals).
//
// The chart bundles no database in 1.8.0: every store is the platform's.
//
// holos renders the chart with no hooks (#HelmTasks), so nothing here is a
// hook: schema.useHelmHooks is off, which makes the schema Job an ordinary
// object, and the chart's ServiceAccounts, which it renders only as hooks,
// are rendered here instead. Argo CD orders the sync by waves: the namespace
// (-3), the password (-2), the database (-1), the schema Job (0) and then the
// Deployments (1). Argo CD waits for the Job to complete before it starts the
// next wave. It has no health check for a CloudNativePG Cluster, so the Job
// may start before the database answers: its init containers fail and are
// restarted (restartPolicy OnFailure, backoffLimit 100) until it does.
_Instance: *"" | "test" | "production" @tag(temporalInstance)
let K = [if _Instance != "" {Temporals[_Instance]}, Temporal][0]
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

// KeepDatabase keeps Argo CD from pruning or deleting the database. On an
// instance for projects a restore leaves the older cluster behind, until a
// person deletes it, and it does not count against the Application meanwhile.
let KeepDatabase = {
	"argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
	(Wave):                            "-1"
	if K.projects {
		"argocd.argoproj.io/compare-options": "IgnoreExtraneous"
	}
}

// Backup is what backs up the database (DB.backup), rendered where the cluster
// takes barman-cloud.
let Backup = #PostgresBackup & {
	namespace:     NS
	store:         DB.backup.store
	bucket:        DB.backup.bucket
	cluster:       DB.cluster
	retentionDays: DB.backup.retentionDays
	restore:       DB.backup.restore
}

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

		if K.metrics.enabled {
			metrics: serviceMonitor: enabled: true
		}

		config: {
			logLevel: "info"

			persistence: {
				defaultStore:    "default"
				visibilityStore: "visibility"
				// It cannot change once the cluster has started: 512, the
				// chart's default, Temporal's own advice for a small cluster.
				// The system instance has as many, though a few hundred
				// previews need far fewer: idle, shipyard's 512 cost history
				// 60m of CPU and 250Mi (2026-12-23), less than a rebuild of
				// an instance that outgrew a smaller number.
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

			// The Temporal namespace of each claim that opts in (K.claims)
			// and of each platform worker (K.platform), which the namespace
			// Job makes (NamespaceJob, below): none, and no Job, until there
			// is one. No hooks, as for the schema Job.
			namespaces: {
				create:       len(K.namespaces) > 0
				useHelmHooks: false
				namespace: [for N in K.namespaces {name: N, retention: K.retention}]
			}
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
			// On an instance for projects, who started, signalled or ended a workflow
			// is in its history, as the frontend knew them by their token: an app by
			// its actor, and a worker by its ServiceAccount. No caller can set it.
			// The server's log has each such call too (images/temporal-server/audit.go).
			if K.projects {
				"frontend.enablePrincipalPropagation": [{value: true}]
			}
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
		// place of the frontend, and which the namespace Job and the
		// admin tools use for admin calls with no token.
		"internal-frontend": enabled: true

		// The frontend's gRPC port is grpc, not the chart's tcp, on its
		// Service and its headless Service alike, which must agree: the
		// ingress gateway speaks HTTP/2 to a grpc port, and HTTP/1.1, which
		// gRPC cannot use, to a tcp one, so the GRPCRoute (below) needs it.
		// ztunnel carries the port at L4 whatever it says.
		frontend: service: appProtocol: "grpc"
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

	// The web UI, temporalio/ui's server, whose settings are its environment
	// (its config/docker.yaml template). It signs a person in through
	// the confidential client K.clients.web and does the code exchange
	// itself; the browser then sends every API call with the person's access
	// token in Authorization and the ID token in Authorization-Extras
	// (src/lib/utilities/oss-provider.svelte.ts). The UI server checks the ID
	// token against the issuer and its own client ID, and grpc-gateway
	// forwards Authorization to the frontend as the authorization metadata
	// (server/server.go): with TEMPORAL_AUTH_USE_ID_TOKEN_AS_BEARER false,
	// the frontend gets the access token, whose aud and permissions it
	// checks. It reaches the frontend in the cluster, at K.frontend.address,
	// over the mesh. It trusts the private root for the issuer as the server
	// does (CAMount).
	web: {
		enabled:         true
		temporalAddress: K.frontend.address
		image: K.images.ui & {pullPolicy: "IfNotPresent"}
		serviceAccount: name:          SA.web
		deploymentAnnotations: (Wave): "1"
		securityContext:          RestrictedPod
		containerSecurityContext: Restricted
		resources: {
			requests: {cpu: "10m", memory: "64Mi"}
			limits: memory: "256Mi"
		}

		additionalVolumes: [{name: "private-ca", configMap: name: PrivateCA.bundle}]
		additionalVolumeMounts: [{name: "private-ca", mountPath: CAMount, readOnly: true}]
		additionalEnv: [
			{name: "SSL_CERT_DIR", value: "/etc/ssl/certs:\(CAMount)"},
			{name: "TEMPORAL_AUTH_ENABLED", value: "true"},
			{name: "TEMPORAL_AUTH_PROVIDER_URL", value: Keycloak.issuer},
			{name: "TEMPORAL_AUTH_CLIENT_ID", value: K.clients.web},
			{name: "TEMPORAL_AUTH_CLIENT_SECRET", valueFrom: secretKeyRef: K.web.secret},
			{name: "TEMPORAL_AUTH_CALLBACK_URL", value: K.web.callback},
			{name: "TEMPORAL_AUTH_SCOPES", value: "openid,profile,email"},
			{name: "TEMPORAL_AUTH_USE_ID_TOKEN_AS_BEARER", value: "false"},
			{name: "TEMPORAL_CORS_ORIGINS", value: K.web.url},
			// The only namespace until one is made is temporal-system,
			// on which the owners hold the read role, so the UI shows it
			// and opens on it.
			{name: "TEMPORAL_SHOW_TEMPORAL_SYSTEM_NAMESPACE", value: "true"},
			{name: "TEMPORAL_DEFAULT_NAMESPACE", value: Auth.systemNamespace},
		]
	}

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
	for S in K.services {
		(S): {
			requests: K.requests.server[S]
			limits: memory: [if S == "history" {"2Gi"}, if S == "matching" {"1Gi"}, "512Mi"][0]
		}
	}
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

// ChartNamespaceJob is the name the chart gives the namespace Job without
// hooks, temporal-namespace-<chart version>-<Release.Revision>, as ChartJob
// is the schema Job's. The chart's Job has one init container for each
// namespace, create-<name>-namespace, which runs
//
//	temporal operator namespace describe -n <name> ||
//	  temporal operator namespace create -n <name> --retention <retention>
//
// against the internal frontend, temporal-internal-frontend:7236, so a
// namespace that exists is left as it is, its retention included, and the
// Job succeeds; then a container that prints that it is done. It is patched
// below the way the schema Job is: NamespaceJob is a hash of what it runs
// from, so a claim that opts in or out gives a new Job, which Argo CD runs
// once, and the TTL is removed, so a finished Job stays. The chart runs it as
// the schema Job's ServiceAccount, with the schema Job's annotations: the
// patch runs it as SA.namespaces, the identity the internal frontend's mesh
// policy admits it by, and in wave 2, after the Deployments (wave 1), so the
// internal frontend answers by the time it starts. Opting out deletes no
// namespace: the Job only creates.
let ChartNamespaceJob = "\(K.release)-namespace-\(strings.Replace(K.chart.version, ".", "-", -1))-1"
let NamespaceInputs = {
	chart:      K.chart.version
	image:      Values.admintools.image
	namespaces: Values.server.config.namespaces
	sa:         SA.namespaces
	security: {
		pod:       Values.schema.securityContext
		container: Values.schema.containerSecurityContext
	}
}
let NamespaceHash = strings.SliceRunes(hex.Encode(sha256.Sum256(json.Marshal(NamespaceInputs))), 0, 10)
let NamespaceJob = "\(K.release)-namespaces-\(NamespaceHash)"

// Permissions is the access token claim both clients write: the
// temporal-permissions attribute of the person and of every group they are
// in, joined (aggregate), as a list even of one (multivalued), in the claim
// Temporal's ClaimMapper reads.
let Permissions = {
	attribute:   Auth.attribute
	claim:       Auth.permissionsClaim
	aggregate:   true
	multivalued: true
}

// Principal is the mesh identity of a ServiceAccount in the namespace.
let Principal = {
	sa:  string
	out: "\(Istio.trustDomain)/ns/\(NS)/sa/\(sa)"
}

// KeysVolume is what the frontend of an instance for projects fetches the
// issuers' keys with (Auth.issuers), each source in a directory of its own
// under Auth.keysDir: the pod's own token for the API server with the root of
// that, and the live root of Agent Substrate's identity service. That root is
// optional, so a cluster whose Substrate is not up yet still starts the
// frontend, for people and workers. The kubelet renews each, and the server
// reads them again at each fetch. The token holds no right of its own: every ServiceAccount may read
// the API server's keys (system:service-account-issuer-discovery).
let KeysVolume = {
	name: "token-issuers"
	projected: sources: [
		{serviceAccountToken: {path: "kubernetes/token", expirationSeconds: 3600}},
		{configMap: {
			name: "kube-root-ca.crt"
			items: [{key: "ca.crt", path: "kubernetes/ca.crt"}]
		}},
		if Takes.substrate {clusterTrustBundle: {
			signerName: Substrate.signers.serviceDNS
			labelSelector: matchLabels: "podcert.ate.dev/canarying": "live"
			path:     "substrate/ca.pem"
			optional: true
		}},
	]
}

// A cluster that names an instance sets its pin (clusters.cue); the component
// renders only where it is set, so cue vet, which evaluates it for estuary,
// passes on a cluster that does not take it.
holos: spec: tasks: {if K.pinned {(#HelmTasks & {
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
	}, if len(K.namespaces) > 0 {
		target: {
			group: "batch"
			kind:  "Job"
			name:  ChartNamespaceJob
		}
		patch: yaml.Marshal([
			{op: "replace", path: "/metadata/name", value: NamespaceJob},
			{op: "replace", path: "/spec/template/metadata/name", value: NamespaceJob},
			{op: "remove", path: "/spec/ttlSecondsAfterFinished"},
			{op: "replace", path: "/spec/template/spec/serviceAccountName", value: SA.namespaces},
			{op: "replace", path: "/metadata/annotations/\(strings.Replace(Wave, "/", "~1", -1))", value: "2"},
		])
	}, if len(Auth.issuers) > 0 {
		// The frontend alone checks tokens, so it alone knows the issuers.
		target: {
			group: "apps"
			kind:  "Deployment"
			name:  K.frontend.service
		}
		patch: yaml.Marshal([
			{op: "add", path: "/spec/template/spec/volumes/-", value: KeysVolume},
			{op: "add", path: "/spec/template/spec/containers/0/volumeMounts/-", value: {name: KeysVolume.name, mountPath: Auth.keysDir, readOnly: true}},
			{op: "add", path: "/spec/template/spec/containers/0/env/-", value: {name: "HOLOS_TOKEN_ISSUERS", value: json.Marshal(Auth.issuers)}},
		])
	}]
}).tasks
}}

_Resources: #Resources & {
	// In the mesh, and restricted: every pod here, the database's included,
	// meets the restricted standard.
	// Its routes are on the ingress Gateway's shared listener, which admits
	// the platform's namespaces alone (IngressGateway.routes).
	Namespace: (NS): metadata: {
		labels: Istio.ambient & IngressGateway.routes & {"pod-security.kubernetes.io/enforce": "restricted"}
		annotations: (Wave): "-3"
	}

	// Every ServiceAccount the chart's pods and the namespace Job run as.
	// None calls the Kubernetes API, so no token is mounted; the mesh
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
			namespace:   NS
			annotations: KeepDatabase
		}
		spec: {
			instances: 1
			enablePDB: false
			imageName: DB.postgresql
			// shipyard's two stores held 230 MB after three weeks
			// (2026-12-23). A volume can grow and not shrink, and ceph-rbd
			// takes only what is written.
			storage: size: DB.volumeSize
			// A first database is made empty, and one that a restore made comes
			// from the backup of another, up to the moment asked for. The two
			// stores are in the one cluster, so they come back to one moment.
			// CloudNativePG reads bootstrap when it makes the cluster, and never
			// again.
			if DB.backup.restore == null {
				bootstrap: initdb: {
					database: DB.default
					owner:    DB.owner
					secret: name: DB.secret
				}
			}
			if DB.backup.restore != null {
				bootstrap: recovery: {
					source:   DB.backup.restore.cluster
					database: DB.default
					owner:    DB.owner
					secret: name: DB.secret
					if DB.backup.restore.moment != _|_ {
						recoveryTarget: targetTime: DB.backup.restore.moment
					}
				}
				externalClusters: Backup.externalClusters
			}
			if DB.backup.enabled {
				plugins: Backup.plugins
			}

			// Above the pools' total (MaxConns). An idle backend holds a
			// few MiB beside shared_buffers, so 200 of them take more
			// memory than Keycloak's database needs: 512Mi requested and a
			// 2Gi limit.
			postgresql: parameters: max_connections: "250"
			resources: {
				requests: K.requests.database
				limits: memory: "2Gi"
			}
		}
	}

	// The visibility store's database, owned by temporal too, with
	// btree_gin, which Temporal's PostgreSQL visibility schema creates if it
	// is missing: CloudNativePG creates it as the superuser, so the schema
	// Job, as the owner, finds it. Retained if the Database is deleted (the
	// default reclaim policy), and Argo CD does not prune it either.
	//
	// Its cluster cannot change, so each generation of the database has its own.
	let Visibility = strings.Replace(DB.visibility, "_", "-", -1)
	Database: ([if DB.generation > 1 {"\(Visibility)-\(DB.generation)"}, Visibility][0]): {
		metadata: {
			namespace:   NS
			annotations: KeepDatabase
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
	// token (Values.server.config.authorization): the web UI and the
	// ingress gateway's GRPCRoute reach it there, and so do a claim's workers,
	// through the gateway at the public name. The internal frontend
	// gives admin to every call, with no Authorizer, so its pods admit
	// beside the server only the namespace Job and the admin tools, on its
	// gRPC port, 7236, alone, and on the test instance the program that makes the
	// projects' namespaces (Capabilities.temporal). On an instance for projects each
	// service's admit on the metrics port, 9090, a caller that shows no identity: Prometheus is
	// outside the mesh, and every project's pod is in it (ProjectCallers), so none
	// reads the names of other projects there. Elsewhere nothing admits that port.
	// The kubelet's probes do not pass through ztunnel.
	//
	// The system instance's frontend (K.system) admits the web UI and the
	// ingress gateway alone, beside the server: its workers and their
	// controller come through the gateway, and no pod of a claim's has a reason
	// to reach it.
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
						if K.system {
							from: [{source: principals: [IngressGateway.principal, (Principal & {sa: SA.web}).out]}]
						}
						to: [{operation: ports: ["\(K.frontend.port)", "\(K.frontend.httpPort)"]}]
					},
					if S == "internal-frontend" {
						from: [{source: principals: [
							for X in [SA.namespaces, SA.admintools] {(Principal & {sa: X}).out},
							if K.instance == "test" if Capabilities.temporal.enabled {Capabilities.temporal.principal},
						]}]
						to: [{operation: ports: ["\(K.internalFrontend.port)"]}]
					},
					if K.metrics.enabled {
						from: [{source: notPrincipals: ["*"]}]
						to: [{operation: ports: ["\(K.metrics.port)"]}]
					},
				]
			}
		}
	}

	// The web UI's pods admit the ingress gateway alone, on the UI's port.
	// The UI itself reaches the frontend on 7233, which admits any source.
	AuthorizationPolicy: "\(K.release)-web": {
		metadata: namespace: NS
		spec: {
			selector: matchLabels: {
				"app.kubernetes.io/name":      K.chart.name
				"app.kubernetes.io/instance":  K.release
				"app.kubernetes.io/component": "web"
			}
			action: "ALLOW"
			rules: [{
				from: [{source: principals: [IngressGateway.principal]}]
				to: [{operation: ports: ["\(K.web.port)"]}]
			}]
		}
	}

	// The UI on temporal.<ingressDomain>, every path to its Service.
	HTTPRoute: "\(K.release)-web": {
		metadata: namespace: NS
		spec: {
			parentRefs: [IngressGateway.parentRef]
			hostnames: [K.web.host]
			rules: [{backendRefs: [{name: K.web.service, port: K.web.port}]}]
		}
	}

	// The frontend's gRPC on temporal-grpc.<ingressDomain>, every service
	// and method, on the shared HTTPS listener, which admits any route kind
	// from a platform namespace: the gateway terminates TLS and sends
	// HTTP/2 to the frontend's grpc port (Values.server.frontend). Nothing
	// checks a token at the gateway: the frontend checks every call's itself
	// (Values.server.config.authorization) and refuses one with none.
	GRPCRoute: "\(K.release)-frontend": {
		metadata: namespace: NS
		spec: {
			parentRefs: [IngressGateway.parentRef]
			hostnames: [K.frontend.host]
			rules: [{backendRefs: [{name: K.frontend.service, port: K.frontend.port}]}]
		}
	}

	// The temporal CLI's client: public, so Keycloak requires PKCE (S256)
	// of it, which the platform controller sets on every public client.
	// The standard flow, to kubelogin's local redirects, as kubectl's, is
	// what kubectl oidc-login uses: its authorization code flow sends PKCE.
	// The device grant is on too, for a tool that sends a code_challenge
	// with its device authorization request; kubelogin 1.36's device-code
	// mode sends none, and Keycloak refuses it. With full scope off, the
	// access token's aud names temporal alone (Auth.audience), and its
	// permissions claim joins the temporal-permissions attribute of every
	// group the person is in, as a list. Neither is in the ID token.
	Client: (K.clients.cli): {
		metadata: namespace: NS
		spec: {
			clientId:                 K.clients.cli
			type:                     "public"
			description:              "temporal CLI: a person's access token for the Temporal frontend"
			instanceRef:              PlatformController.instance
			deviceAuthorizationGrant: true
			redirectUris: [
				"http://localhost:8000",
				"http://localhost:18000",
				"http://127.0.0.1:8000",
				"http://127.0.0.1:18000",
			]
			fullScopeAllowed: false
			audiences: [Auth.audience]
			userAttributeClaims: [Permissions]
		}
	}

	// The web UI's client: confidential, the standard flow to the UI's
	// callback alone, with the same audience and claim. The controller
	// generates the secret once and delivers it to K.web.secret here, which
	// the UI's pod reads.
	Client: (K.clients.web): {
		metadata: namespace: NS
		spec: {
			clientId:    K.clients.web
			type:        "confidential"
			description: "Temporal web UI"
			instanceRef: PlatformController.instance
			redirectUris: [K.web.callback]
			secretRef:        K.web.secret
			fullScopeAllowed: false
			audiences: [Auth.audience]
			userAttributeClaims: [Permissions]
		}
	}

	// The Clients name the Instance in keycloak, another namespace, which
	// the platform controller allows only with a ReferenceGrant there.
	ReferenceGrant: "\(K.release)-clients": {
		apiVersion: "security.holos.run/v1alpha1"
		metadata: namespace: PlatformController.instance.namespace
		spec: {
			from: [{
				group:     "keycloak.holos.run"
				kind:      "Client"
				namespace: NS
			}]
			to: [{
				group: "keycloak.holos.run"
				kind:  "Instance"
				name:  PlatformController.instance.name
			}]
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

if DB.backup.enabled {
	_Resources: Backup.resources
}

// The alerts for the platform team, on an instance for projects. The default
// rules of the platform's monitoring watch its pods and volumes too
// (components/kube-prometheus-stack), and say less.
if K.metrics.enabled {
	let Pods = "namespace=\"\(NS)\""
	let Calls = "\(Pods),service_name=~\"frontend|internal_frontend\",operation!~\"Poll.*\""
	_Resources: PrometheusRule: (K.id): {
		metadata: namespace: NS
		spec: groups: [{
			name: K.id
			rules: list.Concat([[{
				// Without one of these four the server takes no work, or takes it
				// and does nothing with it.
				alert: "TemporalDown"
				expr:  "kube_deployment_status_replicas_available{\(Pods),deployment=~\"\(K.release)-(frontend|history|matching|worker)\"} < 1"
				for:   "5m"
				labels: severity: "critical"
				annotations: {
					summary:     "A service of \(K.id) is down."
					description: "{{ $labels.deployment }} has no pod that is ready. Workflows of the projects that use \(K.id) do not run."
				}
			}, {
				// service_errors is what failed for a fault of the server's, such as a
				// database that does not answer, and never for a client's, such as a
				// token it refuses. A limit that one Temporal namespace is over counts
				// as a client's there, so it is added; a workflow that is busy with
				// itself is no limit. Polls are left out: most calls are, and they wait
				// through a fault, which would hide it.
				alert: "TemporalRefusesWork"
				expr:  """
					(
					  (sum(rate(service_errors{\(Calls)}[5m])) or vector(0))
					  + (sum(rate(service_errors_resource_exhausted{\(Calls),resource_exhausted_scope="Namespace",resource_exhausted_cause!="BusyWorkflow"}[5m])) or vector(0))
					) / sum(rate(service_requests{\(Calls)}[5m])) > 0.1
					"""
				for:   "10m"
				labels: severity: "critical"
				annotations: {
					summary:     "\(K.id) refuses work."
					description: "{{ $value | humanizePercentage }} of the calls to \(K.id) failed for 10 minutes, and not for a mistake of the caller's: they were over a limit, or its database or another of its services did not answer."
				}
			}, {
				alert: "TemporalDatabaseNearlyFull"
				expr:  "max by (persistentvolumeclaim) (kubelet_volume_stats_used_bytes{\(Pods)} / kubelet_volume_stats_capacity_bytes{\(Pods)}) > 0.8"
				for:   "15m"
				labels: severity: "critical"
				annotations: {
					summary:     "The database of \(K.id) is nearly full."
					description: "The volume {{ $labels.persistentvolumeclaim }} is {{ $value | humanizePercentage }} full. The database stops when it is full. Make the volume larger, or find the project that keeps the most."
				}
			}], if DB.backup.enabled {Backup.alerts}])
		}]
	}
}
