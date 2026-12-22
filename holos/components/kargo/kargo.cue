package holos

import "encoding/yaml"

// kargo is Akuity's Kargo (Kargo, components/kargo.cue): its chart's CRDs,
// controller, management controller, webhook server and garbage collector,
// with beside them the namespace and the webhook's serving certificate from
// the private CA. One Kargo per cluster (Attested_Promotion, interview Q10):
// it promotes into the cluster's own Argo CD, and watches the cluster's own
// Quay.
//
// No API server, no UI and no external webhooks server: nothing signs in to
// Kargo yet, and its Projects, Warehouses and Stages are written with
// kubectl. The chart's API server would need an admin password or an OIDC
// client of its own, which comes with the first person who needs the UI.
//
// Outside the mesh, as the other webhooks are, and restricted: the image
// runs as 65532 and needs no capability. The controller reaches the API
// server, and the cluster's Quay through the ingress gateway's public
// address, over TLS from the private CA, which it trusts through the
// private-ca ConfigMap trust-manager keeps in its namespace; the API server
// reaches the webhook on its pod's 9443.
let K = Kargo
let NS = K.namespace

// PollInterval is how often the Warehouse looks for a new artifact, and the
// least the controller lets any Warehouse ask for.
let PollInterval = "1m"

// Restricted is the restricted Pod Security standard's container settings,
// which the namespace enforces, for every container of the chart's.
let Restricted = {
	runAsNonRoot:             true
	allowPrivilegeEscalation: false
	readOnlyRootFilesystem:   true
	capabilities: drop: ["ALL"]
	seccompProfile: type: "RuntimeDefault"
}

