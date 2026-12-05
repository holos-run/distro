package holos

import (
	"encoding/json"
	"list"

	beta "github.com/holos-run/holos/api/core/v1beta1:core"
	core "github.com/holos-run/holos/api/core/v1alpha6:core"
)

// This file is an ancestor of every components/<name> directory, so CUE
// loads it into each component instance. A component sets holos.spec and
// gets the rest of its BuildPlan from here.

_BuildContext: string | *"{}" @tag(holos_build_context, type=string)
BuildContext:  core.#BuildContext & json.Unmarshal(_BuildContext)

// Cluster is the cluster this instance renders for, from clusters.cue. Its
// versions are Cluster.pins, from pins/<cluster>.cue.
Cluster: clusters[clusterName]

// Takes says, for each optional entry, whether this cluster names it in
// #Cluster.components: Takes.toolhive, Takes["substrate-shim"]. An object in a
// component at standard or beneath it that serves an optional entry is
// conditional on it, so a cluster that does not name the entry renders nothing
// for it. The object stays in its component, so the Application that owns it
// does not change. A claim is not here, nor a binding: a claim selects its
// clusters, a binding follows its claim, and no cluster names either.
Takes: {
	for NAME in #OptionalComponents {
		(NAME): list.Contains(Cluster.components, NAME)
	}
}

// ComponentName is the component's name in the platform registry.
ComponentName: _Tags.component.name

// OutputDir is the component's directory in deploy/.
OutputDir: "clusters/\(clusterName)/components/\(ComponentName)"

// ComponentMetadata is the metadata of the component's BuildPlan or TaskSet.
ComponentMetadata: {
	name: ComponentName
	if _Tags.component.labels != _|_ {
		labels: _Tags.component.labels
	}
	if _Tags.component.annotations != _|_ {
		annotations: _Tags.component.annotations
	}
}

// ComponentAPIVersion is the holos API version of the component, the
// apiVersion of its typemeta.yaml. A v1beta1 component sets it in its
// typemeta.cue (components/taskset.cue); every other component is a
// v1alpha6 BuildPlan.
ComponentAPIVersion: *"v1alpha6" | "v1beta1"

// _ComponentSchema picks the schema of holos by ComponentAPIVersion. holos
// is unconditional, so its definition stays closed: a field the schema does
// not name fails the render.
_ComponentSchema: {
	v1alpha6: core.#BuildPlan & {kind: "BuildPlan"}
	v1beta1: beta.#TaskSet & {kind: "TaskSet"}
}

holos: _ComponentSchema[ComponentAPIVersion] & {
	apiVersion:   ComponentAPIVersion
	buildContext: BuildContext
	metadata:     ComponentMetadata
}

// #HelmArtifact renders a Helm chart into OutputDir, one file per resource.
// The chart is read from the component's vendor/ cache, which holos fills on
// the first render and which is committed. Helm hooks are not rendered
// (holos runs helm template --no-hooks). Documents that are not Kubernetes
// objects, such as the comment-only output of Istio's profile templates, are
// dropped.
//
// resources, if set, are rendered beside the chart, and patches, if any, are
// Kustomize patches applied to both; either routes the output through
// kubectl kustomize before it is sliced.
#HelmArtifact: {
	chart: core.#Chart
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

	artifact: core.#Artifact & {
		artifact: OutputDir
		generators: [
			{
				kind:   "Helm"
				output: "helm-output.yaml"
				helm: {
					"chart":       chart
					"values":      values
					"namespace":   namespace
					"enableHooks": enableHooks
					// Capabilities.KubeVersion for the chart's version checks;
					// helm template otherwise assumes its own built-in version.
					kubeVersion: "v\(Cluster.kubernetesVersion)"
				}
			},
			if HasResources {
				kind:        "Resources"
				output:      "resources.yaml"
				"resources": resources
			},
		]
		transformers: [
			if Kustomized {
				kind: "Kustomize"
				inputs: ["helm-output.yaml", if HasResources {"resources.yaml"}]
				output: "kustomize-output.yaml"
				kustomize: kustomization: {
					"resources": inputs
					"patches":   patches
				}
			},
			{
				kind: "Command"
				inputs: [SliceInput]
				output: OutputDir
				command: args: ["holos", "kubectl-slice", "--skip-non-k8s", "-f", "\(BuildContext.tempDir)/\(SliceInput)", "-o", "\(BuildContext.tempDir)/\(OutputDir)"]
			},
		]
	}
}

