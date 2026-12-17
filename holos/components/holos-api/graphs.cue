package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// The graphs of the Holos API (HolosAPI.graphs, components/holos-api.cue):
// its data services' (HolosAPI.dataServices), one KRO
// ResourceGraphDefinition for each of PostgresInstanceGraph and
// ValkeyInstanceGraph, namespaced instances that holos-api writes beside each
// PostgresInstance and ValkeyInstance record of a project, and the Claude
// kinds' (HolosAPI.claude, claude.cue), ClaudeToolsGraph, ClaudeWorkspaceGraph
// and ClaudeAgentGraph, which holos-api writes for each layer or stack of a
// graph-backed kind; and everything that lets KRO expand them and holds what
// it writes:
//
//   - KRO's access to the graphs' kinds and to their children's kinds,
//     ClusterRoles that aggregate into KRO's own (components/kro);
//   - the write guard of the children, KRO.app.guard.holosAPI: one policy
//     that holds each child KRO writes for a graph to the kind and name the
//     definition renders, in the graph's own namespace, and one that
//     refuses any other instance's child of a kind only compositions'
//     children may be;
//   - the two CertificateRequestPolicies that approve each data service
//     instance's CA and server certificate, in a project's namespace alone,
//     and the role that lets cert-manager use them (components/private-ca).
//
// The rest of this comment is the data services'; claude.cue says what the
// Claude kinds' definitions make. Each data service instance, named N by holos-api (a prefix and a hash of its project
// and ID), is in its project's namespace:
//
//   - a self-signed Issuer N-selfsigned, which makes the CA N-ca, whose
//     name constraints permit the instance's one host and no IP; a CA
//     Issuer N-ca, from the CA's Secret N-issuer-ca, which signs the
//     server certificate N-tls for that host;
//   - an External Secrets Password generator N-password, and the
//     connection Secret N-connection, written once from it (refreshPolicy
//     CreatedOnce) so the password never rotates under the stacks that use
//     it: username, password, host, port, uri, ca.crt and, for Postgres,
//     database. ca.crt is copied from the server certificate's Secret
//     through a SecretStore N-ca that may read that one Secret, as the
//     ServiceAccount, Role and RoleBinding N-ca-reader grant, so the
//     connection Secret holds no key. The definition grants no one else the
//     Secret; holos-api reads it and hands it to the layer that holds the
//     instance and the stacks that list that layer.
//
//     Who else reads them: the connection Secret N-connection, the server
//     certificate's N-tls and the CA's N-issuer-ca, with its key, are in the
//     project's namespace, and Kubernetes' built-in admin and edit roles,
//     which a claim's owners and editors hold there, read every Secret of
//     the namespace. So a project's owners and editors can read their own
//     instances' credentials and keys, and mint a certificate for their own
//     instance's host from its CA; nobody outside the project can. Keeping
//     them from the project's own people would need the Secrets in a
//     namespace of holos-api's, which a graph, whose children are in its
//     own namespace alone, cannot write. Recorded as a known limit of this
//     design.
//   - Postgres: one CloudNativePG Cluster N of one instance, TLS alone with
//     the server certificate, with the owner a managed role whose password
//     is the connection Secret's, the database a CloudNativePG Database
//     N-app, and the -rw Service alone. Backups come later.
//   - Valkey: a StatefulSet N of one replica, TLS alone, append-only
//     persistence on a volume, the password from the connection Secret, and
//     a Service N.
//
// The record's api.holos.run/layer label, which holos-api copies onto the
// graph, is on each child that holds data or connects to it, when the graph
// has it.
//
// The egress gateway that carries every actor's egress passes a data
// service's DENY, so the network does not keep one project's actors out of
// another's instances: each instance's own CA, TLS alone and credentials do.
// The definitions add no AuthorizationPolicy.

let DS = HolosAPI.dataServices
let HG = HolosAPI.graphs

