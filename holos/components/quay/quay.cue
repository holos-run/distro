package holos

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/yaml"
	"strings"
)

// quay is the platform's registry (interview Q13, Q56, Q57 and Q59), at
// https://quay.treasury.bank.internal: Quay 3.17.6 as one plain Deployment,
// with no Quay Operator, no mirror worker and no config editor. Clair scans its images on a cluster that names it
// (components/clair). Its database is its own one-instance
// CloudNativePG cluster, its blobs are in RustFS's bucket quay, and its
// build-log and event queues are in an ephemeral Redis beside it. It holds
// the demo actor's image, public, where the cluster names substrate; the
// Substrate and kagent images are on ghcr.io (docs/forks.md).
//
// Quay (components/quay.cue) holds the release, the names and the URL. Quay
// serves plain HTTP on 8080 behind the ingress gateway, which terminates TLS
// as it does for Keycloak, in the mesh namespace quay. Login is OIDC against
// the realm default, through the confidential client quay, which a
// platform controller Client here creates; Keycloak is Quay's only identity
// store, and SUPER_USERS names the controller's realm user and the site's
// owners.
//
// Quay reads /conf/stack/config.yaml and substitutes no environment, so the
// ConfigMap holds a template and an init container writes the config into an
// emptyDir from the Secrets, which are generated in the cluster
// (#GeneratedSecret), copied from rustfs (#ScopedSecretStore) or delivered
// by the controller. Nothing secret is in git.
//
// The platform controller reconciles the demo Organization and its Repository
// here, on a cluster that names substrate, whose actors alone run that image,
// against Quay's API with an OAuth token minted by cmd/quay-bootstrap, which
// writes it as the platform secret quay-controller-token; this component
// copies that into the controller's namespace. Until bootstrap has run, the
// copy's ExternalSecret reports Degraded and so does the Application
// (registry.cue, README.md, Quay).
//
// Every kind's CRD comes from an earlier component: Cluster from
// cloudnative-pg, ExternalSecret, SecretStore and the generators from
// external-secrets, Client, Organization, Repository and the
// security.holos.run ReferenceGrant from holos-controller,
// AuthorizationPolicy from istio-base, HTTPRoute from gateway-api.

let Q = Quay
let NS = Q.namespace
let Room = Cluster.sizing.quay
let Name = Q.name
let Labels = {"app.kubernetes.io/name": Name}

// Site is the cluster's site, whose emailDomain every organization's email
// is in. A let, since Cluster inside the resources is CloudNativePG's kind.
let Site = Cluster.site

// DB is the CloudNativePG cluster's name and its owner's Secret's.
// CloudNativePG names its read-write Service <name>-rw. The database and its
// owner are both quay.
let DB = "quay-db"
let Database = "quay"
let Owner = "quay"

// PostgreSQLImage is CloudNativePG 1.30.1's default, PostgreSQL 18.6, as
// keycloak's is, pinned by tag (Cluster.pins.quay.postgresql) so an operator upgrade does not move the database to a new
// major version by itself.
let PostgreSQLImage = "ghcr.io/cloudnative-pg/postgresql:\(Cluster.pins.quay.postgresql)"

// SecretKeys is the Secret holding Quay's SECRET_KEY and DATABASE_SECRET_KEY.
let SecretKeys = "quay-secret-keys"

// Redis is Quay's queue for build logs and user events, which Quay requires
// even with builds off, and its data model cache (Config, below). maxmemory is
// below the container's limit, and volatile-lru evicts only keys with an
// expiry, which the cache's are, so the cache cannot fill it or push out a
// queue. The image is pinned by index digest.
let Redis = {
	name:      "quay-redis"
	port:      6379
	maxmemory: "96mb"
	image:     "docker.io/library/redis:\(Cluster.pins.quay.redis.version)@\(Cluster.pins.quay.redis.digest)"
	labels: {"app.kubernetes.io/name": name}
}

// RustFS is the blob store: rustfs-svc in rustfs (components/rustfs), the
// bucket and the keys its Job registers for Quay. The host is fully
// qualified: Quay's nginx resolves a proxied storage URL through the pod's
// dnsmasq without the search path (FEATURE_PROXY_STORAGE, below).
let RustFS = {
	namespace: "rustfs"
	host:      "rustfs-svc.\(namespace).svc.cluster.local"
	port:      9000
	bucket:    "quay"
	keys:      "rustfs-\(bucket)"
}

