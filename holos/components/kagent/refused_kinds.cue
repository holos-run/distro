package holos

// The kinds of kagent's that no project writes (Kagent.refused), refused with words
// that say what to use instead. Without this a project reads only that it has no
// right, and asks for it. So the roles of a project's people let the request reach
// the policy, which refuses every one.
//
// It refuses a create, and a change of anything but the metadata and the status, so
// that kagent's controller can still take its finalizer off. A namespace that is no
// project's, such as kagent's own, is the platform team's.
if Kagent.projects.enabled {
	let NAME = "\(Kagent.release)-refused-kinds"
	let Kinds = [for K, R in Kagent.refused {R, kind: K}]
	let WAVE = {"argocd.argoproj.io/sync-wave": "-1"}
	_Resources: {
		ValidatingAdmissionPolicy: (NAME): {
			metadata: annotations: WAVE
			spec: {
				failurePolicy: "Fail"
				matchConstraints: {
					namespaceSelector: matchExpressions: [{key: "holos.run/project", operator: "Exists"}]
					resourceRules: [{
						apiGroups: [Kagent.projects.kinds.group]
						apiVersions: ["*"]
						operations: ["CREATE", "UPDATE"]
						resources: [for K in Kinds {K.resource}]
						scope: "Namespaced"
					}]
				}
				matchConditions: [{
					name:       "changes-it"
					expression: "request.operation == 'CREATE' || !(\(_sameButMetadata))"
				}]
				validations: [for K in Kinds {
					expression: "request.resource.resource != '\(K.resource)'"
					message:    "A project may not write a \(K.kind): \(K.why)."
					reason:     "Forbidden"
				}]
			}
		}
		ValidatingAdmissionPolicyBinding: (NAME): {
			metadata: annotations: WAVE
			spec: {
				policyName: NAME
				validationActions: ["Deny"]
			}
		}
		ClusterRole: (NAME): {
			metadata: labels: {for A in ["admin", "edit"] {"rbac.authorization.k8s.io/aggregate-to-\(A)": "true"}}
			rules: [{
				apiGroups: [Kagent.projects.kinds.group]
				resources: [for K in Kinds {K.resource}]
				verbs: ["create", "get", "list", "patch", "update", "watch"]
			}]
		}
	}
}
