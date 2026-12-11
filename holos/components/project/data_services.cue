package holos

import (
	"list"
	"regexp"
	"strings"
)

// DataServiceDefinitions are the ResourceGraphDefinitions of the managed
// data services (DataServices, components/data-services.cue), by the kind's
// name, which app.cue renders beside the App's with the write guard's
// entries and KRO's grants. A record nests no Claim and no MachinesAPI: its
// definition makes the Namespace of the record's name itself, the service's
// own project, and every other child refers to it, so KRO makes it first and
// deletes it last, and kro-app-guard admits a child of a service's only in
// the Namespace a record of the same kind and name made (#ServiceMade,
// components/kro.cue).
//
// Each child's name is fixed, or, for a child of a collection (forEach),
// a fixed prefix and the name of the item, which the guard matches as the
// prefix and a DNS label (#DataServiceGuard).
DataServiceDefinitions: [string]: #DataServiceDefinition

// #DataServiceDefinition is one kind's definition: the record kind, its
// schema and its children.
#DataServiceDefinition: {
	kind:       string
	plural:     string
	definition: string
	schema: {...}
	resources: [...#DataServiceChild]
}

// #DataServiceChild is a child of a service's definition: in the service's
// Namespace, or the Namespace itself.
#DataServiceChild: {
	id: =~"^[a-z][a-zA-Z0-9]*$" & !="namespace" & !="schema" & !="each"
	template: {
		apiVersion: string
		kind:       string
		metadata: {
			name: string
			...
		}
		...
	}
	readyWhen?: [...string]
	forEach?: [...{[string]: string}]
	// guardRules and namePrefix are for a Role one of whose rules names, by
	// an expression, a Secret of each item of a collection beside fixed
	// names: guardRules are its rules with the fixed names alone, which the
	// guard compares, and namePrefix the prefix of the names beside them,
	// which the guard admits in a rule on secrets alone as the prefix and
	// a DNS label (#DataServiceGuard, #AppRulesCEL).
	guardRules?: [...{...}]
	namePrefix?: string
}

