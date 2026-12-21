package holos

import "list"

// keycloak is the platform's one identity provider (interview Q11): Keycloak
// 26.8.2, run by the Keycloak Operator (the keycloak-operator component) from
// the Keycloak resource here, with its own one-instance CloudNativePG
// cluster, behind the ingress gateway at keycloak.<ingressDomain>. That URL
// is the issuer every token carries,
// https://keycloak.treasury.bank.internal/realms/<realm>, and pods and the
// laptop resolve it alike, to the gateway. The realm, default, is
// keycloak-realm's, imported once and then reconciled in part by the
// platform controller; this component is the server and its database alone, and
// the master realm its bootstrap admin logs in to.
//
// The gateway terminates TLS with the private CA's wildcard and reaches the
// server over HBONE, as it does hello, so Keycloak serves plain HTTP in the
// cluster, with its full URL set and the gateway's X-Forwarded headers
// trusted, and the operator's own Ingress is off. The namespace, which the
// keycloak-operator component renders, is in the mesh, the database's pods
// included: Keycloak reaches PostgreSQL over HBONE too.
//
// Both passwords are generated in the cluster (#GeneratedSecret), each a
// kubernetes.io/basic-auth Secret with a fixed username:
//
//   - keycloak-admin, the bootstrap admin, user admin, which the operator
//     gives the server to create in the master realm on its first start.
//   - keycloak-db, the database's owner, user keycloak, which CloudNativePG's
//     initdb creates the owner with and Keycloak connects as.
//
// They stay here, where they are used (Q46); nothing copies them out.

// KC is Keycloak (components/keycloak.cue), under a name the resources'
// Keycloak kind does not hide.
let KC = Keycloak
let Namespace = KC.namespace

// DB is the CloudNativePG cluster's name. CloudNativePG names its read-write
// Service <name>-rw.
let DB = "keycloak-db"

// Database and Owner are the database initdb creates and its owner, who is
// the user Keycloak connects as. Keycloak never uses the superuser, which
// CloudNativePG leaves disabled by default.
let Database = "keycloak"
let Owner = "keycloak"

// Registration is the rule that sends an MCP client's registration to the
// Holos API (HolosAPI.registration, components/holos-api.cue) in place of the
// server, on both Gateways, where the cluster runs the API. A POST alone:
// any other request on the path goes on to Keycloak, or on the second
// Gateway nowhere. The API's namespace grants the reference
// (components/holos-api).
let Registration = [if HolosAPI.enabled {
	matches: [{
		method: "POST"
		path: {type: "Exact", value: HolosAPI.registration.keycloakPath}
	}]
	filters: [{
		type: "URLRewrite"
		urlRewrite: path: {type: "ReplaceFullPath", replaceFullPath: HolosAPI.registration.path}
	}]
	backendRefs: [{name: HolosAPI.server, namespace: HolosAPI.namespace, port: HolosAPI.port}]
}]

// Admin is the bootstrap admin's username. The operator's own default is
// temp-admin, for an admin meant to be replaced by hand. This one is not: it
// is the platform's lasting admin of the master realm, its credential
// generated and kept in the cluster. The platform controller does not use
// it: it logs in to the realm default as its own client,
// svc-seabank-controller. The
// server still flags any bootstrap admin as temporary and says so in the
// admin console; the flag changes nothing else.
let Admin = "admin"

// AdminReconcileScript is the keycloak-admin CronJob's: it makes the master
// realm's admin log in with keycloak-admin's password, and changes nothing
// when it already does.
let AdminReconcileScript = #"""
#!/bin/bash
set -euo pipefail
KCADM=/opt/keycloak/bin/kcadm.sh
CFG=/tmp/kcadm.config
login() { $KCADM config credentials --config "$CFG" --server "$SERVER" --realm master --user "$1" --password "$2" >/dev/null 2>&1; }
if login "$ADMIN_USERNAME" "$ADMIN_PASSWORD"; then
  echo "admin logs in with keycloak-admin; nothing to do"; exit 0