// #KustomizePatch is one entry of a kustomization's patches: a strategic
// merge or JSON 6902 patch, inline, and the objects it applies to, by kind
// and name or by label (labelSelector, a JSON 6902 patch for objects of any
// kind), and by namespace where a chart makes objects of one name in more
// than one.
#KustomizePatch: {
	target: {
		group?:         string
		version?:       string
		kind?:          string
		name?:          string
		namespace?:     string
		labelSelector?: string
	}
	patch: string
}

// #FileArtifact renders vendored manifest files into OutputDir, one file per
// resource. file, or files for more than one, is relative to the component's
// directory. Documents that are not Kubernetes objects, such as a release
// file's comment-only license header, are dropped.
//
// resources, if any, are rendered beside the files; namespace, if set, is
// Kustomize's namespace: it is given to every namespaced resource, replacing
// any namespace one already names, and to the ServiceAccount subjects of
// role bindings, which suits a release whose manifests name no namespace
// and are meant for kubectl apply -n; and patches, if any, are
// Kustomize patches applied to all of them. More than one file, or any of
// these, routes the files through kubectl kustomize before they are sliced,
// so the vendored files stay as released.
#FileArtifact: {
	file?: string
	files: [string, ...string]
	if file != _|_ {
		files: [file]
	}
	resources:  #Resources
	namespace?: string
	patches: [...#KustomizePatch]

	// Empty unless the component sets some. Not an optional field tested
	// with != _|_, which reads an error in the resources as no resources
	// and drops them from the render without a word: a reference to the
	// struct makes the error fail the render.
	let HasResources = len(resources) > 0
	let Kustomized = len(files) > 1 || HasResources || namespace != _|_ || len(patches) > 0
	let Outputs = [for I, _ in files {[if I == 0 {"file-output.yaml"}, "file-output-\(I).yaml"][0]}]
	let SliceInput = [if Kustomized {"kustomize-output.yaml"}, Outputs[0]][0]

	artifact: core.#Artifact & {
		artifact: OutputDir
		generators: [
			for I, F in files {
				kind:   "File"
				output: Outputs[I]
				"file": source: F
			},
			if HasResources {
				kind:        "Resources"
				output:      "resources.yaml"
				"resources": resources
			},
		]
		transformers: [
			if Kustomized {
				kind: "Kustomize"
				inputs: list.Concat([Outputs, [if HasResources {"resources.yaml"}]])
				output: "kustomize-output.yaml"
				kustomize: kustomization: {
					"resources": inputs
					"patches":   patches
					if namespace != _|_ {
						"namespace": namespace
					}
				}
			},
			{
				kind: "Command"
				inputs: [SliceInput]
				output: OutputDir
				command: args: ["holos", "kubectl-slice", "--skip-non-k8s", "-f", "\(BuildContext.tempDir)/\(SliceInput)", "-o", "\(BuildContext.tempDir)/\(OutputDir)"]
			},
		]
	}
}

// #ResourcesArtifact renders CUE resources into OutputDir, one file per
// resource.
//
// directory, if set, renders them somewhere else in deploy/ instead, for a
// component with a second artifact, as components/project has. Every
// artifact of a BuildPlan writes its intermediate files into the one
// temporary directory, so a second artifact names its own file there,
// generated.
#ResourcesArtifact: {
	resources: #Resources
	directory: string | *OutputDir
	generated: string | *"resources.yaml"

	artifact: core.#Artifact & {
		artifact: directory
		generators: [{
			kind:        "Resources"
			output:      generated
			"resources": resources
		}]
		transformers: [{
			kind: "Command"
			inputs: [generated]
			output: directory
			command: args: ["holos", "kubectl-slice", "-f", "\(BuildContext.tempDir)/\(generated)", "-o", "\(BuildContext.tempDir)/\(directory)"]
		}]
	}
}
