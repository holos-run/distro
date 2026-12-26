package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// _SignedImageRules let a production project run only the images that the platform
// checked and signed for it (Capabilities.signer, components/image-signer.cue;
// docs/production-images.md).
//
//   - shape is a ValidatingAdmissionPolicy, in the API server: each image is one of the
//     project's own in the cluster's Quay, by its digest. It asks no network, and it
//     closes a production project that has no registry.
//   - signed is an ImageValidatingPolicy of Kyverno's for each project: the image has the
//     platform's attestation, by a key in ImageSigningKeys, for this project and this
//     cluster. Quay's login is for one organization, and Kyverno takes the first login
//     that it has for a host, so each project needs a policy of its own.
//
// Both look at the same writes, by the same match conditions, which the API server
// evaluates:
//
//   - Each kind that is marked for Git and names an image (GitKinds,
//     Capabilities.signer.fields), so that a refusal says at the Deployment what is
//     wrong and Argo CD shows it. A kind that is marked later is here with no change.
//   - Each pod, and a container that somebody adds to one that runs, which holds what no
//     kind above names. The platform team is held too, also with kubectl.
//   - A write is let through when two things hold: a controller of the platform or of
//     Kubernetes makes it, and each image is one that the platform runs in projects
//     (Own). So a database starts again while Kyverno is down. A project can give itself
//     neither: what Argo CD writes for a project's own Application is the project's, and
//     a Deployment of the project with an image of Own is refused before it makes a pod.
//
// While Kyverno is down, a change that names an image is refused in the production
// projects, and in no other namespace. A write that changes no spec asks for no check.
//
// enforce is the cluster's (#Cluster.imageCheck). Without it both only warn and record,
// and a failure of Kyverno's stops nothing.
_SignedImageRules: {
	let P = Production
	let S = Capabilities.signer
	let W = _ProjectWriters
	let SHAPE = "project-production-images"
	let ARGO = KRO.admission.users.argoCD
	let Enforce = [if S.enabled {Cluster.imageCheck.enforce}, false][0]

	// Own are the repositories of what the platform runs in a project's namespace for the
	// project. It names no version, so that an update of the platform is not refused. The
	// controllers choose what they run, and a project chooses none of these.
	let Repository = {in: string, out: strings.Split(strings.Split(in, "@")[0], ":")[0]}
	let Own = list.SortStrings([for R, _ in {
		// CloudNativePG's servers, with the operator's own image in an init container
		// and the backup's beside it.
		"ghcr.io/cloudnative-pg/cloudnative-pg":              true
		"ghcr.io/cloudnative-pg/postgresql":                  true
		"ghcr.io/cloudnative-pg/plugin-barman-cloud-sidecar": true
		// The server of a Cache.
		"docker.io/valkey/valkey": true
		// The project's waypoint.
		((Repository & {in: Istio.images.proxyv2}).out): true
		// The workers of its agents, on both kinds of sandbox.
		for N in ["ateworker-gvisor", "ateworker-microvm"] {((Repository & {in: Substrate.images[N]}).out): true}
		// The proxy in front of a tool server.
		"ghcr.io/stacklok/toolhive/proxyrunner": true
		// The sign-in in front of a claim's route.
		(OAuth2Proxy.repository): true
		// What answers the challenge for a certificate.
		"quay.io/jetstack/cert-manager-acmesolver": true
		// The agent of a HolosAgent.
		"ghcr.io/holos-run/agent": true
	} {R}])

	// Manifests are the images in the platform's repository for a claim, under
	// projects/<name>/, as "<project> <image>". The platform's own Application writes
	// them, from a commit that the platform signed.
	let Manifests = list.SortStrings([for I, _ in {
		for N, C in clusterProjects[Cluster.name] if C.production != _|_
		for D in projectManifests[N]
		for T in [
			if D.kind == "CronJob" {D.object.spec.jobTemplate.spec.template.spec},
			if list.Contains(["Deployment", "StatefulSet", "Job"], D.kind) {D.object.spec.template.spec},
		]
		for L in ["containers", "initContainers"] if T[L] != _|_
		for C in T[L] {"\(N) \(C.image)": true}
	} {I}])

	// Named is the CEL of the images that an object names, by a kind's entry in
	// Capabilities.signer.fields. An image that a pod leaves out is '', which no rule
	// lets through.
	let Named = {
		in: {...}
		let Optional = {path: string, out: strings.Join([for F in strings.Split(path, ".") {".?\(F)"}], "")}
		out: strings.Join([
			if in.images != _|_ for F in in.images {
				let L = strings.Split(F, "[].")
				let At = "dyn(object)\((Optional & {path: L[0]}).out)"
				[
					if len(L) == 1 {"(\(At).hasValue() ? [\(At).value()] : [])"},
					"\(At).orValue([]).filter(e, e\((Optional & {path: L[1]}).out).hasValue()).map(e, e.\(L[1]))",
				][0]
			},
			if in.pods != _|_ for F in in.pods {
				let At = "dyn(object)\((Optional & {path: F}).out)"
				strings.Join([
					for L in ["containers", "initContainers", "ephemeralContainers"] {"\(At).?\(L).orValue([]).map(c, c.?image.orValue(''))"},
					"\(At).?volumes.orValue([]).filter(v, v.?image.?reference.hasValue()).map(v, v.image.reference)",
				], " + ")
			},
		], " + ")
	}

	// Kinds are the kinds that are looked at, by group and resource.
	let Kinds = {
		for K, G in GitKinds
		let F = S.fields["\(G.group)/\(G.kind)"]
		if [if F != _|_ {F.images != _|_ || F.pods != _|_}, false][0] {
			(K): {group: G.group, resources: [G.resource], fields: F}
		}
		"/pods": {group: "", resources: ["pods", "pods/ephemeralcontainers"], fields: pods: ["spec"]}
	}
	let Images = strings.Join([for K, V in Kinds {
		"request.resource.group + '/' + request.resource.resource == '\(K)' ? \((Named & {in: V.fields}).out) : "
	}], "") + "[]"

	let Match = {
		resourceRules: [for V in Kinds {
			apiGroups: [V.group]
			apiVersions: ["*"]
			operations: ["CREATE", "UPDATE"]
			resources: V.resources
			scope:     "Namespaced"
		}]
	}

	let Track = "dyn(object).metadata.?annotations[?'argocd.argoproj.io/tracking-id'].orValue('')"
	let Conditions = [{
		name:       "spec-changed"
		expression: "request.operation == 'CREATE' || dyn(object).?spec != dyn(oldObject).?spec"
	}, {
		name:       "names-an-image"
		expression: "(\(Images)).size() > 0"
	}, {
		// Argo CD writes for the platform and for the projects with one account, and puts
		// the name of the Application in each object (app_objects.cue).
		name: "not-the-platforms-own"
		let Writer = strings.Join([
			"(request.userInfo.username == '\(ARGO)'",
			" ? \(Track) != '' && !\(Track).startsWith(request.namespace + '_')",
			" : \(W.platform) || request.userInfo.username in \(json.Marshal(W.controllers)))",
		], "")
		let Mine = "\(json.Marshal(Own)).exists(r, i.startsWith(r + ':') || i.startsWith(r + '@')) || (request.namespace + ' ' + i) in \(json.Marshal(Manifests))"
		expression: "!(\(Writer) && (\(Images)).all(i, \(Mine)))"
	}]

	let What = "request.resource.resource + (request.name == '' ? '' : ' ' + request.name)"
	let Guide = "Get an image into production: docs/production-images.md."

	if P.enabled {
		// In the wave before the definition, as the root's own.
		let WAVE = {"argocd.argoproj.io/sync-wave": "-1"}
		ValidatingAdmissionPolicy: (SHAPE): {
			metadata: annotations: WAVE
			spec: {
				failurePolicy: "Fail"
				matchConstraints: Match & {namespaceSelector: matchLabels: (P.label): "true"}
				matchConditions: Conditions
				let Registry = "'\(Quay.host)/' + request.namespace + '/'"
				variables: [
					{name: "images", expression: Images},
					{name: "outside", expression: "variables.images.filter(i, !i.startsWith(\(Registry)))"},
					{name: "loose", expression: "variables.images.filter(i, !i.matches('^[^@]+@sha256:[0-9a-f]{64}$'))"},
				]
				let Start = "'production: project ' + request.namespace + ' is production, so ' + \(What) + ' may not run "
				validations: [
					{
						expression:        "request.namespace in \(json.Marshal(list.SortStrings([for N, _ in S.projects {N}])))"
						messageExpression: "\(Start)' + variables.images.join(', ') + ': the platform signs no image for this project.'"
						reason:            "Forbidden"
					},
					{
						expression:        "variables.outside.size() == 0"
						messageExpression: "\(Start)' + variables.outside.join(', ') + ': an image has to be in the project\\'s own registry, below ' + \(Registry) + '. \(Guide)'"
						reason:            "Forbidden"
					},
					{
						expression:        "variables.loose.size() == 0"
						messageExpression: "\(Start)' + variables.loose.join(', ') + ': an image has to be named by its digest, as <image>@sha256:<digest>. \(Guide)'"
						reason:            "Forbidden"
					},
				]
			}
		}
		ValidatingAdmissionPolicyBinding: (SHAPE): {
			metadata: annotations: WAVE
			spec: {
				policyName: SHAPE
				if Enforce {validationActions: ["Deny"]}
				if !Enforce {validationActions: ["Warn", "Audit"]}
			}
		}
	}

	if S.enabled {
		let K = ImageSigningKeys[Cluster.name]
		// By a number, since a key's name is no name in CEL.
		let Keys = [K.current, for _, R in K.retired {R}]
		for NAME, _ in S.projects {
			ImageValidatingPolicy: "\(SHAPE)-\(NAME)": spec: {
				if Enforce {
					validationActions: ["Deny"]
					failurePolicy: "Fail"
				}
				if !Enforce {
					validationActions: ["Audit", "Warn"]
					failurePolicy: "Ignore"
				}
				// The first look at an image fetches its signatures from Quay.
				webhookConfiguration: timeoutSeconds: 30
				evaluation: background: enabled: false
				// Kyverno would make rules for each kind that has a pod template, which the
				// match has already.
				autogen: podControllers: controllers: []
				matchConstraints: Match & {namespaceSelector: matchLabels: {
					(P.label):                     "true"
					"kubernetes.io/metadata.name": NAME
				}}
				matchConditions: Conditions
				variables: [{name: "named", expression: Images}]
				matchImageReferences: [{glob: "\(Quay.host)/\(NAME)/*"}]
				// shape says it for each image, of another registry too.
				validationConfigurations: {
					mutateDigest: false
					verifyDigest: false
					required:     false
				}
				credentials: secrets: [(S.reader.#Of & {project: NAME}).name]
				attestors: [for I, KEY in Keys {
					name: "key\(I)"
					cosign: {
						key: data: KEY
						// No attestation is in a transparency log, by design: it would
						// publish every digest.
						ctlog: {
							insecureIgnoreTlog: true
							insecureIgnoreSCT:  true
						}
					}
				}]
				attestations: [{
					name: "checked"
					intoto: type: S.attestation
				}]
				// One key in each call: Kyverno keeps a result only when every attestor in the
				// call verified.
				let Signed = strings.Join([for I, _ in Keys {"verifyAttestationSignatures(i, attestations.checked, [attestors.key\(I)]) > 0"}], " || ")
				let Payload = "extractPayload(i, attestations.checked).predicate"
				validations: [
					{
						expression: "variables.named.all(i, \(Signed))"
						message:    "production: the platform has not checked and signed each image for project \(NAME). Open a pull request that names the image under the production path, and merge it when the status \(S.status) is good. \(Guide)"
					},
					{
						expression: "variables.named.all(i, \(Payload).project == '\(NAME)' && \(Payload).cluster == '\(Cluster.name)')"
						message:    "production: the platform signed an image for another project or another cluster, and not for project \(NAME) on \(Cluster.name). \(Guide)"
					},
				]
			}
		}
	}
}
