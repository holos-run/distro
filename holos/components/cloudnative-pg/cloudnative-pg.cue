package holos

import (
	"encoding/yaml"
	"list"
)

// cloudnative-pg is the CloudNativePG operator, its CRDs and its webhooks. It
// runs no PostgreSQL itself: every consumer writes its own Cluster in its
// own namespace, on the default StorageClass (Storage, components/storage.cue).
//
// The operator is the one the pinned chart ships (Cluster.pins.cloudNativePG),
// the cloudnative-pg chart at https://cloudnative-pg.github.io/charts, with the
// image the chart names on ghcr.io: 1.30.1 from chart 0.29.1. The operator is
// a Deployment that tolerates no taint, so the control plane's NoSchedule taint keeps it, and
// every PostgreSQL pod it creates, on the workers. Its pods meet the
// restricted Pod Security standard, so cnpg-system needs no label. The
// chart's PodMonitor is on where the cluster has a Prometheus (Monitoring), and
// its Grafana dashboard is off.
let Pins = Cluster.pins.cloudNativePG

// Webhook is the Service that serves both webhook configurations.
let Webhook = {name: "cnpg-webhook-service", namespace: ProjectCallers.operator.namespace}

// webhookCertDir is the chart's mount of the webhook-certificates volume.
let webhookCertDir = "/run/secrets/cnpg.io/webhook"

holos: spec: tasks: (#HelmTasks & {
	namespace: Webhook.namespace
	chart: {
		name:    "cloudnative-pg"
		version: Pins.chart
		release: "cloudnative-pg"
		repository: {
			name: "cnpg"
			url:  "https://cloudnative-pg.github.io/charts"
		}
	}
	values: {
		// The CRDs are part of the chart's output and of this component
		// (the chart's default, stated). The chart marks them
		// helm.sh/resource-policy: keep, which only Helm reads; the patch
		// below keeps them for Argo CD.
		crds: create: true

		// By default the operator makes its own CA and webhook certificate,
		// and writes the CA into both configurations' caBundle every hour.
		// With WEBHOOK_CERT_DIR set it does neither: it serves the
		// certificate it finds in the directory, as apiserver.crt and
		// apiserver.key, and leaves the configurations alone. The certificate
		// is the cnpg-webhook Certificate below, and cainjector fills the
		// caBundle. The operator reads the variable before its ConfigMap, so
		// it is an environment variable, not config.data.
		additionalEnv: [{name: "WEBHOOK_CERT_DIR", value: webhookCertDir}]

		// The image of a Cluster that names none, where projects write their
		// own (Postgres), so that the operator and the rules read one pin.
		if Postgres.enabled {
			config: data: POSTGRES_IMAGE_NAME: Postgres.image
		}

		// The operator's own metrics, on a cluster with a Prometheus
		// (Monitoring). The databases' are PodMonitor platform-databases,
		// below.
		if Monitoring.enabled {
			monitoring: podMonitorEnabled: true
		}
	}

	resources: {
		Namespace: (Webhook.namespace): _

		// Who may write the kinds in a project, and what, where the cluster
		// offers them (Postgres, postgres.cue).
		if Postgres.enabled {Postgres.objects}

			// The backups of the servers of production projects (project-backups.cue).
			_ProjectBackups.resources

		// The metrics of the platform's own databases, which each instance
		// serves on 9187, on a cluster with a Prometheus. One monitor for all,
		// in the operator's namespace: a Cluster's own (enablePodMonitor) is
		// deprecated. It names their namespaces, so a project's database is not
		// among them.
		if Monitoring.enabled {
			PodMonitor: "platform-databases": {
				metadata: namespace: Webhook.namespace
				spec: {
					namespaceSelector: matchNames: Monitoring.databases
					selector: matchLabels: "cnpg.io/podRole": "instance"
					podTargetLabels: ["cnpg.io/cluster"]
					podMetricsEndpoints: [{port: "metrics"}]
				}
			}
		}

		// The webhook's serving certificate, from the private CA, for the
		// Service's cluster name, from its entry in PrivateCA.requesters
		// (components/private-ca.cue). The CA's root, which cainjector
		// writes into the caBundle, does not change when the certificate is
		// renewed.
		Certificate: "cnpg-webhook": {
			metadata: namespace: Webhook.namespace
			spec: {
				PrivateCA.requesters[Webhook.namespace]["cnpg-webhook"]
				secretName: "cnpg-webhook-tls"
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

	let InjectCA = {
		target: {
			group:   "admissionregistration.k8s.io"
			version: "v1"
			kind:    string
			name:    string
		}
		patch: yaml.Marshal({
			apiVersion: "admissionregistration.k8s.io/v1"
			kind:       target.kind
			metadata: {
				name: target.name
				annotations: "cert-manager.io/inject-ca-from": "\(Webhook.namespace)/cnpg-webhook"
			}
		})
	}

	// The kinds that provide something carry its label (Provides,
	// components/provides.cue).
	//
	// Both webhook configurations are served by the one webhook Service, and
	// cainjector fills their caBundle from the cnpg-webhook Certificate.
	patches: list.Concat([(#ProvidesPatches & {component: "cloudnative-pg"}).out, [
		InjectCA & {target: {kind: "MutatingWebhookConfiguration", name: "cnpg-mutating-webhook-configuration"}},
		InjectCA & {target: {kind: "ValidatingWebhookConfiguration", name: "cnpg-validating-webhook-configuration"}},
		// Argo CD neither prunes nor deletes the CRDs. Deleting one deletes
		// every resource of its kind, and a Cluster owns its volumes, which
		// the default class reclaims with Delete, so removing or renaming this
		// component would otherwise drop every consumer's database.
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
		// The chart's webhook-certificates volume mounts the operator's own
		// Secret, cnpg-webhook-cert, optionally. It mounts the Certificate's
		// Secret instead, under the names WEBHOOK_CERT_DIR is read with, and
		// is required, so the operator does not start without it.
		{
			target: {kind: "Deployment", name: "cloudnative-pg"}
			patch: yaml.Marshal({
				apiVersion: "apps/v1"
				kind:       "Deployment"
				metadata: {
					name:      "cloudnative-pg"
					namespace: Webhook.namespace
				}
				// The pod alone is in the mesh, so the policy of a project's
				// databases can name the operator (ProjectCallers). Its webhook
				// still answers the API server, which is outside the mesh.
				spec: template: metadata: labels: Istio.ambient
				spec: template: spec: volumes: [{
					name: "webhook-certificates"
					secret: {
						secretName: "cnpg-webhook-tls"
						optional:   false
						items: [
							{key: "tls.crt", path: "apiserver.crt"},
							{key: "tls.key", path: "apiserver.key"},
						]
					}
				}]
			})
		},
	]])
}).tasks
