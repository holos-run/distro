package holos

import "encoding/yaml"

// perses-operator is the operator of Perses (Perses, components/perses.cue): its
// kinds, group perses.dev, and the program that runs a Perses server and writes the
// dashboards and data sources into it. The platform makes no server: whoever
// takes this component writes a Perses object in its namespace.
//
//   - The definitions are the release's files (vendor/), each without the version
//     v1alpha1, which only a webhook could convert. So v1alpha2 is the one version,
//     and the operator runs without its webhooks.
//   - It runs a server in its own namespace alone: elsewhere it may read the
//     objects that a server is made of, which it asks for before it starts, and
//     write none.
//   - It lists the Secrets of the whole cluster, since it wants to know of those
//     that carry a label of its own, and Kubernetes cannot hold a right to a label.
//     It keeps no Secret without the label, and no data of one. No person and no
//     project can make it read another.
//   - It has two tokens: one for the API server, by the kubeconfig, and one for
//     Perses, which the API server refuses.
//     The program takes the second from the path of a pod's own token.
let P = Perses
let O = P.operator
let NS = P.namespace
let RBAC = "rbac.authorization.k8s.io"
let Subject = {kind: "ServiceAccount", name: O.name, namespace: NS}
let API = "/etc/perses-operator"
let Own = "/var/run/secrets/kubernetes.io/serviceaccount"
let Kinds = ["perses", "persesdashboards", "persesdatasources", "persesglobaldatasources"]

