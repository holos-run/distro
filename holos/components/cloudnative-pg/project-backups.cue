package holos

import (
	"encoding/json"
	"strings"
)

// The admission policies of the backups of production projects
// (Capabilities.backups, components/project-backups.cue).
//
//   - project-backups puts the plugin into each Cluster of a production project, and
//     takes it away once the project is not production. The rules of what a project
//     may write (Postgres.rules) hold the result, so nobody takes it away.
//   - project-backups-login keeps everyone but the program from the login.
//   - capabilities-backups holds the program to projects, and to the plugin and its own
//     annotations in a Cluster.
_ProjectBackups: {
	let B = Capabilities.backups
	let PROJECT = "holos.run/project"
	let PRODUCTION = "namespaceObject.metadata.?labels[?'\(Production.label)'].orValue('') == 'true'"
	let InProject = "namespaceObject.metadata.?labels[?'\(PROJECT)'].orValue('') == request.namespace"
	let WAVE = {"argocd.argoproj.io/sync-wave": "-1"}
	let Projects = {matchExpressions: [{key: PROJECT, operator: "Exists"}]}
	let BY = "request.userInfo.username == '\(B.user)'"

	// check is for the rules of a Cluster (#KindRules): the plugin is there in
	// production, as the policy writes it, and nowhere else. One from before the mark
	// has none until the program writes to it, once there is a store.
	let Plugins = {of: string, out: "dyn(\(of)).spec.?plugins.orValue([])"}
	let Now = (Plugins & {of: "object"}).out
	let Before = (Plugins & {of: "oldObject"}).out
	check: {
		expression: "size(\(Now)) == 0 ? !(\(PRODUCTION)) || (request.operation == 'UPDATE' && size(\(Before)) == 0) : \(PRODUCTION) && size(\(Now)) == 1 && \(Now)[0].?isWALArchiver.orValue(false) && \(Now)[0].?parameters.orValue({}) == {'barmanObjectName': string(dyn(object).metadata.name) + '\(B.storeSuffix)', 'serverName': string(dyn(object).metadata.name)}"
		message:    "spec.plugins is the platform's: it adds the backup in a production project, where a Cluster needs metadata.name and not generateName. Take spec.plugins out"
	}

	resources: {...}
	if B.needed && !B.enabled {
		resources: "the cluster \(Cluster.name) marks projects as production and offers postgres, so it has to back up their servers: name barman-cloud and pin the image capabilities.backups (pins/\(Cluster.name).cue)"
	}
	if B.enabled {
		resources: {
			MutatingAdmissionPolicy: "project-backups": {
				metadata: annotations: WAVE
				spec: {
					failurePolicy:      "Fail"
					reinvocationPolicy: "IfNeeded"
					matchConstraints: {
						namespaceSelector: Projects
						matchPolicy:       "Equivalent"
						resourceRules: [{
							apiGroups: [Postgres.group]
							apiVersions: ["v1"]
							operations: ["CREATE", "UPDATE"]
							"resources": ["clusters"]
							scope: "Namespaced"
						}]
					}
					// What KRO made is the inside of a Database. The rules keep everyone else
					// from its label.
					matchConditions: [{
						name:       "written-by-a-project"
						expression: "!('kro.run/owned' in object.metadata.?labels.orValue({}))"
					}]
					variables: [
						{name: "production", expression: "\(InProject) && \(PRODUCTION)"},
						{name: "name", expression: "string(object.metadata.?name.orValue(''))"},
						{name: "plugins", expression: "object.spec.?plugins.orValue([])"},
						{name: "had", expression: "request.operation == 'UPDATE' && oldObject.spec.?plugins.orValue([]).exists(p, p.name == '\(Backups.plugin)')"},
						// The operator writes to a Cluster too. One from before the mark gets the
						// plugin from the program alone, which has made the store by then.
						{name: "wanted", expression: "variables.production && (request.operation == 'CREATE' || variables.had || \(BY))"},
						{name: "right", expression: "size(variables.plugins) == 1 && variables.plugins.all(p, p.name == '\(Backups.plugin)' && p.?enabled.orValue(true) && p.?isWALArchiver.orValue(false) && p.?parameters.orValue({}) == {'barmanObjectName': variables.name + '\(B.storeSuffix)', 'serverName': variables.name})"},
					]
					mutations: [{
						patchType: "JSONPatch"
						jsonPatch: expression: strings.Join([
							"(variables.wanted && !variables.right ? [JSONPatch{op: 'add', path: '/spec/plugins', value: [{'name': dyn('\(Backups.plugin)'), 'enabled': dyn(true), 'isWALArchiver': dyn(true), 'parameters': dyn({'barmanObjectName': variables.name + '\(B.storeSuffix)', 'serverName': variables.name})}]}] : [])",
							"(!variables.production && variables.had && size(variables.plugins) > 0 && variables.plugins.all(p, p.name == '\(Backups.plugin)') ? [JSONPatch{op: 'remove', path: '/spec/plugins'}] : [])",
						], " + ")
					}]
				}
			}
			MutatingAdmissionPolicyBinding: "project-backups": {
				metadata: annotations: WAVE
				spec: policyName: "project-backups"
			}

			let Policies = {
				"project-backups-login": {
					matchConstraints: {
						namespaceSelector: Projects
						resourceRules: [{
							apiGroups: [""]
							apiVersions: ["*"]
							operations: ["CREATE", "UPDATE", "DELETE"]
							"resources": ["secrets"]
							scope: "Namespaced"
						}]
					}
					matchConditions: [{
						name:       "the-login"
						expression: "[object, oldObject].exists(o, o != null && o.metadata.?name.orValue('') == '\(B.login)')"
					}]
					// The platform's owners may repair it, and Kubernetes deletes it with
					// the project.
					validations: [{
						expression: "\(BY) || request.userInfo.username.startsWith('system:serviceaccount:kube-system:') || request.userInfo.?groups.orValue([]).exists(g, g in \(json.Marshal(DelegatedWrites.deleters)))"
						message:    "The Secret \(B.login) is the platform's: the backups of the project's PostgreSQL servers go through it."
						reason:     "Forbidden"
					}]
				}
				(B.name): {
					matchConstraints: resourceRules: [{
						apiGroups: [Postgres.group]
						apiVersions: ["*"]
						operations: ["CREATE", "UPDATE", "DELETE"]
						"resources": ["clusters", "scheduledbackups", "backups"]
					}, {
						apiGroups: ["barmancloud.cnpg.io"]
						apiVersions: ["*"]
						operations: ["CREATE", "UPDATE", "DELETE"]
						"resources": ["objectstores", "objectstores/status"]
					}, {
						apiGroups: [""]
						apiVersions: ["*"]
						operations: ["CREATE", "UPDATE", "DELETE"]
						"resources": ["secrets"]
					}]
					matchConditions: [{
						name:       "by-\(B.name)"
						expression: BY
					}]
					let Same = {
						of:    string
						but:   string
						let N = "object.metadata.?\(of).orValue({})"
						let O = "oldObject.metadata.?\(of).orValue({})"
						out:   "\(N).all(k, \(but) || (k in \(O) && \(O)[k] == \(N)[k])) && \(O).all(k, \(but) || k in \(N))"
					}
					validations: [{
						expression: "\(InProject) || (request.resource.resource == 'secrets' && request.namespace == '\(B.namespace)')"
						message:    "\(B.name) writes in projects alone."
						reason:     "Forbidden"
					}, {
						expression: "[object, oldObject].all(o, o == null || request.resource.resource == 'clusters' || o.metadata.?labels[?'app.kubernetes.io/managed-by'].orValue('') == '\(B.name)' || (request.resource.resource == 'secrets' && request.operation == 'UPDATE' && o == oldObject))"
						message:    "\(B.name) writes only what has the label app.kubernetes.io/managed-by: \(B.name)."
						reason:     "Forbidden"
					}, {
						expression: "request.resource.resource != 'clusters' || " + strings.Join([
							"object.spec.all(k, k == 'plugins' || (k in oldObject.spec && oldObject.spec[k] == object.spec[k]))",
							"oldObject.spec.all(k, k == 'plugins' || k in object.spec)",
							"object.metadata.?finalizers == oldObject.metadata.?finalizers",
							"object.metadata.?ownerReferences == oldObject.metadata.?ownerReferences",
							(Same & {of: "labels", but: "k.startsWith('\(Provides.domain)/')"}).out,
							(Same & {of: "annotations", but: "k in ['\(B.annotation)', '\(B.annotation)-since', '\(B.annotation)-tried']"}).out,
						], " && ")
						message: "\(B.name) changes only its own annotations of a Cluster, at which the platform puts the backup in or takes it out."
						reason:  "Forbidden"
					}]
				}
			}
			for NAME, SPEC in Policies {
				ValidatingAdmissionPolicy: (NAME): {
					metadata: annotations: WAVE
					spec: SPEC & {failurePolicy: "Fail"}
				}
				ValidatingAdmissionPolicyBinding: (NAME): {
					metadata: annotations: WAVE
					spec: {
						policyName: NAME
						validationActions: ["Deny"]
					}
				}
			}
		}
	}
}