// GraphResources are what the component renders for the graphs, where
// HolosAPI.graphs.enabled; nothing otherwise.
_GraphResources: {
	if HG.enabled {
		for G in Graphs {
			ResourceGraphDefinition: (G.definition): {
				metadata: labels: "holos.run/component": "holos-api"
				spec: {
					schema: G.schema & {
						apiVersion: DS.version
						group:      DS.group
						kind:       G.kind
						plural:     G.plural
					}
					resources: [for X in G.resources {
						id:       X.id
						template: X.template
						if X.readyWhen != _|_ {readyWhen: X.readyWhen}
					}]
				}
			}
		}

		// KRO's access to the graphs' kinds and their status, which it does
		// not hold in the chart's aggregation mode.
		ClusterRole: "\(KRO.release):holos-api": {
			metadata: labels: (KRO.aggregateLabel): "true"
			rules: [{
				apiGroups: [DS.group]
				resources: list.Concat([for G in Graphs {[G.plural, "\(G.plural)/status"]}])
				verbs: ["get", "list", "watch", "update", "patch"]
			}]
		}

		// KRO's access to the children's kinds, cluster-wide as an
		// aggregated role is. The guard holds the writes.
		ClusterRole: "\(KRO.release):holos-api:children": {
			metadata: labels: (KRO.aggregateLabel): "true"
			rules: [for GROUP in list.SortStrings([for GR, _ in ByGroup {GR}]) {
				apiGroups: [GROUP]
				resources: list.SortStrings([for RES, _ in ByGroup[GROUP] {RES}])
				verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
			}]
		}

		ValidatingAdmissionPolicy: (HG.guard): {
			metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
			spec: Guard
		}
		ValidatingAdmissionPolicy: (HG.kindsGuard): {
			metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
			spec: KindsGuard
		}
		for P in [HG.guard, HG.kindsGuard] {
			ValidatingAdmissionPolicyBinding: (P): {
				metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
				spec: {
					policyName: P
					validationActions: ["Deny"]
				}
			}
		}

		if DS.enabled {
			CertificateRequestPolicy: CertificatePolicies
			ClusterRole: "approver-policy:holos-api": rules: [{
				apiGroups: ["policy.cert-manager.io"]
				resources: ["certificaterequestpolicies"]
				verbs: ["use"]
				resourceNames: list.SortStrings([for N, _ in CertificatePolicies {N}])
			}]
			ClusterRoleBinding: "approver-policy:holos-api": {
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     "approver-policy:holos-api"
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      PrivateCA.certManager.name
					namespace: PrivateCA.certManager.namespace
				}]
			}
		}
	}
}

// N and NS are the graph's name and namespace, as the definition's
// expressions.
let GN = "${schema.metadata.name}"
let GNS = "${schema.metadata.namespace}"

// After names an annotation that orders a child after another, by referring
// to it, when nothing else in the child does.
let After = "api.holos.run/after-"

// LayerLabels are the child's labels: the graph's layer label, when it has
// one, and no other.
let LayerLabels = "${schema.metadata.?labels.orValue({}).transformMap(k, v, k == '\(DS.layerLabel)', v)}"

// Ready is a child's Ready condition, as its controller reports it.
#GraphReady: {
	id:  string
	out: "${\(id).?status.?conditions.orValue([]).exists(c, c.type == 'Ready' && c.status == 'True')}"
}

// #GraphChild is a child of a graph's definition, named N and a suffix.
#GraphChild: {
	id:     =~"^[a-z][a-zA-Z0-9]*$"
	suffix: string
	template: {
		apiVersion: string
		kind:       string
		metadata: {
			name:      "\(GN)\(suffix)"
			namespace: GNS
			...
		}
		...
	}
	readyWhen?: [...string]
}