if DataServices.enabled {
	let DS = DataServices
	let NS = "${namespaceService.metadata.name}"
	let After = "machines.holos.run/after-"
	let MA = MachinesAPI

	// Ready is a child's Ready condition, as the controller that reconciles
	// it reports it: CNPG for its Cluster, External Secrets for an
	// ExternalSecret and a SecretStore, cert-manager for a Certificate and an
	// Issuer.
	let Ready = {
		id:  string
		out: "${\(id).?status.?conditions.orValue([]).exists(c, c.type == 'Ready' && c.status == 'True')}"
	}

	// Common are the children every service has, by product: the Namespace,
	// its quota and LimitRange, the data-port DENY, machines-api's Role, the
	// CA and the server certificate, the credentials, and the copy of the CA
	// certificate machines-api reads.
	let Common = {
		kind: #DataServiceKind
		let K = kind
		let D = DS[K.product]
		let CQ = Cluster.claimQuota
		let MARules = [
			{
				apiGroups: [""]
				resources: ["services"]
				verbs: ["get", "list"]
			},
			{
				apiGroups: ["security.istio.io"]
				resources: ["authorizationpolicies"]
				resourceNames: [MA.dataServices.policy]
				verbs: ["get"]
			},
			{
				apiGroups: [""]
				resources: ["secrets"]
				resourceNames: [D.secrets.credentials, D.secrets.ca]
				verbs: ["get"]
			},
		]
		out: [
			{
				id: "namespaceService"
				template: {
					apiVersion: "v1"
					kind:       "Namespace"
					metadata: {
						name: "${schema.metadata.name}"
						labels: {
							"holos.run/project":        "${schema.metadata.name}"
							(DS.label):                 K.product
							"istio.io/dataplane-mode": "ambient"
						}
					}
				}
			},
			{
				id: "resourceQuotaService"
				template: {
					apiVersion: "v1"
					kind:       "ResourceQuota"
					metadata: {
						name:      "platform-quota"
						namespace: NS
						labels: "holos.run/project": "${schema.metadata.name}"
						annotations: "holos.run/description": "The quota of a managed \(K.product) service, the \(K.name) kind's (DataServices, components/data-services.cue)."
					}
					spec: hard: {
						"requests.cpu":    K.quota.requestsCPU
						"requests.memory": K.quota.requestsMemory
						"limits.memory":   K.quota.limitsMemory
						if K.quota.requestsStorage != _|_ {
							"requests.storage": K.quota.requestsStorage
						}
						pods: "10"
					}
				}
			},
			{
				id: "limitRangePlatformDefault"
				template: {
					apiVersion: "v1"
					kind:       "LimitRange"
					metadata: {
						name:      "platform-default"
						namespace: NS
						labels: "holos.run/project": "${schema.metadata.name}"
					}
					spec: limits: [{
						type: "Container"
						default: memory: CQ.containerDefaults.limit.memory
						defaultRequest: {
							cpu:    CQ.containerDefaults.request.cpu
							memory: CQ.containerDefaults.request.memory
						}
					}]
				}
			},
			// The data port answers the egress gateway, which relays an
			// attached app's Machines' TLS, and the namespace's own pods,
			// as in an opted-in claim's namespace (MachinesAPI.dataServices).
			// machines-api waits for it before it acts on the service.
			{
				id: "authorizationPolicyDataServices"
				template: {
					apiVersion: "security.istio.io/v1"
					kind:       "AuthorizationPolicy"
					metadata: {
						name:      MA.dataServices.policy
						namespace: NS
						labels: "holos.run/project": "${schema.metadata.name}"
					}
					spec: {
						action: "DENY"
						rules: [{
							from: [{source: {
								notPrincipals: [MA.dataServices.egressPrincipal]
								notNamespaces: ["${schema.metadata.name}"]
							}}]
							to: [{operation: ports: [for P in MA.dataServices.ports {"\(P)"}]}]
						}]
					}
				}
			},
			// machines-api's Role: the Services, which an attachment reads,
			// the DENY, which it waits for, and the two Secrets it reads,
			// and for postgres the Secret of each user of the spec, whose
			// credentials fly mpg reads, by an expression, so KRO keeps
			// the names in step with the spec.
			{
				id: "roleMachinesAPI"
				template: {
					apiVersion: "rbac.authorization.k8s.io/v1"
					kind:       "Role"
					metadata: {
						name:      D.grant
						namespace: NS
					}
					if K.product != "postgres" {rules: MARules}
					if K.product == "postgres" {
						let Fixed = strings.Join([for N in MARules[2].resourceNames {"'\(N)'"}], ", ")
						rules: [MARules[0], MARules[1], {
							apiGroups:     MARules[2].apiGroups
							resources:     MARules[2].resources
							resourceNames: "${[\(Fixed)] + schema.spec.?postgres.?users.orValue([]).map(u, '\(D.userSecretPrefix)' + u.name)}"
							verbs:         MARules[2].verbs
						}]
					}
				}
				if K.product == "postgres" {
					guardRules: MARules
					namePrefix: D.userSecretPrefix
				}
			},
			{
				id: "roleBindingMachinesAPI"
				template: {
					apiVersion: "rbac.authorization.k8s.io/v1"
					kind:       "RoleBinding"
					metadata: {
						name:      D.grant
						namespace: NS
					}
					roleRef: {
						apiGroup: "rbac.authorization.k8s.io"
						kind:     "Role"
						name:     "${roleMachinesAPI.metadata.name}"
					}
					subjects: [{
						kind:      "ServiceAccount"
						name:      MA.server
						namespace: MA.namespace
					}]
				}
			},

			// The service's CA: a self-signed Issuer makes it, with name
			// constraints that permit the service's one host and no IP, and a
			// CA Issuer signs the server certificate for that host. Two
			// platform policies approve exactly these requests in a
			// namespace of the kind (components/private-ca).
			{
				id: "issuerSelfSigned"
				template: {
					apiVersion: "cert-manager.io/v1"
					kind:       "Issuer"
					metadata: {
						name:      D.issuers.selfSigned
						namespace: NS
					}
					spec: selfSigned: {}
				}
				readyWhen: [(Ready & {id: "issuerSelfSigned"}).out]
			},
			{
				id: "certificateSigningCA"
				template: {
					apiVersion: "cert-manager.io/v1"
					kind:       "Certificate"
					metadata: {
						name:      D.secrets.signingCA
						namespace: NS
					}
					spec: {
						isCA:       true
						commonName: D.commonName
						secretName: D.secrets.signingCA
						duration:   D.caDuration
						privateKey: {algorithm: "ECDSA", size: 256}
						nameConstraints: {
							critical: true
							permitted: dnsDomains: [D.host]
							excluded: ipRanges: ["0.0.0.0/0", "::/0"]
						}
						issuerRef: {
							group: "cert-manager.io"
							kind:  "Issuer"
							name:  "${issuerSelfSigned.metadata.name}"
						}
					}
				}
				readyWhen: [(Ready & {id: "certificateSigningCA"}).out]
			},
			{
				id: "issuerCA"
				template: {
					apiVersion: "cert-manager.io/v1"
					kind:       "Issuer"
					metadata: {
						name:      D.issuers.ca
						namespace: NS
					}
					spec: ca: secretName: "${certificateSigningCA.spec.secretName}"
				}
				readyWhen: [(Ready & {id: "issuerCA"}).out]
			},
			{
				id: "certificateTLS"
				template: {
					apiVersion: "cert-manager.io/v1"
					kind:       "Certificate"
					metadata: {
						name:      D.secrets.tls
						namespace: NS
					}
					spec: {
						secretName:  D.secrets.tls
						duration:    D.tlsDuration
						renewBefore: D.tlsRenewBefore
						dnsNames: [D.host]
						usages: ["server auth", "digital signature", "key encipherment"]
						privateKey: {algorithm: "ECDSA", size: 256, rotationPolicy: "Always"}
						issuerRef: {
							group: "cert-manager.io"
							kind:  "Issuer"
							name:  "${issuerCA.metadata.name}"
						}
					}
				}
				readyWhen: [(Ready & {id: "certificateTLS"}).out]
			},

			// The generator every password of the service is made from: one
			// password a Secret, written once (refreshPolicy CreatedOnce),
			// so none rotates under an attached app. Letters and digits, so
			// a URL needs no escaping.
			{
				id: "passwordGenerator"
				template: {
					apiVersion: "generators.external-secrets.io/v1alpha1"
					kind:       "Password"
					metadata: {
						name:      D.generator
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
				id: "externalSecretCredentials"
				template: (#DataServiceCredentials & {
					names:     D
					name:      D.secrets.credentials
					namespace: NS
					generator: "${passwordGenerator.metadata.name}"
					if K.product == "postgres" {
						username: D.owner
						database: D.database
					}
					if K.product == "valkey" {username: D.username}
				}).out
				readyWhen: [(Ready & {id: "externalSecretCredentials"}).out]
			},

			// The copy of the CA certificate, ca.crt alone, from the server
			// certificate's Secret, through a store that may read that one
			// Secret: machines-api reads it, never a Secret with a key.
			{
				id: "serviceAccountCAReader"
				template: {
					apiVersion: "v1"
					kind:       "ServiceAccount"
					metadata: {
						name:      D.reader
						namespace: NS
					}
				}
			},
			{
				id: "roleCAReader"
				template: {
					apiVersion: "rbac.authorization.k8s.io/v1"
					kind:       "Role"
					metadata: {
						name:      D.reader
						namespace: NS
					}
					rules: [{
						apiGroups: [""]
						resources: ["secrets"]
						resourceNames: [D.secrets.tls]
						verbs: ["get"]
					}]
				}
			},
			{
				id: "roleBindingCAReader"
				template: {
					apiVersion: "rbac.authorization.k8s.io/v1"
					kind:       "RoleBinding"
					metadata: {
						name:      D.reader
						namespace: NS
					}
					roleRef: {
						apiGroup: "rbac.authorization.k8s.io"
						kind:     "Role"
						name:     "${roleCAReader.metadata.name}"
					}
					subjects: [{
						kind:      "ServiceAccount"
						name:      "${serviceAccountCAReader.metadata.name}"
						namespace: NS
					}]
				}
			},
			{
				id: "secretStoreCA"
				template: {
					apiVersion: "external-secrets.io/v1"
					kind:       "SecretStore"
					metadata: {
						name:      D.store
						namespace: NS
						annotations: "\(After)roleBindingCAReader": "${roleBindingCAReader.metadata.name}"
					}
					spec: provider: kubernetes: {
						remoteNamespace: NS
						server: caProvider: {
							type: "ConfigMap"
							name: "kube-root-ca.crt"
							key:  "ca.crt"
						}
						auth: serviceAccount: name: "${serviceAccountCAReader.metadata.name}"
					}
				}
				readyWhen: [(Ready & {id: "secretStoreCA"}).out]
			},
			{
				id: "externalSecretCA"
				template: {
					apiVersion: "external-secrets.io/v1"
					kind:       "ExternalSecret"
					metadata: {
						name:      D.secrets.ca
						namespace: NS
						annotations: "\(After)certificateTLS": "${certificateTLS.metadata.name}"
					}
					spec: {
						refreshInterval: "1h"
						secretStoreRef: {
							kind: "SecretStore"
							name: "${secretStoreCA.metadata.name}"
						}
						target: {
							name:           D.secrets.ca
							creationPolicy: "Owner"
							deletionPolicy: "Delete"
							// A template with no metadata, so no labels or
							// annotations of KRO's reach the Secret.
							template: {
								engineVersion: "v2"
								mergePolicy:   "Replace"
								data: "ca.crt": "{{ .ca }}"
							}
						}
						data: [{
							secretKey: "ca"
							remoteRef: {
								key:      D.secrets.tls
								property: "ca.crt"
							}
						}]
					}
				}
				readyWhen: [(Ready & {id: "externalSecretCA"}).out]
			},
		]
	}

	// The schema's types and fields every record has, as machines-api
	// writes them (holos-run/machines-api, newServiceRecord).
	let Schema = {
		kind: #DataServiceKind
		let K = kind
		out: {
			apiVersion: KRO.app.version
			group:      KRO.app.group
			scope:      "Cluster"
			categories: [MA.server]
			types: {
				Creator: {
					issuer:   #"string | required=true immutable=true description="The issuer of the creator's OIDC token.""#
					subject:  #"string | required=true immutable=true description="The subject of the creator's OIDC token.""#
					username: #"string | required=true immutable=true maxLength=253 pattern="\#(#AppUsernamePattern)" description="The creator's Keycloak username.""#
					email:    #"string | required=true immutable=true pattern="\#(#AppEmailPattern)" description="The creator's email.""#
				}
				Resources: {
					cpu:      #"string | required=true pattern="^[1-9][0-9]*m?$" description="The CPU the service's pod requests, the plan's.""#
					memoryMB: #"integer | required=true minimum=64 maximum=262144 description="The memory of the service's pod, in MiB, the plan's.""#
					diskGB:   #"integer | required=true minimum=1 maximum=4096 description="The size of the service's volume, in GiB, the plan's.""#
				}
			}
			spec: {
				creator: #"Creator | required=true immutable=true description="Who created the service, a person or the creator client.""#
				org:     #"string | required=true immutable=true enum="\#(MA.organization)" description="The Machines service's organization the service is in.""#
				name:    #"string | required=true maxLength=63 pattern="^[A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?$" description="The name the creator gave the service.""#
				product: #"string | required=true immutable=true enum="\#(K.product)" description="The Fly product that serves the service.""#
				// The plan's id; data-service-record holds it to the kind's
				// plans, which may change, where an enum would be a breaking
				// change of the schema, which KRO refuses.
				plan: #"string | required=true maxLength=63 pattern="^[A-Za-z0-9]([-A-Za-z0-9]*[A-Za-z0-9])?$" description="The plan the service was made with, one of its kind's.""#
				resources: #"Resources | required=true description="The plan's size.""#
				root:      #"string | immutable=true description="The root, an app record, whose set the service belongs to.""#
			}
			status: namespace: "${namespaceService.metadata.name}"
			additionalPrinterColumns: [
				{name: "Creator", type: "string", jsonPath: ".spec.creator.username"},
				{name: "Plan", type: "string", jsonPath: ".spec.plan"},
				{name: "State", type: "string", jsonPath: ".status.state"},
				{name: "Age", type: "date", jsonPath: ".metadata.creationTimestamp"},
			]
		}
	}

	// The record's size, as the definition's expressions.
	let CPU = "${schema.spec.resources.cpu}"
	let Memory = "${string(schema.spec.resources.memoryMB) + 'Mi'}"
	let Disk = "${string(schema.spec.resources.diskGB) + 'Gi'}"

	if DS.kinds.postgres != _|_ {
		let K = DS.kinds.postgres
		let P = DS.postgres
		let R = P.roles
		let Users = "schema.spec.?postgres.?users.orValue([])"
		let Databases = "schema.spec.?postgres.?databases.orValue([])"
		// Role is a CloudNativePG managed role, as CEL.
		let Role = {
			name: string
			login: bool
			inRoles: [...string]
			secret: string
			let L = [if login {"true"}, "false"][0]
			let IR = [if len(inRoles) > 0 {", 'inRoles': [" + strings.Join([for X in inRoles {"'\(X)'"}], ", ") + "]"}, ""][0]
			let S = [if secret != "" {", 'passwordSecret': {'name': \(secret)}"}, ""][0]
			out: "{'name': \(name), 'ensure': 'present', 'login': \(L), 'inherit': true, 'superuser': false, 'createdb': false, 'createrole': false, 'replication': false, 'bypassrls': false\(IR)\(S)}"
		}
		let Groups = [for _, G in R {(Role & {name: "'\(G)'", login: false, secret: ""}).out}]
		let Owner = (Role & {name: "'\(P.owner)'", login: true, inRoles: [R.schema_admin], secret: "'\(P.secrets.credentials)'"}).out
		let PerUser = "{'name': u.name, 'ensure': 'present', 'login': true, 'inherit': true, 'superuser': false, 'createdb': false, 'createrole': false, 'replication': false, 'bypassrls': false, 'inRoles': [u.role], 'passwordSecret': {'name': '\(P.userSecretPrefix)' + u.name}}"

		DataServiceDefinitions: (K.name): {
			kind:       K.record.kind
			plural:     K.record.plural
			definition: K.definition
			schema: (Schema & {kind: K}).out & {
				types: {
					User: {
						name: #"string | required=true maxLength=40 pattern="^[a-z]([-a-z0-9]*[a-z0-9])?$" description="The user's name, a role of the cluster.""#
						role: #"string | required=true enum="\#(R.schema_admin),\#(R.writer),\#(R.reader)" description="The user's role. schema_admin may create in the public schema of fly-db; writer may read and write, and reader read, the tables and sequences fly-user makes in fly-db's public schema, by fly-user's default privileges there. Another database's public schema belongs to fly-user, its owner, and the roles get nothing in it.""#
						// machines-api raises it to rotate the user's password (fly mpg
						// users rotate-password).
						passwordGeneration: #"integer | default=0 minimum=0 description="The generation of the user's password; each raise makes a new one, and nothing else does.""#
					}
					Database: name: #"string | required=true maxLength=40 pattern="^[a-z]([-a-z0-9]*[a-z0-9])?$" description="The database's name.""#
				}
				spec: postgres: {
					// data-service-record holds it to the pinned image's at
					// the create, so that a later image's major version is
					// no breaking change of the schema.
					majorVersion: #"integer | default=\#(DS.majorVersion) minimum=14 immutable=true description="The PostgreSQL major version, the pinned image's.""#
					users:        #"[]User | description="The users beside fly-user, each a managed role with a password of its own in the Secret \#(P.userSecretPrefix)<name>.""#
					databases:    #"[]Database | description="The databases beside fly-db, each owned by fly-user.""#
				}
				// What machines-api reads to know a user or a database is made
				// (holos-run/machines-api 0.47.0, README Users and databases):
				// each role whose password CloudNativePG has put in force, as
				// <role>=<the resourceVersion of the Secret it applied>, from
				// the Cluster's managedRolesStatus, and the names of the
				// Databases CloudNativePG has applied. Each list is sorted, so
				// the status changes only when they do.
				status: postgres: {
					rolePasswords: "${postgresCluster.?status.?managedRolesStatus.?passwordStatus.orValue({}).transformList(r, s, s.?resourceVersion.orValue('') != '', r + '=' + s.?resourceVersion.orValue('')).sort()}"
					databases:     "${postgresDatabases.filter(d, d.?status.?applied.orValue(false)).map(d, d.spec.name).sort()}"
				}
			}
			resources: list.Concat([(Common & {kind: K}).out, [
				// The database: one instance of the plan's size, TLS alone
				// with the service's own server certificate, which names the
				// -rw Service alone, the only Service made, which carries the
				// passthrough label from inheritedMetadata. No superuser
				// access. fly-user owns fly-db, as flyctl's URL names them,
				// and is in schema_admin; fly-user's default privileges give
				// writer and reader the tables it makes in fly-db.
				{
					id: "postgresCluster"
					template: {
						apiVersion: "postgresql.cnpg.io/v1"
						kind:       "Cluster"
						metadata: {
							name:      P.cluster
							namespace: NS
							// The data-port DENY is there before any data pod.
							annotations: "\(After)authorizationPolicyDataServices": "${authorizationPolicyDataServices.metadata.name}"
						}
						spec: {
							instances: 1
							imageName: P.image
							inheritedMetadata: labels: (MA.dataServices.label): "true"
							enableSuperuserAccess: false
							enablePDB:             false
							storage: size: Disk
							resources: {
								requests: {cpu: CPU, memory: Memory}
								limits: memory: Memory
							}
							postgresql: parameters: shared_buffers: "${string(schema.spec.resources.memoryMB / 4) + 'MB'}"
							certificates: {
								serverTLSSecret: "${certificateTLS.spec.secretName}"
								serverCASecret:  "${certificateTLS.spec.secretName}"
							}
							managed: {
								services: disabledDefaultServices: ["r", "ro"]
								// The group roles, fly-user and each user of
								// the spec, so KRO keeps them as the spec
								// says rather than a change by hand.
								roles: "${[" + strings.Join(list.Concat([Groups, [Owner]]), ", ") + "] + \(Users).map(u, \(PerUser))}"
							}
							bootstrap: initdb: {
								database: P.database
								owner:    P.owner
								secret: name: "${externalSecretCredentials.spec.target.name}"
								postInitApplicationSQL: [
									for _, G in R {"CREATE ROLE \(G) NOLOGIN"},
									"GRANT \(R.schema_admin) TO \"\(P.owner)\"",
									"GRANT USAGE, CREATE ON SCHEMA public TO \(R.schema_admin)",
									"GRANT USAGE ON SCHEMA public TO \(R.writer), \(R.reader)",
									"ALTER DEFAULT PRIVILEGES FOR ROLE \"\(P.owner)\" IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO \(R.writer)",
									"ALTER DEFAULT PRIVILEGES FOR ROLE \"\(P.owner)\" IN SCHEMA public GRANT USAGE, SELECT, UPDATE ON SEQUENCES TO \(R.writer)",
									"ALTER DEFAULT PRIVILEGES FOR ROLE \"\(P.owner)\" IN SCHEMA public GRANT SELECT ON TABLES TO \(R.reader)",
									"ALTER DEFAULT PRIVILEGES FOR ROLE \"\(P.owner)\" IN SCHEMA public GRANT SELECT ON SEQUENCES TO \(R.reader)",
								]
							}
						}
					}
					readyWhen: [(Ready & {id: "postgresCluster"}).out]
				},
				// A password of its own for each user of the spec, in the
				// basic-auth Secret its managed role names: one
				// ExternalSecret for each generation of the user's
				// password, postgres-user-<user>-<generation>, written once,
				// into the Secret postgres-user-<user>. A raise of the
				// generation makes a new one, which writes a new password
				// over the Secret, and KRO prunes the old, which leaves the
				// Secret; nothing else rotates it (#DataServiceCredentials).
				// Nothing refers to it, so its place in KRO's apply order,
				// which KRO writes on it, stays as it is.
				{
					id: "userCredentials"
					forEach: [{user: "${\(Users)}"}]
					template: (#DataServiceCredentials & {
						names:      P
						name:       "\(P.userSecretPrefix)${user.name + '-' + string(user.?passwordGeneration.orValue(0))}"
						secret:     "\(P.userSecretPrefix)${user.name}"
						namespace:  NS
						generator:  "${passwordGenerator.metadata.name}"
						username:   "${user.name}"
						database:   P.database
						generation: "${string(user.?passwordGeneration.orValue(0))}"
					}).out
					readyWhen: ["${each.?status.?conditions.orValue([]).exists(c, c.type == 'Ready' && c.status == 'True')}"]
				},
				// Each database of the spec, owned by fly-user.
				{
					id: "postgresDatabases"
					forEach: [{database: "${\(Databases)}"}]
					template: {
						apiVersion: "postgresql.cnpg.io/v1"
						kind:       "Database"
						metadata: {
							name:      "\(P.databasePrefix)${database.name}"
							namespace: NS
						}
						spec: {
							name:   "${database.name}"
							owner:  P.owner
							ensure: "present"
							cluster: name: "${postgresCluster.metadata.name}"
						}
					}
					readyWhen: ["${each.?status.?applied.orValue(false)}"]
				},
			]])
		}
	}

	if DS.kinds.valkey != _|_ {
		let K = DS.kinds.valkey
		let V = DS.valkey
		DataServiceDefinitions: (K.name): {
			kind:       K.record.kind
			plural:     K.record.plural
			definition: K.definition
			schema: (Schema & {kind: K}).out & {
				spec: valkey: maxmemoryPolicy: #"string | default="\#(K.defaults.maxmemoryPolicy)" enum="noeviction,allkeys-lru,allkeys-lfu,allkeys-random,volatile-lru,volatile-lfu,volatile-random,volatile-ttl" description="Valkey's maxmemory-policy.""#
			}
			resources: list.Concat([(Common & {kind: K}).out, [
				// Valkey: one replica with TLS alone, its password from a file
				// the command writes, never an argument, the persistence
				// layer's restricted ACL on its one user, default, and
				// append-only persistence on a volume of the plan's size,
				// which a destroy deletes with the StatefulSet. maxmemory is
				// two thirds of the pod's memory.
				{
					id: "valkeyStatefulSet"
					template: {
						apiVersion: "apps/v1"
						kind:       "StatefulSet"
						metadata: {
							name:      V.service
							namespace: NS
							annotations: {
								"\(After)certificateTLS":                  "${certificateTLS.metadata.name}"
								"\(After)externalSecretCredentials":       "${externalSecretCredentials.metadata.name}"
								"\(After)authorizationPolicyDataServices": "${authorizationPolicyDataServices.metadata.name}"
							}
						}
						spec: {
							serviceName: V.service
							replicas:    1
							selector: matchLabels: "app.kubernetes.io/name": V.service
							persistentVolumeClaimRetentionPolicy: {
								whenDeleted: "Delete"
								whenScaled:  "Retain"
							}
							volumeClaimTemplates: [{
								metadata: name: "data"
								spec: {
									accessModes: ["ReadWriteOnce"]
									resources: requests: storage: Disk
								}
							}]
							template: {
								metadata: {
									labels: "app.kubernetes.io/name": V.service
									// Valkey 8.1 reads its certificate only at its
									// start, and has no tls-auto-reload-interval
									// (Valkey 9.1). The certificate's revision,
									// which cert-manager raises at each renewal,
									// changes the pod template, so KRO's next
									// reconcile rolls the pod onto the renewed
									// certificate, with its data on the volume.
									annotations: "machines.holos.run/tls-revision": "${string(certificateTLS.?status.?revision.orValue(0))}"
								}
								spec: {
									automountServiceAccountToken: false
									enableServiceLinks:           false
									securityContext: {
										runAsNonRoot:        true
										runAsUser:           V.uid
										runAsGroup:          V.uid
										fsGroup:             V.uid
										fsGroupChangePolicy: "OnRootMismatch"
										seccompProfile: type: "RuntimeDefault"
									}
									containers: [{
										name:  V.service
										image: V.image
										command: ["/bin/sh", "-c", """
											set -eu
											umask 077
											cat > /tmp/valkey.conf <<EOF
											port 0
											tls-port \(V.port)
											tls-cert-file /tls/tls.crt
											tls-key-file /tls/tls.key
											tls-ca-cert-file /tls/ca.crt
											tls-auth-clients no
											save ""
											appendonly yes
											appendfsync everysec
											dir /data
											maxmemory ${string(schema.spec.resources.memoryMB * 2 / 3)}mb
											maxmemory-policy ${schema.spec.?valkey.?maxmemoryPolicy.orValue('\(K.defaults.maxmemoryPolicy)')}
											sanitize-dump-payload yes
											user \(V.username) on >$VALKEY_PASSWORD \(PersistenceLayer.members.valkeyACL)
											EOF
											exec valkey-server /tmp/valkey.conf
											"""]
										env: [{
											name: "VALKEY_PASSWORD"
											valueFrom: secretKeyRef: {name: V.secrets.credentials, key: "password"}
										}]
										ports: [{name: "valkey", containerPort: V.port}]
										readinessProbe: {
											tcpSocket: port: "valkey"
											periodSeconds: 10
										}
										resources: {
											requests: {cpu: CPU, memory: Memory}
											limits: memory: Memory
										}
										securityContext: {
											allowPrivilegeEscalation: false
											readOnlyRootFilesystem:   true
											capabilities: drop: ["ALL"]
										}
										volumeMounts: [
											{name: "tls", mountPath: "/tls", readOnly: true},
											{name: "tmp", mountPath: "/tmp"},
											{name: "data", mountPath: "/data"},
										]
									}]
									volumes: [
										{name: "tls", secret: {secretName: V.secrets.tls, defaultMode: 288}},
										{name: "tmp", emptyDir: medium: "Memory"},
									]
								}
							}
						}
					}
					readyWhen: ["${valkeyStatefulSet.?status.?readyReplicas.orValue(0) == 1}"]
				},
				// Its Service, labelled for passthrough: machines-api writes a
				// tls_passthrough rule to its full name on 6379 into an
				// attached app's egress policies.
				{
					id: "valkeyService"
					template: {
						apiVersion: "v1"
						kind:       "Service"
						metadata: {
							name:      V.service
							namespace: NS
							labels: (MA.dataServices.label): "true"
							annotations: "\(After)authorizationPolicyDataServices": "${authorizationPolicyDataServices.metadata.name}"
						}
						spec: {
							type: "ClusterIP"
							selector: "app.kubernetes.io/name": V.service
							ports: [{name: "tls-valkey", port: V.port, targetPort: "valkey", protocol: "TCP"}]
						}
					}
				},
			]])
		}
	}
}

