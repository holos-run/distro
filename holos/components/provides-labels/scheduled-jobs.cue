package holos

import (
	"encoding/json"
	"list"

	pods "go.holos.run/distro/holos/podrules"
)

// What a project may write in Kubernetes' own CronJob, and the rule of who may
// (the Temporal_And_Events planning project, cronjob-as-a-capability;
// docs/upstream-kinds.md), on a cluster that offers the capability
// scheduled-jobs. The API server has the kind and its controller, so no component
// installs it, and the rules are here, beside its label (Provides.kinds). The
// instructions of the capability, holos/scheduled-jobs/SKILL.md, name the same
// fields: change them together.
//
// The rules hold the CronJob alone. A Job that a project writes by hand, or with
// kubectl create job --from, is held by the namespace's Pod Security level and
// quota, as a Deployment is. No project's right to a CronJob comes from here
// either, since Kubernetes' own roles admin and edit have it.
ScheduledJobs: #Resources
if Cluster.providers.holosAPI.capabilities[Offer] != _|_ {
	ScheduledJobs: (#CapabilityAdmission & {
		capability: Offer
		contact:    Cluster.providers.holosAPI.capabilities[Offer].contact
		resources: [{group: "batch", resource: "cronjobs"}]
		rules: "cronjobs.batch": Rules
	}).out
}

let Offer = "scheduled-jobs"
let L = Cluster.scheduledJobs.limits
let JOB = "spec.jobTemplate.spec"
let POD = "\(JOB).template.spec"
let Pods = pods.#Restricted & {
	pod: POD
	// The two that Kubernetes takes in a Job.
	restart: ["Never", "OnFailure"]
}

// SCHEDULE is the CEL of the schedule, and Minutes that of its first field.
let SCHEDULE = "dyn(object).spec.?schedule.orValue('')"

// Form is what a schedule may look like. The API server checks the rest of it.
// It takes more than this: @every, which a restart of the controller moves, and
// more than one space between two fields. One minute of the first field is
// every one (* or ?), a number or a range, each with a step or without.
let Minute = "([*?]|[0-9]{1,2}(-[0-9]{1,2})?)(/[0-9]{1,4})?"
let Form = {
	name:   "^@(yearly|annually|monthly|weekly|daily|midnight|hourly)$"
	fields: "^\(Minute)(,\(Minute))*( [^[:space:]]+){4}$"
}

// Starts is how many minutes of an hour the first field names, as Kubernetes
// reads it: a number with a step and no end goes on to the end of the hour. The
// hours do not count, so a CronJob that runs in one hour of the day is held to the
// same number. The other fields cannot add a start.
//
// From the inside: f is what is before the step, in the parts of a range, and p the
// two sides of the slash. They give the first minute, the last and the step, r.
let Every = "f[0] in ['*', '?']"
let First = "\(Every) ? 0 : int(f[0])"
let Last = "\(Every) || (size(p) > 1 && size(f) == 1) ? 59 : int(f[size(f) - 1])"
let Step = "size(p) > 1 ? int(p[1]) : 1"
let Ranges = "\(SCHEDULE).split(' ')[0].split(',').map(e, [e.split('/')].map(p, [p[0].split('-')].map(f, [\(First), \(Last), \(Step)])[0])[0])"
let Starts = "[\(Ranges)].map(r, \(json.Marshal(list.Range(0, 60, 1))).filter(m, r.exists(p, m >= p[0] && m <= p[1] && (m - p[0]) % p[2] == 0)).size())[0]"

let Rules = #KindRules & {
	version: "v1"
	required: list.Concat([
		["spec.concurrencyPolicy", "\(JOB).activeDeadlineSeconds"],
		Pods.required,
	])
	allowed: list.Concat([
		[
			"spec.schedule",
			"spec.startingDeadlineSeconds",
			"spec.suspend",
			"spec.timeZone",
			"spec.jobTemplate.metadata.annotations",
			"spec.jobTemplate.metadata.labels",
			"\(JOB).ttlSecondsAfterFinished",
			"\(JOB).template.metadata.annotations",
			"\(JOB).template.metadata.labels",
			// Any of the project's own: Kubernetes finds no other. It writes the
			// older field too, with the same name.
			"\(POD).serviceAccountName",
			"\(POD).serviceAccount",
		],
		Pods.allowed,
	])
	refused: Pods.refused
	values: {
		// Allow, which Kubernetes fills in, would let runs pile up.
		"spec.concurrencyPolicy": ["Forbid", "Replace"]
		// What Kubernetes fills in.
		"\(POD).dnsPolicy": ["ClusterFirst"]
		"\(POD).schedulerName": ["default-scheduler"]
		Pods.values
	}
	most: {
		"spec.successfulJobsHistoryLimit": L.history
		"spec.failedJobsHistoryLimit":     L.history
		"\(JOB).activeDeadlineSeconds":    L.seconds
		"\(JOB).backoffLimit":             6
		"\(JOB).parallelism":              5
		"\(JOB).completions":              20
		Pods.most
	}
	annotations: "batch.kubernetes.io": []
	labels: "batch.kubernetes.io": []
	checks: list.Concat([[
		{
			expression: "\(SCHEDULE).matches('\(Form.name)') || \(SCHEDULE).matches('\(Form.fields)')"
			message:    "write spec.schedule as five fields with one space between them, such as 30 2 * * *, or as @hourly, @daily, @weekly, @monthly or @yearly"
		},
		{
			let STEP = div(60+L.startsPerHour-1, L.startsPerHour)
			expression: "!\(SCHEDULE).matches('\(Form.fields)') || \(Starts) <= \(L.startsPerHour)"
			message:    "spec.schedule may start it at most \(L.startsPerHour) times in an hour: write */\(STEP) or less often as the first field"
		},
	], Pods.checks])
}
