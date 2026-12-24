@extern(embed)
package holos

// _MaintenanceWindows is what the example capability maintenance-windows is, on
// every cluster that offers it: the words that people and Claude read, the kind,
// and how the Holos console lists and makes one (docs/your-own-capability.md). A
// cluster adds who may use it (providers.holosAPI.capabilities, clusters.cue).
// The kind is the component's (components/maintenance-windows).
_MaintenanceWindows: {
	displayName: "Maintenance windows"
	description: "Say when your app may be interrupted, as a weekly window that the app can read. An example: nothing on the cluster acts on it."
	category:    "operations"

	instructions: _ @embed(file=maintenance-windows/SKILL.md, type=text)

	let Kind = {group: "example.holos.run", resource: "maintenancewindows"}
	resources: [Kind]

	lists: [{
		Kind
		columns: [
			{label: "Window", path: "metadata.name"},
			{label: "Day (UTC)", path: "spec.day"},
			{label: "Starts at", path: "spec.startHour"},
			{label: "Hours", path: "spec.hours"},
			{label: "State", path: "status.state"},
			{label: "Made", path: "metadata.creationTimestamp", format: "Time"},
		]
	}]

	let Days = {
		label: "Day"
		help:  "The day of the week, in UTC."
		input: "Choice"
		path:  "spec.day"
		choices: [for D in ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"] {value: D}]
	}
	let Start = {label: "Start hour", help: "From 0 to 23, in UTC.", input: "Number", path: "spec.startHour"}
	let Hours = {label: "Hours", help: "How long it lasts, from 1 to 12.", input: "Number", path: "spec.hours"}
	forms: [{
		name:   "make"
		title:  "Make a maintenance window"
		action: "Create"
		Kind
		fields: [
			{label: "Name", help: "Such as the name of your app, in lower case.", input: "Text", path: "metadata.name"},
			Days, Start, Hours,
		]
	}, {
		name:   "change"
		title:  "Change a maintenance window"
		action: "Change"
		Kind
		fields: [Days, Start, Hours]
	}]
}
