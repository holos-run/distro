package holos

import (
	"list"
	"strings"
)

// The onyx-root, onyx-app and onyx-live kinds' own resources
// (PersistenceLayer, components/persistence-layer.cue). onyx-data has none:
// its apps' data lives in their Machines' DurableDirs, and its connection
// comes from the layer's set secrets.
if PersistenceLayer.enabled {
	let P = PersistenceLayer
	let DB = P.database
	let V = P.valkey
	let NS = "${claim.status.namespace}"
	let Domain = Cluster.network.dnsDomain

	// Ready is a child's Ready condition, as the controller that reconciles
	// it reports it: CNPG for its Cluster, External Secrets for an
	// ExternalSecret, cert-manager for a Certificate and an Issuer.
	let Ready = {
		id:  string
		out: "${\(id).?status.?conditions.orValue([]).exists(c, c.type == 'Ready' && c.status == 'True')}"
	}
	let After = "machines.holos.run/after-"

	// The generated credentials, each a Password generator and an
	// ExternalSecret that writes it once into a Secret of its own.
	let Generated = {
		for N, G in P.generated {
			let ID = {
				"valkey-password":            "ValkeyPassword"
				"onyx-user-auth":             "OnyxUserAuth"
				"layer-s3-access-key":        "S3AccessKey"
				"layer-s3-secret-key":        "S3SecretKey"
				"layer-opensearch-admin":     "OpenSearchAdmin"
				"layer-pg-member":            "PGMember"
				"layer-s3-member-secret-key": "S3MemberSecretKey"
				"layer-opensearch-member":    "OpenSearchMember"
			}[N]
			(N): {
				password:       "password\(ID)"
				externalSecret: "externalSecret\(ID)"
				resources: [
					{
						id: password
						template: {
							apiVersion: "generators.external-secrets.io/v1alpha1"
							kind:       "Password"
							metadata: {
								name:      N
								namespace: NS
							}
							spec: {
								length:      G.length
								allowRepeat: true
								noUpper:     false
								symbols:     G.symbols
								if G.digits != _|_ {digits: G.digits}
								if G.symbolCharacters != _|_ {symbolCharacters: G.symbolCharacters}
							}
						}
					},
					{
						id: externalSecret
						template: {
							apiVersion: "external-secrets.io/v1"
							kind:       "ExternalSecret"
							metadata: {
								name:      N
								namespace: NS
							}
							spec: {
								refreshPolicy: "CreatedOnce"
								target: {
									name:           N
									creationPolicy: "Owner"
									// A template with no metadata, so no labels
									// or annotations of KRO's reach the Secret.
									template: {
										engineVersion: "v2"
										mergePolicy:   "Merge"
										// A managed role's password, in the
										// basic-auth Secret CloudNativePG
										// reads, which names the role.
										if G.username != _|_ {
											type: "kubernetes.io/basic-auth"
											data: username: G.username
										}
									}
								}
								dataFrom: [{
									sourceRef: generatorRef: {
										apiVersion: "generators.external-secrets.io/v1alpha1"
										kind:       "Password"
										name:       "${\(password).metadata.name}"
									}
								}]
							}
						}
						readyWhen: [(Ready & {id: externalSecret}).out]
					},
				]
			}
		}
	}

	// A cert-manager Issuer or Certificate is Ready when cert-manager says.
	let ValkeyHost = "\(V.name).\(NS).svc.\(Domain)"

	// Valkey's one user, default, which every member uses: with
	// ownerSetSecrets, held to PersistenceLayer.members.valkeyACL, so no
	// member wipes, reconfigures or stops it; before, the password alone.
	let ValkeyAuth = [
		if MachinesAPI.ownerSetSecrets.enabled {"sanitize-dump-payload yes\nuser default on >$VALKEY_PASSWORD \(P.members.valkeyACL)"},
		"requirepass $VALKEY_PASSWORD",
	][0]

	// The set's secrets: the connection of members to the layer's data
	// services and apps (the holos-run/onyx-foss fork's
	// deployment/fly/README.md). The hosts are the full names the
	// certificates and the passthrough rules match, and the set names of the
	// layer's apps. OwnerData holds the layer's owner-level credentials,
	// and, with ownerSetSecrets, the members' users and passwords as
	// HOLOS_MEMBER_*; MemberData the same keys, with credentials scoped to
	// the layer's data in place of the owner's (PersistenceLayer.members).
	let OwnerData = {
		POSTGRES_HOST:            "\(DB.service).\(NS).svc.\(Domain)"
		POSTGRES_USER:            "{{ .username }}"
		POSTGRES_PASSWORD:        "{{ .password }}"
		POSTGRES_DB:              "{{ .dbname }}"
		POSTGRES_CA_PEM:          "{{ .postgresCA }}"
		REDIS_HOST:               ValkeyHost
		REDIS_PASSWORD:           "{{ .redisPassword }}"
		REDIS_CA_PEM:             "{{ .redisCA }}"
		S3_ENDPOINT_URL:          "http://\((P.#SetHost & {app: P.apps.rustfs}).out):\(P.setPort)"
		S3_AWS_ACCESS_KEY_ID:     "{{ .s3AccessKey }}"
		S3_AWS_SECRET_ACCESS_KEY: "{{ .s3SecretKey }}"
		OPENSEARCH_HOST: (P.#SetHost & {app: P.apps.opensearch}).out
		OPENSEARCH_ADMIN_USERNAME: "admin"
		OPENSEARCH_ADMIN_PASSWORD: "{{ .opensearchAdmin }}"
		USER_AUTH_SECRET:          "{{ .userAuth }}"
		if MachinesAPI.ownerSetSecrets.enabled {
			HOLOS_MEMBER_POSTGRES_USER:        P.members.postgres
			HOLOS_MEMBER_POSTGRES_PASSWORD:    "{{ .postgresMember }}"
			HOLOS_MEMBER_S3_ACCESS_KEY_ID:     P.members.s3
			HOLOS_MEMBER_S3_SECRET_ACCESS_KEY: "{{ .s3MemberSecretKey }}"
			HOLOS_MEMBER_OPENSEARCH_USERNAME:  P.members.opensearch
			HOLOS_MEMBER_OPENSEARCH_PASSWORD:  "{{ .opensearchMember }}"
		}
	}
	let Ref = {
		key:      string
		property: string
		secret:   string
		out: {secretKey: key, remoteRef: {"key": secret, "property": property}}
	}
	let OwnerRefs = [
		for K in ["username", "password", "dbname"] {(Ref & {key: K, secret: DB.appSecret, property: K}).out},
		(Ref & {key: "postgresCA", secret: DB.caSecret, property: "ca.crt"}).out,
		(Ref & {key: "redisCA", secret: V.ca.secret, property: "ca.crt"}).out,
		(Ref & {key: "redisPassword", secret: V.password, property: "password"}).out,
		(Ref & {key: "s3AccessKey", secret: "layer-s3-access-key", property: "password"}).out,
		(Ref & {key: "s3SecretKey", secret: "layer-s3-secret-key", property: "password"}).out,
		(Ref & {key: "opensearchAdmin", secret: "layer-opensearch-admin", property: "password"}).out,
		(Ref & {key: "userAuth", secret: "onyx-user-auth", property: "password"}).out,
		if MachinesAPI.ownerSetSecrets.enabled {
			(Ref & {key: "postgresMember", secret: P.members.postgresSecret, property: "password"}).out
		},
		if MachinesAPI.ownerSetSecrets.enabled {
			(Ref & {key: "s3MemberSecretKey", secret: P.members.s3Secret, property: "password"}).out
		},
		if MachinesAPI.ownerSetSecrets.enabled {
			(Ref & {key: "opensearchMember", secret: P.members.opensearchSecret, property: "password"}).out
		},
	]

	// The scoped keys: the members' users in place of the owner's.
	let Scoped = {
		POSTGRES_USER:             P.members.postgres
		POSTGRES_PASSWORD:         "{{ .postgresMember }}"
		S3_AWS_ACCESS_KEY_ID:      P.members.s3
		S3_AWS_SECRET_ACCESS_KEY:  "{{ .s3MemberSecretKey }}"
		OPENSEARCH_ADMIN_USERNAME: P.members.opensearch
		OPENSEARCH_ADMIN_PASSWORD: "{{ .opensearchMember }}"
	}
	let MemberData = {
		for K, X in OwnerData if Scoped[K] == _|_ && !strings.HasPrefix(K, "HOLOS_MEMBER_") {(K): X}
		Scoped
	}
	let MemberRefs = [
		for R in OwnerRefs if list.Contains(["dbname", "postgresCA", "redisCA", "redisPassword", "userAuth", "postgresMember", "s3MemberSecretKey", "opensearchMember"], R.secretKey) {R},
	]

	// Before ownerSetSecrets, the one set secret holds the owner's.
	let SetData = [if MachinesAPI.ownerSetSecrets.enabled {MemberData}, OwnerData][0]
	let SetRefs = [if MachinesAPI.ownerSetSecrets.enabled {MemberRefs}, OwnerRefs][0]

	// LayerSetSecrets is an ExternalSecret that writes a set secret, secret,
	// from setData and setRefs, which it owns, once the database, Valkey's
	// certificate and the generated credentials are made.
	let LayerSetSecrets = {
		esID:   string
		esName: string
		secret: string
		setData: {...}
		setRefs: [...]
		out: {
			"id": esID
			template: {
				apiVersion: "external-secrets.io/v1"
				kind:       "ExternalSecret"
				metadata: {
					name:      esName
					namespace: NS
					annotations: {
						"\(After)database":             "${database.metadata.name}"
						"\(After)certificateValkeyTLS": "${certificateValkeyTLS.metadata.name}"
						for N, _ in P.generated {
							"\(After)\(Generated[N].externalSecret)": "${\(Generated[N].externalSecret).metadata.name}"
						}
					}
				}
				spec: {
					refreshInterval: "1h"
					secretStoreRef: {
						kind: "SecretStore"
						name: "${secretStoreLayerSecrets.metadata.name}"
					}
					target: {
						name:           secret
						creationPolicy: "Owner"
						deletionPolicy: "Delete"
						template: {
							engineVersion: "v2"
							mergePolicy:   "Replace"
							data:          setData
						}
					}
					data: setRefs
				}
			}
			readyWhen: [(Ready & {"id": esID}).out]
		}
	}

	AppRootExtras: (P.layer.kind): [
		// The database, as onyx-standalone's (onyx_standalone.cue): one
		// instance, CNPG's own CA and server certificate for -rw, direct TLS,
		// and the -rw Service alone labelled for passthrough.
		{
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
						// when it does not exist, and the owner may not.
						roles: [
							{name: "db_readonly_user", ensure: "present", login: false},
							// The members' role (PersistenceLayer.members),
							// which the background grants DML on Onyx's
							// tables at each start, as their owner. It
							// owns nothing and makes nothing.
							if MachinesAPI.ownerSetSecrets.enabled {
								name:        P.members.postgres
								ensure:      "present"
								login:       true
								inherit:     true
								createdb:    false
								createrole:  false
								superuser:   false
								replication: false
								bypassrls:   false
								passwordSecret: name: "${\(Generated[P.members.postgresSecret].externalSecret).metadata.name}"
							},
						]
					}
					enableSuperuserAccess: false
					enablePDB:             false
					storage: size: DB.storage
					resources: DB.resources
					bootstrap: initdb: {
						database: DB.database
						owner:    DB.owner
						postInitApplicationSQL: [for E in DB.extensions {"CREATE EXTENSION IF NOT EXISTS \(E)"}]
					}
				}
			}
			readyWhen: [(Ready & {id: "database"}).out]
		},

		// Valkey's CA, from a self-signed Issuer, and the CA Issuer that
		// signs its server certificate. Two platform policies approve
		// exactly these requests in a persistence layer's namespace
		// (PersistenceLayer.valkey.policies, components/private-ca).
		{
			id: "issuerValkeySelfSigned"
			template: {
				apiVersion: "cert-manager.io/v1"
				kind:       "Issuer"
				metadata: {
					name:      V.selfSigned
					namespace: NS
				}
				spec: selfSigned: {}
			}
			readyWhen: [(Ready & {id: "issuerValkeySelfSigned"}).out]
		},
		{
			id: "certificateValkeyCA"
			template: {
				apiVersion: "cert-manager.io/v1"
				kind:       "Certificate"
				metadata: {
					name:      V.ca.secret
					namespace: NS
				}
				spec: {
					isCA:       true
					commonName: V.ca.commonName
					secretName: V.ca.secret
					duration:   V.ca.duration
					privateKey: {algorithm: "ECDSA", size: 256}
					issuerRef: {
						group: "cert-manager.io"
						kind:  "Issuer"
						name:  "${issuerValkeySelfSigned.metadata.name}"
					}
				}
			}
			readyWhen: [(Ready & {id: "certificateValkeyCA"}).out]
		},
		{
			id: "issuerValkeyCA"
			template: {
				apiVersion: "cert-manager.io/v1"
				kind:       "Issuer"
				metadata: {
					name:      V.ca.issuer
					namespace: NS
				}
				spec: ca: secretName: "${certificateValkeyCA.metadata.name}"
			}
			readyWhen: [(Ready & {id: "issuerValkeyCA"}).out]
		},
		{
			id: "certificateValkeyTLS"
			template: {
				apiVersion: "cert-manager.io/v1"
				kind:       "Certificate"
				metadata: {
					name:      V.tls.secret
					namespace: NS
				}
				spec: {
					secretName:  V.tls.secret
					duration:    V.tls.duration
					renewBefore: V.tls.renewBefore
					dnsNames: [ValkeyHost]
					usages: ["server auth", "digital signature", "key encipherment"]
					privateKey: {algorithm: "ECDSA", size: 256, rotationPolicy: "Always"}
					issuerRef: {
						group: "cert-manager.io"
						kind:  "Issuer"
						name:  "${issuerValkeyCA.metadata.name}"
					}
				}
			}
			readyWhen: [(Ready & {id: "certificateValkeyTLS"}).out]
		},

		// Valkey: one instance with TLS alone, its password from a file
		// the command writes, never an argument, no persistence, and the
		// valkey user of the image.
		{
			id: "statefulSetValkey"
			template: {
				apiVersion: "apps/v1"
				kind:       "StatefulSet"
				metadata: {
					name:      V.name
					namespace: NS
					annotations: {
						"\(After)certificateValkeyTLS":         "${certificateValkeyTLS.metadata.name}"
						"\(After)externalSecretValkeyPassword": "${externalSecretValkeyPassword.metadata.name}"
					}
				}
				spec: {
					serviceName: V.name
					replicas:    1
					selector: matchLabels: "app.kubernetes.io/name": V.name
					template: {
						metadata: labels: "app.kubernetes.io/name": V.name
						spec: {
							automountServiceAccountToken: false
							enableServiceLinks:           false
							securityContext: {
								runAsNonRoot: true
								runAsUser:    V.uid
								runAsGroup:   V.uid
								fsGroup:      V.uid
								seccompProfile: type: "RuntimeDefault"
							}
							containers: [{
								name:  V.name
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
									appendonly no
									dir /data
									maxmemory \(V.maxmemory)
									maxmemory-policy noeviction
									\(ValkeyAuth)
									EOF
									exec valkey-server /tmp/valkey.conf
									"""]
								env: [{
									name: "VALKEY_PASSWORD"
									valueFrom: secretKeyRef: {name: V.password, key: "password"}
								}]
								ports: [{name: "valkey", containerPort: V.port}]
								readinessProbe: {
									tcpSocket: port: "valkey"
									periodSeconds: 10
								}
								resources: V.resources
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
								{name: "tls", secret: {secretName: V.tls.secret, defaultMode: 288}},
								{name: "tmp", emptyDir: medium: "Memory"},
								{name: "data", emptyDir: {}},
							]
						}
					}
				}
			}
			readyWhen: ["${statefulSetValkey.?status.?readyReplicas.orValue(0) == 1}"]
		},
		// Its Service, labelled for passthrough: machines-api writes a
		// tls_passthrough rule to valkey.<layer>.svc.<domain>:6379 into
		// the layer's members' egress policies.
		{
			id: "serviceValkey"
			template: {
				apiVersion: "v1"
				kind:       "Service"
				metadata: {
					name:      V.name
					namespace: NS
					labels: (MachinesAPI.dataServices.label): "true"
				}
				spec: {
					type: "ClusterIP"
					selector: "app.kubernetes.io/name": V.name
					ports: [{name: "tls-valkey", port: V.port, targetPort: "valkey", protocol: "TCP"}]
				}
			}
		},

		// The generated credentials.
		for N, _ in P.generated for X in Generated[N].resources {X},

		// The store the set's secrets are read through: the layer's own
		// namespace, and the Secrets PersistenceLayer.readable alone.
		{
			id: "serviceAccountLayerSecretsReader"
			template: {
				apiVersion: "v1"
				kind:       "ServiceAccount"
				metadata: {
					name:      P.reader
					namespace: NS
				}
			}
		},
		{
			id: "roleLayerSecretsReader"
			template: {
				apiVersion: "rbac.authorization.k8s.io/v1"
				kind:       "Role"
				metadata: {
					name:      P.reader
					namespace: NS
				}
				rules: [{
					apiGroups: [""]
					resources: ["secrets"]
					resourceNames: P.readable
					verbs: ["get"]
				}]
			}
		},
		{
			id: "roleBindingLayerSecretsReader"
			template: {
				apiVersion: "rbac.authorization.k8s.io/v1"
				kind:       "RoleBinding"
				metadata: {
					name:      P.reader
					namespace: NS
				}
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Role"
					name:     "${roleLayerSecretsReader.metadata.name}"
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      "${serviceAccountLayerSecretsReader.metadata.name}"
					namespace: NS
				}]
			}
		},
		{
			id: "secretStoreLayerSecrets"
			template: {
				apiVersion: "external-secrets.io/v1"
				kind:       "SecretStore"
				metadata: {
					name:      P.store
					namespace: NS
					annotations: "\(After)roleBindingLayerSecretsReader": "${roleBindingLayerSecretsReader.metadata.name}"
				}
				spec: provider: kubernetes: {
					remoteNamespace: NS
					server: caProvider: {
						type: "ConfigMap"
						name: "kube-root-ca.crt"
						key:  "ca.crt"
					}
					auth: serviceAccount: name: "${serviceAccountLayerSecretsReader.metadata.name}"
				}
			}
		},

		// The set's secrets: the connection of every member to the layer's
		// data services and apps (the holos-run/onyx-foss fork's
		// deployment/fly/README.md), in one Secret the ExternalSecret owns,
		// which machines-api alone reads, and gives each live member's
		// Machines at boot (MachinesAPI.setApps). The hosts are the full
		// names the certificates and the passthrough rules match, and the
		// set names of the layer's apps.
		(LayerSetSecrets & {
			esID:    "externalSecretLayerSetSecrets"
			esName:  P.setSecrets
			secret:  MachinesAPI.setApps.setSecret
			setData: SetData
			setRefs: SetRefs
		}).out,
		// The owner set secrets, which onyx-data's members alone are given:
		// the owner-level credentials and the members' passwords, from which
		// the background makes the members' users.
		if MachinesAPI.ownerSetSecrets.enabled {
			(LayerSetSecrets & {
				esID:    "externalSecretLayerSetOwnerSecrets"
				esName:  P.ownerSetSecrets
				secret:  MachinesAPI.ownerSetSecrets.ownerSecret
				setData: OwnerData
				setRefs: OwnerRefs
			}).out
		},

		// machines-api may get the set's secrets in the layer's namespace,
		// that one Secret alone, to give the layer's members at boot.
		{
			id: "roleMachinesAPISetSecrets"
			template: {
				apiVersion: "rbac.authorization.k8s.io/v1"
				kind:       "Role"
				metadata: {
					name:      P.grant
					namespace: NS
				}
				rules: [{
					apiGroups: [""]
					resources: ["secrets"]
					resourceNames: [
						MachinesAPI.setApps.setSecret,
						if MachinesAPI.ownerSetSecrets.enabled {MachinesAPI.ownerSetSecrets.ownerSecret},
					]
					verbs: ["get"]
				}]
			}
		},
		{
			id: "roleBindingMachinesAPISetSecrets"
			template: {
				apiVersion: "rbac.authorization.k8s.io/v1"
				kind:       "RoleBinding"
				metadata: {
					name:      P.grant
					namespace: NS
				}
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Role"
					name:     "${roleMachinesAPISetSecrets.metadata.name}"
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      MachinesAPI.server
					namespace: MachinesAPI.namespace
				}]
			}
		},
	]

	// A preview's WEB_DOMAIN, its own URL, merged into its own Secret once
	// its MachinesAPI has made it. The generator's value is discarded: the
	// template holds one key.
	AppRootExtras: (P.preview.kind): [
		{
			id: "passwordOnyxWebDomain"
			template: {
				apiVersion: "generators.external-secrets.io/v1alpha1"
				kind:       "Password"
				metadata: {
					name:      P.webDomain
					namespace: NS
				}
				spec: {
					length:      8
					allowRepeat: true
					noUpper:     false
					symbols:     0
				}
			}
		},
		{
			id: "externalSecretOnyxWebDomain"
			template: {
				apiVersion: "external-secrets.io/v1"
				kind:       "ExternalSecret"
				metadata: {
					name:      P.webDomain
					namespace: NS
					annotations: "\(After)machinesAPI": "${machinesAPI.metadata.name}"
				}
				spec: {
					refreshPolicy: "CreatedOnce"
					target: {
						name:           MachinesAPI.appSecret
						creationPolicy: "Merge"
						deletionPolicy: "Retain"
						template: {
							engineVersion: "v2"
							mergePolicy:   "Replace"
							data: WEB_DOMAIN: "https://${schema.metadata.name}.\(MachinesAPI.appDomain)"
						}
					}
					dataFrom: [{
						sourceRef: generatorRef: {
							apiVersion: "generators.external-secrets.io/v1alpha1"
							kind:       "Password"
							name:       "${passwordOnyxWebDomain.metadata.name}"
						}
					}]
				}
			}
			readyWhen: [(Ready & {id: "externalSecretOnyxWebDomain"}).out]
		},
	]

	// The live app's WEB_DOMAIN, its own URL, as a preview's.
	AppRootExtras: (P.live.kind): AppRootExtras[P.preview.kind]

	// The Secrets the store reads are the ones the template reads.
	_layerStoreSecrets: P.readable & [for X in AppRootExtras[P.layer.kind] if X.id == "roleLayerSecretsReader" for R in X.template.rules for N in R.resourceNames {N}]
}
