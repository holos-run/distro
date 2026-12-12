package holos

import (
	"list"
	"strings"
)

// The onyx-root-v2, onyx-app and onyx-live kinds' own resources
// (PersistenceLayer, components/persistence-layer.cue). onyx-data has none:
// its apps' data lives in their Machines' DurableDirs, and its connection
// comes from the layer's set secrets.
//
// onyx-root-v2 runs no database, no Valkey and no CA of its own. It reads
// the credentials and CA Secrets of the ManagedPostgres and the
// ManagedValkey its parameters name (AppRootRefs), in the namespaces their
// records made, copies what the set secrets need into one Secret of its own
// namespace, and writes the set secrets from it and the credentials it
// makes.
if PersistenceLayer.enabled {
	let P = PersistenceLayer
	let DS = DataServices
	let NS = "${claim.status.namespace}"
	let Service = KRO.app.group + "/" + KRO.app.version

	// Ready is a child's Ready condition, as the controller that reconciles
	// it reports it: External Secrets for an ExternalSecret.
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
				"onyx-user-auth":             "OnyxUserAuth"
				"layer-s3-access-key":        "S3AccessKey"
				"layer-s3-secret-key":        "S3SecretKey"
				"layer-opensearch-admin":     "OpenSearchAdmin"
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

	// The set's secrets: the connection of members to the layer's data
	// services and apps (the holos-run/onyx-foss fork's
	// deployment/fly/README.md). Every set secret holds fly-user's URL, as
	// one fly mpg attach gives a Fly customer's app (Onyx's least privilege
	// is out of the demo's scope), Valkey's URL and both CAs. The hosts of
	// the layer's apps are their set names. OwnerData holds the layer's
	// owner-level RustFS and OpenSearch credentials, and the members' users
	// and passwords as HOLOS_MEMBER_*, from which the background makes those
	// users; MemberData the same keys, with credentials scoped to the
	// layer's data in place of the owner's (PersistenceLayer.members).
	let Services = {
		DATABASE_URL:    "{{ .postgresOwnerURL }}"
		DATABASE_CA_PEM: "{{ .postgresCA }}"
		REDIS_URL:       "{{ .redisURL }}"
		REDIS_CA_PEM:    "{{ .redisCA }}"
		S3_ENDPOINT_URL: "http://\((P.#SetHost & {app: P.apps.rustfs}).out):\(P.setPort)"
		OPENSEARCH_HOST: (P.#SetHost & {app: P.apps.opensearch}).out
		USER_AUTH_SECRET: "{{ .userAuth }}"
	}
	let OwnerData = {
		Services
		S3_AWS_ACCESS_KEY_ID:              "{{ .s3AccessKey }}"
		S3_AWS_SECRET_ACCESS_KEY:          "{{ .s3SecretKey }}"
		OPENSEARCH_ADMIN_USERNAME:         "admin"
		OPENSEARCH_ADMIN_PASSWORD:         "{{ .opensearchAdmin }}"
		HOLOS_MEMBER_S3_ACCESS_KEY_ID:     P.members.s3
		HOLOS_MEMBER_S3_SECRET_ACCESS_KEY: "{{ .s3MemberSecretKey }}"
		HOLOS_MEMBER_OPENSEARCH_USERNAME:  P.members.opensearch
		HOLOS_MEMBER_OPENSEARCH_PASSWORD:  "{{ .opensearchMember }}"
	}
	let MemberData = {
		Services
		S3_AWS_ACCESS_KEY_ID:      P.members.s3
		S3_AWS_SECRET_ACCESS_KEY:  "{{ .s3MemberSecretKey }}"
		OPENSEARCH_ADMIN_USERNAME: P.members.opensearch
		OPENSEARCH_ADMIN_PASSWORD: "{{ .opensearchMember }}"
	}
	let Ref = {
		key:      string
		property: string
		secret:   string
		out: {secretKey: key, remoteRef: {"key": secret, "property": property}}
	}
	let ServiceRefs = [for K in ["postgresOwnerURL", "postgresCA", "redisURL", "redisCA"] {(Ref & {key: K, secret: P.copy, property: K}).out}]
	let OwnerRefs = list.Concat([ServiceRefs, [
		(Ref & {key: "s3AccessKey", secret: "layer-s3-access-key", property: "password"}).out,
		(Ref & {key: "s3SecretKey", secret: "layer-s3-secret-key", property: "password"}).out,
		(Ref & {key: "opensearchAdmin", secret: "layer-opensearch-admin", property: "password"}).out,
		(Ref & {key: "userAuth", secret: "onyx-user-auth", property: "password"}).out,
		(Ref & {key: "s3MemberSecretKey", secret: P.members.s3Secret, property: "password"}).out,
		(Ref & {key: "opensearchMember", secret: P.members.opensearchSecret, property: "password"}).out,
	]])
	let MemberRefs = [
		for R in OwnerRefs if list.Contains(["postgresOwnerURL", "postgresCA", "redisURL", "redisCA", "userAuth", "s3MemberSecretKey", "opensearchMember"], R.secretKey) {R},
	]

	// LayerAfter are the annotations that make a set secret wait for the
	// copy and the generated credentials.
	let LayerAfter = {
		"\(After)secretManagedServices": "${secretManagedServices.metadata.name}"
		for N, _ in P.generated {
			"\(After)\(Generated[N].externalSecret)": "${\(Generated[N].externalSecret).metadata.name}"
		}
	}

	// LayerSetSecrets is an ExternalSecret that writes a set secret, secret,
	// from setData and setRefs, which it owns, once what the annotations
	// after name are made.
	let LayerSetSecrets = {
		esID:   string
		esName: string
		secret: string
		setData: {...}
		setRefs: [...]
		after: {[string]: string}
		out: {
			"id": esID
			template: {
				apiVersion: "external-secrets.io/v1"
				kind:       "ExternalSecret"
				metadata: {
					name:        esName
					namespace:   NS
					annotations: after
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

	// LayerStore is the store the set's secrets are read through, which
	// reads the layer's own namespace, and the Secrets readable alone: a
	// ServiceAccount, a Role that may get those Secrets, its RoleBinding and
	// the SecretStore.
	let LayerStore = {
		readable: [...string]
		out: [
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
						resourceNames: readable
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
		]
	}

	// LayerGrant is the Role and RoleBinding that let machines-api get the
	// set's secrets in the layer's namespace, and those Secrets alone.
	let LayerGrant = [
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
						MachinesAPI.ownerSetSecrets.ownerSecret,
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

	// MadeBy is true of a service's record that the layer's creator made,
	// by issuer and subject, as machines-api's sameCreator holds an
	// attachment.
	let MadeBy = {
		id:  string
		out: "\(id).spec.creator.issuer == schema.spec.creator.issuer && \(id).spec.creator.subject == schema.spec.creator.subject"
	}

	// HasKey is true of a Secret that holds key.
	let HasKey = {
		id:  string
		key: string
		out: "${'\(key)' in \(id).?data.orValue({})}"
	}

	// ServiceRef is a service's record, by the parameter that names it,
	// ready once KRO reports it Ready, so a service still being made, or
	// one that is not well, is not copied.
	let ServiceRef = {
		id:    string
		kind:  string
		field: string
		out: {
			"id": id
			externalRef: {
				apiVersion: Service
				"kind":     kind
				metadata: name: "${schema.\(field)}"
			}
			readyWhen: ["${\(id).?status.?conditions.orValue([]).exists(c, c.type == 'Ready' && c.status == 'True')}"]
		}
	}

	// SecretRef is a Secret of a service's namespace, read only once the
	// service's record says the layer's creator made it, and when. The
	// namespace is the record's name, which the service's definition
	// names its namespace after and kro-app-guard holds its children to
	// (#ServiceMade), never a field of its status.
	let SecretRef = {
		id:      string
		service: string
		name:    string
		key:     string
		when: [...string]
		out: {
			"id": id
			externalRef: {
				apiVersion: "v1"
				kind:       "Secret"
				metadata: {
					"name":    name
					namespace: "${\(service).metadata.name}"
				}
			}
			includeWhen: ["${" + strings.Join(list.Concat([[(MadeBy & {"id": service}).out], when]), " && ") + "}"]
			readyWhen: [(HasKey & {"id": id, "key": key}).out]
		}
	}

	AppRootRefs: (P.layer.kind): [
		(ServiceRef & {id: "postgresService", kind: DS.kinds.postgres.record.kind, field: P.postgres.field}).out,
		(SecretRef & {id: "postgresOwner", service: "postgresService", name: DS.postgres.secrets.credentials, key: "uri"}).out,
		(SecretRef & {id: "postgresCA", service: "postgresService", name: DS.postgres.secrets.ca, key: "ca.crt"}).out,
		(ServiceRef & {id: "valkeyService", kind: DS.kinds.valkey.record.kind, field: P.valkey.field}).out,
		(SecretRef & {id: "valkeyCredentials", service: "valkeyService", name: DS.valkey.secrets.credentials, key: "uri"}).out,
		(SecretRef & {id: "valkeyCA", service: "valkeyService", name: DS.valkey.secrets.ca, key: "ca.crt"}).out,
	]

	// CopyData is a key of a copy: the bytes of a key of a reference's
	// data, base64, as a Secret's data holds it. KRO 0.10 types a
	// Secret's data as CEL bytes, both the reference's and the
	// template's, but writes no bytes into a template
	// (conversion.EnsureJSONSafe): base64.encode gives the string the
	// API takes for a value of data, and dyn lets that string stand
	// where the template's schema says bytes. stringData is never
	// read back, so KRO would see a difference at every reconcile.
	let CopyData = {
		id:  string
		key: string
		out: "${dyn(base64.encode(\(id).data['\(key)']))}"
	}

	AppRootExtras: (P.layer.kind): [
		// The copy of what the set secrets read of the services, the
		// services' URLs as fly-user and default and both CAs, as KRO
		// reads them from the references, in the layer's own namespace,
		// where the layer's store reads it. KRO writes it again when a
		// reference changes, and the set secrets follow at their next
		// refresh.
		{
			id: "secretManagedServices"
			template: {
				apiVersion: "v1"
				kind:       "Secret"
				metadata: {
					name:      P.copy
					namespace: NS
				}
				type: "Opaque"
				data: {
					postgresOwnerURL: (CopyData & {id: "postgresOwner", key: "uri"}).out
					postgresCA: (CopyData & {id: "postgresCA", key: "ca.crt"}).out
					redisURL: (CopyData & {id: "valkeyCredentials", key: "uri"}).out
					redisCA: (CopyData & {id: "valkeyCA", key: "ca.crt"}).out
				}
			}
		},

		// The generated credentials.
		for N, _ in P.generated for X in Generated[N].resources {X},

		// The store, which reads the copy and those credentials alone.
		for X in (LayerStore & {readable: P.readable}).out {X},

		(LayerSetSecrets & {
			esID:    "externalSecretLayerSetSecrets"
			esName:  P.setSecrets
			secret:  MachinesAPI.setApps.setSecret
			setData: MemberData
			setRefs: MemberRefs
			after:   LayerAfter
		}).out,
		(LayerSetSecrets & {
			esID:    "externalSecretLayerSetOwnerSecrets"
			esName:  P.ownerSetSecrets
			secret:  MachinesAPI.ownerSetSecrets.ownerSecret
			setData: OwnerData
			setRefs: OwnerRefs
			after:   LayerAfter
		}).out,

		// machines-api may get the two set secrets alone.
		for X in LayerGrant {X},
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

	// The Secrets the store reads are the ones the set secrets read.
	_layerStoreSecrets: list.SortStrings(P.readable) & list.SortStrings([for N, _ in {for R in list.Concat([OwnerRefs, MemberRefs]) {(R.remoteRef.key): true}} {N}])
}