fi
echo "admin does not log in with keycloak-admin; recovering"
export RECOVERY_USERNAME="recovery-$(date +%s)"
export RECOVERY_PASSWORD="$(head -c 32 /dev/urandom | base64 | tr -dc 'A-Za-z0-9')"
/opt/keycloak/bin/kc.sh bootstrap-admin user --username:env RECOVERY_USERNAME --password:env RECOVERY_PASSWORD --no-prompt
login "$RECOVERY_USERNAME" "$RECOVERY_PASSWORD"
k() { $KCADM "$@" --config "$CFG"; }
id=$(k get users -r master -q username="$ADMIN_USERNAME" -q exact=true --fields id --format csv --noquotes)
if [ -z "$id" ]; then
  k create users -r master -s username="$ADMIN_USERNAME" -s enabled=true
fi
k update users/$(k get users -r master -q username="$ADMIN_USERNAME" -q exact=true --fields id --format csv --noquotes) -r master -s enabled=true
k add-roles -r master --uusername "$ADMIN_USERNAME" --rolename admin
k set-password -r master --username "$ADMIN_USERNAME" --new-password "$ADMIN_PASSWORD"
rid=$(k get users -r master -q username="$RECOVERY_USERNAME" -q exact=true --fields id --format csv --noquotes)
k delete users/$rid -r master
rm -f "$CFG"
login "$ADMIN_USERNAME" "$ADMIN_PASSWORD"
echo "admin's password set from keycloak-admin"
"""#

// PostgreSQLImage is the image CloudNativePG 1.30.1 runs by default,
// PostgreSQL 18.6, pinned by tag (Cluster.pins.keycloak.postgresql) so an
// operator upgrade does not move the database to a new major version by itself.
let PostgreSQLImage = "ghcr.io/cloudnative-pg/postgresql:\(Cluster.pins.keycloak.postgresql)"

// Sizing is the cluster's (#Cluster.sizing), under a name the resources'
// Cluster kind does not hide.
let Sizing = Cluster.sizing

holos: spec: tasks: (#ResourcesTasks & {
	resources: {
		// The database: one instance, one volume on the default class
		// (Storage), and a bootstrap initdb that creates the keycloak database
		// owned by keycloak, with the password from keycloak-db. Argo CD
		// does not prune it: the Cluster owns its volume, which the class
		// reclaims with Delete, so the Cluster dropping out of the render
		// while the Application stays would otherwise drop every realm.
		// Nothing here stands in
		// the way of a backup stanza later (interview Q11): the WAL and the
		// data are on the one volume, and no plugin or object store is set.
		Cluster: (DB): {
			metadata: {
				namespace: Namespace
				annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
			}
			spec: {
				instances: 1
				// No PodDisruptionBudget. With one instance CloudNativePG's
				// keycloak-db-primary budget allows no disruption, so a
				// drain or upgrade of the node holding the database would
				// hang forever. One instance already means downtime on a
				// drain; a hang is worse.
				enablePDB: false
				imageName: PostgreSQLImage
				storage: size: "10Gi"
				bootstrap: initdb: {
					database: Database
					owner:    Owner
					secret: name: DB
				}
				// 256Mi of memory, unless the cluster asks for less
				// (#Cluster.sizing).
				resources: {
					requests: cpu: "100m"
					if Sizing.memoryRequests.keycloakDatabase != _|_ {
						requests: memory: Sizing.memoryRequests.keycloakDatabase
					}
					if Sizing.memoryRequests.keycloakDatabase == _|_ {
						requests: memory: "256Mi"
					}
					limits: memory: "1Gi"
				}
			}
		}

		Keycloak: (KC.name): {
			metadata: namespace: Namespace
			spec: {
				// One server. More would cluster over JGroups, which the
				// operator configures, but one is the base's size.
				instances: 1

				// The database, as CloudNativePG serves it: the read-write
				// Service in this namespace, and the owner's Secret. With a
				// database set the operator runs the server with start, the
				// production mode, never start-dev.
				db: {
					vendor:   "postgres"
					host:     "\(DB)-rw"
					port:     5432
					database: Database
					usernameSecret: {name: DB, key: "username"}
					passwordSecret: {name: DB, key: "password"}
				}

				// Plain HTTP on 8080, the port the operator's Service, and
				// the route, reach. The gateway terminates TLS.
				http: {
					httpEnabled: true
					httpPort:    KC.port
				}

				// The full URL, so every URL Keycloak writes, the issuer
				// first, is the gateway's, whatever host a request came in
				// with. strict stays on and backchannelDynamic off: a pod
				// calls the same URL a browser does, through the gateway,
				// so Keycloak never advertises its plain HTTP Service.
				hostname: hostname: KC.url

				// The gateway sets X-Forwarded-For and X-Forwarded-Proto,
				// and from outside the cluster only the gateway reaches the
				// server's port. A pod in the cluster can reach
				// keycloak-service:8080 directly and forge
				// X-Forwarded-For, which Keycloak records as the client's
				// address in its logs and events, and nothing more: the
				// hostname is fixed above. proxy.trustedAddresses cannot
				// narrow this cleanly, since the gateway's connections
				// arrive from its pods' addresses, anywhere in the pod
				// network.
				proxy: headers: "xforwarded"

				// No Prometheus Operator, so no ServiceMonitor. Without
				// this the operator reports a warning on the resource that
				// it is not creating one.
				serviceMonitor: enabled: false

				// The route below is the way in. The operator's default, an
				// Ingress for the hostname, is off.
				ingress: enabled: false

				// The bootstrap admin, created in the master realm on the
				// server's first start, from keycloak-admin's username and
				// password. Once the master realm has an admin the server
				// ignores it, so a rotated keycloak-admin changes nothing
				// in Keycloak by itself (README.md, Keycloak).
				bootstrapAdmin: user: secret: "keycloak-admin"

				// The private root, for any outbound call the server makes
				// to a bank.internal name, such as a later identity broker
				// or backchannel call through the gateway. The operator
				// takes a ConfigMap here and mounts it among the server's
				// truststore paths, beside the image's own public roots, so
				// trust-manager's private-ca ConfigMap, which it keeps in
				// every namespace, is used as it is, with no copy into a
				// Secret.
				truststores: (PrivateCA.bundle): configMap: name: PrivateCA.bundle

				// Keycloak does not call the Kubernetes API, and the
				// operator would otherwise add the token's cluster CA to the
				// truststore.
				automountServiceAccountToken: false

				// The JVM's heap is a share of the memory limit, which the
				// operator sets; a 2Gi limit gives the heap about 1.4Gi, a
				// fifth of a worker.
				resources: {
					requests: {cpu: "500m", memory: "1Gi"}
					limits: memory: "2Gi"
				}
			}
		}

		// The operator puts a NetworkPolicy, keycloak-network-policy, on the
		// server's pods that admits their own ports alone: 8080, the
		// management port 9000, and JGroups'. In the mesh, ztunnel delivers
		// a meshed client's connection, the gateway's included, to the pod
		// on 15008, HBONE, and forwards it to 8080 inside the pod, so that
		// policy would drop it; the CRD can narrow the policy's sources but
		// not add a port. Policies add up, so this one admits 15008 to the
		// same pods beside it. ztunnel authenticates every HBONE peer with
		// mutual TLS, so the source is left open. The kubelet's probes of
		// 9000 come from 169.254.7.127, which cilium-resources' policy
		// admits.
		NetworkPolicy: "\(KC.name)-allow-hbone": {
			metadata: namespace: Namespace
			spec: {
				// The operator's own policy's selector, the labels it puts
				// on the server's pods.
				podSelector: matchLabels: {
					app:                            "keycloak"
					"app.kubernetes.io/instance":   KC.name
					"app.kubernetes.io/managed-by": "keycloak-operator"
				}
				policyTypes: ["Ingress"]
				ingress: [{ports: [{protocol: "TCP", port: 15008}]}]
			}
		}

		// The admin's credential, kept in step with keycloak-admin. The
		// server reads keycloak-admin only to create the admin in an empty
		// master realm, so without this a Secret made again, a password set
		// by hand, or a database restored under a new Secret leaves the
		// admin with a password no Secret holds. Each hour, and at once by
		// kubectl create job --from=cronjob/keycloak-admin, the job logs in
		// as admin with the Secret. When that fails it makes a temporary
		// admin of its own, with kc.sh bootstrap-admin against the database,
		// uses it to create or enable admin, give it the master realm's
		// admin role and set its password to the Secret's, and then deletes
		// it. So keycloak-admin is always the master realm's credential,
		// and a kubeconfig that reads the Secret can log in.
		ConfigMap: "keycloak-admin": {
			metadata: namespace: Namespace
			data: "reconcile.sh": AdminReconcileScript
		}

		CronJob: "keycloak-admin": {
			metadata: namespace: Namespace
			spec: {
				schedule:                   "17 * * * *"
				concurrencyPolicy:          "Forbid"
				successfulJobsHistoryLimit: 1
				failedJobsHistoryLimit:     1
				jobTemplate: spec: {
					backoffLimit:            2
					ttlSecondsAfterFinished: 86400
					template: spec: {
						restartPolicy:                "Never"
						automountServiceAccountToken: false
						securityContext: {
							runAsNonRoot: true
							runAsUser:    1000
							runAsGroup:   0
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  "reconcile"
							image: KC.images.server
							command: ["/bin/bash", "/scripts/reconcile.sh"]
							env: [
								{name: "SERVER", value: "http://\(KC.service):\(KC.port)"},
								{name: "ADMIN_USERNAME", valueFrom: secretKeyRef: {name: "keycloak-admin", key: "username"}},
								{name: "ADMIN_PASSWORD", valueFrom: secretKeyRef: {name: "keycloak-admin", key: "password"}},
								// The server's database settings, as the
								// operator gives them to the server, for
								// kc.sh bootstrap-admin. The cache is local,
								// so the job never joins the server's
								// cluster.
								{name: "KC_DB", value: "postgres"},
								{name: "KC_DB_URL_HOST", value: "\(DB)-rw"},
								{name: "KC_DB_URL_PORT", value: "5432"},
								{name: "KC_DB_URL_DATABASE", value: Database},
								{name: "KC_DB_USERNAME", valueFrom: secretKeyRef: {name: DB, key: "username"}},
								{name: "KC_DB_PASSWORD", valueFrom: secretKeyRef: {name: DB, key: "password"}},
								{name: "KC_CACHE", value: "local"},
								{name: "KC_HOSTNAME", value: KC.url},
								{name: "KC_HTTP_ENABLED", value: "true"},
							]
							// kc.sh builds the server before bootstrap-admin
							// runs, and writes the build under /opt/keycloak.
							securityContext: {
								allowPrivilegeEscalation: false
								capabilities: drop: ["ALL"]
							}
							// A small request: most runs only log in with
							// kcadm. The recovery path starts the server's
							// JVM, which the 1Gi limit leaves room for. The
							// request counts on tidepool's one worker
							// (holos/rendertest, TestTidepoolWorkerMemoryRequests).
							resources: {
								requests: {cpu: "100m", memory: "128Mi"}
								limits: memory: "1Gi"
							}
							volumeMounts: [{name: "scripts", mountPath: "/scripts"}]
						}]
						volumes: [{name: "scripts", configMap: name: "keycloak-admin"}]
					}
				}
			}
		}

		HTTPRoute: (KC.name): {
			metadata: namespace: Namespace
			spec: {
				// The private name keeps answering beside the public one,
				// so a client still set to it reaches the server and its
				// metadata, which names the one issuer. A console opened
				// there may not finish its sign-in: the start page links
				// the one URL.
				parentRefs: [IngressGateway.parentRef, if PublicNames.enabled {PublicNames.parentRef}]
				hostnames: [IngressGateway.hosts.keycloak, if PublicNames.enabled {PublicNames.hosts.keycloak}]
				rules: list.Concat([Registration, [{backendRefs: [{name: KC.service, port: KC.port}]}]])
			}
		}

		// What the second Gateway serves of Keycloak (PublicNames.paths), and
		// nothing else but client registration, which the Holos API answers:
		// not the sign-in page, the admin console, the admin API or the
		// master realm.
		if PublicNames.open {
			HTTPRoute: "\(KC.name)-public": {
				metadata: namespace: Namespace
				spec: {
					parentRefs: [PublicNames.gateway.#ParentRef & {sectionName: "keycloak"}]
					hostnames: [PublicNames.hosts.keycloak]
					rules: list.Concat([Registration, [{
						matches: (PublicNames.#Matches & {service: "keycloak"}).out
						backendRefs: [{name: KC.service, port: KC.port}]
					}]])
				}
			}
		}
	}

	resources: (#GeneratedSecret & {
		name:      "keycloak-admin"
		namespace: Namespace
		username:  Admin
	}).resources

	resources: (#GeneratedSecret & {
		name:      DB
		namespace: Namespace
		username:  Owner
	}).resources
}).tasks
