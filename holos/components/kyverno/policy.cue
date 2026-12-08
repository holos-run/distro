package holos

import (
	"encoding/json"
	"strings"
)

// PromotionPolicy is the check before the sync on a cluster that promotes
// (Promotion.policy, components/promotion.cue), as the kyverno component's
// resources: a ValidatingAdmissionPolicy on the shape of every Application's
// source, in the API server, and an ImageValidatingPolicy on its digest, in
// Kyverno's webhook. docs/promotion-registry.md, Who can push to trusted,
// says what the two close and what they do not; docs/bootstrap-and-break-
// glass.md says how a platform owner lifts the webhook.
let P = Promotion.policy
let Host = Quay.host
let Trusted = Promotion.trusted
let A = Promotion.artifacts

// The repoURL of every source: one of the two trusted repositories,
// exactly, as the IVPol's glob below cannot tell another host string, case,
// port or organization from it.
let RepoRE = "^oci://\(strings.Replace(Host, ".", "\\.", -1))/\(Trusted)/(\(A.apps)|\(A.components))$"
let DigestRE = "^sha256:[0-9a-f]{64}$"

// The Applications both policies match: Argo CD's, in its own namespace, the
// one it reads (argocd-cmd-params-cm sets no application.namespaces).
let Match = {
	resourceRules: [{
		apiGroups: ["argoproj.io"]
		apiVersions: ["v1alpha1"]
		operations: ["CREATE", "UPDATE"]
		resources: ["applications"]
	}]
	namespaceSelector: matchLabels: "kubernetes.io/metadata.name": ArgoCD.namespace
}

let Wave = {
	#wave: int
	metadata: annotations: "argocd.argoproj.io/sync-wave": "\(#wave)"
}

let Name = "'Application ' + object.metadata.name"
let Sync = "object.operation.sync"