// ConfigTemplate is the ConfigMap the init container reads, and CAMount
// where Quay's entrypoint picks up extra roots: it installs every file in
// /conf/stack/extra_ca_certs into the system trust and into certifi's
// bundle, which Python's requests uses for Quay's calls to Keycloak.
let ConfigTemplate = "quay-config-template"
let CAMount = "/conf/stack/extra_ca_certs"

// Config is Quay's config.yaml. The values in __NAME__ are placeholders the
// init container fills from Secrets (InitScript).
//
//   - EXTERNAL_TLS_TERMINATION: the gateway terminates TLS, and Quay writes
//     https URLs for SERVER_HOSTNAME.
//   - DISTRIBUTED_STORAGE_CONFIG: RadosGWStorage, the driver Quay documents
//     for any S3 endpoint at a host of its own, here RustFS over plain HTTP,
//     reached over HBONE, path-style, region us-east-1, SigV4.
//   - FEATURE_PROXY_STORAGE: a pull's blob request would otherwise be
//     redirected to a presigned URL on rustfs-svc, which neither the laptop
//     nor a worker's containerd can resolve. With it Quay redirects to
//     /_storage_proxy/ on its own host, and its nginx fetches the blob from
//     RustFS.
//   - AUTHENTICATION_TYPE OIDC, with the provider in KEYCLOAK_LOGIN_CONFIG:
//     Keycloak is the only identity store, FEATURE_DIRECT_LOGIN off removes
//     the password form, and a first login creates the user.
//     FEATURE_USERNAME_CONFIRMATION off takes preferred_username as it is,
//     so a user's Quay name is their realm username, which SUPER_USERS
//     matches.
//   - OIDC_SERVER is the realm's issuer with a trailing slash, which Quay
//     requires. LOGIN_SCOPES ask for groups, a realm default scope carrying
//     full paths, so teams sync from /platform/owners. USE_PKCE is off:
//     Quay 3.17 keeps the PKCE state in its CSRF cookie and does not clear it
//     on logout, so the next login fails with a 400 on the code exchange.
//     The Client sets no PKCE method, so Keycloak does not require it.
//   - FEATURE_TEAM_SYNCING: a synced team's members are the users whose
//     groups claim named its group at their last login. Quay cannot list an
//     OIDC group's members, so its resync worker does nothing and
//     TEAM_RESYNC_STALE_TIME has no effect: a user taken out of the group
//     stays in the team until they next log in.
//   - FEATURE_SUPERUSERS_FULL_ACCESS: SUPER_USERS may administer
//     organizations they neither own nor belong to, so the platform controller,
//     acting as svc-quay-controller, can reconcile one somebody else made.
//     It widens an owner's session the same way.
//   - FEATURE_ANONYMOUS_ACCESS, Quay's default, stated: an anonymous pull
//     of a public repository, the demo actor's, works.
//   - CREATE_PRIVATE_REPO_ON_PUSH, Quay's default, stated: a push that
//     creates a repository makes it private, so every repository of the
//     promotion organizations, candidates and trusted, is private and an
//     anonymous pull of one is refused (Promotion).
//   - FEATURE_REFERRERS_API, Quay 3.17's default, stated: OCI 1.1's /v2/<repository>/referrers/<digest>, so cosign
//     attest stores an attestation as a referrer of what it attests, not
//     under a .att tag, and oras cp -r carries it from candidates to trusted
//     (cosign copy does not; docs/promotion-registry.md).
//   - DATA_MODEL_CACHE_CONFIG: a repository's tag list is cached for a second.
//     Quay's default is 120 seconds, and a push does not clear it, so a
//     Warehouse that Quay's own webhook had just told of a new tag read the
//     list without it. 0s would keep a list for good. The cache is in Redis,
//     not in the image's memcached, whose endpoint has to be a Python tuple,
//     which a YAML file cannot hold: set here, it would turn off the whole
//     cache. When Redis is down, Quay reads the database.
//   - FEATURE_SECURITY_SCANNER, on a cluster that names clair: Quay sends each
//     image to Clair and shows the report to whoever may read the image. Clair
//     fetches the layers through FEATURE_PROXY_STORAGE's address. Quay takes no
//     notification of a new flaw (FEATURE_SECURITY_NOTIFICATIONS).
let Config = {
	SERVER_HOSTNAME:          Q.host
	PREFERRED_URL_SCHEME:     "https"
	EXTERNAL_TLS_TERMINATION: true
	SETUP_COMPLETE:           true
	TESTING:                  false
	REGISTRY_TITLE:           Brand.name
	REGISTRY_TITLE_SHORT:     Brand.name

	DB_URI:              "__DB_URI__"
	SECRET_KEY:          "__SECRET_KEY__"
	DATABASE_SECRET_KEY: "__DATABASE_SECRET_KEY__"

	BUILDLOGS_REDIS: {host: Redis.name, port: Redis.port}
	USER_EVENTS_REDIS: {host: Redis.name, port: Redis.port}

	DISTRIBUTED_STORAGE_CONFIG: rustfs: ["RadosGWStorage", {
		hostname:          RustFS.host
		port:              RustFS.port
		is_secure:         false
		bucket_name:       RustFS.bucket
		storage_path:      "/registry"
		access_key:        "__S3_ACCESS_KEY__"
		secret_key:        "__S3_SECRET_KEY__"
		region_name:       "us-east-1"
		signature_version: "s3v4"
	}]
	DISTRIBUTED_STORAGE_PREFERENCE: ["rustfs"]
	FEATURE_PROXY_STORAGE: true

	AUTHENTICATION_TYPE: "OIDC"
	KEYCLOAK_LOGIN_CONFIG: {
		SERVICE_NAME:  "Keycloak"
		OIDC_SERVER:   "\(Keycloak.issuer)/"
		CLIENT_ID:     Q.clientId
		CLIENT_SECRET: "__OIDC_CLIENT_SECRET__"
		LOGIN_SCOPES: ["openid", "profile", "email", Keycloak.groupsClaim]
		PREFERRED_USERNAME_CLAIM_NAME: "preferred_username"
		VERIFIED_EMAIL_CLAIM_NAME:     "email"
		PREFERRED_GROUP_CLAIM_NAME:    Keycloak.groupsClaim
		USE_PKCE:                      false
	}
	FEATURE_DIRECT_LOGIN:           false
	FEATURE_USER_CREATION:          true
	FEATURE_USERNAME_CONFIRMATION:  false
	FEATURE_TEAM_SYNCING:           true
	TEAM_RESYNC_STALE_TIME:         "30m"
	SUPER_USERS:                    Q.superUsers
	FEATURE_SUPERUSERS_FULL_ACCESS: true
	FEATURE_ANONYMOUS_ACCESS:       true
	CREATE_PRIVATE_REPO_ON_PUSH:    true
	FEATURE_REFERRERS_API:          true
	DATA_MODEL_CACHE_CONFIG: {
		engine: "redis"
		redis_config: primary: {host: Redis.name, port: Redis.port}
		active_repo_tags_cache_ttl: "1s"
	}
	if Clair.enabled {
		FEATURE_SECURITY_SCANNER:       true
		SECURITY_SCANNER_V4_ENDPOINT:   Clair.url
		FEATURE_SECURITY_NOTIFICATIONS: false
	}
	FEATURE_MAILING:         false
	FEATURE_USER_LOG_ACCESS: false
}

