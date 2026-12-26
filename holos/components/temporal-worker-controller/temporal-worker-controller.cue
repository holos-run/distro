package holos

import "encoding/yaml"

// temporal-worker-controller is temporalio's worker controller
// (TemporalWorkerController, components/temporal-worker-controller.cue):
// its chart's controller, two replicas with leader election, its
// WorkerResourceTemplate webhook, which the chart always renders, and its
// roles, with beside them the namespace and the webhook's serving
// certificate from the private CA.
//
// The controller watches every namespace. It reads each WorkerDeployment's
// Connection, and the Secrets that Connection names, in the
// WorkerDeployment's namespace, and dials the Connection's hostPort with
// TLS and the token as an API key (internal/controller/clientpool at
// v1.15.0). Its ClusterRole, the chart's, gets, lists and watches every
// Secret and ConfigMap in the cluster and writes Deployments in every
// namespace, as the chart renders it without rbac.restrictWatchNamespaces.
// With the system instance (Temporal.system) it is a Role in each namespace of
// K.watched instead, and the component renders those namespaces, each with its
// worker's Temporal identity, token and Connection. The WorkerDeployment is the
// component's whose image it runs (Capabilities.worker).
//
// Outside the mesh, as the other webhooks are, and restricted: the image is
// distroless, runs as 65532 and needs no capability. It reaches the API
// server, and the frontend through the ingress gateway's public address,
// temporal-grpc.<ingressDomain>:443, where the frontend admits any source
// and checks the token itself; the API server reaches the webhook on its
// pod's 9443, as it reaches external-secrets' and CloudNativePG's.
let K = TemporalWorkerController
let NS = K.namespace

// EndUserRole is the name the chart gives each of its optional end-user
// ClusterRoles (rbac.createEndUserRoles), by kind and access, editor or
// viewer, which bind no one by themselves.
let EndUserRole = "\(K.release)-\(NS)-"

// Aggregated are the labels each end-user role gets: the tenant kinds'
// editor roles aggregate into admin and edit, so a claim's owners and
// editors write WorkerDeployments and WorkerResourceTemplates in its
// namespace, and their viewer roles, and the Connection's, into view, which
// edit and admin aggregate in turn, so every member of a claim can read
// them, and its Connection, there. No role that writes a platform kind,
// Connection, ClusterConnection or the deprecated TemporalConnection, gets
// a label (TemporalWorkerController.platformKinds), so no claim's people can
// change where a worker dials or with which token.
//
// The system instance has none of them. A project there may write a
// WorkerDeployment with the capability temporal, by a role of its own
// (projects.cue).
let Aggregated = {if !Temporal.system {
	for KIND in ["workerdeployment", "workerresourcetemplate"] {
		"\(EndUserRole)\(KIND)-editor-role": {
			"rbac.authorization.k8s.io/aggregate-to-admin": "true"
			"rbac.authorization.k8s.io/aggregate-to-edit":  "true"
		}
	}
	for KIND in ["workerdeployment", "workerresourcetemplate", "connection"] {
		"\(EndUserRole)\(KIND)-viewer-role": {
			"rbac.authorization.k8s.io/aggregate-to-view": "true"
		}
	}
}}

// Workers are the platform's workers of the system instance, each a
// Temporal.#Claim with what its workers are.
let Workers = [if Temporal.system {
	claim:       Temporal.previews
	description: "The platform's Temporal workers that make the previews of pull requests"
}]

