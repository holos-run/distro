package holos

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/yaml"
)

// agentgateway is the model gateway (AgentGateway, components/agentgateway.cue):
// one Deployment of upstream's image, with its configuration from Git and the
// keys of the model providers, which External Secrets copies from the platform's
// secrets.
//
// It is one pod. What it counts for the limits is in its memory, so a second pod
// would double each limit, and a restart starts the counts again.
//
// It trusts Substrate's issuer by the ClusterTrustBundle of Substrate's service
// certificates, and the model providers by the public roots of its image. It does
// not start while it cannot read the issuer's keys.

let G = AgentGateway
let NS = G.namespace
let Labels = {"app.kubernetes.io/name": G.name}
let Keys = "\(G.name)-keys"

// Only a cluster that names it renders it, so that cue vet, which evaluates it
// for the example cluster, passes there (tags.cue).
holos: spec: tasks: {if AgentGateway.enabled {(#ResourcesTasks & {
	resources: {
		Namespace: (NS): metadata: labels: Istio.ambient

		ServiceAccount: (G.name): metadata: namespace: NS

		ConfigMap: (G.name): {
			metadata: namespace: NS
			data: "config.yaml": G.file
		}

		// Each provider's key is a file with the provider's name.
		(#ScopedSecretStore & {
			name:      "platform"
			namespace: NS
			secrets: [for P in G.used {G.providers[P].secret}]
		}).resources
		ExternalSecret: (Keys): {
			metadata: namespace: NS
			spec: {
				refreshInterval: "1h"
				secretStoreRef: {kind: "SecretStore", name: "platform"}
				target: creationPolicy: "Owner"
				data: [for P in G.used {
					secretKey: P
					remoteRef: {key: G.providers[P].secret, property: G.providers[P].key}
				}]
			}
		}

		Deployment: (G.name): {
			metadata: namespace: NS
			spec: {
				replicas: 1
				selector: matchLabels: Labels
				template: {
					metadata: {
						labels: Labels
						// It reads the rest of its configuration again by itself.
						annotations: "holos.run/config-sha256": hex.Encode(sha256.Sum256(yaml.Marshal(G.data.config)))
					}
					spec: {
						serviceAccountName:           G.name
						automountServiceAccountToken: false
						securityContext: {
							runAsNonRoot: true
							runAsUser:    65532
							runAsGroup:   65532
							fsGroup:      65532
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  G.name
							image: G.image
							args: ["-f", "\(G.dirs.config)/config.yaml"]
							env: [{name: "SSL_CERT_FILE", value: "\(G.dirs.issuer)/ca.pem"}]
							ports: [
								{name: "http", containerPort: G.ports.http},
								{name: "metrics", containerPort: G.ports.metrics},
								{name: "ready", containerPort: G.ports.ready},
							]
							readinessProbe: httpGet: {path: "/healthz/ready", port: "ready"}
							resources: {
								requests: {cpu: "50m", memory: "128Mi"}
								limits: memory: "512Mi"
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
							// Directories, not subPaths, so that the kubelet changes
							// the files in place.
							volumeMounts: [
								{name: "config", mountPath: G.dirs.config, readOnly: true},
								{name: "keys", mountPath: G.dirs.keys, readOnly: true},
								{name: "issuer", mountPath: G.dirs.issuer, readOnly: true},
							]
						}]
						volumes: [{
							name: "config"
							configMap: name: G.name
						}, {
							name: "keys"
							secret: {secretName: Keys, defaultMode: 0o440}
						}, {
							name: "issuer"
							projected: sources: [{clusterTrustBundle: {
								signerName: Substrate.signers.serviceDNS
								labelSelector: matchLabels: "podcert.ate.dev/canarying": "live"
								path: "ca.pem"
							}}]
						}]
					}
				}
			}
		}

		Service: (G.name): {
			metadata: namespace: NS
			spec: {
				selector: Labels
				ports: [{name: "http", port: G.port, targetPort: "http"}]
			}
		}

		// Substrate's egress gateway alone, which carries every actor's requests.
		// The token says which project's actor it is. The metrics are for one reader.
		AuthorizationPolicy: (G.name): {
			metadata: namespace: NS
			spec: {
				selector: matchLabels: Labels
				action: "ALLOW"
				rules: [{
					from: [{source: principals: [Capabilities.data.egressPrincipal]}]
					to: [{operation: ports: ["\(G.ports.http)"]}]
				}, if G.metricsReader != _|_ {
					from: [{source: principals: ["\(Istio.trustDomain)/ns/\(G.metricsReader.namespace)/sa/\(G.metricsReader.serviceAccount)"]}]
					to: [{operation: {ports: ["\(G.ports.metrics)"]}}]
				}]
			}
		}
	}
}).tasks
}}
