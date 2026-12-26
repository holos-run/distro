package holos

import "strings"

// Capabilities.signer is the program capabilities-signer of holos-run/capabilities, and
// what the platform checks in each pull request to a production project before an image of
// it may run (docs/production-images.md).
//
//   - The worker of the platform's own Temporal (Capabilities.worker) finds the open pull
//     requests, runs one workflow for each commit, and writes the commit status. It holds
//     no key. The signer is a second worker, with one step: it runs every check by itself
//     and signs each image that passes, in the project's own Quay organization.
//   - namespace is the signer's own, since it alone holds the signing key. Its name starts
//     with the prefix that no project may take (Projects.reserved).
//   - key is the Secret with the key pair, which a platform owner makes by hand
//     (cosign generate-key-pair). The public half is in Git (ImageSigningKeys), with the
//     old ones.
//   - temporal is its identity on the server, one apart from the other worker's. The
//     server lets nobody poll without the role write, with which one can start work too.
//     So the signer believes nothing that a step gives it but the name of a commit.
//   - projects are the claims that are production from a repository. Each one's
//     Organization makes the robot in robot for it, whose login goes to the signer's
//     namespace as the Secret login.prefix and the project's name (components/project).
//     A project of the console has no organization in Quay yet.
//     A second robot, in reader, only reads. Its login is for Kyverno.
//   - tokens are two Secrets with a token of the GitHub App for each repository, which
//     capabilities-repositories writes. Git makes both empty. status is the worker's and
//     may write a status and a comment. check is the signer's and only reads.
//   - attestation is the type of what the signer says of an image.
//   - settings is the file that both programs read. fields are its table of where each
//     kind names an image. A kind that is marked for Git and has no entry fails the
//     render (components/console-project-root/production.cue), and one that names no
//     image has an empty entry.
Capabilities: {
	let Enabled = Capabilities.enabled
	let Registry = Capabilities.registry
	signer: {
		enabled: [if Enabled {Cluster.pins.capabilities.signer != _|_}, false][0]

		name:      "capabilities-signer"
		namespace: "\(Brand.slug)-image-signer"
		labels: app: name
		status:      "holos/production"
		attestation: "https://holos.run/attestations/production/v1"

		key: {
			secret: "image-signing-key"
			dir:    "/var/run/capabilities/signing-key"
		}
		robot: "image_signer"
		login: prefix: "quay-"
		login: #Of: {
			project: string
			name:    "\(login.prefix)\(project)"
		}

		// reader is the login that only reads, which each project's Organization puts in
		// Kyverno's namespace for the policy that asks for the signature
		// (components/console-project-root/signed_images.cue).
		reader: {
			robot:     "image_reader"
			namespace: Kyverno.namespace
			prefix:    "images-"
			#Of: {
				project: string
				name:    "\(reader.prefix)\(project)"
			}
		}
		projects: {
			if enabled for NAME, P in clusterProjects[Cluster.name] if P.production != _|_ if P.production.repository != _|_ {(NAME): true}
		}

		tokens: {
			status: {
				name:      "capabilities-status-tokens"
				namespace: Temporal.previews.name
				dir:       "/var/run/capabilities/status-tokens"
			}
			check: {
				name:      "capabilities-check-tokens"
				namespace: signer.namespace
				dir:       "/var/run/capabilities/check-tokens"
			}
		}

		file: {
			name: "image-check"
			dir:  "/etc/capabilities/image-check"
			key:  "settings.json"
		}

		temporal: Temporal.#Claim & {
			name: Temporal.previews.name
			worker: {
				client: "temporal-signer-\(name)"
				group: {
					path:     "platform/previews/temporal/signer"
					resource: "\(name)-temporal-signer"
				}
				permissions: ["\(name):worker", "\(name):write"]
				store: "temporal-signer"
			}
			token: secret: "\(name)-signer-temporal-token"
		}

		// egress is what the signer reaches outside the cluster, on 443: GitHub's API, and
		// GitHub's registry with the host that it sends a blob from.
		egress: ["api.github.com", "ghcr.io", "pkg-containers.githubusercontent.com"]

		// ages is where the scanner's database says how old each source is.
		ages: {
			service: "\(Clair.database.cluster)-metrics"
			port:    9187
			url:     "http://\(service).\(Clair.namespace).svc.cluster.local:\(port)/metrics"
		}

		fields: [GROUP_KIND=string]: {
			images?: [_, ...] & [...string]
			pods?: [_, ...] & [...string]
		}
		fields: {
			let Pod = {pods: ["spec.template.spec"]}
			"apps/Deployment": Pod
			"batch/CronJob": {pods: ["spec.jobTemplate.spec.template.spec"]}
			"temporal.io/WorkerDeployment": Pod
			"\(Capabilities.group)/Workload": Pod & {images: ["spec.containers[].image"]}
			"api.kagent.dev/Harness": images: ["spec.workload.image"]
			"api.kagent.dev/Agent": images: ["spec.template.inline.skills[].source.oci", "spec.template.inline.plugins[].source.oci"]
			"api.kagent.dev/AgentTemplate": images: ["spec.skills[].source.oci", "spec.plugins[].source.oci"]

			// The platform's own images run what each of these asks for.
			for K in ["Service", "ConfigMap", "ServiceAccount"] {"/\(K)": {}}
			for K in ["Database", "Cache", "Bucket", "SearchIndex", "ModelAccess", "TemporalNamespace"] {"\(Capabilities.group)/\(K)": {}}
			"api.kagent.dev/ModelConfig": {}
			"console.holos.run/HolosAgent": {}
			for K in ["ServiceMonitor", "PodMonitor", "PrometheusRule", "AlertmanagerConfig"] {"monitoring.coreos.com/\(K)": {}}

			"perses.dev/PersesDashboard": {}
			"security.istio.io/AuthorizationPolicy": {}
			// The rules of the capability postgres let a Cluster name no image but the
			// platform's (components/cloudnative-pg/postgres.cue).
			for K in ["Cluster", "DatabaseRole"] {"postgresql.cnpg.io/\(K)": {}}
		}

		if enabled {
			let P = Cluster.pins.capabilities.signer
			let C = Cluster.imageCheck
			let K = ImageSigningKeys[Cluster.name]
			image: "\(Quay.host)/\(Registry.org)/\(Registry.repositories.signer):\(P.version)@\(P.digest)"

			settings: {
				cluster:  Cluster.name
				source:   Production.annotation
				"status": status
				app:      C.app
				registry: Quay.host
				contact:  C.contact
				kinds: [for GK, F in fields {
					let S = strings.Split(GK, "/")
					group: S[0]
					kind:  S[1]
					F
				}]
				origin: {
					annotation: "holos.run/image-source"
					registries: ["ghcr.io"]
					others: C.others
					// Not pull_request, whose workflow the pull request itself brings.
					triggers: ["push", "schedule", "workflow_dispatch"]
				}
				scan: {
					severities: ["High", "Critical"]
					unknown: C.unknown
					// The ID in os-release of each source that has a distribution. An image of
					// another one is refused, since its scan would find nothing.
					distributions: [for S in Cluster.clair.sources if {alpine: 1, debian: 1, ubuntu: 1}[S] != _|_ {S}]
					data:       ages.url
					metric:     Clair.metric
					sources:    Cluster.clair.sources
					maxAgeDays: Cluster.clair.maxAgeDays
				}
				keys: [K.current, for _, R in K.retired {R}]
			}
		}
	}
}
