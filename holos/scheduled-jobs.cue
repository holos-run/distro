@extern(embed)
package holos

// _ScheduledJobs is what the capability scheduled-jobs is, on every cluster that
// offers it: Kubernetes' own CronJob, which a project writes itself
// (docs/upstream-kinds.md). It has the words that people and Claude read, and the
// kind. A cluster adds who may use it (providers.holosAPI.capabilities,
// clusters.cue). What a project may write in it is in
// components/provides-labels/scheduled-jobs.cue: change the instructions with it.
//
// It has no list and no form: the platform broker, which would read the objects
// for the Holos console, takes no kind of Kubernetes itself.
_ScheduledJobs: {
	displayName: "Scheduled jobs"
	description: "Run a container at set times, such as a report each night, with Kubernetes' own CronJob."
	category:    "apps"

	instructions: _ @embed(file=scheduled-jobs/SKILL.md, type=text)

	resources: [{group: "batch", resource: "cronjobs"}]
}