let ConfigYAML = yaml.Marshal(Config)

// ConfigHash is a short hash of the template, on the pod template, so a
// change to the config rolls the Deployment: the init container reads the
// template only at start.
let ConfigHash = strings.SliceRunes(hex.Encode(sha256.Sum256(ConfigYAML)), 0, 8)

// Placeholders are the init container's variables, by the placeholder each
// fills, and the Secret key each is read from.
let Placeholders = {
	DB_PASSWORD: {name: DB, key: "password"}
	SECRET_KEY: {name: SecretKeys, key: "SECRET_KEY"}
	DATABASE_SECRET_KEY: {name: SecretKeys, key: "DATABASE_SECRET_KEY"}
	OIDC_CLIENT_SECRET: Q.oidcSecret
	S3_ACCESS_KEY: {name: RustFS.keys, key: "access-key"}
	S3_SECRET_KEY: {name: RustFS.keys, key: "secret-key"}
}

// InitScript writes the config: every placeholder is replaced by its value
// as a JSON string, which is a YAML string whatever the value holds, and a
// placeholder missing from the template is an error rather than a config
// that silently lacks a value. DB_URI is built here from the owner's
// password, since CloudNativePG writes no URI for an initdb Secret it did not
// make; the password is letters and digits, so it needs no escaping. Python
// is the Quay image's own, so the init container needs no second image.
let InitScript = """
	import json, os

	env = os.environ
	values = {
	    "DB_URI": "postgresql://\(Owner):%s@\(DB)-rw:5432/\(Database)" % env["DB_PASSWORD"],
	    "SECRET_KEY": env["SECRET_KEY"],
	    "DATABASE_SECRET_KEY": env["DATABASE_SECRET_KEY"],
	    "OIDC_CLIENT_SECRET": env["OIDC_CLIENT_SECRET"],
	    "S3_ACCESS_KEY": env["S3_ACCESS_KEY"],
	    "S3_SECRET_KEY": env["S3_SECRET_KEY"],
	}
	config = open("/conf/template/config.yaml").read()
	for key, value in values.items():
	    placeholder = "__%s__" % key
	    if placeholder not in config:
	        raise SystemExit("config template has no " + placeholder)
	    config = config.replace(placeholder, json.dumps(value))
	with open("/conf/stack/config.yaml", "w") as f:
	    f.write(config)
	print("wrote /conf/stack/config.yaml")
	"""

