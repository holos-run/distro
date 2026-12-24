package holos

import (
	"encoding/yaml"
	"list"
)

// barman-cloud is CloudNativePG's plugin for backups, Barman Cloud: its
// ObjectStore kind, and the program that puts a sidecar beside each instance of
// a Cluster that names the plugin. The sidecar sends the Cluster's log and its
// full copies to a bucket, and reads them back for a restore (Backups,
// components/backups.cue). The plugin backs up nothing by itself.
//
// The operator finds it by its Service, in the operator's own namespace, and
// each proves itself to the other with a certificate from the private CA. While
// the plugin is down, the operator stops reconciling every Cluster that names
// it: PostgreSQL runs on, but nothing about the Cluster changes.
//
// It takes calls from the operator alone: its pod is in the mesh, as the
// operator's is, and an AuthorizationPolicy names the operator.
//
// It reads the Secrets of every namespace, as upstream releases it, since it
// gives each Cluster's ServiceAccount the right to read the bucket's keys.
//
// To bump it, set the cluster's pins.barmanCloud to the chart's version, its
// appVersion and the index digest of the two images, which are one release,
// re-read the chart's values.yaml and templates against the values and patches
// here, and re-render. A new release restarts each Cluster that names it.
let P = Cluster.pins.barmanCloud
let NS = ProjectCallers.operator.namespace

// Service is the chart's, whose name cannot be set.
let Service = "barman-cloud"

// A cluster that names the component sets its pin (clusters.cue).
holos: spec: tasks: {if P != _|_ {(#HelmTasks & {
	namespace: NS
	chart: {
		name:    "plugin-barman-cloud"
		version: P.chart
		release: "plugin-barman-cloud"
		repository: {
			name: "cnpg"
			url:  "https://cloudnative-pg.github.io/charts"
		}
	}
	values: {
		image: tag:        "v\(P.version)@\(P.digests.plugin)"
		sidecarImage: tag: "v\(P.version)@\(P.digests.sidecar)"

		// The chart's certificates are self-signed. These are the private CA's
		// (below).
		certificate: {
			createClientCertificate: false
			createServerCertificate: false
			createIssuer:            false
		}

		// The chart gives the client's own certificate as the root to check it
		// against, which works for a self-signed one alone: a client shows no
		// certificate to a server that names another issuer. So it is the private
		// CA here, and the last flag is the one that counts. The policy below says
		// which of the CA's many holders may call.
		additionalArgs: ["--client-cert=/client/ca.crt"]
		podLabels: Istio.ambient

		resources: {
			requests: {cpu: "10m", memory: "64Mi"}
			limits: memory: "256Mi"
		}
	}

	resources: AuthorizationPolicy: (Service): {
		metadata: namespace: NS
		spec: {
			selector: matchLabels: "app.kubernetes.io/name": "plugin-barman-cloud"
			action: "ALLOW"
			rules: [{
				from: [{source: principals: [ProjectCallers.operator.principal]}]
				to: [{operation: ports: ["9090"]}]
			}]
		}
	}

	// The two certificates, from their entries in PrivateCA.requesters
	// (components/private-ca.cue), in the Secrets that the chart's Service and
	// Deployment name.
	resources: Certificate: {
		for C in ["server", "client"] {
			"\(Service)-\(C)": {
				metadata: namespace: NS
				spec: {
					PrivateCA.requesters[NS]["\(Service)-\(C)"]
					secretName: "\(Service)-\(C)-tls"
					privateKey: {
						algorithm:      "ECDSA"
						size:           256
						rotationPolicy: "Always"
					}
					issuerRef: {
						group: "cert-manager.io"
						kind:  "ClusterIssuer"
						name:  PrivateCA.issuer
					}
				}
			}
		}
	}

	patches: list.Concat([[
		// The operator checks the certificate for the Service's short name unless
		// told, and the private CA signs no short name.
		{
			target: {kind: "Service", name: Service}
			patch: yaml.Marshal({
				apiVersion: "v1"
				kind:       "Service"
				metadata: {
					name:      Service
					namespace: NS
					annotations: "cnpg.io/pluginServerName": PrivateCA.requesters[NS]["\(Service)-server"].dnsNames[0]
				}
			})
		},
		// Argo CD neither prunes nor deletes the kind: with it would go every
		// ObjectStore, and a Cluster whose ObjectStore is gone stops.
		{
			target: {
				group: "apiextensions.k8s.io"
				kind:  "CustomResourceDefinition"
			}
			patch: yaml.Marshal({
				apiVersion: "apiextensions.k8s.io/v1"
				kind:       "CustomResourceDefinition"
				metadata: {
					name: "any"
					annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
				}
			})
		},
	], (#ProvidesPatches & {component: "barman-cloud"}).out])
}).tasks
}}