PromotionPolicy: {
	// The shape rules, at a wave before the chart, so they hold before the
	// webhook exists. They need no network: they hold when Kyverno and Quay
	// are down. Every write of an Application is checked, status writes
	// included, since the Application CRD has no status subresource; each
	// rule holds for every Application the render makes.
	ValidatingAdmissionPolicy: (P.sources): Wave & {
		#wave: -1
		spec: {
			failurePolicy:    "Fail"
			matchConstraints: Match
			variables: [
				// sources are the Application's sources, single and multiple.
				{
					name:       "sources"
					expression: "(has(object.spec.source) ? [object.spec.source] : []) + (has(object.spec.sources) ? object.spec.sources : [])"
				},
				// opChanged is whether this write sets the sync operation or
				// changes it. One that was admitted equal to the spec of its
				// time, which the IVPol checked, may stay while the spec
				// changes, as when the root's sync updates a child that is
				// syncing: Argo CD runs it, then clears it.
				{
					name:       "opChanged"
					expression: "has(object.operation) && has(object.operation.sync) && !(request.operation == 'UPDATE' && has(oldObject.operation) && object.operation == oldObject.operation)"
				},
			]
			validations: [
				{
					expression:        "size(variables.sources) > 0 && variables.sources.all(s, s.repoURL.matches(r'\(RepoRE)') && !has(s.chart) && has(s.targetRevision) && s.targetRevision.matches(r'\(DigestRE)'))"
					messageExpression: "\(Name) + ': every source must be oci://\(Host)/\(Trusted)/\(A.apps) or oci://\(Host)/\(Trusted)/\(A.components), exactly, at a digest sha256:<64 hex>, which the check before the sync verifies (docs/promotion-registry.md)'"
					reason:            "Forbidden"
				},
				{
					expression:        "!has(object.spec.sourceHydrator)"
					messageExpression: "\(Name) + ': no source hydrator: an Application on this cluster syncs a trusted artifact at a digest'"
					reason:            "Forbidden"
				},
				{
					expression:        "has(object.spec.destination.server) && object.spec.destination.server == 'https://kubernetes.default.svc' && !has(object.spec.destination.name)"
					messageExpression: "\(Name) + ': its destination must be this cluster, server https://kubernetes.default.svc'"
					reason:            "Forbidden"
				},
				// A platform Application renders the artifact's directory as
				// it is: no Helm, Kustomize, plugin or Jsonnet, which could
				// change what syncs without changing the digest. A claim's
				// owner keeps the Helm parameters and Kustomize patches the
				// owner role allows (components/project/claim.cue).
				{
					expression:        "object.spec.project != '\(ArgoCD.project)' || variables.sources.all(s, !has(s.helm) && !has(s.kustomize) && !has(s.plugin) && !(has(s.directory) && has(s.directory.jsonnet)))"
					messageExpression: "\(Name) + ': a platform Application syncs its directory as it is, with no helm, kustomize, plugin or directory.jsonnet'"
					reason:            "Forbidden"
				},
				// A sync operation syncs the spec and nothing else: no local
				// manifests, and a source, sources and revisions equal to the
				// spec's, which auto-sync, a sync from the UI and Kargo's
				// argocd-update all write; a rollback's source from the
				// history, or a sync to another revision, differs.
				{
					expression:        "!variables.opChanged || !has(\(Sync).manifests) || size(\(Sync).manifests) == 0"
					messageExpression: "\(Name) + ': a sync operation may not carry manifests'"
					reason:            "Forbidden"
				},
				{
					expression:        "!variables.opChanged || !has(\(Sync).source) || (has(object.spec.source) && dyn(\(Sync).source) == dyn(object.spec.source))"
					messageExpression: "\(Name) + ': a sync operation\\'s source must be the Application\\'s spec.source'"
					reason:            "Forbidden"
				},
				{
					expression:        "!variables.opChanged || !has(\(Sync).sources) || size(\(Sync).sources) == 0 || (has(object.spec.sources) && dyn(\(Sync).sources) == dyn(object.spec.sources))"
					messageExpression: "\(Name) + ': a sync operation\\'s sources must be the Application\\'s spec.sources'"
					reason:            "Forbidden"
				},
				{
					expression:        "!variables.opChanged || !has(\(Sync).revision) || \(Sync).revision == '' || (has(object.spec.source) && \(Sync).revision == object.spec.source.targetRevision)"
					messageExpression: "\(Name) + ': a sync operation\\'s revision ' + \(Sync).revision + ' must be the Application\\'s targetRevision'"
					reason:            "Forbidden"
				},
				{
					expression:        "!variables.opChanged || !has(\(Sync).revisions) || size(\(Sync).revisions) == 0 || (has(object.spec.sources) && \(Sync).revisions == object.spec.sources.map(s, s.targetRevision))"
					messageExpression: "\(Name) + ': a sync operation\\'s revisions must be the targetRevisions of the Application\\'s spec.sources'"
					reason:            "Forbidden"
				},
				// The root: only Kargo's controller moves it, Argo CD's
				// application controller writes its operation and status, and
				// system:masters is break-glass (docs/bootstrap-and-break-
				// glass.md, Direct pin). Argo CD's server writes as its own
				// ServiceAccount for every user, so the UI and the argocd CLI
				// may sync the root, but not change its spec.
				{
					expression:        "object.metadata.name != '\(Promotion.root)' || (request.operation == 'UPDATE' && object.spec == oldObject.spec) || request.userInfo.username in \(json.Marshal(P.rootWriters)) || (has(request.userInfo.groups) && 'system:masters' in request.userInfo.groups)"
					messageExpression: "'Only Kargo\\'s Stage, or a cluster admin for break-glass, may change the spec of the root Application \(Promotion.root), and ' + request.userInfo.username + ' is neither (docs/bootstrap-and-break-glass.md, Direct pin)'"
					reason:            "Forbidden"
				},
			]
		}
	}
	ValidatingAdmissionPolicyBinding: (P.sources): Wave & {
		#wave: -1
		spec: {
			policyName: P.sources
			if P.enforce {validationActions: ["Deny"]}
			if !P.enforce {validationActions: ["Warn", "Audit"]}
		}
	}

	// The attestation check, after the chart, whose CRDs and webhook it
	// needs. The API server calls it only when an Application is created or
	// its spec changes: auto-sync, self-heal and status writes change no
	// spec, so they go on when Kyverno or Quay is down. Kyverno copies the
	// matchCondition into its webhook configuration, where the API server
	// evaluates it.
	ImageValidatingPolicy: (P.attested): Wave & {
		#wave: 1
		spec: {
			if P.enforce {
				validationActions: ["Deny"]
				failurePolicy: "Fail"
			}
			if !P.enforce {
				validationActions: ["Audit", "Warn"]
				failurePolicy: "Ignore"
			}
			webhookConfiguration: timeoutSeconds: 15
			evaluation: background: enabled: false
			matchConstraints: Match
			matchConditions: [{
				name:       "spec-changed"
				expression: "request.operation == 'CREATE' || object.spec != oldObject.spec"
			}]
			// Each OCI source as an image reference, <host>/<org>/<repo>@<digest>.
			// The shape rules above make every source one of these.
			images: [{
				name:       "sources"
				expression: "((has(object.spec.source) ? [object.spec.source] : []) + (has(object.spec.sources) ? object.spec.sources : [])).filter(s, s.repoURL.startsWith('oci://')).map(s, s.repoURL.substring(6) + '@' + s.targetRevision)"
			}]
			matchImageReferences: [{glob: "\(Host)/\(Trusted)/*"}]
			validationConfigurations: mutateDigest: false
			credentials: secrets: ["\(Trusted)-sync"]
			attestors: [for N, K in AttestationKeys {
				name: N
				cosign: {
					key: data: K
					// No attestation is in a transparency log, by design: it
					// would publish every digest.
					ctlog: {
						insecureIgnoreTlog: true
						insecureIgnoreSCT:  true
					}
				}
			}]
			attestations: [{
				name: "slsa"
				intoto: type: "https://slsa.dev/provenance/v1"
			}]
			validations: [
				// One key per call: Kyverno caches a verification only when
				// every attestor in the call verified.
				{
					expression: "images.sources.all(i, " + strings.Join([for N, _ in AttestationKeys {"verifyAttestationSignatures(i, attestations.slsa, [attestors.\(N)]) > 0"}], " || ") + ")"
					message:    "an OCI source in \(Trusted) has no SLSA v1 provenance attestation from a key in holos/attestation-keys"
				},
				{
					expression: "images.sources.all(i, extractPayload(i, attestations.slsa).predicate.buildDefinition.externalParameters.cluster == '\(Cluster.name)' && i.split('@')[0].endsWith('/' + extractPayload(i, attestations.slsa).predicate.buildDefinition.externalParameters.artifact))"
					message:    "the attestation names another cluster or another artifact"
				},
			]
		}
	}
}
