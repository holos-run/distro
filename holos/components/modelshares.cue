package holos

import (
	"encoding/json"
	"list"
	"strconv"
	"strings"
)

// ModelShares are the shares that a project's owners give its apps and agents of what
// the project may spend on models in a day (ModelBudgets; the Model_Use_Within_Bounds
// planning project, the-cluster-holds-the-owners-split; docs/project-capabilities.md).
//
//   - The budget of the project is in this repository, and its owners cannot change it. A
//     share is a limit on one app, and not a reserve: a share above the budget does
//     nothing, the shares may add up to more than it, and an app without one is held by
//     the budget alone.
//   - The platform broker writes the shares to the root of the project (field), from the
//     record that it writes approvedHosts from and under the same revision, and KRO to an
//     annotation of the project's namespace. Of a project claimed in Git, the broker
//     writes the annotation. HolosBroker.choicesGuard lets nobody else write it.
//   - capabilities-controller joins the two, and writes the file of the service that
//     counts (ModelBudgets.written).
ModelShares: {
	// enabled is whether the cluster's broker takes shares, which it does from 0.33.0,
	// and the cluster counts what the projects spend.
	enabled: HolosBroker.enabled && ModelBudgets.enabled && (strconv.Atoi(V[0]) > 0 || strconv.Atoi(V[1]) >= 33)
	let V = strings.Split(HolosBroker.version, ".")

	// kept is whether the roots and the namespaces hold the shares, and the policies
	// guard them. It does not follow the broker's version, as Stops.kept does not: KRO
	// refuses a definition that drops a field.
	kept: enabled || Capabilities.projects.enabled

	// kinds are the kinds whose name the model gateway knows for a call
	// (AgentGateway). The broker takes a share of these alone, since another one would
	// limit nothing. Without caller-lookup the gateway knows no agent.
	kinds: {
		Workload: true
		if CallerLookup.enabled {Agent: true}
	}

	// field is the field of a ProjectRoot, and annotation the one of the namespace. max
	// is the most that a project has. pattern is one share, the kind and the name of the
	// app and the dollars for a day, such as Agent/helper/2.50. A comma in one would make
	// two of it in the annotation.
	field:      "modelShares"
	annotation: "holos.run/model-shares"
	max:        50
	pattern:    "^[A-Z][A-Za-z0-9]{0,62}/[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?/(0|[1-9][0-9]{0,4})[.][0-9]{2}$"

	// env is what the broker reads.
	env: {
		if enabled {
			HOLOS_BROKER_MODEL_SHARE_KINDS: strings.Join(list.SortStrings([for K, _ in kinds {K}]), ",")
		}
	}

	// role is the ClusterRole by which capabilities-controller lists the namespaces.
	role: "\(Capabilities.controller.name)-model-shares"

	// budgets is the file that capabilities-controller reads: the budgets, and where it
	// writes them with the shares.
	budgets: {
		key: "budgets.json"
		data: json.Marshal({
			domain:         ModelBudgets.domain
			unitsPerDollar: ModelBudgets.unitsPerDollar
			projects:       ModelBudgets.projects
			configMap:      ModelBudgets.written
		})
	}
}
