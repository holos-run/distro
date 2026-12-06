package holos

// The persistence-layer and onyx-preview kinds' own resources
// (PersistenceLayer, components/persistence-layer.cue). layer-app has none:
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
				"valkey-password":        "ValkeyPassword"
				"onyx-user-auth":         "OnyxUserAuth"
				"layer-s3-access-key":    "S3AccessKey"
				"layer-s3-secret-key":    "S3SecretKey"
				"layer-opensearch-admin": "OpenSearchAdmin"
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
						roles: [{name: "db_readonly_user", ensure: "present", login: false}]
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
									requirepass $VALKEY_PASSWORD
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
		{
			id: "externalSecretLayerSetSecrets"
			template: {
				apiVersion: "external-secrets.io/v1"
				kind:       "ExternalSecret"
				metadata: {
					name:      P.setSecrets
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
						name:           MachinesAPI.setApps.setSecret
						creationPolicy: "Owner"
						deletionPolicy: "Delete"
						template: {
							engineVersion: "v2"
							mergePolicy:   "Replace"
							data: {
								POSTGRES_HOST:             "\(DB.service).\(NS).svc.\(Domain)"
								POSTGRES_USER:             "{{ .username }}"
								POSTGRES_PASSWORD:         "{{ .password }}"
								POSTGRES_DB:               "{{ .dbname }}"
								POSTGRES_CA_PEM:           "{{ .postgresCA }}"
								REDIS_HOST:                ValkeyHost
								REDIS_PASSWORD:            "{{ .redisPassword }}"
								REDIS_CA_PEM:              "{{ .redisCA }}"
								S3_ENDPOINT_URL:           "http://\((P.#SetHost & {app: P.apps.rustfs}).out):\(P.setPort)"
								S3_AWS_ACCESS_KEY_ID:      "{{ .s3AccessKey }}"
								S3_AWS_SECRET_ACCESS_KEY:  "{{ .s3SecretKey }}"
								OPENSEARCH_HOST:           (P.#SetHost & {app: P.apps.opensearch}).out
								OPENSEARCH_ADMIN_USERNAME: "admin"
								OPENSEARCH_ADMIN_PASSWORD: "{{ .opensearchAdmin }}"
								USER_AUTH_SECRET:          "{{ .userAuth }}"
							}
						}
					}
					data: [
						for K in ["username", "password", "dbname"] {
							secretKey: K
							remoteRef: {key: DB.appSecret, property: K}
						},
						{secretKey: "postgresCA", remoteRef: {key: DB.caSecret, property: "ca.crt"}},
						{secretKey: "redisCA", remoteRef: {key: V.ca.secret, property: "ca.crt"}},
						{secretKey: "redisPassword", remoteRef: {key: V.password, property: "password"}},
						{secretKey: "s3AccessKey", remoteRef: {key: "layer-s3-access-key", property: "password"}},
						{secretKey: "s3SecretKey", remoteRef: {key: "layer-s3-secret-key", property: "password"}},
						{secretKey: "opensearchAdmin", remoteRef: {key: "layer-opensearch-admin", property: "password"}},
						{secretKey: "userAuth", remoteRef: {key: "onyx-user-auth", property: "password"}},
					]
				}
			}
			readyWhen: [(Ready & {id: "externalSecretLayerSetSecrets"}).out]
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
					resourceNames: [MachinesAPI.setApps.setSecret]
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

	// The Secrets the store reads are the ones the template reads.
	_layerStoreSecrets: P.readable & [for X in AppRootExtras[P.layer.kind] if X.id == "roleLayerSecretsReader" for R in X.template.rules for N in R.resourceNames {N}]
}