// A cluster that names the component sets its pin (clusters.cue); the
// component renders only where it is set, so cue vet, which evaluates it for
// estuary, passes on a cluster that does not take it.
holos: spec: tasks: {if Cluster.pins.temporalWorkerController != _|_ {(#HelmTasks & {
	namespace: NS
	chart:     K.charts.controller
	values: {
		image: K.image

		// The restricted Pod Security standard, which the namespace
		// enforces: the image's nonroot user, the runtime's seccomp profile,
		// no privilege escalation, no capability and a read-only root.
		podSecurityContext: {
			runAsNonRoot: true
			runAsUser:    65532
			runAsGroup:   65532
			seccompProfile: type: "RuntimeDefault"
		}
		containerSecurityContext: {
			allowPrivilegeEscalation: false
			readOnlyRootFilesystem:   true
			capabilities: drop: ["ALL"]
		}

		// No metrics: nothing scrapes them, and the chart's kube-rbac-proxy
		// sidecar, which serves them, is an image of its own.
		metrics: enabled: false

		// The chart's ClusterRole and its binding, cluster-wide (the
		// chart's defaults, stated), and its end-user roles, some of which
		// the patches below aggregate.
		rbac: {
			create:                  true
			restrictWatchNamespaces: K.watched
			createEndUserRoles:      !Temporal.system
		}

		// The optional WorkerDeployment webhook stays off (the chart's
		// default, stated): the CRD's own validation holds a
		// WorkerDeployment. The WorkerResourceTemplate webhook is always on,
		// and allows a template of a HorizontalPodAutoscaler alone (the
		// chart's default).
		webhook: enabled: false

		// Not the chart's self-signed Issuer and Certificate:
		// approver-policy approves no request from a namespace without a
		// policy, and a self-signed root would be one more the API server
		// trusts for this webhook alone. The component's own Certificate,
		// below, is the private CA's, and the patch below gives the
		// configurations the inject-ca-from annotation the chart drops with
		// it, so cert-manager's cainjector writes the root into their
		// caBundle and nothing else does.
		certmanager: {
			enabled:  false
			caBundle: ""
			caInjectorJob: enabled: false
		}
	}

	resources: {
		// What a project may write in a WorkerDeployment, where it has the
		// capability temporal (projects.cue).
		if Capabilities.temporal.enabled {WorkerRules.objects}

		Namespace: (NS): metadata: labels: "pod-security.kubernetes.io/enforce": "restricted"

		// The webhook's serving certificate, from the private CA, for the
		// Service's cluster name, from its entry in PrivateCA.requesters
		// (components/private-ca.cue), in the Secret the chart's Deployment
		// mounts. controller-runtime's webhook server reloads it when the
		// kubelet updates the files. The CA's root, which cainjector writes
		// into the caBundle, does not change when it is renewed.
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

		// The namespace of each of the platform's workers (Workers),
		// restricted, with its Temporal identity and token
		// (#WorkerIdentity) and the grant in keycloak that lets them name
		// the Instance, as the render worker's, and the Connection its
		// WorkerDeployment names, as a claim's (components/project).
		for W in Workers {
			let C = W.claim
			let WNS = C.name
			let Labels = {"app.kubernetes.io/part-of": WNS}
			Namespace: (WNS): metadata: {
				labels: Labels & {"pod-security.kubernetes.io/enforce": "restricted"}
				annotations: "argocd.argoproj.io/sync-wave": "-2"
			}
			(#WorkerIdentity & {
				claim:       C
				namespace:   WNS
				labels:      Labels
				description: W.description
			}).resources
			ReferenceGrant: (WNS): {
				apiVersion: "security.holos.run/v1alpha1"
				metadata: {
					namespace: PlatformController.instance.namespace
					labels:    Labels
					annotations: "argocd.argoproj.io/sync-wave": "-1"
				}
				spec: {
					from: [for KIND in ["Client", "Group", "GroupMembership", "GroupAttribute"] {
						group:     "keycloak.holos.run"
						kind:      KIND
						namespace: WNS
					}]
					to: [{
						group: "keycloak.holos.run"
						kind:  "Instance"
						name:  PlatformController.instance.name
					}]
				}
			}
			Connection: (C.connection): {
				metadata: {
					namespace: WNS
					labels:    Labels
				}
				spec: {
					hostPort: C.address
					apiKeySecretRef: {
						name: C.token.secret
						key:  C.token.key
					}
					tls: caCertSecretRef: name: C.token.secret
				}
			}
		}

		// The pull robot's Secret, which quay's Organization of the
		// capabilities' images writes into the worker's namespace
		// (Capabilities.registry).
		if Capabilities.registry.pulls.worker != _|_ {
			let R = Capabilities.registry
			ReferenceGrant: (R.pullSecret): (#RobotGrant & {secret: {namespace: R.pulls.worker, name: R.pullSecret}}).grant
		}
	}

	patches: [
		{
			target: {
				group: "admissionregistration.k8s.io"
				kind:  "ValidatingWebhookConfiguration"
			}
			patch: yaml.Marshal({
				apiVersion: "admissionregistration.k8s.io/v1"
				kind:       "ValidatingWebhookConfiguration"
				metadata: {
					name: "any"
					annotations: "cert-manager.io/inject-ca-from": "\(NS)/\(K.webhook.certificate)"
				}
			})
		},
		for NAME, LABELS in Aggregated {
			target: {
				group: "rbac.authorization.k8s.io"
				kind:  "ClusterRole"
				name:  NAME
			}
			patch: yaml.Marshal({
				apiVersion: "rbac.authorization.k8s.io/v1"
				kind:       "ClusterRole"
				metadata: {
					name:   NAME
					labels: LABELS
				}
			})
		},
	]
}).tasks
}}
