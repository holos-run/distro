package holos

// AppRootExtras are the resources a root kind other than App renders of its
// own, beside the Claim and the MachinesAPI it nests (KRO.app.others,
// components/kro.cue), by the root's kind: each a child of the root's
// definition, which app.cue renders with the two compositions, the write
// guard's entries and KRO's grants. Each is in the namespace the root's
// Claim made, ${claim.status.namespace}, so KRO makes it once the Claim is
// Ready and removes it before the Claim, and kro-app-guard admits it there
// only for the root that Claim is named for (#ClaimMade). Its name holds no
// expression, so the guard holds it to exactly that name.
AppRootExtras: [string]: [...#AppRootExtra]

// #AppRootExtra is one of them: its resource id, its template, and its
// readyWhen, if any.
#AppRootExtra: {
	id: =~"^[a-z][a-zA-Z0-9]*$" & !="namespace" & !="claim" & !="machinesAPI" & !="schema"
	template: {
		apiVersion: string
		kind:       string
		metadata: {
			name:      =~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$"
			namespace: "${claim.status.namespace}"
			...
		}
		...
	}
	readyWhen?: [...string]
}

// AppRootRefs are, by the root kind, the objects outside the root that its
// definition reads and never writes: KRO external references, which the
// root's own resources (AppRootExtras) may read the data of, as
// ${dyn(base64.encode(<id>.data['<key>']))}: KRO types a Secret's data as
// CEL bytes and writes no bytes into a template, so the value is the base64
// string the API takes, as dyn where the template's schema says bytes. KRO
// reads them with its own cluster-wide reads
// (components/kro.cue), so a reference reads only a managed data service's
// record (KRO.app.services) or a Secret, and the definition names which
// with an expression of the record's spec, held by the record's schema. The
// write guard sees none of them, since KRO writes none.
AppRootRefs: [string]: [...#AppRootRef]

// #AppRootRef is one of them: its resource id, the object it reads, and
// when it is read (includeWhen) and ready (readyWhen).
#AppRootRef: {
	id: =~"^[a-z][a-zA-Z0-9]*$" & !="namespace" & !="claim" & !="machinesAPI" & !="schema"
	externalRef: {
		// A core Secret, or a record of a managed data service's kind in
		// the compositions' group and version.
		{apiVersion: "v1", kind: "Secret"} | {
			apiVersion: "\(KRO.app.group)/\(KRO.app.version)"
			kind:       or([for S in KRO.app.services {S.kind}])
		}
		metadata: {
			name:       string
			namespace?: string
		}
	}
	includeWhen?: [...string]
	readyWhen?: [...string]
}

// The onyx-standalone kind's own resources (OnyxStandalone,
// components/onyx-standalone.cue): the database and the fly secrets, and of
// its second version, onyx-standalone-v2 (OnyxStandalone.managed), the fly
// secrets that are no database's alone, since a person gets the database
// with fly launch --db=mpg.
//
// The Secrets each version's store reads are the ones its template names.
if OnyxStandalone.enabled {
	let O = OnyxStandalone
	_onyxStandaloneExtras: v1: _
	AppRootExtras: (O.kind):   _onyxStandaloneExtras.v1
	_onyxStoreSecrets: v1: [O.database.appSecret, O.database.caSecret, O.userAuth] & [for X in _onyxStandaloneExtras.v1 if X.id == "roleOnyxSecretsReader" for R in X.template.rules for N in R.resourceNames {N}]
}
if OnyxStandalone.managed.enabled {
	_onyxStandaloneExtras: v2:                    _
	AppRootExtras: (OnyxStandalone.managed.kind): _onyxStandaloneExtras.v2
	_onyxStoreSecrets: v2: [OnyxStandalone.userAuth] & [for X in _onyxStandaloneExtras.v2 if X.id == "roleOnyxSecretsReader" for R in X.template.rules for N in R.resourceNames {N}]
}

