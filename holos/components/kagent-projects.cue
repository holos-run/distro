package holos

import (
	"encoding/json"
	"list"
)

// Kagent.projects lets an owner of a project turn agents on, in the console and
// with no change in Git (the Agents_With_Kagent planning project,
// docs/project-agents.md). It holds for a project that is claimed in Git and for one
// that is claimed in the console.
//
// kagent's controller needs four things in a project: rights there, a worker
// pool, a harness, and the project on the list that it follows. They are in the kit
// of the capability agents, which capabilities-projects puts in place in this
// order (Capabilities.projects):
//
//   - The RoleBinding of role to the controller, in the project. The controller
//     has no such right on the whole cluster. The binding stays, when the project
//     goes, until the last Agent and the last SandboxTemplate are gone, since the
//     controller takes its finalizers off them.
//   - The placeholder WorkerPool, which a Harness names, and the project's own
//     worker pool in ate-workers, as a claim's (Kagent.pools). Its class and its
//     size are the cluster's (agents.workers, clusters.cue).
//   - On a cluster that takes metrics and traces, the EgressPolicy by which its
//     agents send them (Kagent.telemetry).
//   - The Harness of each entry of the platform's list that the project may use
//     (Harnesses). A project claimed in Git that opts in with kagent: true has all
//     of these from Git already (Kagent.claims), so the kit leaves it out.
//   - The entry in listConfigMap: the project, with the groups whose members may
//     change its agents, its owners and its editors, and the group that may only
//     talk to them, its viewers (pins.kagent.viewers). The controller reads the list
//     again when it changes, without a restart, and adds the groups to its
//     authorizer (pins.kagent.liveNamespaces). A released project stays on the
//     list with no groups.
//
// role is what the controller may do in such a project. Unlike in a claim that
// opts in in Git, its page writes the kinds of the capability alone, and no
// Secret and no ConfigMap.
Kagent: {
	projects: {
		let Pins = Cluster.pins.kagent

		// enabled is whether the cluster names the workers of such projects.
		enabled: Takes.kagent && Cluster.agents != _|_

		capability:    "agents"
		role:          "\(Kagent.release)-controller-project"
		listConfigMap: "\(Kagent.release)-namespaces"
		// kinds are the kinds of the capability that kagent's page writes too. A Harness
		// is the third (written): it runs an image, so a person writes it with their own
		// rights, and not with the controller's. So is a RemoteMCPServer, which says where
		// an agent sends a token.
		kinds: {
			group:   "api.kagent.dev"
			version: "v1alpha3"
			resources: ["agents", "agenttemplates"]
			written: [for R in resources {R}, "harnesses", "remotemcpservers"]
		}

		if enabled {
			_needs: "a kagent that follows the list, the authorizer and the program that sets up a project"
			let Follows = [if Pins.liveNamespaces != _|_ {Pins.liveNamespaces}, false][0]
			if !Follows || !Kagent.authorization.enabled || !Capabilities.projects.enabled {
				_needs: "cluster \(Cluster.name) sets agents.workers (clusters.cue), which needs pins.kagent.liveNamespaces, pins.kagent.authorizer and pins.capabilities.projects (pins/\(Cluster.name).cue)"
			}

			// The admission rule holds everyone who writes an Agent, so a claim that
			// opts in in Git needs the capability too.
			let Offer = Cluster.providers.holosAPI.capabilities[capability]
			let Off = [
				for C in Kagent.claims
				let MAY = Offer.access == "Open" || (Offer.access == "Limited" && list.Contains([if Offer.access == "Limited" for P in Offer.projects {P}], C))
				let ON = Offer.enabledByDefault || list.Contains([if !Offer.enabledByDefault for P in Offer.enabledProjects {P}], C)
				if !MAY || !ON {C},
			]
			_claimsMayUseIt: "every claim with kagent: true may use the capability"
			if len(Off) > 0 {
				_claimsMayUseIt: "the claims \(json.Marshal(Off)) of cluster \(Cluster.name) have kagent: true, and the capability \(capability) is not available to them and enabled for them (providers.holosAPI.capabilities, clusters.cue)"
			}
		}
	}
}