// Restricted is the container security context every container here has but
// Quay's own, which needs a writable root (below).
let Restricted = {
	allowPrivilegeEscalation: false
	readOnlyRootFilesystem:   true
	capabilities: drop: ["ALL"]
}

holos: spec: tasks: (#ResourcesTasks & {
	resources: {
		// Its route is on the ingress Gateway's shared listener, which
		// admits the platform's namespaces alone (IngressGateway.routes).
		Namespace: (NS): metadata: labels: Istio.ambient & IngressGateway.routes

		// The database: one instance, one volume on the default class
		// (Storage), and a bootstrap initdb that creates the quay database
		// owned by quay, with the password from quay-db, as keycloak's. Quay
		// needs pg_trgm, which postInitApplicationSQL creates once, as the
		// superuser, in the new database. Argo CD does not prune it: the
		// Cluster owns its volume, which the class reclaims with Delete, and
		// the database holds every manifest and tag. No PodDisruptionBudget,
		// for the reason keycloak-db has none: with one instance it allows
		// no disruption, and a drain would hang.
		Cluster: (DB): {
			metadata: {
				namespace: NS
				annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
			}
			spec: {
				instances: 1
				enablePDB: false
				imageName: PostgreSQLImage
				storage: size: "10Gi"
				bootstrap: initdb: {
					database: Database
					owner:    Owner
					secret: name: DB
					postInitApplicationSQL: ["CREATE EXTENSION IF NOT EXISTS pg_trgm"]
				}
				resources: {
					requests: {cpu: "100m", memory: "256Mi"}
					limits: memory: "1Gi"
				}
			}
		}

		ConfigMap: (ConfigTemplate): {
			metadata: {
				namespace: NS
				labels:    Labels
			}
			data: "config.yaml": ConfigYAML
		}

		// Quay's own ServiceAccount, which Redis's AuthorizationPolicy
		// admits by its mesh identity. Its token stays mounted: Quay's
		// KubernetesConfigProvider, chosen whenever KUBERNETES_SERVICE_HOST
		// is set, will not start without one. It is bound to no role, so the
		// token grants nothing.
		ServiceAccount: (Name): metadata: namespace: NS

		Deployment: (Name): {
			metadata: {
				namespace: NS
				labels:    Labels
			}
			spec: {
				replicas: 1
				// Recreate: two Quay pods would hold twice the memory, and
				// a new release's pod migrates the schema the old one is
				// still using.
				strategy: type:        "Recreate"
				selector: matchLabels: Labels
				template: {
					metadata: {
						labels: Labels
						annotations: "holos.run/config-hash": ConfigHash
					}
					spec: {
						serviceAccountName: Name
						// The image's user is 1001.
						securityContext: {
							runAsNonRoot: true
							seccompProfile: type: "RuntimeDefault"
						}
						initContainers: [{
							name:  "config"
							image: Q.image
							command: ["python3", "-c", InitScript]
							env: [for K, V in Placeholders {
								name: K
								valueFrom: secretKeyRef: V
							}]
							volumeMounts: [
								{name: "config-template", mountPath: "/conf/template", readOnly: true},
								{name: "config", mountPath: "/conf/stack"},
							]
							resources: {
								requests: {cpu: "10m", memory: "64Mi"}
								limits: memory: "256Mi"
							}
							securityContext: Restricted
						}]
						containers: [{
							name:  Name
							image: Q.image
							// Quay sizes each gunicorn pool from the CPU
							// count unless told, and clamps a pin below each
							// pool's minimum, eight for the registry, back
							// up to it, unless
							// WORKER_COUNT_UNSUPPORTED_MINIMUM lowers the
							// floor. An earlier deployment saw the
							// unpinned pools OOMKilled at 4Gi.
							env: [
								{name: "WORKER_COUNT_WEB", value: "2"},
								{name: "WORKER_COUNT_REGISTRY", value: "\(Room.registryWorkers)"},
								{name: "WORKER_COUNT_SECSCAN", value: "1"},
								{name: "WORKER_COUNT_UNSUPPORTED_MINIMUM", value: "1"},
							]
							ports: [{name: "http", containerPort: Q.port}]
							// The first start runs the schema migrations
							// before anything serves, so the startup probe
							// allows ten minutes. /health/instance checks
							// the database and gunicorn from a busy
							// Python process, so every probe waits 5s. The
							// kubelet's probes reach an ambient pod from
							// 169.254.7.127, which cilium-resources' policy
							// admits.
							startupProbe: {
								httpGet: {path: "/health/instance", port: "http"}
								periodSeconds:    10
								failureThreshold: 60
								timeoutSeconds:   5
							}
							// The check fails too when no registry worker
							// answers it within two seconds, which Quay sets
							// and which happens under a load of pulls and
							// deletions. marina's Quay was restarted for it
							// three times in a day. It is the only pod, so to
							// take it out of the Service or restart it helps
							// no client: it has one minute, then two.
							readinessProbe: {
								httpGet: {path: "/health/instance", port: "http"}
								timeoutSeconds:   5
								failureThreshold: 6
							}
							livenessProbe: {
								httpGet: {path: "/health/instance", port: "http"}
								timeoutSeconds:   5
								failureThreshold: 12
							}
							// About twenty Python workers, each with the
							// whole codebase: treasury measured Quay at
							// 3.6Gi idle, as an earlier deployment had,
							// and 3.8Gi after a push; that deployment saw
							// OOMKills at 2Gi and 4Gi limits. The default
							// request (sizing.quay, clusters.cue) is that
							// measurement rounded up, so the scheduler
							// places nothing on memory Quay is using, and
							// the limit leaves headroom for a push.
							resources: {
								requests: {cpu: Room.cpu, memory: Room.memory.request}
								limits: memory: Room.memory.limit
							}
							// The root stays writable: the entrypoint writes
							// supervisord's state and the extracted trust
							// store.
							securityContext: {
								allowPrivilegeEscalation: false
								capabilities: drop: ["ALL"]
							}
							volumeMounts: [
								{name: "config", mountPath: "/conf/stack"},
								{name: "private-ca", mountPath: CAMount, readOnly: true},
							]
						}]
						volumes: [
							{name: "config-template", configMap: name: ConfigTemplate},
							{name: "config", emptyDir: {}},
							// trust-manager's private-ca ConfigMap, for
							// Quay's calls to Keycloak through the gateway.
							// Quay has no option to skip verification.
							// Not optional: trust-manager comes earlier.
							{name: "private-ca", configMap: {
								name: PrivateCA.bundle
								items: [{key: PrivateCA.bundleKey, path: "private-ca.crt"}]
							}},
						]
					}
				}
			}
		}

		Service: (Name): {
			metadata: {
				namespace: NS
				labels:    Labels
			}
			spec: {
				selector: Labels
				ports: [{name: "http", port: Q.port, targetPort: "http"}]
			}
		}

		// Every path, the UI, the API and /v2, to Quay. The gateway sets no
		// body size limit, so a large layer push goes through whole.
		HTTPRoute: (Name): {
			metadata: namespace: NS
			spec: {
				parentRefs: [IngressGateway.parentRef]
				hostnames: [Q.host]
				rules: [{backendRefs: [{name: Name, port: Q.port}]}]
			}
		}

		// Redis keeps nothing across a restart (--save "" --appendonly no)
		// and has no password. Its AuthorizationPolicy admits Quay's
		// ServiceAccount alone, by mesh identity, which ztunnel checks;
		// the kubelet's TCP probes bypass ztunnel.
		Deployment: (Redis.name): {
			metadata: {
				namespace: NS
				labels:    Redis.labels
			}
			spec: {
				replicas: 1
				selector: matchLabels: Redis.labels
				template: {
					metadata: labels: Redis.labels
					spec: {
						automountServiceAccountToken: false
						// The image's redis user.
						securityContext: {
							runAsNonRoot: true
							runAsUser:    999
							runAsGroup:   1000
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  "redis"
							image: Redis.image
							args: ["redis-server", "--save", "", "--appendonly", "no", "--maxmemory", Redis.maxmemory, "--maxmemory-policy", "volatile-lru"]
							ports: [{name: "redis", containerPort: Redis.port}]
							readinessProbe: tcpSocket: port: "redis"
							livenessProbe: tcpSocket: port:  "redis"
							resources: {
								requests: {cpu: "25m", memory: "32Mi"}
								limits: memory: "128Mi"
							}
							securityContext: Restricted
							volumeMounts: [{name: "data", mountPath: "/data"}]
						}]
						volumes: [{name: "data", emptyDir: {}}]
					}
				}
			}
		}

		Service: (Redis.name): {
			metadata: {
				namespace: NS
				labels:    Redis.labels
			}
			spec: {
				selector: Redis.labels
				ports: [{name: "redis", port: Redis.port, targetPort: "redis"}]
			}
		}

		AuthorizationPolicy: (Redis.name): {
			metadata: namespace: NS
			spec: {
				selector: matchLabels: Redis.labels
				action: "ALLOW"
				rules: [{from: [{source: principals: ["\(Istio.trustDomain)/ns/\(NS)/sa/\(Name)"]}]}]
			}
		}

		// Quay's client: confidential, standard flow alone, with the three
		// callbacks Quay's Keycloak provider uses, for login, for attaching
		// a login to an existing user, and for the CLI token page. The
		// controller generates the secret once and delivers it to
		// quay-oidc here. The client gets the realm's default scopes,
		// groups among them. No PKCE method is set (Config, above).
		Client: (Name): {
			metadata: namespace: NS
			spec: {
				clientId:    Q.clientId
				type:        "confidential"
				description: "Quay"
				instanceRef: PlatformController.instance
				redirectUris: [for P in ["", "/attach", "/cli"] {"\(Q.url)/oauth2/keycloak/callback\(P)"}]
				secretRef: Q.oidcSecret
			}
		}

		// The Client names the Instance in keycloak, another namespace,
		// which the platform controller allows only with a ReferenceGrant there.
		ReferenceGrant: "\(Name)-clients": {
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

		// The organizations (Q13), each with the platformowners team synced
		// from the platform owners' group as admin. They name no caBundle: the
		// controller trusts the private root through SSL_CERT_DIR
		// (components/holos-controller), and reads its token from
		// Q.credentials.controller, seabank-controller-quay-creds,
		// below, which each names in credentialsSecretRef: the CRD's
		// default is the upstream name, holos-controller-quay-creds.
		// Orphan, so deleting one, or Argo CD pruning it, leaves the
		// organization and its images in Quay: they are not in git.
		for O in Q.organizations if O.rendered {
			Organization: (O.name): {
				metadata: namespace: NS
				spec: {
					name:           O.name
					email:          "quay+\(O.name)@\(Site.emailDomain)"
					deletionPolicy: "Orphan"
					credentialsSecretRef: name: Q.credentials.controller
					syncedTeams: [{
						name:      Q.ownersTeam
						oidcGroup: SecretsManager.owners
						role:      "admin"
					}]
					if len(O.robots) > 0 {
						robots: [for R in O.robots {
							name: R.name
							role: R.role
							secrets: [for S in R.secrets {S}]
						}]
					}
				}
			}
		}

		// The grants that let the Organizations here write their robots'
		// Secrets (Promotion, components/promotion.cue): holos-controller
		// writes one only where a grant in its namespace names it, from
		// Organization in this namespace. One for each Secret, by its name,
		// so a grant never reaches a Secret the platform did not name. Wave
		// -1, so it is there before the Organization asks for it. Not the
		// ones into Kargo's Project's namespace, or its shared one, and
		// Kyverno's, which the kargo and kyverno components render, nor holos-api's pull Secret's, which
		// the holos-api component renders, nor the previews' worker's, which
		// temporal-worker-controller does, nor those of
		// capabilities-controller, capabilities-repositories,
		// capabilities-projects and capabilities-temporal, which the capabilities
		// component does, nor telemetry-reader's and caller-lookup's, which their components do: each namespace is theirs, and a
		// grant here would fail this sync on a new cluster until the
		// component, later in the stack, made it.
		for O in Q.organizations if O.rendered for R in O.robots for S in R.secrets
		if S.namespace != Promotion.kargo.project && S.namespace != Kyverno.namespace && S.namespace != HolosAPI.namespace && S.namespace != Temporal.previews.name && S.namespace != Capabilities.controller.namespace && S.namespace != Capabilities.repositories.namespace && S.namespace != Capabilities.projects.namespace && S.namespace != Capabilities.temporal.namespace && S.namespace != TelemetryReader.namespace && S.namespace != CallerLookup.namespace {
			ReferenceGrant: (S.name): (#RobotGrant & {secret: S}).grant
		}

		// The demo actor's repository, public (Q13), with its Organization:
		// atelet pulls actor images with no pull secret. The actor template
		// pins its digest.
		if Q.organizations.demo.rendered {
			Repository: "demo-echo": {
				metadata: namespace: NS
				spec: {
					organizationRef: Q.organizations.demo.name
					name:            "echo"
					visibility:      "public"
					description:     "The demo actor's image, public so atelet can pull it anonymously."
					deletionPolicy:  "Orphan"
					credentialsSecretRef: name: Q.credentials.controller
				}
			}
		}

		// holos-api's repository, private (HolosAPI.registry): a robot
		// cannot make one by pushing. Orphan, as the others are.
		if HolosAPI.registry.rendered {
			Repository: "\(HolosAPI.registry.org)-\(HolosAPI.registry.repository)": {
				metadata: namespace: NS
				spec: {
					organizationRef: HolosAPI.registry.org
					name:            HolosAPI.registry.repository
					visibility:      "private"
					description:     "The Holos API server's image, private (HolosAPI.registry, components/holos-api.cue)."
					deletionPolicy:  "Orphan"
					credentialsSecretRef: name: Q.credentials.controller
				}
			}
		}

		// The static site server's repository, public, beside holos-api's
		// (HolosAPI.staticSites.registry): Substrate's workers pull an actor's
		// image with no pull secret, as demo's.
		if HolosAPI.registry.rendered {
			let SR = HolosAPI.staticSites.registry
			Repository: "\(HolosAPI.registry.org)-\(SR.repository)": {
				metadata: namespace: NS
				spec: {
					organizationRef: HolosAPI.registry.org
					name:            SR.repository
					visibility:      "public"
					description:     "The static site server's image, public so atelet can pull it anonymously (HolosAPI.staticSites, components/holos-api.cue)."
					deletionPolicy:  "Orphan"
					credentialsSecretRef: name: Q.credentials.controller
				}
			}
		}

		// The capabilities' repositories, private, one for each image
		// (Capabilities.registry), Orphan as the others are.
		if Capabilities.registry.rendered {
			let CR = Capabilities.registry
			for _, R in CR.repositories {
				Repository: "\(CR.org)-\(R)": {
					metadata: namespace: NS
					spec: {
						organizationRef: CR.org
						name:            R
						visibility:      "private"
						description:     "The image \(R) of holos-run/capabilities, private (Capabilities.registry, components/capabilities.cue)."
						deletionPolicy:  "Orphan"
						credentialsSecretRef: name: Q.credentials.controller
					}
				}
			}
		}

		// The promotion organizations' repositories, private, each in
		// both organizations (Promotion.repositories), Orphan as the demo's
		// is: deleting one leaves its artifacts in Quay.
		if Promotion.enabled
		for O in [Promotion.candidates, Promotion.trusted]
		for R in Promotion.repositories {
			Repository: "\(O)-\(R)": {
				metadata: namespace: NS
				spec: {
					organizationRef: Q.organizations[O].name
					name:            R
					visibility:      "private"
					description:     "The \(R) artifact, private (Promotion, components/promotion.cue)."
					deletionPolicy:  "Orphan"
					credentialsSecretRef: name: Q.credentials.controller
					// Quay tells Kargo of each push to the one repository its
					// Warehouse watches (Promotion.kargo.receiver).
					if O == Promotion.trusted && R == Promotion.artifacts.apps {
						webhook: urlSecretRef: {
							name: Promotion.kargo.receiver.url.name
							key:  Promotion.kargo.receiver.url.key
						}
					}
				}
			}
		}

		// The URL Quay posts a push to trusted's apps repository to, made
		// from the generated secret as Kargo makes it
		// (Promotion.kargo.receiver). Owner, so it follows the secret and
		// the template. Wave 1, after the ExternalSecret that generates the
		// secret, so it does not report Degraded for the want of it.
		if Promotion.enabled {
			let W = Promotion.kargo.receiver
			ExternalSecret: (W.url.name): {
				metadata: {
					namespace: NS
					annotations: "argocd.argoproj.io/sync-wave": "1"
				}
				spec: {
					refreshInterval: "1h"
					secretStoreRef: {kind: "SecretStore", name: NS}
					target: {
						creationPolicy: "Owner"
						template: {
							engineVersion: "v2"
							mergePolicy:   "Replace"
							data: (W.url.key): W.urlTemplate
						}
					}
					dataFrom: [{extract: key: W.secret.name}]
				}
			}
		}

		// The RustFS keys' copy, from the immutable rustfs-quay the rustfs
		// component generates, through the store below. Owner, as every
		// copy is: it follows its source.
		ExternalSecret: (RustFS.keys): {
			metadata: namespace: NS
			spec: {
				refreshInterval: "1h"
				secretStoreRef: {kind: "SecretStore", name: RustFS.namespace}
				target: creationPolicy: "Owner"
				dataFrom: [{extract: key: RustFS.keys}]
			}
		}

		// The platform controller's Quay credential, url, token and username, the
		// Secret its Quay reconcilers read from its own namespace, copied
		// from the platform secret cmd/quay-bootstrap writes (Q57). It is
		// here rather than in the controller's component, which syncs before Quay
		// exists: an ExternalSecret there would keep that Application
		// Degraded, and the root would never reach this one. Until bootstrap
		// has run, it reports SecretSyncedError.
		ExternalSecret: (Q.credentials.controller): {
			metadata: namespace: PlatformController.namespace
			spec: {
				refreshInterval: "1h"
				secretStoreRef: {kind: "SecretStore", name: "platform"}
				target: creationPolicy: "Owner"
				dataFrom: [{extract: key: Q.credentials.platform}]
			}
		}
	}

	resources: (#GeneratedSecret & {
		name:      DB
		namespace: NS
		username:  Owner
	}).resources

	// SECRET_KEY and DATABASE_SECRET_KEY. DATABASE_SECRET_KEY encrypts fields
	// in the database, so it must not change while the database lives: the
	// generated Secret is immutable, and a rebuilt cluster makes both anew
	// with the database.
	resources: (#GeneratedSecret & {
		name:      SecretKeys
		namespace: NS
		generator: spec: secretKeys: ["SECRET_KEY", "DATABASE_SECRET_KEY"]
	}).resources

	// The secret in the URL of Kargo's receiver of Quay's webhook
	// (Promotion.kargo.receiver), and the store the URL's ExternalSecret
	// reads it through, in this same namespace: it may get that and nothing
	// else.
	if Promotion.enabled {
		let W = Promotion.kargo.receiver
		resources: (#GeneratedSecret & {
			name:      W.secret.name
			namespace: NS
			generator: spec: secretKeys: [W.secret.key]
		}).resources
		resources: (#ScopedSecretStore & {
			name:      NS
			namespace: NS
			source:    NS
			secrets: [W.secret.name]
		}).resources
	}

	// The store for the RustFS keys: it may get rustfs-quay in rustfs and
	// nothing else.
	resources: (#ScopedSecretStore & {
		name:      RustFS.namespace
		namespace: NS
		source:    RustFS.namespace
		secrets: [RustFS.keys]
	}).resources

	// The store for the controller's credential, in the controller's
	// namespace: it may get quay-controller-token in
	// seabank-prj-platform and nothing else. Its reader is
	// seabank-controller-platform-reader.
	resources: (#ScopedSecretStore & {
		name:      "platform"
		namespace: PlatformController.namespace
		secrets: [Q.credentials.platform]
	}).resources
}).tasks
