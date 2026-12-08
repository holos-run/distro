package holos

import "encoding/yaml"

// kyverno is Kyverno (Kyverno, components/kyverno.cue): its chart's CRDs and
// admission controller, three replicas with a PodDisruptionBudget, and beside
// them the namespace and, on a cluster that promotes, the check before the
// sync (policy.cue). Only the admission controller: the background, cleanup
// and reports controllers are off, since no policy here generates, cleans up
// or scans in the background, and so are the reports the admission
// controller would write for the reports controller to collect.
//
// Outside the mesh, as the other webhooks are, and restricted: the images run
// as 65534 and need no capability. The API server reaches the webhook on its
// pod's 9443 through the chart's Service, in the service: form of ADR 0003,
// which Kyverno writes into its webhook configurations itself at runtime: the
// chart renders none. Their caBundle is from the CA Kyverno makes and renews
// itself in its namespace's Secrets (the chart's default), which the API
// server trusts for Kyverno's webhooks alone. Not the private CA's: Kyverno
// reads the CA it writes into caBundle from a Secret, and the private root is
// in the cluster only as trust-manager's ConfigMap.
//
// The admission controller reaches the cluster's Quay through the ingress
// gateway's public address, over TLS from the private CA, which it trusts
// through the private-ca ConfigMap trust-manager keeps in its namespace, as
// Kargo's controller does.
let K = Kyverno
let NS = K.namespace

// A cluster that names the component sets its pin (clusters.cue); the
// component renders only where it is set, so cue vet, which evaluates it for
// marina, passes on a cluster that does not take it.
holos: spec: artifacts: [if Cluster.pins.kyverno != _|_ {(#HelmArtifact & {
	namespace: NS
	chart:     K.chart
	values: {
		admissionController: {
			replicas: 3
			podDisruptionBudget: {
				enabled:      true
				minAvailable: 1
			}
			container: {
				image: {
					registry:   K.registry
					repository: K.image.repository
					tag:        K.image.tag
				}
				// Go reads SSL_CERT_DIR beside the image's SSL_CERT_FILE,
				// once, at start. The mount is optional, as Kargo's is,
				// since trust-manager writes the ConfigMap into a new
				// namespace after the namespace exists: on a new cluster,
				// restart the Deployment once it is there.
				extraEnvVars: [{name: "SSL_CERT_DIR", value: "/etc/ssl/private-ca"}]
			}
			initContainer: image: {
				registry:   K.registry
				repository: K.preImage.repository
				tag:        K.preImage.tag
			}
			extraVolumes: [{name: "private-ca", configMap: {name: PrivateCA.bundle, optional: true}}]
			extraVolumeMounts: [{name: "private-ca", mountPath: "/etc/ssl/private-ca", readOnly: true}]
		}

		backgroundController: enabled: false
		cleanupController: enabled:    false
		reportsController: enabled:    false

		features: {
			// The reports need the reports controller, which is off:
			// without it, the admission reports would pile up.
			admissionReports: enabled:                 false
			aggregateReports: enabled:                 false
			policyReports: enabled:                    false
			validatingAdmissionPolicyReports: enabled: false
			// Kyverno writes no ValidatingAdmissionPolicy of its own: the
			// platform's are rendered.
			generateValidatingAdmissionPolicy: enabled: false
			// No PolicyException, of either kind, may lift a policy: one flag
			// governs both, and the policy checks every change to an
			// Application's source.
			policyExceptions: enabled: false
			// With no generating policy, the webhook that protects the
			// labels of generated objects would match nothing, on every
			// kind, failing closed: it is not registered.
			protectGenerationLabels: enabled: false
			// V(4) logs each attestation verification and each cache hit,
			// for the run that proved the check on marina
			// (docs/bootstrap-and-break-glass.md, The check before the sync).
			// Put back to the chart's 2 once that run is recorded.
			logging: verbosity: 4
		}
	}

	resources: {
		Namespace: (NS): metadata: labels: "pod-security.kubernetes.io/enforce": "restricted"

		// The grant that lets Quay's trusted Organization write trusted+sync's
		// credential into this namespace, where the policy reads it
		// (Promotion.organizations, components/promotion.cue). Here and not in
		// the quay component, which syncs before this namespace exists.
		for O in Quay.organizations if O.rendered for R in O.robots for S in R.secrets
		if S.namespace == NS {
			ReferenceGrant: (S.name): (#RobotGrant & {secret: S}).grant
		}

		if Promotion.enabled {
			PromotionPolicy
		}
	}

	// Argo CD neither prunes nor deletes a CRD. Deleting one deletes every
	// object of its kind, so removing or renaming this component would
	// otherwise delete the policies.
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
}).artifact
}]