// The rules of the kinds (components/kagent/agents.cue) are where projects.enabled is.
// A cluster that offers the capability without them would let a claim sync the kinds
// with no rule (#ProjectKinds).
Kagent: projects: _offered: "the capability agents is offered only with its rules"
if !Kagent.projects.enabled && Takes.kagent if Cluster.providers.holosAPI.capabilities[Kagent.projects.capability] != _|_ {
	Kagent: projects: _offered: "cluster \(Cluster.name) offers the capability \(Kagent.projects.capability) and does not set agents.workers, without which it has no rules (clusters.cue)"
}

// Argo CD may write them in a project of the console too, from a repository of the
// project's (GitKinds), since the rules hold it as they hold a person. They are no
// contract kinds (Contracts): an editor writes an agent as an owner does.
if Kagent.projects.enabled {
	for KIND, R in {Agent: "agents", AgentTemplate: "agenttemplates", Harness: "harnesses", RemoteMCPServer: "remotemcpservers"} {
		GitKinds: "\(Kagent.projects.kinds.group)/\(R)": {group: Kagent.projects.kinds.group, resource: R, kind: KIND}
	}
	if ModelConfigs.enabled {
		GitKinds: "\(ModelConfigs.resource.group)/\(ModelConfigs.resource.resource)": {ModelConfigs.resource, kind: "ModelConfig"}
	}
}

if Kagent.projects.enabled {
	Capabilities: projects: kits: (Kagent.projects.capability): {
		let K = Kagent
		let P = K.projects
		let W = Cluster.agents.workers
		let Project = "$(project)"
		let Labels = {"holos.run/project": Project}
		let Pool = {
			gvisor:  Substrate.workerPool
			microvm: Substrate.microvm.workerPool
		}[W.sandboxClass]
		let Workers = {
			replicas: int
			out: {
				resource: "workerpools"
				object: {
					apiVersion: "ate.dev/v1"
					kind:       "WorkerPool"
					metadata: {
						name:      "\(W.sandboxClass)-\(Project)"
						namespace: Pool.namespace
						labels: Labels & {
							"kagent.dev/worker-pool-name":      K.placeholderName
							"kagent.dev/worker-pool-namespace": Project
						}
					}
					spec: {
						for F, V in Pool.spec if F != "replicas" {(F): V}
						"replicas": replicas
					}
				}
			}
		}

		except: K.claims
		objects: list.Concat([[{
			resource: "rolebindings"
			object: {
				metadata: {
					name:   K.controller.serviceAccount
					labels: Labels
				}
				roleRef: name: P.role
				subjects: [{name: K.controller.serviceAccount, namespace: K.namespace}]
			}
		}, {
			resource: "workerpools"
			object: {
				apiVersion: "ate.dev/v1"
				kind:       "WorkerPool"
				metadata: {
					name:      K.placeholderName
					namespace: Project
					labels:    Labels
				}
				spec: {
					replicas:       0
					workerImage:    Pool.spec.workerImage
					sandboxClasses: Pool.spec.sandboxClasses
					if W.sandboxClass == Substrate.microvm.sandboxClass {
						template: nodeSelector: Pool.spec.template.nodeSelector
					}
				}
			}
		}, {
			(Workers & {replicas: W.count}).out
			except: [for N, _ in W.projects {N}]
		}],
			[for N, COUNT in W.projects {
				(Workers & {replicas: COUNT}).out
				projects: [N]
			}],
			[if K.telemetry.enabled {
				resource: "egresspolicies"
				object: {
					apiVersion: "\(P.kinds.group)/\(P.kinds.version)"
					kind:       "EgressPolicy"
					(K.telemetry.#Policy & {project: Project}).out
				}
			}],
			[for _, E in Harnesses.entries if E.enabled {
				resource: "harnesses"
				object: {
					apiVersion: "\(P.kinds.group)/\(P.kinds.version)"
					kind:       "Harness"
					(K.#HarnessObject & {entry: E, project: Project}).out
				}
				if (E.projects & string) == _|_ {
					projects: E.projects
				}
			}],
		])
		last: [for KIND, R in {Agent: "agents", SandboxTemplate: "sandboxtemplates"} {
			apiVersion: "\(P.kinds.group)/\(P.kinds.version)"
			kind:       KIND
			resource:   R
		}]
		"list": {
			namespace: K.namespace
			name:      P.listConfigMap
			key:       "namespaces.yaml"
			field:     "namespaces"
			value: (K.#Grants & {project: Project}).out
			released: []
		}
	}
}