// _onyxStandaloneExtras are the resources of each version of the kind, by
// the version: v1 with its own database, v2 with none.
_onyxStandaloneExtras: [Version="v1" | "v2"]: {
	let O = OnyxStandalone
	let DB = O.database
	let NS = "${claim.status.namespace}"
	let OwnDatabase = Version == "v1"

	// Ready is a child's Ready condition, as the controller that reconciles
	// it reports it: CNPG for its Cluster, External Secrets for an
	// ExternalSecret.
	let Ready = {
		id:  string
		out: "${\(id).?status.?conditions.orValue([]).exists(c, c.type == 'Ready' && c.status == 'True')}"
	}
	let After = "machines.holos.run/after-"

	[
		// The database: one instance, its own CA and server certificate
		// from CNPG, which name the -rw Service, and direct TLS, which
		// PostgreSQL 18 takes with ALPN postgresql. CNPG puts
		// inheritedMetadata's labels on every object it makes for the
		// Cluster, the -rw Service among them, whose label machines-api
		// writes the tls_passthrough rule for (MachinesAPI.dataServices);
		// the -r and -ro Services are not made, so only -rw is a data
		// service, and the certificate names only it.
		if OwnDatabase {
			id: "database"
			template: {
				apiVersion: "postgresql.cnpg.io/v1"
				kind:       "Cluster"
				metadata: {
					name:      DB.name
					namespace: NS
				}
				spec: {
					instances: 1
					imageName: DB.image
					inheritedMetadata: labels: (MachinesAPI.dataServices.label): "true"
					managed: {
						services: disabledDefaultServices: ["r", "ro"]
						// Onyx's migration 495cb26ce93e creates this role
						// for its knowledge-graph reads when it does not
						// exist, and the app's owner may not create roles.
						// CNPG makes it, with no login, so the migration
						// finds it and goes on.
						roles: [{name: "db_readonly_user", ensure: "present", login: false}]
					}
					enableSuperuserAccess: false
					// One instance: a PodDisruptionBudget would block a
					// node's drain for good.
					enablePDB: false
					storage: size: DB.storage
					resources: DB.resources
					bootstrap: initdb: {
						database: DB.database
						owner:    DB.owner
						// The extensions Onyx's migrations create, made by
						// the superuser at bootstrap. Both are trusted, so
						// the owner could make them too.
						postInitApplicationSQL: [for E in DB.extensions {"CREATE EXTENSION IF NOT EXISTS \(E)"}]
					}
				}
			}
			readyWhen: [(Ready & {id: "database"}).out]
		},

		// USER_AUTH_SECRET, generated once into a Secret of its own.
		{
			id: "passwordOnyxUserAuth"
			template: {
				apiVersion: "generators.external-secrets.io/v1alpha1"
				kind:       "Password"
				metadata: {
					name:      O.userAuth
					namespace: NS
				}
				spec: {
					length:      32
					allowRepeat: true
					noUpper:     false
					symbols:     0
				}
			}
		},
		{
			id: "externalSecretOnyxUserAuth"
			template: {
				apiVersion: "external-secrets.io/v1"
				kind:       "ExternalSecret"
				metadata: {
					name:      O.userAuth
					namespace: NS
				}
				spec: {
					refreshPolicy: "CreatedOnce"
					target: {
						name:           O.userAuth
						creationPolicy: "Owner"
						// A template with no metadata, so no labels or
						// annotations of KRO's reach the Secret
						// (AppDifferences.added, app.cue). External Secrets
						// adds its own managed label and data-hash
						// annotation.
						template: {
							engineVersion: "v2"
							mergePolicy:   "Merge"
						}
					}
					dataFrom: [{
						sourceRef: generatorRef: {
							apiVersion: "generators.external-secrets.io/v1alpha1"
							kind:       "Password"
							name:       "${passwordOnyxUserAuth.metadata.name}"
						}
					}]
				}
			}
			readyWhen: [(Ready & {id: "externalSecretOnyxUserAuth"}).out]
		},

		// The store the fly secrets are read through: the app's own
		// namespace, and the three Secrets alone (#ScopedSecretStore).
		{
			id: "serviceAccountOnyxSecretsReader"
			template: {
				apiVersion: "v1"
				kind:       "ServiceAccount"
				metadata: {
					name:      O.reader
					namespace: NS
				}
			}
		},
		{
			id: "roleOnyxSecretsReader"
			template: {
				apiVersion: "rbac.authorization.k8s.io/v1"
				kind:       "Role"
				metadata: {
					name:      O.reader
					namespace: NS
				}
				rules: [{
					apiGroups: [""]
					resources: ["secrets"]
					resourceNames: [if OwnDatabase {DB.appSecret}, if OwnDatabase {DB.caSecret}, O.userAuth]
					verbs: ["get"]
				}]
			}
		},
		{
			id: "roleBindingOnyxSecretsReader"
			template: {
				apiVersion: "rbac.authorization.k8s.io/v1"
				kind:       "RoleBinding"
				metadata: {
					name:      O.reader
					namespace: NS
				}
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Role"
					name:     "${roleOnyxSecretsReader.metadata.name}"
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      "${serviceAccountOnyxSecretsReader.metadata.name}"
					namespace: NS
				}]
			}
		},
		{
			id: "secretStoreOnyxSecrets"
			template: {
				apiVersion: "external-secrets.io/v1"
				kind:       "SecretStore"
				metadata: {
					name:      O.store
					namespace: NS
					annotations: "\(After)roleBindingOnyxSecretsReader": "${roleBindingOnyxSecretsReader.metadata.name}"
				}
				spec: provider: kubernetes: {
					remoteNamespace: NS
					server: caProvider: {
						type: "ConfigMap"
						name: "kube-root-ca.crt"
						key:  "ca.crt"
					}
					auth: serviceAccount: name: "${serviceAccountOnyxSecretsReader.metadata.name}"
				}
			}
		},

		// The fly secrets the compose reads (holos-run/onyx-foss,
		// deployment/fly/README.md), merged into the app's one Secret once
		// the MachinesAPI has made it, the database is Ready and
		// USER_AUTH_SECRET is generated. The host is the -rw Service's full
		// name, which the server certificate names (verify-full) and the
		// tls_passthrough rule matches.
		{
			id: "externalSecretOnyxFlySecrets"
			template: {
				apiVersion: "external-secrets.io/v1"
				kind:       "ExternalSecret"
				metadata: {
					name:      O.flySecrets
					namespace: NS
					annotations: {
						"\(After)machinesAPI": "${machinesAPI.metadata.name}"
						if OwnDatabase {"\(After)database": "${database.metadata.name}"}
						"\(After)externalSecretOnyxUserAuth": "${externalSecretOnyxUserAuth.metadata.name}"
					}
				}
				spec: {
					refreshInterval: "1h"
					secretStoreRef: {
						kind: "SecretStore"
						name: "${secretStoreOnyxSecrets.metadata.name}"
					}
					// Merged into the MachinesAPI's Secret: the template
					// has no metadata, so none of KRO's labels reach it;
					// External Secrets adds its managed label and data-hash
					// annotation, and watches the Secret by them, so one of
					// these keys a person removes comes back at once.
					target: {
						name:           MachinesAPI.appSecret
						creationPolicy: "Merge"
						deletionPolicy: "Retain"
						template: {
							engineVersion: "v2"
							mergePolicy:   "Replace"
							data: {
								if OwnDatabase {
									POSTGRES_HOST:     "\(DB.service).\(NS).svc.cluster.local"
									POSTGRES_USER:     "{{ .username }}"
									POSTGRES_PASSWORD: "{{ .password }}"
									POSTGRES_DB:       "{{ .dbname }}"
									POSTGRES_CA_PEM:   "{{ .ca }}"
								}
								USER_AUTH_SECRET: "{{ .userAuth }}"
								WEB_DOMAIN:       "https://${schema.metadata.name}.\(MachinesAPI.appDomain)"
							}
						}
					}
					data: [
						if OwnDatabase for K in ["username", "password", "dbname"] {
							secretKey: K
							remoteRef: {key: DB.appSecret, property: K}
						},
						if OwnDatabase {secretKey: "ca", remoteRef: {key: DB.caSecret, property: "ca.crt"}},
						{secretKey: "userAuth", remoteRef: {key: O.userAuth, property: "password"}},
					]
				}
			}
			readyWhen: [(Ready & {id: "externalSecretOnyxFlySecrets"}).out]
		},
	]
}