// A cluster that names the component sets its pin (clusters.cue).
holos: spec: tasks: {if Cluster.pins.perses != _|_ {(#FileTasks & {
	files: [
		"vendor/\(O.version)/perses.dev_perses.yaml",
		"vendor/\(O.version)/perses.dev_persesdashboards.yaml",
		"vendor/\(O.version)/perses.dev_persesdatasources.yaml",
		"vendor/\(O.version)/perses.dev_persesglobaldatasources.yaml",
	]

	patches: [
		for K in Kinds if K != "persesglobaldatasources" {
			target: {group: "apiextensions.k8s.io", kind: "CustomResourceDefinition", name: "\(K).\(P.group)"}
			patch: yaml.Marshal([
				{op: "test", path: "/spec/versions/0/name", value: "v1alpha1"},
				{op: "remove", path: "/spec/versions/0"},
			])
		},
		// Argo CD neither prunes nor deletes a definition, which would delete every
		// dashboard with it.
		{
			target: {group: "apiextensions.k8s.io", kind: "CustomResourceDefinition"}
			patch: yaml.Marshal({
				apiVersion: "apiextensions.k8s.io/v1"
				kind:       "CustomResourceDefinition"
				metadata: {
					name: "any"
					annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
				}
			})
		},
	]

	resources: {
		// The server's route is on the ingress Gateway's shared listener.
		Namespace: (NS): metadata: labels: {
			Istio.ambient
			IngressGateway.routes
			"pod-security.kubernetes.io/enforce": "restricted"
		}

		ServiceAccount: (O.name): {
			metadata: namespace: NS
			automountServiceAccountToken: false
		}

		ClusterRole: (O.name): rules: [{
			apiGroups: [P.group]
			resources: Kinds
			verbs: ["get", "list", "watch", "update", "patch"]
		}, {
			// It makes and deletes none itself. Perses asks for these rights when the
			// operator writes the copy of an object into it.
			apiGroups: [P.group]
			resources: [for R in P.kinds {R}]
			verbs: ["create", "delete"]
		}, {
			apiGroups: [P.group]
			resources: [for K in Kinds for S in ["finalizers", "status"] {"\(K)/\(S)"}]
			verbs: ["get", "update", "patch"]
		}, {
			apiGroups: ["apps"]
			resources: ["deployments", "statefulsets"]
			verbs: ["list", "watch"]
		}, {
			apiGroups: [""]
			resources: ["configmaps", "pods", "secrets", "services"]
			verbs: ["list", "watch"]
		}, {
			apiGroups: ["", "events.k8s.io"]
			resources: ["events"]
			verbs: ["create", "patch"]
		}]
		ClusterRoleBinding: (O.name): {
			roleRef: {apiGroup: RBAC, kind: "ClusterRole", name: O.name}
			subjects: [Subject]
		}
		// The server that it makes. The Secret is the key by which Perses encrypts
		// what it keeps, which the operator makes itself.
		Role: (O.name): {
			metadata: namespace: NS
			rules: [{
				apiGroups: ["apps"]
				resources: ["deployments", "statefulsets"]
				verbs: ["get", "create", "update", "patch", "delete"]
			}, {
				apiGroups: [""]
				resources: ["configmaps", "secrets", "services"]
				verbs: ["get", "create", "update", "patch", "delete"]
			}]
		}
		RoleBinding: (O.name): {
			metadata: namespace: NS
			roleRef: {apiGroup: RBAC, kind: "Role", name: O.name}
			subjects: [Subject]
		}

		ConfigMap: "\(O.name)-api": {
			metadata: namespace: NS
			data: kubeconfig: yaml.Marshal({
				apiVersion: "v1"
				kind:       "Config"
				clusters: [{name: "cluster", cluster: {
					server:                  "https://kubernetes.default.svc"
					"certificate-authority": "\(API)/ca.crt"
				}}]
				users: [{name: O.name, user: tokenFile: "\(API)/token"}]
				contexts: [{name: "cluster", context: {cluster: "cluster", user: O.name}}]
				"current-context": "cluster"
			})
		}

		Deployment: (O.name): {
			metadata: {
				namespace: NS
				labels:    O.labels
			}
			spec: {
				// One, and never two at once, so it needs no lease.
				replicas: 1
				strategy: type:        "Recreate"
				selector: matchLabels: O.labels
				template: {
					metadata: labels: O.labels
					spec: {
						serviceAccountName:           O.name
						automountServiceAccountToken: false
						securityContext: {
							runAsNonRoot: true
							runAsUser:    65532
							runAsGroup:   65532
							fsGroup:      65532
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  O.name
							image: O.image
							args: [
								"--metrics-bind-address=:\(O.ports.metrics)",
								"--health-probe-bind-address=:\(O.ports.health)",
								"--perses-default-base-image=\(P.image)",
								// Perses keeps what it is given in its pod alone, so a new
								// pod is empty until the next round.
								"--resource-sync-interval=1m",
							]
							env: [
								{name: "KUBECONFIG", value: "\(API)/kubeconfig"},
								{name: "ENABLE_WEBHOOKS", value: "false"},
								{name: "GOMEMLIMIT", value: "200MiB"},
							]
							ports: [for N, V in O.ports {name: N, containerPort: V}]
							livenessProbe: httpGet: {path: "/healthz", port: "health"}
							readinessProbe: httpGet: {path: "/readyz", port: "health"}
							resources: {
								requests: {cpu: "10m", memory: "64Mi"}
								limits: memory: "256Mi"
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
							volumeMounts: [
								{name: "api", mountPath: API, readOnly: true},
								{name: "perses", mountPath: Own, readOnly: true},
							]
						}]
						volumes: [{
							name: "api"
							projected: sources: [
								{serviceAccountToken: {path: "token", expirationSeconds: 3600}},
								{configMap: {name: "kube-root-ca.crt", items: [{key: "ca.crt", path: "ca.crt"}]}},
								{configMap: name: "\(O.name)-api"},
							]
						}, {
							name: "perses"
							projected: sources: [{serviceAccountToken: {path: "token", audience: O.audience, expirationSeconds: 3600}}]
						}]
					}
				}
			}
		}

		// Nobody calls the operator, but for Prometheus, which is outside the mesh.
		NetworkPolicy: "default-deny-ingress": {
			metadata: namespace: NS
			spec: {
				podSelector: {}
				policyTypes: ["Ingress"]
			}
		}
		// It connects to the DNS, to Perses and to the API server, and to nothing else,
		// since it may list every Secret. HBONE is the mesh's port, by which it reaches
		// Perses.
		NetworkPolicy: (O.name): {
			metadata: namespace: NS
			spec: {
				podSelector: matchLabels: O.labels
				policyTypes: ["Ingress", "Egress"]
				ingress: [if Monitoring.enabled {
					from: [{
						namespaceSelector: matchLabels: "kubernetes.io/metadata.name": Monitoring.namespace
						podSelector: matchLabels: "app.kubernetes.io/name":            "prometheus"
					}]
					ports: [{protocol: "TCP", port: "metrics"}]
				}]
				egress: [{
					to: [{
						namespaceSelector: matchLabels: "kubernetes.io/metadata.name": "kube-system"
						podSelector: matchLabels: "k8s-app":                           "kube-dns"
					}]
					ports: [for T in ["UDP", "TCP"] {protocol: T, port: 53}]
				}, {
					to: [{podSelector: matchLabels: P.labels}]
					ports: [for N in [P.port, 15008] {protocol: "TCP", port: N}]
				}]
			}
		}
		// The API server, by Cilium's identity rather than its address, as Coder
		// reaches it (components/coder). Cilium allows what either policy allows.
		CiliumNetworkPolicy: "\(O.name)-apiserver": {
			apiVersion: "cilium.io/v2"
			kind:       "CiliumNetworkPolicy"
			metadata: namespace: NS
			spec: {
				endpointSelector: matchLabels: O.labels
				egress: [{
					toEntities: ["kube-apiserver"]
					toPorts: [{ports: [{port: "\(Cluster.apiServer.port)", protocol: "TCP"}]}]
				}]
			}
		}
		if Monitoring.enabled {
			PodMonitor: (O.name): {
				metadata: namespace: NS
				spec: {
					selector: matchLabels: O.labels
					podMetricsEndpoints: [{port: "metrics", interval: "30s"}]
				}
			}
		}
	}
}).tasks
}}
