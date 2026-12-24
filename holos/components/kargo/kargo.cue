package holos

import "encoding/yaml"

// kargo is Akuity's Kargo (Kargo, components/kargo.cue): its chart's CRDs,
// controller, management controller, webhook server, API server and garbage
// collector, with beside them the namespace, the webhook's serving
// certificate from the private CA, and the web UI's route, Keycloak client
// and mesh policy. One Kargo per cluster (Attested_Promotion, interview Q10):
// it promotes into the cluster's own Argo CD, and watches the cluster's own
// Quay.
//
// The API server serves the web UI (Kargo.api). A person signs in through
// the public Keycloak client kargo, with PKCE: the UI runs the code flow in
// the browser and sends the ID token with each request, and the API server
// checks the token and its groups claim. The platform's owners are Kargo's
// admins, who may approve and promote Freight; nobody else has a role, so
// Kargo refuses them. There is no admin account, and no management of
// Secrets through the UI. Projects, Warehouses and Stages stay the render's.
//
// On a cluster that promotes, the external webhooks server receives a webhook
// from the cluster's own Quay for each push to the repository the Warehouse
// watches (Promotion.kargo.receiver), so the Warehouse looks at once. It polls
// too, for a webhook that is lost.
//
// Outside the mesh, as the other webhooks are, but for the API server's pod
// (Values.api.podLabels), and restricted: the image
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

		// The receiver of registries' webhooks, on a cluster that promotes,
		// for the cluster's own Quay (Promotion.kargo.receiver). No Ingress:
		// Quay dials the Service, over TLS from the private CA, whose
		// Certificate is below. The management controller makes the
		// receiver's URL from host.
		externalWebhooksServer: {
			enabled: Promotion.enabled
			host:    K.externalWebhooks.host
			tls: {
				selfSignedCert: false
				secretName:     K.externalWebhooks.secret
			}
		}

		api: {
			enabled: true
			host:    K.api.host
			// The ingress gateway terminates TLS. This pod alone of the
			// namespace is in the mesh, by its own label, so the gateway
			// reaches it over HBONE and no person's token crosses the node
			// network in the clear, and its AuthorizationPolicy, below,
			// admits the gateway alone.
			tls: {
				enabled:            false
				terminatedUpstream: true
				selfSignedCert:     false
			}
			podLabels: Istio.ambient
			// Keycloak is the only way in: no admin password, and so no
			// signing key, to keep.
			adminAccount: enabled: false
			// Promoting needs no Secret, and the credentials Kargo reads
			// are written by the platform (Promotion), so the UI may
			// not manage them.
			secretManagementEnabled: false
			// No Argo Rollouts on any cluster.
			rollouts: integrationEnabled: false
			// The UI links an Application a Stage moves to Argo CD's UI.
			// The key is the shard's name, empty for the one there is.
			argocd: urls: "": "https://\(IngressGateway.hosts.argocd)"
			oidc: {
				enabled:   true
				issuerURL: Keycloak.issuer
				clientID:  K.api.clientId
				additionalScopes: [Keycloak.groupsClaim]
				admins: claims: (Keycloak.groupsClaim): [K.api.admins]
				dex: enabled: false
			}
			// Keycloak's certificate is the private CA's, read as the
			// controller reads Quay's (below). Not optional here: without
			// the root nobody can sign in, so the pod waits for it.
			volumes: [{name: "private-ca", configMap: name: PrivateCA.bundle}]
			volumeMounts: [{name: "private-ca", mountPath: "/etc/ssl/private-ca", readOnly: true}]
			env: [{name: "SSL_CERT_DIR", value: "/etc/ssl/private-ca"}]
			resources: {
				requests: {cpu: "25m", memory: "128Mi"}
				limits: memory: "512Mi"
			}
		}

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
		// The UI's route is on the ingress Gateway's shared listener, which
		// admits the platform's namespaces alone (IngressGateway.routes).
		Namespace: (NS): metadata: labels: IngressGateway.routes & {"pod-security.kubernetes.io/enforce": "restricted"}

		// The web UI and its API on kargo.<ingressDomain>, every path.
		HTTPRoute: (K.api.service): {
			metadata: namespace: NS
			spec: {
				parentRefs: [IngressGateway.parentRef]
				hostnames: [K.api.host]
				rules: [{backendRefs: [{name: K.api.service, port: K.api.port}]}]
			}
		}

		// The API server's pod admits the ingress gateway alone, on its one
		// port, by mesh identity, which ztunnel checks. The kubelet's
		// probes do not pass through ztunnel.
		AuthorizationPolicy: (K.api.service): {
			metadata: namespace: NS
			spec: {
				selector: matchLabels: {
					"app.kubernetes.io/instance":  K.release
					"app.kubernetes.io/component": "api"
				}
				action: "ALLOW"
				rules: [{
					from: [{source: principals: [IngressGateway.principal]}]
					to: [{operation: ports: ["\(K.api.podPort)"]}]
				}]
			}
		}

		// The UI's client: public, so no secret, with the standard flow to
		// the UI's sign-in page alone. The browser makes the code exchange,
		// with PKCE, so its origin is allowed at the token endpoint. The
		// client gets the realm's default scopes, groups among them.
		Client: (K.api.clientId): {
			metadata: namespace: NS
			spec: {
				clientId:    K.api.clientId
				type:        "public"
				description: "Kargo"
				instanceRef: PlatformController.instance
				redirectUris: [K.api.callback]
				webOrigins: [K.api.url]
			}
		}

		// The Client names the Instance in keycloak, another namespace,
		// which the platform controller allows only with a ReferenceGrant
		// there, from Clients in this namespace to that one Instance.
		ReferenceGrant: "\(K.api.clientId)-clients": {
			apiVersion: "security.holos.run/v1alpha1"
			metadata: namespace: PlatformController.instance.namespace
			spec: {
				from: [{
					group:     "keycloak.holos.run"
					kind:      "Client"
					namespace: NS
				}]
				to: [{
					group: "keycloak.holos.run"
					kind:  "Instance"
					name:  PlatformController.instance.name
				}]
			}
		}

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
		// robot's Kargo credential into the namespace of the platform's own
		// Project, below, whose Warehouse reads it, and no other Project's
		// (Promotion, components/promotion.cue). Here and not in the quay
		// component, which syncs before this one makes the namespace, at
		// wave 1, so the grant is at that wave too, after the namespace.
		for O in Quay.organizations if O.rendered for R in O.robots for S in R.secrets
		if S.namespace == Promotion.kargo.project {
			ReferenceGrant: (S.name): (#RobotGrant & {secret: S, wave: 1}).grant
		}
		// The same into the chart's shared namespace, which every Project's
		// Warehouses read, on a cluster whose credential has not moved
		// (#Cluster.promotion.kargoCredential).
		for O in Quay.organizations if O.rendered for R in O.robots for S in R.secrets
		if S.namespace == K.sharedNamespace {
			ReferenceGrant: "\(S.name)-shared": (#RobotGrant & {secret: S}).grant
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
			let X = K.externalWebhooks

			// The external webhooks server's serving certificate, as the
			// webhook's above.
			Certificate: (X.certificate): {
				metadata: namespace: NS
				spec: {
					PrivateCA.requesters[NS][X.certificate]
					secretName: X.secret
					privateKey: {
						algorithm:      "ECDSA"
						size:           256
						rotationPolicy: "Always"
					}
					issuerRef: PrivateCA.issuerRef
				}
			}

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
				spec: {
					promotionPolicies: [{
						stageSelector: name: P.stage
						autoPromotionEnabled: Cluster.promotion.autoPromote
					}]
					// Quay's webhook (Promotion.kargo.receiver), which
					// refreshes the Warehouses here that subscribe to the
					// repository pushed.
					webhookReceivers: [{
						name: P.receiver.name
						quay: secretRef: name: P.receiver.secret.name
					}]
				}
			}
			// The receiver's secret, copied from Quay's namespace, where the
			// quay component generates it, through a store that may get it
			// alone. The label is the one Kargo gives a Secret of a Project's
			// that is no repository's credential.
			(#ScopedSecretStore & {
				name:      Quay.namespace
				namespace: P.project
				source:    Quay.namespace
				secrets: [P.receiver.secret.name]
			}).resources
			ServiceAccount: "\(P.project)-\(Quay.namespace)-reader": Wave & {#wave: 1}
			SecretStore: (Quay.namespace): Wave & {#wave: 1}
			ExternalSecret: (P.receiver.secret.name): Wave & {
				#wave: 1
				metadata: namespace: P.project
				spec: {
					refreshInterval: "1h"
					secretStoreRef: {kind: "SecretStore", name: Quay.namespace}
					target: {
						creationPolicy: "Owner"
						template: {
							engineVersion: "v2"
							mergePolicy:   "Merge"
							metadata: labels: "kargo.akuity.io/cred-type": "generic"
						}
					}
					dataFrom: [{extract: key: P.receiver.secret.name}]
				}
			}
			// A Warehouse makes Freight of the newest tag it finds. Tags sort
			// lexically, in commit order (cmd/render), and only cmd/render's
			// are considered (Promotion.kargo.tags), none below the cluster's
			// floor (Promotion.kargo.below). It looks when Quay's webhook
			// says there is a new tag, and polls every PollInterval besides.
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
