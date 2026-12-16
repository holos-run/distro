package holos

import "strings"

// The platform's onyx layer kinds (Holos_API, stacks-as-ordered-layers),
// onyx-data and onyx-workers, Kinds of api.holos.run in holos-api's own
// namespace, where every project reads them and a project's own kind of the
// same name loses to them. Argo CD syncs them, which the writers' policy lets
// it do in this namespace alone (components/holos-api, Writers). They render
// only where the server serves layers (HolosAPI.layers).
//
// Each is the record of the onyx-foss fork's holos branch,
// deployment/holos/kinds/<kind>.yaml, field for field in spec: the fork keeps
// the YAML beside the code that runs in the kinds, and the distro renders
// it. A change to one goes to both. The images are pinned here (OnyxImages),
// each by its index digest, as the fork pins them.
//
//   - onyx-data: the lowest layer of a schema revision. Its Postgres, Valkey
//     and bucket, and one actor running nginx in front of OpenSearch, with
//     the index on a durable directory. It gives the secret onyx, the owner
//     connection of each, to the workers role alone.
//   - onyx-workers: Onyx's background and the indexing model server in one
//     actor, on an onyx-data layer. It takes the secret onyx, reaches
//     holos.run for the docs it indexes, and is given the credential
//     anthropic-api-key, which the egress gateway puts in x-api-key for the
//     projects the cluster names (providers.holosAPI.credentials,
//     clusters.cue): the credential provider refuses every other project.
//     It is ready when its log says the docs are indexed, which the server
//     reads from the worker pod's log (HolosAPI.layers.workerLogs).

// OnyxImages are the images of the onyx layer kinds. nginx and backend are
// the fork's images of its commit 0938fdc on the holos branch; the model
// server is the one its deployment/fly composes pin, from df396d1, and
// OpenSearch is upstream's 3.10.1. Each is under a prefix of
// HolosAPI.layers.registries, which the server refuses a layer's image
// outside of, and cue vet checks it (below).
let OnyxCommit = "0938fdc3b8b9a6041876f0b31bb0fa8b04f8e439"
let OnyxImages = {
	nginx:      "ghcr.io/holos-run/onyx-layer-opensearch-nginx:sha-\(OnyxCommit)@sha256:0e28b02d8d15b6b086438b4e1e5f06f6a2bef844d0912b7e0a748a4db74d24e5"
	backend:    "ghcr.io/holos-run/onyx-backend:sha-\(OnyxCommit)@sha256:771b83baaa74f23802f158257a0fcae6ebd6bfc7b097bc696f6106270eab801a"
	model:      "ghcr.io/holos-run/onyx-model-server:sha-df396d1cc14261f3a8399fae875fcc03a02c0062@sha256:90ac988aec1f7e054f4ad50a702a2fb8bdedb3592c92e19d5e7c10f5364c949c"
	opensearch: "docker.io/opensearchproject/opensearch:3.10.1@sha256:02358b2be62b268a404a54581184d027ac0dfa8f875be15fe4c4fa3f8884f464"
}

// Every image of the kinds is under a registry the server takes, and every
// credential they name is one holos-api can give.
_onyxKindsCheck: {
	for K in _OnyxKinds for C in K.spec.containers {
		let Prefixes = [for R in HolosAPI.layers.registries if strings.HasPrefix(C.image, R) {R}]
		"\(K.metadata.name)/\(C.name)": len(Prefixes) & >0
	}
	for K in _OnyxKinds if K.spec.credentials != _|_ for C in K.spec.credentials {
		"\(K.metadata.name)/credential/\(C.name)": HolosAPI.actors.credentials.platformSecrets[C.name].key
	}
}

