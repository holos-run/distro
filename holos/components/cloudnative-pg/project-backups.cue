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
//   - project-backups-restore writes in a new Cluster that restores which store of the
//     project it reads, with the first moment that the store has. A rule of admission
//     reads one other object at a time and cannot look for one, so this policy goes over the
//     stores, and the rules refuse a Cluster in which it wrote nothing.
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

	// known and reached are for a new Cluster that restores: the project has the store
	// that it names, with the backups of the server that it names, and the store goes back
	// to the moment. Without them CloudNativePG says nothing of a store that is not there,
	// and tries for ever with the others. Who writes the annotation by hand only misses
	// the refusal, since the plugin looks for the store in the project alone.
	let FROM = "holos.run/restore-from"
	let New = "request.operation != 'CREATE' || !dyn(object).spec.?bootstrap.?recovery.hasValue()"
	let Found = "string(dyn(object).metadata.?annotations[?'\(FROM)'].orValue(''))"
	let Of = {key: string, out: "dyn(object).spec.?externalClusters.orValue([]).map(e, string(e.?plugin.?parameters[?'\(key)'].orValue('')))"}
	let Store = "(\((Of & {key: "barmanObjectName"}).out) + [''])[0]"
	let Moment = "string(dyn(object).spec.?bootstrap.?recovery.?recoveryTarget.?targetTime.orValue(''))"
	known: {
		expression: "\(New) || \(Store) == '' || \(Found).startsWith(\(Store) + ' ')"
		message:    "the project has no such backups: barmanObjectName is one of the project's own stores, and serverName the server whose backups it has"
		says:       "'the project ' + request.namespace + ' has no store ' + \(Store) + ' with the backups of the server ' + (\((Of & {key: "serverName"}).out) + [''])[0] + '. For a server main, the entry of spec.externalClusters is {name: old, plugin: {name: \(Backups.plugin), parameters: {barmanObjectName: main\(B.storeSuffix), serverName: main}}}. Once the server is deleted, its store is main-gone-<8 characters>. List the stores with: kubectl -n ' + request.namespace + ' get objectstores.barmancloud.cnpg.io'"
	}
	reached: {
		let First = "\(Found).split(' ')"
		expression: "\(New) || !\(Moment).matches('^[0-9-]{10}T[0-9:]{8}([.][0-9]+)?(Z|[+-][0-9]{2}:[0-9]{2})$') || size(\(First)) != 2 || \(First)[1] == '' || timestamp(\(Moment)) >= timestamp(\(First)[1])"
		message:    "the store does not go back to targetTime"
		says:       "'the store ' + \(Store) + ' goes back to ' + \(First)[1] + ' and not to ' + \(Moment) + ', which is spec.bootstrap.recovery.recoveryTarget.targetTime'"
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

			MutatingAdmissionPolicy: "project-backups-restore": {
				metadata: annotations: WAVE
				spec: {
					failurePolicy:      "Fail"
					reinvocationPolicy: "Never"
					paramKind: {apiVersion: "barmancloud.cnpg.io/v1", kind: "ObjectStore"}
					matchConstraints: {
						namespaceSelector: Projects
						matchPolicy:       "Equivalent"
						resourceRules: [{
							apiGroups: [Postgres.group]
							apiVersions: ["v1"]
							operations: ["CREATE"]
							"resources": ["clusters"]
							scope: "Namespaced"
						}]
					}
					matchConditions: [{
						name:       "restores"
						expression: "object.spec.?bootstrap.?recovery.hasValue() && object.spec.?externalClusters.orValue([]).size() == 1"
					}]
					variables: [
						{name: "entry", expression: "object.spec.externalClusters[0].?plugin.?parameters.orValue({})"},
						{name: "server", expression: "variables.entry[?'serverName'].orValue('')"},
						{name: "named", expression: "variables.entry[?'barmanObjectName'].orValue('') == params.metadata.name && variables.server != '' && params.metadata.?annotations[?'\(B.annotation)-server'].orValue('') == variables.server"},
						{name: "first", expression: "params.?status.?serverRecoveryWindow[?variables.server].?firstRecoverabilityPoint.orValue('')"},
					]
					mutations: [{
						patchType: "ApplyConfiguration"
						applyConfiguration: expression: "variables.named ? Object{metadata: Object.metadata{annotations: {'\(FROM)': params.metadata.name + ' ' + string(variables.first)}}} : Object{}"
					}]
				}
			}
			// Without a namespace, the stores are those of the Cluster's own.
			MutatingAdmissionPolicyBinding: "project-backups-restore": {
				metadata: annotations: WAVE
				spec: {
					policyName: "project-backups-restore"
					paramRef: {selector: {}, parameterNotFoundAction: "Allow"}
				}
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