// #DataServiceCredentials is the ExternalSecret that writes a service's
// credentials once, from its Password generator, into a basic-auth Secret
// of secret: username, password, host, port, uri, and for postgres database.
// CloudNativePG reads a role's password from such a Secret. Its template has
// metadata of its own or none, so no label or annotation of KRO's reaches
// the Secret.
//
// It is written once (refreshPolicy CreatedOnce): External Secrets makes a
// new password at every refresh, and refreshPolicy OnChange refreshes at any
// change of the ExternalSecret's labels and annotations, KRO's among them:
// its version at an upgrade, and a collection item's index and size when
// another user is added. So the password of a generation is made once, and
// a rotation is a new ExternalSecret.
//
// With a generation, it is one generation of a postgres user's password:
// it writes the Secret secret, which the next generation's writes over, so
// it does not own it (creationPolicy Orphan, and deletionPolicy Retain, as
// External Secrets deletes only a Secret it owns), annotates it with the
// generation, which machines-api reads, and labels it cnpg.io/reload, so
// CloudNativePG puts a new password in force at once.
#DataServiceCredentials: {
	names: #DataServiceNames
	name:        string
	secret:      string | *name
	namespace:   string
	generator:   string
	username:    string
	database?:   string
	generation?: string
	let N = names
	let H = N.host
	out: {
		apiVersion: "external-secrets.io/v1"
		kind:       "ExternalSecret"
		metadata: {
			"name":      name
			"namespace": namespace
		}
		spec: {
			refreshPolicy: "CreatedOnce"
			target: {
				"name": secret
				if generation == _|_ {
					creationPolicy: "Owner"
					deletionPolicy: "Delete"
				}
				if generation != _|_ {
					creationPolicy: "Orphan"
					deletionPolicy: "Retain"
				}
				template: {
					engineVersion: "v2"
					mergePolicy:   "Replace"
					type:          "kubernetes.io/basic-auth"
					if generation != _|_ {
						metadata: {
							annotations: (N.passwordGenerationAnnotation): generation
							labels: "cnpg.io/reload":                      "true"
						}
					}
					data: {
						"username": username
						password:   "{{ .password }}"
						host:       H
						port:       "\(N.port)"
						if N.product == "postgres" {
							"database": database
							uri:        "postgresql://\(username):{{ .password }}@\(H)/\(database)"
						}
						if N.product == "valkey" {
							uri: "rediss://\(username):{{ .password }}@\(H):\(N.port)"
						}
					}
				}
			}
			dataFrom: [{
				sourceRef: generatorRef: {
					apiVersion: "generators.external-secrets.io/v1alpha1"
					kind:       "Password"
					"name":     generator
				}
			}]
		}
	}
}

