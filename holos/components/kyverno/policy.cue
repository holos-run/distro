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

// The Applications both policies match: every one, in any namespace. Argo
// CD reads only its own (argocd-cmd-params-cm sets no
// application.namespaces), but if it is ever set to read others, the
// policies already hold there.
let Match = {
	resourceRules: [{
		apiGroups: ["argoproj.io"]
		apiVersions: ["v1alpha1"]
		operations: ["CREATE", "UPDATE"]
		resources: ["applications"]
	}]
}

// Masters is whether the request is break-glass's, a cluster admin's
// certificate in system:masters.
let Masters = "(has(request.userInfo.groups) && 'system:masters' in request.userInfo.groups)"
let Platform = "'\(ArgoCD.project)'"

let Wave = {
	#wave: int
	metadata: annotations: "argocd.argoproj.io/sync-wave": "\(#wave)"
}

// FromGit is CEL true of an Application a project's owners write in
// the project's own namespace, in the project's own AppProject, on a cluster
// that names project repositories (ProjectRoot.git): it syncs a git
// repository of theirs, which nobody attests. What it may hold is
// project-root-applications' to say, and what it may write the AppProject's
// and kro-argocd-namespace-guard's: the kinds marked for git, which
// the owners write with kubectl too. Every other Application, and every one
// in Argo CD's own namespace, is held to the trusted repositories.
let FromGit = [
	if ProjectRoot.git.enabled {"(request.namespace != '\(ArgoCD.namespace)' && namespaceObject.metadata.?labels[?'\(ProjectRoot.projectLabel)'].orValue('') == request.namespace && object.spec.project == '\(strings.Replace(ProjectRoot.names.appProject, "%s", "' + request.namespace", 1)))"},
	"false",
][0]

// Or lets an Application of FromGit past a rule about the trusted artifacts.
// Its revision is a branch, which Argo CD resolves to a commit in the sync
// operation it writes, so the two never agree.
let Or = [if ProjectRoot.git.enabled {"variables.fromGit || "}, ""][0]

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
				if ProjectRoot.git.enabled {name: "fromGit", expression: FromGit},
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
					expression:        "\(Or)size(variables.sources) > 0 && variables.sources.all(s, s.repoURL.matches(r'\(RepoRE)') && !has(s.chart) && has(s.targetRevision) && s.targetRevision.matches(r'\(DigestRE)'))"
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
				// Every Application renders the artifact's directory as it
				// is: no Helm, Kustomize, plugin or Jsonnet, which could
				// change what syncs without changing the digest. A claim's
				// too: no Application on the cluster uses them, and an owner
				// changes what their claim runs through its artifact. This is
				// a choice that can be undone by putting back the platform
				// project's condition here (components/project/claim.cue).
				{
					expression:        "variables.sources.all(s, !has(s.helm) && !has(s.kustomize) && !has(s.plugin) && !(has(s.directory) && has(s.directory.jsonnet)))"
					messageExpression: "\(Name) + ': an Application syncs its directory as it is, with no helm, kustomize, plugin or directory.jsonnet'"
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
					expression:        "\(Or)!variables.opChanged || !has(\(Sync).revision) || \(Sync).revision == '' || (has(object.spec.source) && \(Sync).revision == object.spec.source.targetRevision)"
					messageExpression: "\(Name) + ': a sync operation\\'s revision ' + \(Sync).revision + ' must be the Application\\'s targetRevision'"
					reason:            "Forbidden"
				},
				{
					expression:        "\(Or)!variables.opChanged || !has(\(Sync).revisions) || size(\(Sync).revisions) == 0 || (has(object.spec.sources) && \(Sync).revisions == object.spec.sources.map(s, s.targetRevision))"
					messageExpression: "\(Name) + ': a sync operation\\'s revisions must be the targetRevisions of the Application\\'s spec.sources'"
					reason:            "Forbidden"
				},
				// Who may change a platform Application's spec, or make one,
				// or move one out of the platform project: Kargo's controller
				// the root's, which nothing else manages; Argo CD's
				// application controller every other one's, which it syncs
				// from the root's attested artifact; and system:masters,
				// which is break-glass (docs/bootstrap-and-break-glass.md,
				// Direct pin). Argo CD's server writes as its own
				// ServiceAccount for every user, so the UI and the argocd
				// CLI may sync a platform Application, but not change it,
				// which would point it at an older attested digest, such as
				// one whose policies only warn. A claim's Application, in
				// the claim's own project, stays its owners'.
				{
					expression:        "!(object.spec.project == \(Platform) || (request.operation == 'UPDATE' && oldObject.spec.project == \(Platform))) || (request.operation == 'UPDATE' && object.spec == oldObject.spec) || \(Masters) || request.userInfo.username in (object.metadata.name == '\(Promotion.root)' ? \(json.Marshal(P.rootWriters)) : \(json.Marshal(P.platformWriters)))"
					messageExpression: "'Only ' + (object.metadata.name == '\(Promotion.root)' ? 'Kargo\\'s Stage' : 'Argo CD\\'s sync of the root') + ', or a cluster admin for break-glass, may change the spec of the platform Application ' + object.metadata.name + ', and ' + request.userInfo.username + ' is neither (docs/bootstrap-and-break-glass.md, Direct pin)'"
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

	// The guard of the check itself, at the shape rules' wave. A
	// ValidatingAdmissionPolicy cannot match the admission objects, so
	// RBAC alone keeps this policy, the shape policy and their bindings,
	// and Kyverno's webhook configuration (the argocd component's
	// argocd-server rules, holos/README.md, Kyverno). It matches by name,
	// and never a status subresource:
	//
	//   - Kyverno's admission controller, and its scale: a Deployment that
	//     asks for no replicas is how Kyverno once removed its own webhook
	//     on the way down (its ClusterRole no longer lets it), and the
	//     webhook fails closed with no pod to answer. Replicas stay at one
	//     or more for everyone but system:masters.
	//   - Kyverno's ConfigMap, whose webhooks namespaceSelector Kyverno
	//     merges into every policy's webhook, and the Secrets of trusted+sync
	//     and of the production projects' images, which the holos-controller
	//     writes.
	//   - Every policies.kyverno.io object, the CRDs of the
	//     ImageValidatingPolicy and the Application, the kyverno and argocd
	//     namespaces, and the Applications argocd-apps and kyverno, whose
	//     deletion would take the rest with them.
	//
	// Argo CD's application controller syncs them from the root's attested
	// artifact; system:masters is break-glass (docs/bootstrap-and-break-
	// glass.md, Lifting the webhook).
	let KNS = Kyverno.namespace
	let SyncLogin = "request.name == '\(Trusted)-sync'"
	let Logins = [if Capabilities.signer.enabled {"(\(SyncLogin) || request.name.startsWith('\(Capabilities.signer.reader.prefix)'))"}, SyncLogin][0]
	let Guarded = strings.Join([
		"(request.resource.group == 'apps' && request.resource.resource == 'deployments' && request.namespace == '\(KNS)' && request.name == '\(Kyverno.admission)')",
		"(request.resource.group == '' && request.resource.resource == 'configmaps' && request.namespace == '\(KNS)' && request.name == '\(Kyverno.release)')",
		"(request.resource.group == '' && request.resource.resource == 'secrets' && request.namespace == '\(KNS)' && \(Logins))",
		"(request.resource.group == '' && request.resource.resource == 'namespaces' && request.name in ['\(KNS)', '\(ArgoCD.namespace)'])",
		"request.resource.group == 'policies.kyverno.io'",
		"(request.resource.group == 'apiextensions.k8s.io' && request.name in ['imagevalidatingpolicies.policies.kyverno.io', 'applications.argoproj.io'])",
		"(request.resource.group == 'argoproj.io' && request.resource.resource == 'applications' && request.namespace == '\(ArgoCD.namespace)' && request.name in ['\(Promotion.root)', 'kyverno'])",
	], " || ")
	ValidatingAdmissionPolicy: (P.guard): Wave & {
		#wave: -1
		spec: {
			failurePolicy: "Fail"
			matchConstraints: resourceRules: [
				{apiGroups: ["apps"], apiVersions: ["v1"], operations: ["UPDATE", "DELETE"], resources: ["deployments", "deployments/scale"]},
				{apiGroups: [""], apiVersions: ["v1"], operations: ["UPDATE", "DELETE"], resources: ["configmaps", "secrets"]},
				{apiGroups: [""], apiVersions: ["v1"], operations: ["DELETE"], resources: ["namespaces"]},
				{apiGroups: ["policies.kyverno.io"], apiVersions: ["*"], operations: ["CREATE", "UPDATE", "DELETE"], resources: ["*"]},
				{apiGroups: ["apiextensions.k8s.io"], apiVersions: ["v1"], operations: ["UPDATE", "DELETE"], resources: ["customresourcedefinitions"]},
				{apiGroups: ["argoproj.io"], apiVersions: ["v1alpha1"], operations: ["DELETE"], resources: ["applications"]},
			]
			matchConditions: [
				{name: "guarded", expression: Guarded},
				{name: "not-break-glass", expression: "!\(Masters)"},
			]
			validations: [
				{
					expression:        "request.userInfo.username in (request.resource.resource == 'secrets' ? \(json.Marshal([P.robotWriter])) : \(json.Marshal(P.guardWriters)))"
					messageExpression: "request.resource.resource + ' ' + request.name + ' keeps the check before the sync: only Argo CD\\'s sync of the root, or a cluster admin for break-glass, may change it, and ' + request.userInfo.username + ' is neither (docs/bootstrap-and-break-glass.md, Lifting the webhook)'"
					reason:            "Forbidden"
				},
				{
					// dyn: the rule is type-checked against every kind the
					// policy matches, and only a Deployment and its Scale have
					// spec.replicas.
					expression: "request.resource.resource != 'deployments' || request.operation == 'DELETE' || (has(dyn(object).spec.replicas) && dyn(object).spec.replicas >= 1)"
					message:    "Kyverno's admission controller keeps at least one replica, except by a cluster admin for break-glass (docs/bootstrap-and-break-glass.md, Lifting the webhook)"
					reason:     "Forbidden"
				},
			]
		}
	}
	ValidatingAdmissionPolicyBinding: (P.guard): Wave & {
		#wave: -1
		spec: {
			policyName: P.guard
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
			// A dry run persists nothing, so it is not checked: Argo CD's
			// server-side diff dry-runs every changed child on each refresh
			// of the root while it syncs, which made most of Kyverno's calls
			// (docs/bootstrap-and-break-glass.md, Break-glass, step 5). The
			// write that follows is checked.
			matchConditions: [{
				name:       "spec-changed"
				expression: "request.operation == 'CREATE' || object.spec != oldObject.spec"
			}, {
				name:       "not-dry-run"
				expression: "!(has(request.dryRun) && request.dryRun)"
			},
				// One with no OCI source has no image to check, and the shape
				// rules refuse it unless it is a project's own (FromGit).
				if ProjectRoot.git.enabled {
					name:       "has-an-oci-source"
					expression: "((has(object.spec.source) ? [object.spec.source] : []) + (has(object.spec.sources) ? object.spec.sources : [])).exists(s, s.repoURL.startsWith('oci://'))"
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
					message: "an OCI source in \(Trusted) has no SLSA v1 provenance attestation from a key in holos/attestation-keys"
				},
				{
					expression: "images.sources.all(i, extractPayload(i, attestations.slsa).predicate.buildDefinition.externalParameters.cluster == '\(Cluster.name)' && i.split('@')[0].endsWith('/' + extractPayload(i, attestations.slsa).predicate.buildDefinition.externalParameters.artifact))"
					message:    "the attestation names another cluster or another artifact"
				},
			]
		}
	}
}
