package holos

// external-secrets is the External Secrets operator, its CRDs and its
// webhook. It renders no SecretStore and no ExternalSecret of its own: a
// component that needs a secret generated in the cluster renders one with
// #GeneratedSecret (components/generated-secret.cue), and the stores that
// read from outside the cluster come with the Secrets Manager.
//
// The operator is the one the pinned chart ships (Cluster.pins.externalSecrets),
// the external-secrets chart at https://charts.external-secrets.io, of the
// operator's own version, with the image the chart names on ghcr.io. The controller
// and the webhook are one replica each, Deployments that tolerate no taint, so the control plane's
// NoSchedule taint keeps them on the workers. Their pods meet the restricted
// Pod Security standard, so external-secrets needs no label. The
// ServiceMonitor is on where the cluster has a Prometheus (Monitoring). The
// Grafana dashboard and the Bitwarden SDK server are off by default.
let Pins = Cluster.pins.externalSecrets

// Webhook is the Service that serves both webhook configurations.
let Webhook = {name: "external-secrets-webhook", namespace: "external-secrets"}

// WebhookCertificate is the name the chart gives the webhook's Secret, which
// its Deployment mounts, and the Certificate its inject-ca-from annotation
// names: the release name, then -webhook.
let WebhookCertificate = "external-secrets-webhook"

holos: spec: tasks: (#HelmTasks & {
	namespace: Webhook.namespace
	chart: {
		name:    "external-secrets"
		version: Pins.version
		release: "external-secrets"
		repository: {
			name: "external-secrets"
			url:  "https://charts.external-secrets.io"
		}
	}
	values: {
		// The CRDs are part of the chart's output and of this component
		// (the chart's default, stated). Argo CD neither prunes nor deletes
		// them: deleting one deletes every resource of its kind, so removing
		// or renaming this component would otherwise drop every
		// ExternalSecret and generator, and a re-created ExternalSecret
		// regenerates nothing only while its Secret survives. The chart puts
		// these annotations on every CRD it renders.
		installCRDs: true
		crds: annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"

		// No CRD has a conversion webhook: since 2.0 every CRD serves one
		// version (v1beta1 is not served), and the chart renders no
		// spec.conversion. The chart's default, stated: enabled only adds an
		// inject-ca-from annotation to the CRDs.
		crds: conversion: enabled: false

		// By default the chart's cert-controller makes the webhook's CA and
		// certificate into Secret external-secrets-webhook, and writes the CA
		// into the configurations' caBundle and the CRDs'.
		// certManager.enabled drops the cert-controller and that Secret from
		// the output and adds cert-manager.io/inject-ca-from:
		// external-secrets/external-secrets-webhook to both configurations,
		// so cainjector fills the caBundle and nothing else writes it.
		// cert.create is off: the component renders its own Certificate,
		// below, under the same name, from the private CA with its entry in
		// PrivateCA.requesters.
		certController: create: false
		webhook: certManager: {
			enabled:                true
			addInjectorAnnotations: true
			cert: create: false
		}

		// The webhook neither mints nor rotates certificates; it serves
		// tls.crt and tls.key from the mounted Secret, reloads them when the
		// kubelet updates the files, and checks every five minutes that they
		// chain to ca.crt and are valid for its .svc name at now plus this
		// interval, shutting down if not. The default, 90 days, is longer
		// than a cert-manager certificate's whole 90-day life, so the webhook
		// would stop five minutes after it started. One hour matches its
		// readiness check: it serves for as long as the certificate is
		// valid, and cert-manager, which renews 30 days ahead, is the only
		// thing that rotates it.
		webhook: lookaheadInterval: "1h"

		// The controller's and the webhook's metrics, on a cluster with a
		// Prometheus (Monitoring). alwaysRender: holos renders the chart with no
		// cluster to ask whether the kind exists, and the CRDs come earlier.
		if Monitoring.enabled {
			serviceMonitor: {
				enabled:    true
				renderMode: "alwaysRender"
			}
		}
	}

	resources: {
		Namespace: (Webhook.namespace): _

		// The webhook's serving certificate, from the private CA, for the
		// Service's cluster name, from its entry in PrivateCA.requesters
		// (components/private-ca.cue). The webhook validates the .svc name
		// and the chain to ca.crt, which a private-ca Secret carries. The
		// CA's root, which cainjector writes into the caBundle, does not
		// change when the certificate is renewed.
		Certificate: (WebhookCertificate): {
			metadata: namespace: Webhook.namespace
			spec: {
				PrivateCA.requesters[Webhook.namespace][WebhookCertificate]
				secretName: WebhookCertificate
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
}).tasks
