// Package podrules has the rules that hold a pod template in a kind that
// another project wrote to the restricted Pod Security Standard, with no field
// that reaches past the project. The rules of Temporal's WorkerDeployment and of
// Kubernetes' CronJob use it (docs/upstream-kinds.md).
//
// It is a package of its own, and not a file of components/, so only the
// components that import it pay for it in a render.
package podrules

import (
	"list"
	"strings"
)

// #Restricted are the parts of the rules of one kind (#KindRules,
// components/kind-rules.cue) that are for its pod template. The kind adds each
// to its own. It allows no ServiceAccount, no Service of another kind and no more
// than the fields here, so a kind names the rest itself.
#Restricted: {
	// pod is the path of the pod's spec, such as spec.template.spec.
	pod: =~"^spec[.].*[.]spec$"
	// restart is what the pod's restartPolicy may be.
	restart: [_, ...] & [..."Always" | "OnFailure" | "Never"]

	let POD = pod
	let RESTART = restart

	// TEMPLATE is the CEL of the pod's spec, an optional, and META that of the
	// template's metadata.
	let Steps = strings.Split(POD, ".")
	let Outer = "dyn(object).spec.?" + strings.Join(list.Slice(Steps, 1, len(Steps)-1), ".?")
	let TEMPLATE = "\(Outer).?spec"
	let META = "\(Outer).?metadata"

	// Containers are both lists of them, as paths and as CEL.
	let Containers = ["containers", "initContainers"]
	let All = "(\(TEMPLATE).?containers.orValue([]) + \(TEMPLATE).?initContainers.orValue([]))"
	let Hooks = ["livenessProbe", "readinessProbe", "startupProbe", "lifecycle.postStart", "lifecycle.preStop"]

	required: [for C in Containers for F in ["requests.cpu", "requests.memory", "limits.memory"] {"\(POD).\(C)[].resources.\(F)"}]
	allowed: list.Concat([
		[for F in [
			"automountServiceAccountToken",
			"enableServiceLinks",
			"imagePullSecrets",
			"topologySpreadConstraints",
			"securityContext.fsGroup",
			"securityContext.fsGroupChangePolicy",
			"securityContext.runAsGroup",
			"securityContext.runAsNonRoot",
			"securityContext.runAsUser",
			"securityContext.supplementalGroups",
			// The types of volume of the restricted Pod Security Standard,
			// without those that storage outside the project is behind.
			"volumes[].name",
			"volumes[].configMap",
			"volumes[].downwardAPI",
			"volumes[].emptyDir",
			"volumes[].persistentVolumeClaim",
			"volumes[].projected",
			"volumes[].secret",
		] {"\(POD).\(F)"}],
		[for C in Containers for F in list.Concat([[
			"args",
			"command",
			"env",
			"envFrom",
			"image",
			"imagePullPolicy",
			"name",
			"ports[].containerPort",
			"ports[].name",
			"ports[].protocol",
			"resources.limits.cpu",
			"resources.limits.ephemeral-storage",
			"resources.requests.ephemeral-storage",
			"securityContext.capabilities.drop",
			"securityContext.readOnlyRootFilesystem",
			"securityContext.runAsGroup",
			"securityContext.runAsNonRoot",
			"securityContext.runAsUser",
			"terminationMessagePath",
			"terminationMessagePolicy",
			"volumeMounts",
			"workingDir",
		], Hooks]) {"\(POD).\(C)[].\(F)"}],
	])
	// The kubelet calls these, so a host would be one that the node reaches.
	refused: [for C in Containers for H in Hooks for F in ["httpGet.host", "tcpSocket.host"] {"\(POD).\(C)[].\(H).\(F)"}]
	values: {
		"\(POD).restartPolicy": RESTART
		"\(POD).securityContext.seccompProfile.type": ["RuntimeDefault"]
		for C in Containers {
			"\(POD).\(C)[].securityContext.allowPrivilegeEscalation": [false]
			"\(POD).\(C)[].securityContext.seccompProfile.type": ["RuntimeDefault"]
		}

		// A container that runs beside the others.
		"\(POD).initContainers[].restartPolicy": ["Always"]
	}
	most: "\(POD).terminationGracePeriodSeconds": 600

	// The older way to take AppArmor's profile off a container.
	let AppArmor = "container.apparmor.security.beta.kubernetes.io/"
	checks: [
		{
			expression: "\(All).all(c, c.?securityContext.?allowPrivilegeEscalation.orValue(true) == false)"
			message:    "each container has to set securityContext.allowPrivilegeEscalation to false"
		},
		{
			expression: "\(All).all(c, 'ALL' in c.?securityContext.?capabilities.?drop.orValue([]))"
			message:    "each container has to drop ALL in securityContext.capabilities"
		},
		{
			expression: "\(All).all(c, c.?securityContext.?runAsNonRoot.orValue(\(TEMPLATE).?securityContext.?runAsNonRoot.orValue(false)))"
			message:    "securityContext.runAsNonRoot has to be true, for the pod or for each container"
		},
		{
			expression: "\(TEMPLATE).?securityContext.?runAsUser.orValue(1) != 0 && \(All).all(c, c.?securityContext.?runAsUser.orValue(1) != 0)"
			message:    "securityContext.runAsUser may not be 0"
		},
		{
			expression: "\(TEMPLATE).?securityContext.?seccompProfile.?type.hasValue() || \(All).all(c, c.?securityContext.?seccompProfile.?type.hasValue())"
			message:    "securityContext.seccompProfile.type has to be RuntimeDefault, for the pod or for each container"
		},
		{
			expression: "!\(META).?annotations.orValue({}).exists(k, k.startsWith('\(AppArmor)'))"
			message:    "take out the annotations \(AppArmor) of the pods"
		},
	]
}
