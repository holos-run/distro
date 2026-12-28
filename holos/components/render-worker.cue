package holos

import (
	"list"
	"strconv"
	"strings"
)

// RenderWorker is the render worker on the build cluster, shipyard (the
// Attested_Promotion planning project, the-render-worker-and-workflow-on-shipyard):
// a Temporal worker in a platform namespace, Promotion.worker.namespace,
// that renders a target cluster at a commit on main, or at the commit on main
// its site pins, with cmd/render and promotes it with cmd/promote, as the workflow promote-<cluster>
// (images/render-worker, docs/render-worker.md). The render-worker component
// renders it on a cluster that names it, with temporal and its pin.
//
// The promote worker is a plain Deployment, not a claim's WorkerDeployment:
// the worker controller runs workers only in claim namespaces, next to the
// claim's people, and this worker holds the cosign key and the push tokens
// of every target. It runs the workflow and every activity from its own
// image. The code of a commit runs only in a render Job, one per render,
// which the promote worker starts from the template below once promote
// check-source passed the commit: a new pod, with a new workspace, each
// target's candidates push token, no Temporal token and no Kubernetes API
// token, never on the promote worker's node. promote then checks every
// file the render pushed against the committed render.
//
// Its Temporal identity is a claim's workers' (#WorkerIdentity, Temporal
// Q17's one client): a confidential Client temporal-worker-<namespace>, in
// a group that holds the worker and write roles on its own Temporal
// namespace, named for its Kubernetes namespace (Temporal.platform), and
// a token refreshed into a Secret every 5 minutes, which only the promote
// worker mounts.
//
// The tokens and the key are made by hand and are not in git
// (docs/promotion-registry.md): the copies of each target's robots,
// <target>-candidates-render, <target>-candidates-promote and
// <target>-trusted-promote, and promote-worker-key. The namespace keeps
// them: Argo CD neither prunes nor deletes it, and owns none of them.
//
// A target in sites renders with a site directory (docs/sites.md), the
// repository sites names (the Private_Site_Overlay planning project,
// render-on-a-push-to-garage-site): the worker reads it with a read-only
// deploy key, the Secret site.key, made by hand like the tokens. A render
// Job clones it in an init container, the only container that mounts the
// key, beside the distro's clone, and cmd/render renders with --site-dir;
// promote checks the site commit and the site's values in the render
// against its own clone. The site pins the distro commit, in its file
// distro.commit, so a push to the site's main starts a render of each target
// that renders with it, through the same hook, with a webhook secret of its
// own, and a push to the distro starts one of the other targets alone.
RenderWorker: {
	namespace: Promotion.worker.namespace

	// version and image are the worker's, from the cluster's pin
	// (pins.renderWorker), built by the Publish images workflow
	// (docs/forks.md, Images).
	version?: string
	image?:   string
	let P = Cluster.pins.renderWorker
	if P != _|_ {
		version: P.version
		image:   "ghcr.io/holos-run/render-worker:\(P.version)@\(P.digest)"
	}

	// source is the distro's repository, whose main holds every commit the
	// worker renders and promotes: the garage's source, which promote's main-head gate reads
	// with git ls-remote.
	source: upstream.repoURL

	// targets are the clusters the worker renders and promotes, each a
	// cluster that promotes (Promotion.enabled there) and whose robots'
	// tokens are copied here by hand. A target's private root, from
	// ClusterRoots, is trusted for its Quay alone. The cluster the worker
	// runs on can be one: its Kargo then promotes the worker itself,
	// Temporal and Kargo like any other component
	// (docs/bootstrap-and-break-glass.md, The cluster that runs the worker).
	// The clusters are values, not the worker's: render-targets.cue sets
	// them.
	targets: [...string] | *[]

	// registries is each target's Quay host, which promote's --registry
	// names: the worker's, never the candidate's. render-targets.cue writes
	// them out, since a target need not be a cluster that this module
	// defines (docs/sites.md, A cluster the site owns). One it does define
	// has to have the host written here.
	registries: [string]: string
	registries: {for T in targets if clusters[T] != _|_ {(T): "quay.\(clusters[T].ingressDomain)"}}
	for T in targets {
		_targetHasRegistry: (T): registries[T] != _|_ & true
	}

	// sites are the targets that render with a site directory, each with
	// the repository of its site, an ssh:// URL git reads with site.key. A
	// site sets a cluster's own values in place of the module's example
	// defaults, and pins the distro commit the cluster renders with
	// (docs/sites.md, The distro commit a site pins). Every site is one
	// repository: one deploy key reads it. render-targets.cue sets them.
	sites: [T=string]: =~"^ssh://[^ ]+$"
	for T, _ in sites {
		_siteIsTarget: (T): list.Contains(targets, T) & true
	}
	let SiteURLs = [for U, _ in {for _, U in sites {(U): true}} {U}]
	_oneSite: len(SiteURLs) <= 1 & true

	// readsSites is whether the pinned image reads sites: 0.4.0 and later.
	// An older image would run the render Job's site container with no
	// arguments, so the site wiring below waits for the pin.
	readsSites: bool | *false
	if version != _|_ {
		let V = strings.Split(version, ".")
		readsSites: strconv.Atoi(V[0])*1000000+strconv.Atoi(V[1])*1000 >= 4000
	}

	// renderSites is sites once the image reads them, and empty before.
	renderSites: {if readsSites {sites}}

	// site is the site repository's read credential and GitHub's host keys.
	site: {
		if len(SiteURLs) > 0 {
			url: SiteURLs[0]
			// repository is url's owner/name, whose pushes the hook takes.
			repository: strings.TrimSuffix(strings.TrimPrefix(url, "ssh://git@github.com/"), ".git")
		}

		// key is a Secret of type kubernetes.io/ssh-auth, made by hand,
		// never in git: the private half of a read-only deploy key of the
		// site's repository alone (docs/render-worker.md, The site).
		key: {
			name: "garage-site-read"
			key:  "ssh-privatekey"
		}
		// knownHosts is the ConfigMap of GitHub's SSH host keys, as
		// https://api.github.com/meta lists them, so ssh checks the host
		// against these alone.
		knownHosts: "render-worker-known-hosts"
		githubHostKeys: [
			"github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl",
			"github.com ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBEmKSENjQEezOmxkZMy7opKgwFB9nkt5YRrYMjNuG5N87uRgg6CLrbo5wAdT/y6v0mKV0U2w0WZ2YB/++Tpockg=",
			"github.com ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABgQCj7ndNxQowgcQnjshcLrqPEiiphnt+VTTvDP6mHBL9j1aNUkY4Ue1gvwnGLVlOhGeYrnZaMgRK6+PKCUXaDbC7qtbW8gIkhL7aGCsOr/C56SJMy/BCZfxd1nWzAOxSDPgVsmerOBYfNqltV9/hWCqBywINIR+5dIg6JTJ72pcEpEjcYgXkE2YEFXV1JHnsKgbLWNlhScqb2UmyRkQyytRLtL+38TGxkxCflmO+5Z8CSSNY7GidjMIZ7Q4zMjA2n1nGrlTDkzwDCsw+wqFPGQA179cnfGWOWRVruj16z6XyvxvjJwbz0wQZ75XK5tKSb7FNyeIEs4TT4jk+S4dhPeAUC5y+bDYirYgM4GC7uEnztnZyaVWQ7B381AK4Qdrwt51ZqExKbQpTUNn+EjqoTwvqNj4kqx5QUCI0ThS/YkOxJCXmPUWZbhjpCg56i+2aB6CmK2JGhn57K5mj0MNdBXA4/WnwH6XoPWJzK5Nyu2zB3nAZp+S5hpQs+p1vN1/wsjk=",
		]
	}

	// temporal is the worker's Temporal identity and namespace, a claim's
	// in shape, with its group under /platform rather than /projects.
	temporal: Temporal.#Claim & {
		name: namespace
		worker: group: path: "platform/render/temporal/workers"
	}

	// promote is the worker: the workflow, check-source, the render Jobs
	// and promote.
	promote: {
		name: "render-worker-promote"
		// Each target's candidates read robot and trusted push robot.
		robots: [for T in targets for R in ["candidates-promote", "trusted-promote"] {"\(T)-\(R)"}]
		// The cosign key, made by cosign generate-key-pair k8s://.
		key: "promote-worker-key"

		// github is the GitHub token the pins gate reads attestations with,
		// for GitHub's higher rate limit alone: the attestations are public,
		// and without a token GitHub takes 60 calls an hour from the
		// cluster's address, which about three pushes to main spend. It is a
		// token of a GitHub App of its own, installed on every repository of
		// the organization, so an image published from another one needs no
		// change here. It may read attestations and nothing else.
		//
		// The App's Secret, appSecret, is in the platform's management
		// namespace (SecretsManager.platform), made by hand with the keys
		// appId, installationId and privateKey (docs/render-worker.md,
		// Making the GitHub App's Secret). A GithubAccessToken generator
		// there mints the token every refresh into minted, and a scoped
		// store copies it into the worker's namespace as secret, every
		// copyRefresh. A token lives an hour, so the copy is never more than
		// refresh plus copyRefresh old. The private key never leaves the
		// management namespace, and a render Job gets neither.
		github: {
			appSecret:   "render-worker-github-app"
			minted:      "render-worker-github-token"
			secret:      "render-worker-github"
			key:         "token"
			store:       "render-worker-github"
			refresh:     "30m"
			copyRefresh: "5m"
			permissions: {
				attestations: "read"
				metadata:     "read"
			}
		}
		resources: {
			requests: {cpu: "200m", memory: "256Mi"}
			limits: memory: "2Gi"
		}
	}

	// render is a render Job's pod: the commit's own cmd/render.
	render: {
		name: "render-worker-render"
		// Each target's candidates push robot.
		robots: [for T in targets {"\(T)-candidates-render"}]
		// The memory request is what a render uses at its peak, 3 to 4 GiB,
		// so the scheduler never puts on a node more renders than it has
		// memory for: with 1Gi, four went to one 16 GiB node, which ran out
		// and stopped answering (2026-12-22). The limit leaves room for a
		// module that grows: at 6Gi most renders were killed (2026-12-25),
		// and a killed Job says only that it failed with no message.
		resources: {
			requests: {cpu: "1", memory: "4Gi"}
			limits: memory: "10Gi"
		}
		// A render that runs longer is killed, its pod with it.
		deadline: 2400
	}

	// hook is the receiver of GitHub's push webhook for source
	// (render-worker hook; interview Q5, Q5a and Q20), which asks the
	// workflow of each target that repository decides for the heads. It runs in a namespace of its own,
	// beside the worker's, so the one pod that takes requests from outside
	// shares a namespace with none of the worker's tokens or its key, and
	// its route on the ingress gateway's https listener admits nothing of
	// the worker's.
	//
	// Its Temporal identity is its own: the Client temporal-hook-<namespace>,
	// in the group /platform/render/temporal/hook, which holds the write
	// role on the worker's Temporal namespace, the least role upstream's
	// authorizer lets signal-with-start. Upstream's write includes all the
	// worker role may do, so the distro's Temporal server denies a client
	// whose ID begins temporal-hook- every call but the health checks and
	// SignalWithStartWorkflowExecution (images/temporal-server/authorizer.go;
	// docs/render-worker.md, The push webhook).
	//
	// Its egress is DNS and the ingress gateway on 443 for the TLS server
	// name of Temporal's frontend alone, which Cilium's proxy checks.
	//
	// Its webhook secrets are made by hand, never in git, and set on the
	// repositories' webhooks: secret for the distro's, and for the site's,
	// a Secret of its own (sites below), so the hook knows a delivery's
	// repository by the secret that signed it, and a push to the site's
	// main asks only the targets that render with it for the heads.
	hook: {
		name:      "render-hook"
		namespace: "\(RenderWorker.namespace)-hook"
		// host is its name on the gateway, on a cluster that takes the
		// worker. A public name reaches it only through a proxy outside the
		// distro that rewrites Host to it.
		if Takes["render-worker"] {
			host: IngressGateway.hosts["render-worker"]
		}
		port: 8080
		// repository is source's owner/name, whose pushes to main count.
		repository: strings.TrimSuffix(strings.TrimPrefix(source, "https://github.com/"), ".git")
		secret: {
			name: "render-hook-github"
			key:  "secret"
		}
		// sites is the site's repository, its webhook's secret, and the
		// targets that render with it.
		sites: [...{repository: string, secret: {name: string, key: string}, clusters: [...string]}]
		sites: [if len(renderSites) > 0 {
			repository: site.repository
			secret: {
				name: "render-hook-site"
				key:  "secret"
			}
			clusters: [for T, _ in renderSites {T}]
		}]
		temporal: Temporal.#Claim & {
			name: RenderWorker.namespace
			worker: {
				client: "temporal-hook-\(name)"
				group: {
					path:     "platform/render/temporal/hook"
					resource: "\(name)-temporal-hook"
				}
				permissions: ["\(name):write"]
				store: "temporal-hook"
			}
			token: secret: "\(name)-hook-temporal-token"
		}
		resources: {
			requests: {cpu: "10m", memory: "32Mi"}
			limits: memory: "128Mi"
		}
	}

	// roots is the ConfigMap of the targets' private roots, and job the
	// ConfigMap of the render Job's template.
	roots: "render-worker-roots"
	job:   "render-worker-job"

	// egress is what each pod may reach, by name, on 443: GitHub for the
	// clone and main's head, each target's Quay, and for promote the GitHub
	// API, ghcr.io and the attestation store verify-pins reads and the
	// Sigstore TUF roots gh verifies with; for a render, Go's module proxy,
	// the Cloud Storage host it redirects some module zips to, and the
	// checksum database. With a site, a render also reaches Quay.io, for the
	// CUE modules the site pins (moduleNames). Temporal's frontend, the ingress gateway, and
	// the Kubernetes API are reached by identity, not by name. With a site,
	// both reach GitHub on 22 too, for git over ssh with the deploy key:
	// sshNames.
	egress: {
		sshNames: [if len(renderSites) > 0 {"github.com"}]
		// moduleNames are Quay.io, where cmd/render gets the CUE modules that
		// a site pins (docs/sites.md, The CUE modules a site pins), and the
		// hosts it redirects a download to, cdn01 to cdn06, any of which it
		// may choose. Nothing trusts what they serve: cmd/render checks each
		// module's signature first.
		moduleNames: [if len(renderSites) > 0 for H in ["", "cdn01.", "cdn02.", "cdn03.", "cdn04.", "cdn05.", "cdn06."] {"\(H)quay.io"}]
		let Quays = [for T in targets {registries[T]}]
		promote: list.Concat([Quays, [
			"github.com",
			"api.github.com",
			"ghcr.io",
			"pkg-containers.githubusercontent.com",
			"tmaproduction.blob.core.windows.net",
			"tuf-repo-cdn.sigstore.dev",
			"tuf-repo.github.com",
		]])
		render: list.Concat([Quays, [
			"github.com",
			"proxy.golang.org",
			"storage.googleapis.com",
			"sum.golang.org",
		], moduleNames])
	}
}

// The clusters that this cluster's worker renders, where it runs one.
if renderWorkers[Cluster.name] != _|_ {
	RenderWorker: renderWorkers[Cluster.name]
}
