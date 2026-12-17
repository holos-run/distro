package holos

import (
	"list"

	beta "github.com/holos-run/holos/api/core/v1beta1:core"
)

// A v1beta1 component is a holos TaskSet, a graph of tasks keyed by name,
// in place of a v1alpha6 BuildPlan. Its directory holds typemeta.yaml
// (apiVersion: v1beta1, kind: TaskSet) and a typemeta.cue that sets
// ComponentAPIVersion from it:
//
//	@extern(embed)
//	package holos
//
//	_TypeMeta: _ @embed(file=typemeta.yaml)
//	ComponentAPIVersion: _TypeMeta.apiVersion
//
// The component sets holos.spec.tasks, as #HelmTasks, #FileTasks or
// #ResourcesTasks give them. The tasks write the same files to deploy/ as
// the v1alpha6 artifacts of component.cue. holos render platform runs every
// component's tasks in one graph, and a task that sets dedupe: true and has the same kind, options
// and input bytes as another, such as the helm task of a chart rendered with
// the same values on every cluster, runs once and shares its output. Since
// holos v0.108.0 a task shares only when it sets dedupe; #HelmTasks sets it
// on helm. component.cue gives holos the TaskSet schema when
// ComponentAPIVersion is v1beta1.

// #HelmTasks are the tasks of #HelmArtifact (component.cue) for a v1beta1
// component: helm renders the chart from the component's vendor/ cache;
// resources, if any, renders the CUE resources beside it; kustomize, if
// there are resources or patches, combines and patches the two; slice
// splits the result into one file per resource; and deploy writes that
// directory to OutputDir. The intermediate file names are the ones
// #HelmArtifact uses.
#HelmTasks: {
	chart: beta.#Chart
	values: {...}
	namespace:   string
	enableHooks: bool | *false
	resources:   #Resources
	patches: [...#KustomizePatch]

	// As #HelmArtifact: empty unless the component sets some, and not an
	// optional field, so an error in the resources fails the render.
	let HasResources = len(resources) > 0
	let Kustomized = HasResources || len(patches) > 0
	let SliceInput = [if Kustomized {"kustomize-output.yaml"}, "helm-output.yaml"][0]

	tasks: {
		helm: {
			kind:   "Helm"
			output: "helm-output.yaml"
			// Share the run with every helm task of the same chart, values
			// and options, such as this component's on another cluster of
			// the same Kubernetes version. The slice Command task does not
			// set it: holos cannot prove a command hermetic, and it would
			// need an identity.
			dedupe: true
			"helm": {
				"chart":       chart
				"values":      values
				"namespace":   namespace
				"enableHooks": enableHooks
				// Capabilities.KubeVersion for the chart's version checks;
				// helm template otherwise assumes its own built-in version.
				kubeVersion: "v\(Cluster.kubernetesVersion)"
			}
		}
		if HasResources {
			"resources": {
				kind:        "Resources"
				output:      "resources.yaml"
				"resources": resources
			}
		}
		if Kustomized {
			kustomize: {
				kind: "Kustomize"
				inputs: ["helm-output.yaml", if HasResources {"resources.yaml"}]
				output: "kustomize-output.yaml"
				"kustomize": kustomization: {
					"resources": inputs
					"patches":   patches
				}
			}
		}
		slice: {
			kind: "Command"
			inputs: [SliceInput]
			output: OutputDir
			command: args: ["holos", "kubectl-slice", "--skip-non-k8s", "-f", "\(BuildContext.tempDir)/\(SliceInput)", "-o", "\(BuildContext.tempDir)/\(OutputDir)"]
		}
		deploy: {
			kind: "Artifact"
			inputs: [OutputDir]
			artifact: path: OutputDir
		}
	}
}

// #FileTasks are the tasks of #FileArtifact (component.cue) for a v1beta1
// component: one File task for each file (file-0 for the first) reads it
// from the component's directory; resources, if any, renders the CUE
// resources beside them; kustomize, under the conditions #FileArtifact
// names, combines the files and resources, sets the namespace and applies
// the patches; slice splits the result into one file per resource,
// dropping documents that are not Kubernetes objects; and deploy writes
// that directory to OutputDir. The intermediate file names are the ones
// #FileArtifact uses.
#FileTasks: {
	file?: string
	files: [string, ...string]
	if file != _|_ {
		files: [file]
	}
	resources:  #Resources
	namespace?: string
	patches: [...#KustomizePatch]

	// As #FileArtifact: empty unless the component sets some, and not an
	// optional field, so an error in the resources fails the render.
	let HasResources = len(resources) > 0
	let Kustomized = len(files) > 1 || HasResources || namespace != _|_ || len(patches) > 0
	let Outputs = [for I, _ in files {[if I == 0 {"file-output.yaml"}, "file-output-\(I).yaml"][0]}]
	let SliceInput = [if Kustomized {"kustomize-output.yaml"}, Outputs[0]][0]

	tasks: {
		for I, F in files {
			"file-\(I)": {
				kind:   "File"
				output: Outputs[I]
				"file": source: F
			}
		}
		if HasResources {
			"resources": {
				kind:        "Resources"
				output:      "resources.yaml"
				"resources": resources
			}
		}
		if Kustomized {
			kustomize: {
				kind: "Kustomize"
				inputs: list.Concat([Outputs, [if HasResources {"resources.yaml"}]])
				output: "kustomize-output.yaml"
				"kustomize": kustomization: {
					"resources": inputs
					"patches":   patches
					if namespace != _|_ {
						"namespace": namespace
					}
				}
			}
		}
		slice: {
			kind: "Command"
			inputs: [SliceInput]
			output: OutputDir
			command: args: ["holos", "kubectl-slice", "--skip-non-k8s", "-f", "\(BuildContext.tempDir)/\(SliceInput)", "-o", "\(BuildContext.tempDir)/\(OutputDir)"]
		}
		deploy: {
			kind: "Artifact"
			inputs: [OutputDir]
			artifact: path: OutputDir
		}
	}
}

// #ResourcesTasks are the tasks of #ResourcesArtifact (component.cue) for a
// v1beta1 component: resources renders the CUE resources; slice splits them
// into one file per resource; and deploy writes that directory to OutputDir.
//
// directory, if set, writes them somewhere else in deploy/ instead, for a
// component with a second set of these tasks, such as the project
// component's own directory. A task's name and its output are each
// write-once in a TaskSet, so a second set gives its own prefix, which
// comes before each task's name, and its own generated, the name of the
// resources task's output.
#ResourcesTasks: {
	resources: #Resources
	directory: string | *OutputDir
	generated: string | *"resources.yaml"
	prefix:    string | *""

	tasks: {
		"\(prefix)resources": {
			kind:        "Resources"
			output:      generated
			"resources": resources
		}
		"\(prefix)slice": {
			kind: "Command"
			inputs: [generated]
			output: directory
			command: args: ["holos", "kubectl-slice", "-f", "\(BuildContext.tempDir)/\(generated)", "-o", "\(BuildContext.tempDir)/\(directory)"]
		}
		"\(prefix)deploy": {
			kind: "Artifact"
			inputs: [directory]
			artifact: path: directory
		}
	}
}
