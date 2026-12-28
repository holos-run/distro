package holos

import (
	"encoding/json"
	"list"

	beta "github.com/holos-run/holos/api/core/v1beta1:core"
)

// This file is an ancestor of every components/<name> directory, so CUE
// loads it into each component instance. A component sets holos.spec.tasks
// and gets the rest of its TaskSet from here.

_BuildContext: string | *"{}" @tag(holos_build_context, type=string)
BuildContext:  beta.#BuildContext & json.Unmarshal(_BuildContext)

// Cluster is the cluster this instance renders for, from clusters.cue. Its
// versions are Cluster.pins, from pins/<cluster>.cue.
Cluster: clusters[clusterName]

// Takes says, for each optional entry, whether this cluster names it in
// #Cluster.components: Takes.toolhive, Takes["substrate-shim"]. An object in a
// component at standard or beneath it that serves an optional entry is
// conditional on it, so a cluster that does not name the entry renders nothing
// for it. The object stays in its component, so the Application that owns it
// does not change. A claim is not here: a claim selects its clusters, and no
// cluster names one. A component whose package the site turned off is not taken
// (PackageOff, components/packages.cue).
Takes: {
	for NAME in #OptionalComponents {
		(NAME): list.Contains(Cluster.components, NAME) && !PackageOff[NAME]
	}
}

// ComponentName is the component's name in the platform registry.
ComponentName: _Tags.component.name

// OutputDir is the component's directory in deploy/.
OutputDir: "clusters/\(clusterName)/components/\(ComponentName)"

// ComponentMetadata is the metadata of the component's TaskSet.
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
// apiVersion of its typemeta.yaml, which its typemeta.cue sets
// (components/taskset.cue). Every component is a v1beta1 TaskSet, so a
// typemeta.yaml that says anything else, such as v1alpha6, fails the render.
ComponentAPIVersion: "v1beta1"

// holos is the component's TaskSet. It is unconditional, so its definition
// stays closed: a field the schema does not name fails the render.
holos: beta.#TaskSet & {
	kind:         "TaskSet"
	apiVersion:   ComponentAPIVersion
	buildContext: BuildContext
	metadata:     ComponentMetadata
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