// #DataServiceGuard is a service's child as kro-app-guard matches it, as a
// composition's child's guard is (app.cue): its namespace, the one the
// record made, as %s, the Namespace's name as %s, a collection's name as its
// prefix and *, and a field that refers to another child by name as that
// name.
#DataServiceGuard: {
	definition: #DataServiceDefinition
	in:         #DataServiceChild
	let T = in.template
	let GuardRules = in.guardRules
	let ById = {for X in definition.resources {(X.id): X}}
	let Resolve = {
		in: string
		out: [
			if in == "${namespaceService.metadata.name}" {"%s"},
			if in == "${schema.metadata.name}" {"%s"},
			if in =~ #"^\$\{[a-z][a-zA-Z0-9]*\.metadata\.name\}$"# {ById[strings.TrimSuffix(strings.TrimPrefix(in, "${"), ".metadata.name}")].template.metadata.name},
			in,
		][0] & !~#"\$\{"#
	}
	let Group = [if len(strings.Split(T.apiVersion, "/")) == 2 {strings.Split(T.apiVersion, "/")[0]}, ""][0]
	// A collection's name is a fixed prefix and the item's name, one
	// expression at its end.
	let Name = [
		if in.forEach != _|_ {regexp.ReplaceAll(#"\$\{[^}]*\}$"#, T.metadata.name, "*") & !~#"\$\{"# & =~#"^[a-z0-9][-a-z0-9]*-\*$"#},
		(Resolve & {in: T.metadata.name}).out,
	][0]
	out: {
		group:     Group
		resource:  #AppResources[T.kind]
		namespace: [if T.metadata.namespace != _|_ {(Resolve & {in: T.metadata.namespace}).out}, ""][0]
		name:      Name
		roleRef: [
			if T.roleRef != _|_ {"\(T.roleRef.kind)/\((Resolve & {in: T.roleRef.name}).out)"},
			"",
		][0]
		subjects: [
			if T.subjects != _|_ {strings.Join([for S in T.subjects {
				"\(S.kind)/\([if S.namespace != _|_ {(Resolve & {in: S.namespace}).out}, ""][0])/\((Resolve & {in: S.name}).out)"
			}], ",")},
			"",
		][0]
		rules: [
			if in.guardRules != _|_ {(#AppRules & {in: GuardRules}).out},
			if T.rules != _|_ {(#AppRules & {in: T.rules}).out},
			"",
		][0]
		if in.namePrefix != _|_ {namePrefix: in.namePrefix}
	}
}
