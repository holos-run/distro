package holos

import (
	"list"

	beta "github.com/holos-run/holos/api/core/v1beta1:core"
)

// Every component is a holos v1beta1 TaskSet, a graph of tasks keyed by
// name. Its directory holds typemeta.yaml (apiVersion: v1beta1, kind:
// TaskSet), which holos reads to choose how to render it, and a typemeta.cue
// that sets ComponentAPIVersion from it, which component.cue holds to
// v1beta1:
//
//	@extern(embed)
//	package holos
//
//	_TypeMeta: _ @embed(file=typemeta.yaml)
//	ComponentAPIVersion: _TypeMeta.apiVersion
//
// The component sets holos.spec.tasks, as #HelmTasks, #FileTasks or
// #ResourcesTasks give them, and component.cue gives holos the rest of the
// TaskSet. holos render platform runs every component's tasks in one graph,
// and a task that sets dedupe: true and has the same kind, options and
// input bytes as another, such as the helm task of a chart rendered with the
// same values on every cluster, runs once and shares its output. Since holos
// v0.108.0 a task shares only when it sets dedupe; #HelmTasks sets it on
// helm.

// #HelmTasks render a Helm chart into OutputDir, one file per resource:
// helm renders the chart from the component's vendor/ cache, which holos
// fills on the first render and which is committed; resources, if any,
// renders the CUE resources beside it; kustomize, if there are resources or
// patches, combines the two and applies the patches, Kustomize patches;
// slice splits the result into one file per resource; and deploy writes that
// directory to OutputDir. Helm hooks are not rendered unless enableHooks is
// set (holos runs helm template --no-hooks). Documents that are not
// Kubernetes objects, such as the comment-only output of Istio's profile
// templates, are dropped.
#HelmTasks: {
	chart: beta.#Chart
	values: {...}
	namespace:   string
	enableHooks: bool | *false
	resources:   #Resources
	patches: [...#KustomizePatch]

	// Empty unless the component sets some. Not an optional field tested
	// with != _|_, which reads an error in the resources as no resources
	// and drops them from the render without a word: a reference to the
	// struct makes the error fail the render.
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

// #FileTasks render vendored manifest files into OutputDir, one file per
// resource. file, or files for more than one, is relative to the
// component's directory: one File task for each (file-0 for the first)
// reads it. resources, if any, are rendered beside the files; namespace, if
// set, is Kustomize's namespace: it is given to every namespaced resource,
// replacing any namespace one already names, and to the ServiceAccount
// subjects of role bindings, which suits a release whose manifests name no
// namespace and are meant for kubectl apply -n; and patches, if any, are
// Kustomize patches applied to all of them. More than one file, or any of
// these, adds a kustomize task that combines them, so the vendored files
// stay as released. slice splits the result into one file per resource,
// dropping documents that are not Kubernetes objects, such as a release
// file's comment-only license header; and deploy writes that directory to
// OutputDir.
#FileTasks: {
	file?: string
	files: [string, ...string]
	if file != _|_ {
		files: [file]
	}
	resources:  #Resources
	namespace?: string
	patches: [...#KustomizePatch]

	// Empty unless the component sets some, and not an optional field, so an
	// error in the resources fails the render, as in #HelmTasks.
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

// #ResourcesTasks render CUE resources into OutputDir, one file per
// resource: resources renders them; slice splits them into one file per
// resource; and deploy writes that directory to OutputDir.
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
