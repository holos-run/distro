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
			kind: or([for S in KRO.app.services {S.kind}])
		}
		metadata: {
			name:       string
			namespace?: string
		}
	}
	includeWhen?: [...string]
	readyWhen?: [...string]
}

// The onyx-standalone-v2 kind's own resources (OnyxStandalone,
// components/onyx-standalone.cue): the fly secrets that are no database's
// alone, since a person gets the database with fly launch --db=mpg.
//
// The Secrets the store reads are the ones its template names.
if OnyxStandalone.enabled {
	let O = OnyxStandalone
	let NS = "${claim.status.namespace}"

	// Ready is a child's Ready condition, as the controller that reconciles
	// it reports it: External Secrets for an ExternalSecret.
	let Ready = {
		id:  string
		out: "${\(id).?status.?conditions.orValue([]).exists(c, c.type == 'Ready' && c.status == 'True')}"
	}
	let After = "machines.holos.run/after-"

	AppRootExtras: (O.kind): [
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
					resourceNames: [O.userAuth]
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

		// The fly secrets the compose reads that are no database's
		// (holos-run/onyx-foss, deployment/fly/README.md), merged into
		// the app's one Secret once the MachinesAPI has made it and
		// USER_AUTH_SECRET is generated.
		{
			id: "externalSecretOnyxFlySecrets"
			template: {
				apiVersion: "external-secrets.io/v1"
				kind:       "ExternalSecret"
				metadata: {
					name:      O.flySecrets
					namespace: NS
					annotations: {
						"\(After)machinesAPI":                "${machinesAPI.metadata.name}"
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
								USER_AUTH_SECRET: "{{ .userAuth }}"
								WEB_DOMAIN:       "https://${schema.metadata.name}.\(MachinesAPI.appDomain)"
							}
						}
					}
					data: [
						{secretKey: "userAuth", remoteRef: {key: O.userAuth, property: "password"}},
					]
				}
			}
			readyWhen: [(Ready & {id: "externalSecretOnyxFlySecrets"}).out]
		},
	]

	_onyxStoreSecrets: [O.userAuth] & [for X in AppRootExtras[O.kind] if X.id == "roleOnyxSecretsReader" for R in X.template.rules for N in R.resourceNames {N}]
}
