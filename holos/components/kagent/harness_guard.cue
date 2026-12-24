package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// The admission policy of kagent's Harness, which keeps the harnesses of the
// platform's list (Harnesses, harnesses.cue) the platform's in every project.
// A platform Harness is one that carries an annotation of Harnesses.domain,
// which every one of them does:
//
//   - only Argo CD, syncing this component's Application, makes, changes or
//     deletes one. Argo CD writes an object's tracking ID itself, so another
//     Application, such as one that syncs a project's own manifests, is
//     refused by the ID it carries. In a project whose owners turned agents on,
//     capabilities-projects does (Kagent.projects), whose own guard says what.
//   - so nobody else writes those annotations: a project's own Harness cannot
//     declare that it waits for a person.
//   - nobody else makes a Harness under a name of the list, on or off, since
//     the platform's would then have to take over an object of the project's.
//   - nobody turns a Harness of a project into one of the platform's, Argo CD
//     neither. Its server-side apply leaves the fields that it does not render,
//     so the project's own command and environment would run under the
//     platform's word. A project that made a Harness before its name came on
//     the list keeps it, and the sync fails and names it, until the project
//     deletes it or the entry takes another name.
//
// kagent's page writes as the kagent controller, which is refused as a person
// is. The garbage collector and the namespace controller still clean up. The
// names come from the list, so a new entry changes this policy by itself.
let Guard = Kagent.harnessGuard

_Resources: {
	let U = KRO.admission.users
	let Declares = {
		in:  string
		out: "\(in).metadata.?annotations.orValue({}).exists(k, k.startsWith('\(Harnesses.domain)/'))"
	}
	let Tracked = {
		in:  string
		out: "\(in).metadata.?annotations[?'argocd.argoproj.io/tracking-id'].orValue('').startsWith('\(Kagent.release):')"
	}
	ValidatingAdmissionPolicy: (Guard): spec: {
		failurePolicy: "Fail"
		matchConstraints: resourceRules: [{
			apiGroups: ["api.kagent.dev"]
			apiVersions: ["*"]
			operations: ["CREATE", "UPDATE", "DELETE"]
			resources: ["harnesses"]
		}]
		variables: list.Concat([[
			{name: "user", expression: "request.userInfo.username"},
			{name: "was", expression: "request.operation != 'CREATE' && \((Declares & {in: "oldObject"}).out)"},
			{name: "becomes", expression: "request.operation != 'DELETE' && \((Declares & {in: "object"}).out)"},
			{name: "platform", expression: strings.Join([
				"variables.user == '\(U.argoCD)' && (request.operation == 'DELETE' ? \((Tracked & {in: "oldObject"}).out) : \((Tracked & {in: "object"}).out))",
				if Kagent.projects.enabled {"variables.user == '\(Capabilities.projects.user)'"},
			], " || ")
			},
		], (#FinalizersOnly & {omitEmpty: {}}).variables, [
			{name: "cleanup", expression: "(variables.user == '\(U.garbageCollector)' && (request.operation == 'DELETE' || variables.finalizersOnly)) || (variables.user == '\(U.namespaceController)' && request.operation == 'DELETE')"},
		]])
		validations: [
			{
				expression:        "!variables.was || variables.platform || variables.cleanup"
				message:           "The Harness is the platform's, and a project cannot change or delete it."
				messageExpression: "'Harness ' + request.name + ' is the platform\\'s, and ' + variables.user + ' may not ' + request.operation.lowerAscii() + ' it. The platform team changes it in the list of harnesses in its GitOps repo. A project may make a Harness of its own under another name.'"
				reason:            "Forbidden"
			},
			{
				expression:        "variables.was || !variables.becomes || (request.operation == 'CREATE' && variables.platform)"
				message:           "Only the platform may write annotations of \(Harnesses.domain), which say what a Harness can do."
				messageExpression: "variables.platform ? 'Harness ' + request.namespace + '/' + request.name + ' is a project\\'s own, made before its name came on the platform\\'s list, and the platform does not take it over. Have the project delete it, or give the entry another name.' : 'Harness ' + object.metadata.?name.orValue('') + ' carries an annotation of \(Harnesses.domain), which says what a harness can do and which only the platform may write. Leave out ' + object.metadata.annotations.map(k, k).filter(k, k.startsWith('\(Harnesses.domain)/')).join(', ') + '.'"
				reason:            "Forbidden"
			},
			{
				expression:        "request.operation != 'CREATE' || variables.platform || !(object.metadata.?name.orValue('') in \(json.Marshal(Harnesses.names)))"
				message:           "The name is one of the platform's list of harnesses."
				messageExpression: "'The name ' + object.metadata.?name.orValue('') + ' is one of the platform\\'s list of harnesses (\(strings.Join(Harnesses.names, ", "))), and a Harness of a project takes another.'"
				reason:            "Forbidden"
			},
		]
	}
	// Before the Harnesses, as the platform's other guards.
	ValidatingAdmissionPolicy: (Guard): metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
	ValidatingAdmissionPolicyBinding: (Guard): {
		metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
		spec: {
			policyName: Guard
			validationActions: ["Deny"]
		}
	}
}