// A cluster that names the component sets its pin (clusters.cue); the
// component renders only where it is set, so cue vet, which evaluates it for
// marina, passes on a cluster that does not take it.
holos: spec: tasks: {if Cluster.pins.kargo != _|_ {(#HelmTasks & {
	namespace: NS
	chart:     K.chart
	values: {
		image: {
			repository: K.image.repository
			tag:        K.image.tag
		}

		global: {
			securityContext: Restricted
			systemResources: namespace: K.systemNamespace
			sharedResources: namespace: K.sharedNamespace
		}

		// Kargo's own API server and the receiver of registries' and git
		// hosts' webhooks stay off (above): a Warehouse polls.
		api: enabled:                    false
		externalWebhooksServer: enabled: false

		controller: {
			// Argo CD's Applications are in its own namespace alone, so the
			// controller watches and patches them there, with a Role, and
			// not with a ClusterRole over every namespace's.
			argocd: {
				integrationEnabled:       true
				namespace:                ArgoCD.namespace
				watchArgocdNamespaceOnly: true
			}
			// No Argo Rollouts on any cluster.
			rollouts: integrationEnabled: false

			// The controller raises a shorter interval on a Warehouse to
			// this minimum without an error, and the chart's default is 5m0s.
			reconcilers: warehouses: minReconciliationInterval: PollInterval

			// The cluster's Quay serves the private CA's wildcard. The
			// chart's own cabundle runs an init container as root, which
			// the namespace refuses, so the controller reads the private-ca
			// ConfigMap from a directory of SSL_CERT_DIR instead, beside the
			// image's SSL_CERT_FILE: Go reads both, once, at start. The
			// mount is optional, as argocd's is, since trust-manager writes
			// the ConfigMap into a new namespace after the namespace exists.
			volumes: [{name: "private-ca", configMap: {name: PrivateCA.bundle, optional: true}}]
			volumeMounts: [{name: "private-ca", mountPath: "/etc/ssl/private-ca", readOnly: true}]
			env: [{name: "SSL_CERT_DIR", value: "/etc/ssl/private-ca"}]
		}

		// Not the chart's self-signed Issuer and Certificate:
		// approver-policy approves no request from a namespace without a
		// policy, and a self-signed root would be one more the API server
		// trusts for this webhook alone. The component's own Certificate,
		// below, is the private CA's, by the name the chart's
		// configurations already name in their inject-ca-from annotation,
		// so cert-manager's cainjector writes the root into their caBundle.
		webhooksServer: tls: selfSignedCert: false
	}

	resources: {
		Namespace: (NS): metadata: labels: "pod-security.kubernetes.io/enforce": "restricted"

		// The webhook's serving certificate, from the private CA, for the
		// Service's cluster name, from its entry in PrivateCA.requesters
		// (components/private-ca.cue), in the Secret the chart's Deployment
		// mounts.
		Certificate: (K.webhook.certificate): {
			metadata: namespace: NS
			spec: {
				PrivateCA.requesters[NS][K.webhook.certificate]
				secretName: K.webhook.secret
				privateKey: {
					algorithm:      "ECDSA"
					size:           256
					rotationPolicy: "Always"
				}
				issuerRef: PrivateCA.issuerRef
			}
		}

		// The grant that lets Quay's trusted Organization write its pull
		// robot's Kargo credential into the chart's shared namespace, which
		// every Project's Warehouses read (Promotion,
		// components/promotion.cue). Here and not in the quay component,
		// which syncs before the chart makes the namespace.
		for O in Quay.organizations if O.rendered for R in O.robots for S in R.secrets
		if S.namespace == K.sharedNamespace {
			ReferenceGrant: (S.name): (#RobotGrant & {secret: S}).grant
		}

		// The cluster's own promotion, on a cluster that promotes
		// (Promotion.kargo): a Project, its Warehouse on the trusted apps
		// artifact and one Stage that moves the root Application to each new
		// Freight by digest. In the components artifact, so a change to them
		// reaches the cluster the way every other change does, through the
		// gates and Kargo itself; Bootstrap and Direct pin
		// (docs/bootstrap-and-break-glass.md) cover a Kargo that cannot
		// promote its own fix.
		//
		// After the chart, at waves 1 and 2: wave 0 holds the webhook
		// server, which must be up to admit them, and a Project's namespace
		// must be a Project's before its Warehouse and Stage are admitted.
		// Kargo adopts the namespace, which is rendered so it is restricted
		// and labelled as a Project's before the Project exists. Nothing runs
		// in it: the controller runs the promotion steps in its own pod.
		if Promotion.enabled {
			let P = Promotion.kargo
			let Wave = {
				#wave: int
				metadata: annotations: "argocd.argoproj.io/sync-wave": "\(#wave)"
			}
			Namespace: (P.project): Wave & {
				#wave: 1
				metadata: labels: {
					"kargo.akuity.io/project":            "true"
					"pod-security.kubernetes.io/enforce": "restricted"
				}
			}
			Project: (P.project): Wave & {
				#wave:      1
				apiVersion: "kargo.akuity.io/v1alpha1"
			}
			// The freeze in Rollback (docs/bootstrap-and-break-glass.md)
			// turns autoPromotionEnabled off here by hand, which the kargo
			// registry entry's ignoreDifferences keeps self-heal from undoing.
			// A cluster that promotes only by hand renders it off
			// (#Cluster.promotion.autoPromote): the same ignoreDifferences
			// means that value is applied when the ProjectConfig is created,
			// and a later change to it by hand.
			ProjectConfig: (P.project): Wave & {
				#wave:      2
				apiVersion: "kargo.akuity.io/v1alpha1"
				metadata: namespace: P.project
				spec: promotionPolicies: [{
					stageSelector: name: P.stage
					autoPromotionEnabled: Cluster.promotion.autoPromote
				}]
			}
			// A Warehouse makes Freight of the newest tag it finds. Tags sort
			// lexically, in commit order (cmd/render), and only cmd/render's
			// are considered (Promotion.kargo.tags), none below the cluster's
			// floor (Promotion.kargo.below). It polls every
			// PollInterval, since no registry webhook reaches Kargo.
			Warehouse: (P.warehouse): Wave & {
				#wave:      2
				apiVersion: "kargo.akuity.io/v1alpha1"
				metadata: namespace: P.project
				spec: {
					interval:              PollInterval
					freightCreationPolicy: "Automatic"
					subscriptions: [{image: {
						repoURL:                P.image
						imageSelectionStrategy: "Lexical"
						allowTagsRegexes: [P.tags]
						if P.below != _|_ {
							ignoreTagsRegexes: [P.below]
						}
						discoveryLimit: 5
					}}]
				}
			}
			// argocd-update moves the root to the Freight's digest only with
			// updateTargetRevision beside desiredRevision; with
			// desiredRevision alone it syncs the root where it is
			// (prove-kargo-syncs-an-oci-artifact-by-digest-on-marina). The
			// root carries Promotion.kargo.authorized, which lets this Stage
			// alone change it.
			Stage: (P.stage): Wave & {
				#wave:      2
				apiVersion: "kargo.akuity.io/v1alpha1"
				metadata: namespace: P.project
				spec: {
					requestedFreight: [{
						origin: {kind: "Warehouse", name: P.warehouse}
						sources: direct: true
					}]
					promotionTemplate: spec: steps: [{
						uses: "argocd-update"
						// argocd-update waits for the root's sync to end, and
						// its default timeout is five minutes. The root's sync
						// walks every wave, which takes longer than that on
						// marina once a component is added, so the Promotion
						// errored while the sync went on to succeed.
						retry: timeout: "20m"
						config: apps: [{
							name:      Promotion.root
							namespace: ArgoCD.namespace
							sources: [{
								repoURL:              "oci://\(P.image)"
								desiredRevision:      "${{ imageFrom(\"\(P.image)\").Digest }}"
								updateTargetRevision: true
							}]
						}]
					}]
				}
			}
		}
	}

	// Argo CD neither prunes nor deletes a CRD. Deleting one deletes every
	// object of its kind, so removing or renaming this component would
	// otherwise delete every Project's Warehouses, Stages and Freight.
	patches: [{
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
	}]
}).tasks
}}