// _OnyxKinds are the Kinds, by name.
_OnyxKinds: {
	"onyx-data": {
		apiVersion: "api.holos.run/v1alpha1"
		kind:       "Kind"
		metadata: {
			name:      "onyx-data"
			namespace: HolosAPI.namespace
		}
		spec: {
			displayName: "Onyx data"
			description: "The Postgres, Valkey, bucket and OpenSearch index of one Onyx schema revision, shared by every Onyx stack of that revision."
			type:        "Layer"
			role:        "data"
			parameters: [{
				name:        "schema"
				required:    true
				description: "The alembic revision at the head of the fork's migrations, such as 6fb778103ec0."
			}]
			dataServices: [{
				name: "db"
				type: "Postgres"
			}, {
				name: "cache"
				type: "Valkey"
			}, {
				name: "files"
				type: "Bucket"
			}]
			containers: [{
				// nginx on :80 in front of OpenSearch, which will not run as root and so
				// cannot bind port 80 itself. It answers the readiness probe and refuses
				// the security API to every user but admin (deployment/fly/layer-opensearch/nginx.conf).
				name:  "app"
				image: OnyxImages.nginx
				ports: [{
					name:          "http"
					containerPort: 80
				}]
				readinessProbe: httpGet: {
					path: "/_holos/ready"
					port: 80
				}
				cpu:    "100m"
				memory: "128Mi"
			}, {
				// One OpenSearch node, as deployment/fly/layer-opensearch/compose.yaml
				// runs it: admin alone, its password the layer's, HTTP on loopback
				// without TLS, and only the security, k-NN and neural-search plugins.
				// Under gVisor the durable directory is held in the actor's memory, so
				// memory holds the 2 GB heap, about 1 GB of the JVM's own and this 1 GB
				// of data.
				name:   "opensearch"
				image:  OnyxImages.opensearch
				cpu:    "2"
				memory: "4864Mi"
				durableDirs: [{
					path: "/usr/share/opensearch/data"
					size: "1Gi"
				}]
				env: [{
					name:  "OPENSEARCH_JAVA_OPTS"
					value: "-Xms2g -Xmx2g"
				}, {
					name:  "DISABLE_PERFORMANCE_ANALYZER_AGENT_CLI"
					value: "true"
				}, {
					name:  "DISABLE_INSTALL_DEMO_CONFIG"
					value: "true"
				}, {
					name: "OPENSEARCH_ADMIN_PASSWORD"
					valueFrom: generated: "opensearch-admin-password"
				}]
				command: [
					"/bin/bash",
					"-c",
					#"""
						set -euo pipefail
						: "${OPENSEARCH_ADMIN_PASSWORD:?the layer sets OPENSEARCH_ADMIN_PASSWORD}"
						C=/usr/share/opensearch/config
						S="$C/opensearch-security"
						umask 077
						hash=$(/usr/share/opensearch/plugins/opensearch-security/tools/hash.sh -env OPENSEARCH_ADMIN_PASSWORD 2>/dev/null | tail -n 1)
						case "$hash" in '$2'*) ;; *) echo "hash.sh made no bcrypt hash" >&2; exit 1 ;; esac
						printf '%s\n' '_meta:' '  type: "internalusers"' '  config_version: 2' 'admin:' "  hash: \"$hash\"" '  reserved: true' '  backend_roles:' '  - "admin"' '  description: "The data layer admin"' > "$S/internal_users.yml"
						pass=$(head -c 24 /dev/urandom | base64 | tr -d '/+=')
						rm -f "$C/transport.p12" "$C/transport-trust.p12" "$C/transport.crt"
						keytool -genkeypair -alias node -keyalg EC -groupname secp256r1 -dname "CN=opensearch-node" \
						  -ext "san=dns:localhost,ip:127.0.0.1" -validity 3650 -storetype PKCS12 \
						  -keystore "$C/transport.p12" -storepass "$pass" -keypass "$pass" -noprompt 2>/dev/null
						keytool -exportcert -alias node -keystore "$C/transport.p12" -storepass "$pass" -file "$C/transport.crt" 2>/dev/null
						keytool -importcert -alias node -file "$C/transport.crt" -storetype PKCS12 \
						  -keystore "$C/transport-trust.p12" -storepass "$pass" -noprompt 2>/dev/null
						unset OPENSEARCH_ADMIN_PASSWORD OPENSEARCH_INITIAL_ADMIN_PASSWORD
						for p in /usr/share/opensearch/plugins/*; do
						  case "${p##*/}" in
						    opensearch-security|opensearch-knn|opensearch-neural-search) ;;
						    *) rm -rf "$p" ;;
						  esac
						done
						exec ./opensearch-docker-entrypoint.sh opensearch \
						  -Ediscovery.type=single-node \
						  -Enetwork.host=127.0.0.1 \
						  -Ehttp.port=9200 \
						  -Ebootstrap.memory_lock=false \
						  -Enode.store.allow_mmap=false \
						  -Eplugins.security.ssl.http.enabled=false \
						  -Eplugins.security.ssl.transport.keystore_type=PKCS12 \
						  -Eplugins.security.ssl.transport.keystore_filepath=transport.p12 \
						  -Eplugins.security.ssl.transport.keystore_password="$pass" \
						  -Eplugins.security.ssl.transport.truststore_type=PKCS12 \
						  -Eplugins.security.ssl.transport.truststore_filepath=transport-trust.p12 \
						  -Eplugins.security.ssl.transport.truststore_password="$pass" \
						  -Eplugins.security.ssl.transport.enforce_hostname_verification=false \
						  -Eplugins.security.nodes_dn=CN=opensearch-node \
						  -Eplugins.security.allow_default_init_securityindex=true \
						  -Eaction.destructive_requires_name=true \
						  -Eplugins.security.restapi.roles_enabled=all_access

						"""#,
				]
			}]

			// What the workers layer above gets, in the names Onyx reads
			// (backend/onyx/configs/app_configs.py). Every key reaches every container
			// that takes the secret. It holds the owner credentials of each data
			// service, so only the workers role takes it; no stack does. Scoped
			// credentials for stacks are a later item.
			secretsGiven: [{
				name:        "onyx"
				description: "The owner connection of the layer's Postgres, Valkey, bucket and OpenSearch, and the secret that signs Onyx's tokens."
				takerRoles: ["workers"]
				values: [{
					// Postgres by TLS passthrough: with DATABASE_CA_PEM set and no TLS
					// setting, Onyx verifies the server (verify-full) and starts TLS
					// directly (sslnegotiation=direct), which a passthrough needs.
					name: "POSTGRES_HOST"
					valueFrom: dataService: {name: "db", key: "host"}
				}, {
					name: "POSTGRES_PORT"
					valueFrom: dataService: {name: "db", key: "port"}
				}, {
					name: "POSTGRES_DB"
					valueFrom: dataService: {name: "db", key: "database"}
				}, {
					name: "POSTGRES_USER"
					valueFrom: dataService: {name: "db", key: "username"}
				}, {
					name: "POSTGRES_PASSWORD"
					valueFrom: dataService: {name: "db", key: "password"}
				}, {
					name: "DATABASE_CA_PEM"
					valueFrom: dataService: {name: "db", key: "ca.crt"}
				}, {
					// Valkey by TLS passthrough: REDIS_CA_PEM alone turns TLS on, and
					// Onyx checks the host name against it.
					name: "REDIS_HOST"
					valueFrom: dataService: {name: "cache", key: "host"}
				}, {
					name: "REDIS_PORT"
					valueFrom: dataService: {name: "cache", key: "port"}
				}, {
					name: "REDIS_PASSWORD"
					valueFrom: dataService: {name: "cache", key: "password"}
				}, {
					name: "REDIS_CA_PEM"
					valueFrom: dataService: {name: "cache", key: "ca.crt"}
				}, {
					// The bucket, in the project's RustFS, at its in-project name over
					// HTTP. Its user may use this one bucket alone, which exists, so
					// Onyx's setup finds it and makes none.
					name:  "FILE_STORE_BACKEND"
					value: "s3"
				}, {
					name: "S3_ENDPOINT_URL"
					valueFrom: dataService: {name: "files", key: "endpoint"}
				}, {
					name: "S3_AWS_ACCESS_KEY_ID"
					valueFrom: dataService: {name: "files", key: "AWS_ACCESS_KEY_ID"}
				}, {
					name: "S3_AWS_SECRET_ACCESS_KEY"
					valueFrom: dataService: {name: "files", key: "AWS_SECRET_ACCESS_KEY"}
				}, {
					name: "S3_FILE_STORE_BUCKET_NAME"
					valueFrom: dataService: {name: "files", key: "BUCKET_NAME"}
				}, {
					name: "AWS_REGION_NAME"
					valueFrom: dataService: {name: "files", key: "AWS_REGION"}
				}, {
					// OpenSearch at the layer's in-project name, port 80, over HTTP.
					name: "OPENSEARCH_HOST"
					valueFrom: layerHost: true
				}, {
					name:  "OPENSEARCH_REST_API_PORT"
					value: "80"
				}, {
					name:  "OPENSEARCH_USE_SSL"
					value: "false"
				}, {
					name:  "OPENSEARCH_ADMIN_USERNAME"
					value: "admin"
				}, {
					name: "OPENSEARCH_ADMIN_PASSWORD"
					valueFrom: generated: "opensearch-admin-password"
				}, {
					// Signs Onyx's tokens; every stack of the layer shares it, as they
					// share the users table.
					name: "USER_AUTH_SECRET"
					valueFrom: generated: "user-auth-secret"
				}]
			}]
			readiness: {
				probe: {
					container: "app"
					// A first boot of OpenSearch on gVisor is CPU-bound and took over 4
					// minutes on marina: the start polls for 480 s.
					probe: {
						httpGet: {
							path: "/_holos/ready"
							port: 80
						}
						period:           "15s"
						failureThreshold: 32
					}
				}
				timeout: "30m"
			}
		}
	}

	"onyx-workers": {
		apiVersion: "api.holos.run/v1alpha1"
		kind:       "Kind"
		metadata: {
			name:      "onyx-workers"
			namespace: HolosAPI.namespace
		}
		spec: {
			displayName: "Onyx workers"
			description: "Onyx's background workers and indexing model server for one schema revision. They run the migrations and the setup once for every Onyx stack of that revision."
			type:        "Layer"
			role:        "workers"
			containers: [{
				name:  "background"
				image: OnyxImages.backend
				dependsOn: ["data"]
				command: [
					"/bin/sh",
					"/app/scripts/holos_layer_background.sh",
				]
				cpu:    "1500m"
				memory: "4608Mi"
				env: [{
					// Two document-processing threads, not six, to stay in memory.
					name:  "CELERY_WORKER_DOCPROCESSING_CONCURRENCY"
					value: "2"
				}, {
					// The indexing container serves the indexing and the inference model.
					name:  "MODEL_SERVER_HOST"
					value: "127.0.0.1"
				}, {
					name:  "INDEXING_MODEL_SERVER_HOST"
					value: "127.0.0.1"
				}, {
					// Inside an actor every public name resolves to a private address,
					// so Onyx's default SSRF level refuses every fetch of the web
					// connector. The kind's egress allow list is the guard.
					name:  "MCP_SERVER_ALLOW_PRIVATE_NETWORK"
					value: "true"
				}, {
					// No downloads at runtime: the models, tokenizers and the cost map
					// are in the images.
					name:  "HF_HUB_OFFLINE"
					value: "1"
				}, {
					name:  "LITELLM_LOCAL_MODEL_COST_MAP"
					value: "True"
				}, {
					name:  "DISABLE_TELEMETRY"
					value: "true"
				}, {
					name:  "ONYX_AIRGAPPED"
					value: "true"
				}, {
					// The layer's setup (backend/onyx/holos_layer_setup.py): an LLM
					// provider with a placeholder key, which the egress gateway replaces
					// with the project's credential, and a web connector of the docs,
					// whose first index makes the layer ready.
					name:  "HOLOS_LAYER_LLM_PROVIDER"
					value: "anthropic"
				}, {
					name:  "HOLOS_LAYER_LLM_MODEL"
					value: "claude-haiku-5-5"
				}, {
					name:  "HOLOS_LAYER_DOCS_URL"
					value: "https://holos.run/docs/"
				}]
			}, {
				// The model server with CPU torch and the embedding model in the image,
				// on 0.0.0.0:9000, as in deployment/fly/compose.layer-background.yaml.
				name:   "indexing"
				image:  OnyxImages.model
				cpu:    "500m"
				memory: "1536Mi"
				env: [{
					name:  "INDEXING_ONLY"
					value: "True"
				}, {
					name:  "HF_HUB_OFFLINE"
					value: "1"
				}, {
					name:  "DISABLE_TELEMETRY"
					value: "true"
				}]
			}]
			secretsTaken: [{
				name:       "onyx"
				sourceRole: "data"
				containers: ["background"]
			}]
			// The web connector scrapes the docs. The gateway passes TLS through, so
			// the background checks the site's own certificate.
			egress: [{host: "holos.run"}]
			// The model provider's key, which the egress gateway puts in x-api-key.
			// The key never enters the actor.
			credentials: [{
				name:     "anthropic-api-key"
				required: true
				containers: ["background"]
				description: "The Anthropic API key of the layer's LLM provider."
			}]
			readiness: {
				// backend/onyx/holos_layer_watch.py writes this line once, after the
				// setup and the first successful index of the docs.
				logMatch: {
					container: "background"
					pattern:   "The layer's docs are indexed: [0-9]+ documents\\."
				}
				timeout: "60m"
			}
		}
	}
}