// #Common are the children of every instance: its CA, its server
// certificate for host, its password generator, the store that reads the
// CA certificate, and the connection Secret, whose data is the product's.
#Common: {
	host: string
	data: {[string]: string}
	let Host = host
	let Data = data
	out: [...#GraphChild] & [
		{
			id:     "issuerSelfSigned"
			suffix: "-selfsigned"
			template: {
				apiVersion: "cert-manager.io/v1"
				kind:       "Issuer"
				spec: selfSigned: {}
			}
			readyWhen: [(#GraphReady & {id: "issuerSelfSigned"}).out]
		},
		{
			id:     "certificateCA"
			suffix: "-ca"
			template: {
				apiVersion: "cert-manager.io/v1"
				kind:       "Certificate"
				spec: {
					isCA:       true
					commonName: "\(GN)-ca"
					// Not N-ca: CloudNativePG makes the Secret <cluster>-ca,
					// N-ca, for the client CA of a Cluster that names none.
					secretName: "\(GN)-issuer-ca"
					duration:   "87600h"
					privateKey: {algorithm: "ECDSA", size: 256}
					nameConstraints: {
						critical: true
						permitted: dnsDomains: [Host]
						excluded: ipRanges: ["0.0.0.0/0", "::/0"]
					}
					issuerRef: {
						group: "cert-manager.io"
						kind:  "Issuer"
						name:  "${issuerSelfSigned.metadata.name}"
					}
				}
			}
			readyWhen: [(#GraphReady & {id: "certificateCA"}).out]
		},
		{
			id:     "issuerCA"
			suffix: "-ca"
			template: {
				apiVersion: "cert-manager.io/v1"
				kind:       "Issuer"
				spec: ca: secretName: "${certificateCA.spec.secretName}"
			}
			readyWhen: [(#GraphReady & {id: "issuerCA"}).out]
		},
		{
			id:     "certificateTLS"
			suffix: "-tls"
			template: {
				apiVersion: "cert-manager.io/v1"
				kind:       "Certificate"
				spec: {
					secretName:  "\(GN)-tls"
					duration:    "8760h"
					renewBefore: "720h"
					dnsNames: [Host]
					usages: ["server auth", "digital signature", "key encipherment"]
					privateKey: {algorithm: "ECDSA", size: 256, rotationPolicy: "Always"}
					issuerRef: {
						group: "cert-manager.io"
						kind:  "Issuer"
						name:  "${issuerCA.metadata.name}"
					}
				}
			}
			readyWhen: [(#GraphReady & {id: "certificateTLS"}).out]
		},
		// Letters and digits, so a URI needs no escaping.
		{
			id:     "passwordGenerator"
			suffix: "-password"
			template: {
				apiVersion: "generators.external-secrets.io/v1alpha1"
				kind:       "Password"
				spec: {
					length:      32
					allowRepeat: true
					noUpper:     false
					symbols:     0
				}
			}
		},
		// The CA certificate's reader: ca.crt alone, from the server
		// certificate's Secret, through a store that may read that one
		// Secret.
		{
			id:     "serviceAccountCAReader"
			suffix: "-ca-reader"
			template: {
				apiVersion: "v1"
				kind:       "ServiceAccount"
			}
		},
		{
			id:     "roleCAReader"
			suffix: "-ca-reader"
			template: {
				apiVersion: "rbac.authorization.k8s.io/v1"
				kind:       "Role"
				rules: [{
					apiGroups: [""]
					resources: ["secrets"]
					resourceNames: ["${certificateTLS.spec.secretName}"]
					verbs: ["get"]
				}]
			}
		},
		{
			id:     "roleBindingCAReader"
			suffix: "-ca-reader"
			template: {
				apiVersion: "rbac.authorization.k8s.io/v1"
				kind:       "RoleBinding"
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Role"
					name:     "${roleCAReader.metadata.name}"
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      "${serviceAccountCAReader.metadata.name}"
					namespace: GNS
				}]
			}
		},
		{
			id:     "secretStoreCA"
			suffix: "-ca"
			template: {
				apiVersion: "external-secrets.io/v1"
				kind:       "SecretStore"
				metadata: annotations: "\(After)roleBindingCAReader": "${roleBindingCAReader.metadata.name}"
				spec: provider: kubernetes: {
					remoteNamespace: GNS
					server: caProvider: {
						type: "ConfigMap"
						name: "kube-root-ca.crt"
						key:  "ca.crt"
					}
					auth: serviceAccount: name: "${serviceAccountCAReader.metadata.name}"
				}
			}
			readyWhen: [(#GraphReady & {id: "secretStoreCA"}).out]
		},
		// The connection Secret, written once: External Secrets makes a new
		// password at every refresh, and a refresh on any change of the
		// ExternalSecret's metadata, KRO's labels among them, so the
		// password is made once. Owned, so it goes with the instance.
		{
			id:     "externalSecretConnection"
			suffix: "-connection"
			template: {
				apiVersion: "external-secrets.io/v1"
				kind:       "ExternalSecret"
				metadata: annotations: "\(After)certificateTLS": "${certificateTLS.metadata.name}"
				spec: {
					refreshPolicy: "CreatedOnce"
					secretStoreRef: {
						kind: "SecretStore"
						name: "${secretStoreCA.metadata.name}"
					}
					target: {
						name:           "\(GN)-connection"
						creationPolicy: "Owner"
						deletionPolicy: "Delete"
						template: {
							engineVersion: "v2"
							mergePolicy:   "Replace"
							type:          "kubernetes.io/basic-auth"
							metadata: labels: LayerLabels
							data: Data & {"ca.crt": "{{ .ca }}"}
						}
					}
					data: [{
						secretKey: "ca"
						remoteRef: {
							key:      "${certificateTLS.spec.secretName}"
							property: "ca.crt"
						}
					}]
					dataFrom: [{
						sourceRef: generatorRef: {
							apiVersion: "generators.external-secrets.io/v1alpha1"
							kind:       "Password"
							name:       "${passwordGenerator.metadata.name}"
						}
					}]
				}
			}
			readyWhen: [(#GraphReady & {id: "externalSecretConnection"}).out]
		},
	]
}

// The schema's fields every graph has, as holos-api writes them
// (api/v1alpha1/graph.go of holos-run/holos-api).
let Project = #"string | required=true immutable=true maxLength=63 pattern="^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" description="The project's ID.""#
let Instance = #"string | required=true immutable=true maxLength=63 pattern="^[a-z]([-a-z0-9]*[a-z0-9])?$" description="The record's name, the instance's ID in the API.""#
let Quantity = "^[1-9][0-9]*(Mi|Gi|Ti)$"

// Graphs are the definitions: the data services' two and the Claude kinds'
// three (claude.cue), each where it is on.
let Graphs = list.Concat([
	[if DS.enabled for G in [Postgres, Valkey] {G}],
	[if HolosAPI.claude.enabled for G in _ClaudeGraphs {G}],
])

let Postgres = {
	let P = DS.postgres
	let Host = "\(GN)-rw.\(GNS).svc.\(Cluster.network.dnsDomain)"
	kind:       P.kind
	plural:     P.plural
	definition: P.definition
	schema: {
		spec: {
			project:     Project
			instance:    Instance
			version:     #"string | default="\#(P.majorVersion)" enum="\#(P.majorVersion)" immutable=true description="The major version of PostgreSQL, the pinned image's.""#
			storageSize: #"string | default="1Gi" immutable=true pattern="\#(Quantity)" description="The size of the instance's volume.""#
		}
		status: {
			endpoint:         "${certificateTLS.spec.dnsNames[0] + ':\(P.port)'}"
			connectionSecret: "${externalSecretConnection.spec.target.name}"
		}
		additionalPrinterColumns: [
			{name: "Project", type: "string", jsonPath: ".spec.project"},
			{name: "Instance", type: "string", jsonPath: ".spec.instance"},
			{name: "State", type: "string", jsonPath: ".status.state"},
			{name: "Age", type: "date", jsonPath: ".metadata.creationTimestamp"},
		]
	}
	resources: list.Concat([(#Common & {
		host: Host
		data: {
			username: P.owner
			password: "{{ .password }}"
			host:     Host
			port:     "\(P.port)"
			database: P.database
			uri:      "postgresql://\(P.owner):{{ .password }}@\(Host):\(P.port)/\(P.database)?sslmode=verify-full"
		}
	}).out, [...#GraphChild] & [
		// One instance, TLS alone with the instance's own server
		// certificate, which names the -rw Service, the only Service made.
		// No superuser access. The owner is a managed role whose password
		// is the connection Secret's, so the cluster keeps it in force.
		{
			id:     "postgresCluster"
			suffix: ""
			template: {
				apiVersion: "postgresql.cnpg.io/v1"
				kind:       "Cluster"
				metadata: labels: LayerLabels
				spec: {
					instances:             1
					imageName:             P.image
					inheritedMetadata: labels: LayerLabels
					enableSuperuserAccess: false
					enablePDB:             false
					storage: size: "${schema.spec.storageSize}"
					resources: {
						requests: {cpu: "100m", memory: "512Mi"}
						limits: memory: "512Mi"
					}
					postgresql: {
						parameters: shared_buffers: "128MB"
						// TLS alone: a connection without it is refused
						// before CloudNativePG's own rules.
						pg_hba: ["hostnossl all all all reject"]
					}
					certificates: {
						serverTLSSecret: "${certificateTLS.spec.secretName}"
						serverCASecret:  "${certificateTLS.spec.secretName}"
					}
					managed: {
						services: disabledDefaultServices: ["r", "ro"]
						roles: [{
							name:        P.owner
							ensure:      "present"
							login:       true
							inherit:     true
							superuser:   false
							createdb:    false
							// CREATEROLE: the onyx workers layer's
							// background uses the owner to create the
							// stack member role onyx_member. On Postgres
							// 18 CREATEROLE lets the owner manage only the
							// roles it created, not the others.
							createrole:  true
							replication: false
							bypassrls:   false
							passwordSecret: name: "${externalSecretConnection.spec.target.name}"
						}]
					}
					bootstrap: initdb: {
						database: P.database
						owner:    P.owner
						secret: name: "${externalSecretConnection.spec.target.name}"
					}
				}
			}
			readyWhen: [(#GraphReady & {id: "postgresCluster"}).out]
		},
		{
			id:     "postgresDatabase"
			suffix: "-\(P.database)"
			template: {
				apiVersion: "postgresql.cnpg.io/v1"
				kind:       "Database"
				metadata: labels: LayerLabels
				spec: {
					name:   P.database
					owner:  P.owner
					ensure: "present"
					cluster: name: "${postgresCluster.metadata.name}"
				}
			}
			readyWhen: ["${postgresDatabase.?status.?applied.orValue(false)}"]
		},
	]])
}

let Valkey = {
	let V = DS.valkey
	let Host = "\(GN).\(GNS).svc.\(Cluster.network.dnsDomain)"
	kind:       V.kind
	plural:     V.plural
	definition: V.definition
	schema: {
		spec: {
			project:     Project
			instance:    Instance
			version:     #"string | default="\#(V.majorVersion)" enum="\#(V.majorVersion)" immutable=true description="The major version of Valkey, the pinned image's.""#
			memoryMB:    #"integer | required=true immutable=true minimum=64 maximum=65536 description="The instance's memory, in MiB; maxmemory is two thirds of it.""#
			storageSize: #"string | default="1Gi" immutable=true pattern="\#(Quantity)" description="The size of the volume that holds the append-only file.""#
		}
		status: {
			endpoint:         "${certificateTLS.spec.dnsNames[0] + ':\(V.port)'}"
			connectionSecret: "${externalSecretConnection.spec.target.name}"
		}
		additionalPrinterColumns: [
			{name: "Project", type: "string", jsonPath: ".spec.project"},
			{name: "Instance", type: "string", jsonPath: ".spec.instance"},
			{name: "State", type: "string", jsonPath: ".status.state"},
			{name: "Age", type: "date", jsonPath: ".metadata.creationTimestamp"},
		]
	}
	resources: list.Concat([(#Common & {
		host: Host
		data: {
			username: V.username
			password: "{{ .password }}"
			host:     Host
			port:     "\(V.port)"
			uri:      "rediss://\(V.username):{{ .password }}@\(Host):\(V.port)"
		}
	}).out, [...#GraphChild] & [
		// One replica with TLS alone, its password from a file the command
		// writes, never an argument, and append-only persistence on a
		// volume that a delete removes with the StatefulSet. The user may
		// run every command but the server's administration.
		{
			id:     "valkeyStatefulSet"
			suffix: ""
			template: {
				apiVersion: "apps/v1"
				kind:       "StatefulSet"
				metadata: {
					labels: LayerLabels
					annotations: {
						"\(After)certificateTLS":           "${certificateTLS.metadata.name}"
						"\(After)externalSecretConnection": "${externalSecretConnection.metadata.name}"
					}
				}
				spec: {
					serviceName: GN
					replicas:    1
					selector: matchLabels: "app.kubernetes.io/instance": GN
					persistentVolumeClaimRetentionPolicy: {
						whenDeleted: "Delete"
						whenScaled:  "Retain"
					}
					volumeClaimTemplates: [{
						metadata: name: "data"
						spec: {
							accessModes: ["ReadWriteOnce"]
							resources: requests: storage: "${schema.spec.storageSize}"
						}
					}]
					template: {
						metadata: {
							labels: "app.kubernetes.io/instance": GN
							// Valkey reads its certificate at its start alone:
							// the certificate's revision, which cert-manager
							// raises at each renewal, rolls the pod.
							annotations: "api.holos.run/tls-revision": "${string(certificateTLS.?status.?revision.orValue(0))}"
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
								name:  "valkey"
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
									maxmemory ${string(schema.spec.memoryMB * 2 / 3)}mb
									maxmemory-policy noeviction
									sanitize-dump-payload yes
									user \(V.username) on >$VALKEY_PASSWORD ~* &* +@all -@admin
									EOF
									exec valkey-server /tmp/valkey.conf
									"""]
								env: [{
									name: "VALKEY_PASSWORD"
									valueFrom: secretKeyRef: {name: "${externalSecretConnection.spec.target.name}", key: "password"}
								}]
								ports: [{name: "valkey", containerPort: V.port}]
								readinessProbe: {
									tcpSocket: port: "valkey"
									periodSeconds: 10
								}
								resources: {
									requests: {cpu: "50m", memory: "${string(schema.spec.memoryMB) + 'Mi'}"}
									limits: memory: "${string(schema.spec.memoryMB) + 'Mi'}"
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
								{name: "tls", secret: {secretName: "${certificateTLS.spec.secretName}", defaultMode: 288}},
								{name: "tmp", emptyDir: medium: "Memory"},
							]
						}
					}
				}
			}
			readyWhen: ["${valkeyStatefulSet.?status.?readyReplicas.orValue(0) == 1}"]
		},
		{
			id:     "valkeyService"
			suffix: ""
			template: {
				apiVersion: "v1"
				kind:       "Service"
				metadata: labels: LayerLabels
				spec: {
					type: "ClusterIP"
					selector: "app.kubernetes.io/instance": "${valkeyStatefulSet.spec.template.metadata.labels['app.kubernetes.io/instance']}"
					ports: [{name: "tls-valkey", port: V.port, targetPort: "valkey", protocol: "TCP"}]
				}
			}
		},
	]])
}

// GraphResourceNames are the plural resources of the children's kinds.
let GraphResourceNames = {
	Issuer:         "issuers"
	Certificate:    "certificates"
	Password:       "passwords"
	ServiceAccount: "serviceaccounts"
	Role:           "roles"
	RoleBinding:    "rolebindings"
	SecretStore:    "secretstores"
	ExternalSecret: "externalsecrets"
	Cluster:        "clusters"
	Database:       "databases"
	StatefulSet:    "statefulsets"
	Service:        "services"
	ConfigMap:      "configmaps"
	Deployment:     "deployments"
	ModelConfig:    "modelconfigs"
	EgressPolicy:   "egresspolicies"
	Harness:        "harnesses"
	Agent:          "agents"
}

// GroupOf is the API group of an apiVersion.
#GraphGroupOf: {
	apiVersion: string
	let Parts = strings.Split(apiVersion, "/")
	out: [if len(Parts) == 2 {Parts[0]}, ""][0]
}

// Children are each graph's children as the guard matches them, by the
// graph's kind: group, resource and the suffix after the graph's name.
let Children = {
	for G in Graphs {
		(G.kind): [for X in G.resources {
			group:    (#GraphGroupOf & {apiVersion: X.template.apiVersion}).out
			resource: GraphResourceNames[X.template.kind]
			suffix:   X.suffix
		}]
	}
}

// ByGroup are the children's resources by API group.
let ByGroup = {
	for _, CS in Children for C in CS {(C.group): (C.resource): true}
}

// GraphOnly are the resources of ByGroup that are not the kro component's
// children (KRO.children), whose own guard holds every other instance's.
let Generic = {for C in KRO.children for RES in C.resources {(C.group): (RES): true}}
let GraphOnly = {
	for GR, RS in ByGroup for RES, _ in RS if Generic[GR][RES] == _|_ {(GR): (RES): true}
}

let Rules = {
	in: {[string]: {[string]: true}}
	out: [for GROUP in list.SortStrings([for GR, _ in in {GR}]) {
		apiGroups: [GROUP]
		apiVersions: ["*"]
		operations: ["CREATE", "UPDATE", "DELETE"]
		resources: list.SortStrings([for RES, _ in in[GROUP] {RES}])
	}]
}

// Guard is the write guard of the graphs' children: what KRO writes for a
// graph is a child the definition renders, by group, resource and name, in
// the graph's own namespace, never an object another writer made, never one
// Argo CD tracks, and the CA reader's and the credential reader's Role and
// RoleBinding as rendered.
let ToolsKind = HolosAPI.claude.tools.kind
let Guard = {
	failurePolicy: "Fail"
	matchConstraints: resourceRules: (Rules & {in: ByGroup}).out
	matchConditions: [
		{
			name:       "kro"
			expression: "request.userInfo.username == '\(KRO.username)'"
		},
		{
			name:       "graph-child"
			expression: KRO.app.guard.holosAPI.child
		},
	]
	variables: [
		{name: "obj", expression: "request.operation == 'DELETE' ? oldObject : object"},
		{name: "applyset", expression: "variables.obj.metadata.?labels[?'\(KRO.applysetLabel)'].orValue('')"},
		{name: "oldApplyset", expression: "request.operation == 'CREATE' ? '' : oldObject.metadata.?labels[?'\(KRO.applysetLabel)'].orValue('')"},
		// release is KRO letting go of an orphan: an update that takes the
		// applyset label off an object that carried it.
		{name: "release", expression: "request.operation == 'UPDATE' && variables.oldApplyset != '' && variables.applyset == ''"},
		{name: "owner", expression: "variables.release ? variables.oldApplyset : variables.applyset"},
		{name: "ownerLabels", expression: "variables.release ? oldObject.metadata.?labels.orValue({}) : variables.obj.metadata.?labels.orValue({})"},
		{name: "graph", expression: "variables.ownerLabels[?'\(KRO.instanceNameLabel)'].orValue('')"},
		{name: "kind", expression: "variables.ownerLabels[?'\(KRO.instanceKindLabel)'].orValue('')"},
		{name: "ns", expression: "has(request.namespace) ? request.namespace : ''"},
		{name: "children", expression: json.Marshal(Children)},
		{name: "match", expression: "(variables.kind in variables.children ? variables.children[variables.kind] : []).exists(c, c.group == request.resource.group && c.resource == request.resource.resource && request.name == variables.graph + c.suffix)"},
	]
	validations: [
		{
			expression:        "variables.owner != ''"
			messageExpression: #"'KRO may not ' + request.operation.lowerAscii() + ' ' + request.resource.resource + ' ' + variables.ns + '/' + request.name + ': it carries no \#(KRO.applysetLabel) label, so no graph owns it'"#
			reason:            "Forbidden"
		},
		{
			expression:        "request.operation != 'UPDATE' || variables.release || variables.oldApplyset == variables.applyset"
			messageExpression: #"'KRO may not adopt ' + request.resource.resource + ' ' + variables.ns + '/' + request.name + ': it exists and does not carry the \#(KRO.applysetLabel) label of the graph that applies it'"#
			reason:            "Forbidden"
		},
		{
			expression:        "variables.ns != '' && variables.ownerLabels[?'\(KRO.instanceNamespaceLabel)'].orValue('') == variables.ns"
			messageExpression: #"'KRO may not ' + request.operation.lowerAscii() + ' ' + request.resource.resource + ' ' + variables.ns + '/' + request.name + ': a graph writes in its own namespace alone'"#
			reason:            "Forbidden"
		},
		{
			expression:        "variables.match"
			messageExpression: #"'KRO may not ' + request.operation.lowerAscii() + ' ' + request.resource.resource + ' ' + variables.ns + '/' + request.name + ': it is no child the definition of ' + variables.kind + ' ' + variables.graph + ' renders'"#
			reason:            "Forbidden"
		},
		{
			expression:        "!variables.obj.metadata.?annotations[?'argocd.argoproj.io/tracking-id'].hasValue()"
			messageExpression: #"'KRO may not ' + request.operation.lowerAscii() + ' ' + request.resource.resource + ' ' + variables.ns + '/' + request.name + ': Argo CD tracks it'"#
			reason:            "Forbidden"
		},
		// A data service's Role, the CA reader's, reads the server
		// certificate's Secret alone; a Claude tools graph's, the credential
		// reader's, gets one or two Secrets by name and nothing else, the
		// two its parameters name (claude.cue).
		{
			expression: strings.Join([
				"request.operation == 'DELETE'",
				"request.resource.resource != 'roles'",
				"(variables.kind != '\(ToolsKind)' && size(object.rules) == 1 && object.rules[0].apiGroups == [''] && object.rules[0].resources == ['secrets'] && object.rules[0].?resourceNames.orValue([]) == [variables.graph + '-tls'] && object.rules[0].verbs == ['get'])",
				"(variables.kind == '\(ToolsKind)' && size(object.rules) == 1 && object.rules[0].apiGroups == [''] && object.rules[0].resources == ['secrets'] && size(object.rules[0].?resourceNames.orValue([])) in [1, 2] && object.rules[0].resourceNames.all(n, n != '') && object.rules[0].verbs == ['get'])",
			], " || ")
			messageExpression: #"'KRO may not ' + request.operation.lowerAscii() + ' Role ' + variables.ns + '/' + request.name + ': ' + (variables.kind == '\#(ToolsKind)' ? 'a Claude tools graph\'s Role gets one or two Secrets by name alone' : 'a graph\'s Role reads the Secret ' + variables.graph + '-tls alone')"#
			reason:            "Forbidden"
		},
		// A data service's RoleBinding, the CA reader's, binds that Role to
		// the reader alone; a Claude tools graph's binds its credential
		// reader to Substrate's credential provider alone.
		{
			expression: strings.Join([
				"request.operation == 'DELETE'",
				"request.resource.resource != 'rolebindings'",
				"(variables.kind != '\(ToolsKind)' && object.roleRef.kind == 'Role' && object.roleRef.name == variables.graph + '-ca-reader' && size(object.subjects) == 1 && object.subjects[0].kind == 'ServiceAccount' && object.subjects[0].name == variables.graph + '-ca-reader' && object.subjects[0].?namespace.orValue('') == variables.ns)",
				"(variables.kind == '\(ToolsKind)' && object.roleRef.kind == 'Role' && object.roleRef.name == variables.graph + '-credential-reader' && size(object.subjects) == 1 && object.subjects[0].kind == 'ServiceAccount' && object.subjects[0].name == '\(_ClaudeCredentialProvider)' && object.subjects[0].?namespace.orValue('') == '\(Substrate.namespace)')",
			], " || ")
			messageExpression: #"'KRO may not ' + request.operation.lowerAscii() + ' RoleBinding ' + variables.ns + '/' + request.name + ': ' + (variables.kind == '\#(ToolsKind)' ? 'a Claude tools graph\'s RoleBinding binds its Role ' + variables.graph + '-credential-reader to \#(Substrate.namespace)/\#(_ClaudeCredentialProvider) alone' : 'a graph\'s RoleBinding binds its Role ' + variables.graph + '-ca-reader to its ServiceAccount of that name alone')"#
			reason:            "Forbidden"
		},
	]
}

// KindsGuard refuses any other instance's child of a kind only the
// compositions' children may be: KRO holds every verb on them,
// cluster-wide. A child of another enabled provider's compositions, such as
// machines-api's App, is held by that provider's own guard.
let AllCompositionChildren = [for P, _ in ProviderPlatforms if KRO.app.guard[P] != _|_ {KRO.app.guard[P].child}]
let KindsGuard = {
	failurePolicy: "Fail"
	matchConstraints: resourceRules: (Rules & {in: GraphOnly}).out
	matchConditions: [
		{
			name:       "kro"
			expression: "request.userInfo.username == '\(KRO.username)'"
		},
		{
			name:       "not-a-composition-child"
			expression: "!(\(strings.Join(AllCompositionChildren, " || ")))"
		},
	]
	validations: [{
		expression:        "false"
		messageExpression: #"'KRO may not ' + request.operation.lowerAscii() + ' ' + request.resource.resource + ' ' + (has(request.namespace) && request.namespace != '' ? request.namespace + '/' : '') + request.name + ': only the children of a composition may be of this kind'"#
		reason:            "Forbidden"
	}]
}

// CertificatePolicies approve each instance's CA and server certificate,
// in the namespace of a project on this cluster alone, from the issuers
// the definitions name: the CA's common name is the name of its
// Certificate, a graph's name and -ca, and the server certificate's one
// DNS name is the instance's Service's full name in the request's own
// namespace. The CA's name constraints are the definition's: approver-policy
// has no allowed field for them (components/private-ca).
let GraphName = "(\(DS.postgres.prefix)|\(DS.valkey.prefix))\(DS.hashPattern)"
let ProjectNamespaces = list.SortStrings([for NAME, _ in clusterProjects[Cluster.name] {NAME}])
let CertificatePolicies = {
	"holos-api-data-service-ca": spec: {
		allowed: {
			commonName: {
				required: true
				value:    "*-ca"
				validations: [{
					rule:    "self.matches('^\(GraphName)-ca$') && cr.name.startsWith(self + '-')"
					message: "must be a data service graph's name and -ca, the name of the request's Certificate"
				}]
			}
			isCA: true
		}
		selector: {
			issuerRef: {
				group: "cert-manager.io"
				kind:  "Issuer"
				name:  "*-selfsigned"
			}
			namespace: matchNames: ProjectNamespaces
		}
	}
	"holos-api-data-service-server": spec: {
		allowed: {
			dnsNames: {
				required: true
				values: ["*.svc.\(Cluster.network.dnsDomain)"]
				validations: [{
					rule:    "self.matches('^\(GraphName)(-rw)?\\\\.' + cr.namespace + '\\\\.svc\\\\.\(strings.Replace(Cluster.network.dnsDomain, ".", "\\\\.", -1))$') && (self.startsWith(cr.name.substring(0, 19) + '-rw.') || self.startsWith(cr.name.substring(0, 19) + '.'))"
					message: "must be the full name of the Service of the request's own data service graph, in the request's own namespace"
				}]
			}
			usages: ["digital signature", "key encipherment", "server auth"]
			isCA: false
		}
		selector: {
			issuerRef: {
				group: "cert-manager.io"
				kind:  "Issuer"
				name:  "*-ca"
			}
			namespace: matchNames: ProjectNamespaces
		}
	}
}
