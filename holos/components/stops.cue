package holos

import (
	"encoding/json"
	"list"
	"strconv"
	"strings"
)

// Stops are what a person stopped: one agent, one app or everything in a project
// (the Agents_With_Kagent planning project, the-cluster-holds-the-list-of-stops;
// docs/stops.md). What is stopped is paused and keeps everything, and the stop
// holds when the app is deleted and made again, since it names the app and not one
// object. A cluster holds two lists, and what is on either is stopped:
//
//   - One of each project, from the console. The platform broker writes it to the
//     root of the project (field), and KRO to an annotation of the project's
//     namespace. Of a project claimed in Git, the broker writes the annotation.
//     HolosBroker.choicesGuard lets nobody else write it. An owner of the project
//     and the platform team each lift their own stops there, and the platform team
//     an owner's too.
//   - One for the cluster, from this repository (Cluster.stops.projects), in the
//     ConfigMap list. Only a commit lifts a stop on it.
//
// The controllers that run apps and agents read both with the package stops of
// holos-run/api, so that all of them agree on what is stopped.
Stops: {
	// enabled is whether the cluster's broker takes stops, which it does from
	// 0.32.0. A cluster without the broker has no version of it.
	enabled: len([if HolosBroker.enabled if strconv.Atoi(V[0]) > 0 || strconv.Atoi(V[1]) >= 32 {true}]) > 0
	let V = strings.Split(HolosBroker.version, ".")

	// kept is whether the roots and the namespaces hold the first list, and the
	// policies guard it. It does not follow the broker's version, so that an older
	// pin, or a cluster that takes the broker away, lifts no stop. KRO also refuses
	// a definition that drops a field.
	kept: enabled || Capabilities.projects.enabled

	// kinds are the kinds whose controllers on the cluster obey a stop. The package
	// that brings such a controller adds its kind, on a cluster that pins a version
	// that obeys. The broker takes a stop of these alone, and a commit may stop
	// these alone: a stop that nothing obeys would say that something is stopped
	// while it runs.
	kinds: [KIND=string]: true

	// readers are the ServiceAccounts of those controllers, by the name of their
	// package, which adds them with its kinds. The broker's package gives each the
	// right to read both lists.
	readers: [NAME=string]: {namespace: string, serviceAccount: string}
	role: "holos-stops-reader"

	// field is the field of a ProjectRoot, revisionField the one with the counter of
	// the owner change that it came from, and annotation the one of the namespace.
	// revisionAnnotation is the counter that the broker keeps beside it for a
	// project claimed in Git. max is the most that a project has: 50 of apps and one
	// of everything, by each of the owners and the platform team. pattern is one
	// stop, a JSON object on one line as the package writes it.
	field:              "stops"
	revisionField:      "stopsRevision"
	annotation:         "holos.run/stops"
	revisionAnnotation: "console.holos.run/stops-revision"
	max:                102
	pattern:            #"^[{]"kind":"[A-Za-z0-9]+","name":"[-a-z0-9.]+","authority":"(owner|platform-team)",.+[}]$"#

	// list is the list of this repository, in the broker's namespace, which the
	// broker mounts, to write each change of it to its log. A controller that reads
	// it needs the right to get, list and watch this one ConfigMap, and to list and
	// watch the namespaces (readers).
	"list": {
		namespace: HolosBroker.namespace
		name:      "holos-stops"
		key:       "stops.json"
		dir:       "/etc/holos-broker/stops"
		file:      "\(dir)/\(key)"
		value: json.Indent(json.Marshal({projects: Cluster.stops.projects}), "", "  ")
	}

	// problems are the stops of this repository that would stop nothing.
	let Obeyed = [for K, _ in kinds {K}]
	problems: [
		for PROJECT, LIST in Cluster.stops.projects for S in LIST
		if !kept || len(Obeyed) == 0 || (S.kind != "Project" && !list.Contains(Obeyed, S.kind)) {
			"cluster \(Cluster.name) stops \(S.kind) \(S.name) of project \(PROJECT), and nothing on it obeys that stop: take the entry off stops.projects (clusters.cue), or run a version of the controller that obeys one (docs/stops.md)"
		},
	]
}
