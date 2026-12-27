// Package pins is every cluster's versions: one file per cluster, which holds
// the version and digest of everything the platform renders into it. A cluster's
// file is the only place its versions are, so a bump edits the file of the
// cluster it names and moves no other (README.md, Versions).
//
//	// holos/pins/my-cluster.cue
//	package pins
//
//	pins: "my-cluster": {
//		cilium: version: "1.20.4"
//		...
//	}
//
// A component reads its own cluster's as Cluster.pins. Only versions are here:
// the names, ports, policies and values of a component are its own and shared
// by every cluster, and so is why it pins what it does, where that holds on any
// cluster. A file says what holds on its cluster alone.
//
// No pin has a default, and none is shared, though the files repeat each other:
// a default or a shared value is one edit that moves every cluster, which is
// what these files are for not doing.
//
// It is a package of its own, beside projects/, for the reason that one is: CUE
// loads only the root-level holos/*.cue files of package holos as ancestors of
// a component, so clusters.cue imports this package and gives each cluster its
// entry.
package pins

import (
	"regexp"
	"strconv"
	"strings"
)

// #Digest is an image or chart digest, the index digest where there is one.
#Digest: =~"^sha256:[0-9a-f]{64}$"

// #Commit is a full commit, never a branch or a tag (docs/forks.md).
#Commit: =~"^[0-9a-f]{40}$"

// #Version is a version as the thing it pins writes it, with its v or without.
// No @ gets past, so a digest has its own field.
#Version: =~"^[0-9A-Za-z][0-9A-Za-z._-]*$"

// #Image is an image's tag, kept for the reader, and the digest that is pulled.
// Its repository is the component's.
#Image: {
	version: #Version
	digest:  #Digest
}

// #Pins is one cluster's versions. It is closed and every pin is required, on a
// cluster that does not take the component too, so one that is missing or
// misspelt fails cue vet with the cluster and the pin in the message:
// pinned."estuary.cilium.version". A pin only some clusters have, such as the digest
// of an image a newer Substrate commit adds, is an optional field until every
// cluster has it, and the component reads it only where it is set.
#Pins: {
	// agentgateway is the model gateway's image, cr.agentgateway.dev/agentgateway,
	// by its index digest (components/agentgateway.cue). Optional, as only a cluster
	// that names agentgateway pins it (clusters.cue).
	agentgateway?: #Image

	// callerLookup is the image of caller-lookup, which says which app or agent is
	// behind an actor's token, in the capabilities' organization of the cluster's
	// own Quay (Capabilities.registry): its tag is the commit of
	// holos-run/capabilities. Optional, as only a cluster that names the component
	// pins it (clusters.cue).
	callerLookup?: #Image

	// modelBudgets are the images of model-budgets, which counts what each project
	// spends on models (components/modelbudgets.cue): the program's own, in the
	// capabilities' organization of the cluster's own Quay, whose tag is the commit of
	// holos-run/capabilities, Envoy's rate limit service, which has no releases and whose tag is its
	// commit, and Valkey. The cluster needs a capabilities.controller of 323a406 or later,
	// which writes the budgets. Optional, as only a cluster that names the component pins it
	// (clusters.cue).
	modelBudgets?: {
		#Image
		ratelimit: #Image
		valkey:    #Image
	}

	// approverPolicy is the chart's version and its image's.
	approverPolicy: #Image

	// argocd is Argo CD's: chart is argo-helm's, version and digest the image
	// the chart runs, and redis the chart's Redis.
	argocd: {
		#Image
		chart: #Version
		redis: #Image
	}

	// cephCSI is the chart's version, the driver's, and its image's digest.
	cephCSI: #Image

	// certManager is the chart's version, the images', and their digests.
	certManager: {
		version: #Version
		digests: {
			controller: #Digest
			cainjector: #Digest
			webhook:    #Digest
		}
	}

	// cilium is the chart's version, the agent's.
	cilium: version: #Version

	// cloudNativePG is the chart's version, which is not the operator's, and,
	// on a cluster that offers the capability postgres, the tag of the server's
	// image that a project's Cluster gets (Postgres, components/cloudnative-pg/postgres.cue).
	cloudNativePG: {
		chart:       #Version
		postgresql?: #Version
	}

	// coder is upstream Coder's Community edition, which the coder component
	// runs (components/coder.cue) and Holos neither builds nor redistributes:
	// version is Coder's release, without its v, and digest the index digest
	// of ghcr.io/coder/coder:v<version>; postgresql is the tag of its
	// database's image. workspace are the images of an OnyxWorkspace's pod:
	// dev is Onyx's own dev container, onyxdotapp/onyx-devcontainer, by the
	// index digest the fork's .devcontainer/devcontainer.json pins, which
	// names no tag; the rest are its sidecars, each a tag kept for the reader
	// and its index digest. Optional, as only a cluster that names coder pins
	// it, and cue vet refuses one that names it without this pin
	// (clusters.cue).
	coder?: {
		#Image
		postgresql: #Version
		workspace: {
			dev: digest: #Digest
			postgres:   #Image
			valkey:     #Image
			opensearch: #Image
			model:      #Image
		}
	}

	// coredns is CoreDNS: chart is its chart, and version and digest the image.
	coredns: {
		#Image
		chart: #Version
	}

	// externalSecrets is the chart's version, the operator's.
	externalSecrets: version: #Version

	// gatewayAPI is the release whose CRDs components/gateway-api vendors.
	gatewayAPI: version: #Version

	// hello is the whoami image's.
	hello: #Image

	// holosAgent is the release of holos-run/agent, without its v, whose
	// ResourceGraphDefinition of the HolosAgent kind the holos-agent
	// component installs (components/holos-agent.cue), vendored from the
	// release's holos-agent-rgd.yaml in
	// components/holos-agent/vendor/<version>/. The definition pins the
	// agent's image by digest, so the version is the whole pin. Optional, as
	// only a cluster that names the component pins it, and cue vet refuses
	// one that names it without this pin (clusters.cue).
	holosAgent?: version: #Version

	// holosBroker is the release of holos-run/agent, without its v, whose
	// broker image the holos-broker component runs (components/holos-broker.cue),
	// and that image's digest, as the release's holos-broker.yaml and its notes
	// give it. Optional, as only a cluster that names the component pins it,
	// and cue vet refuses one that names it without this pin (clusters.cue).
	holosBroker?: #Image

	// holosAuthenticator and holosController are the releases the platform
	// authenticator and the platform controller run, and whose CRDs their
	// components vendor: holosController holos-run/controller's, at tag
	// v<version>, and holosAuthenticator the release
	// components/holos-authenticator.cue describes.
	//
	// groupGrantsOnly and atespacesOnly are the second of the two releases of
	// a move to objects of each claim's own (the Claim_Records_On_KRO
	// planning project, the-shared-entries-and-the-hook-job-removed). The
	// first is the version: from holosAuthenticator 0.23.0 each claim renders
	// a GroupGrant and an impersonator ClusterRole of its own, and from
	// holosController 0.25.0 an Atespace, beside the entries in the shared
	// objects and the hook Job, which stay. Once those are verified on the
	// cluster, the second takes the claims' entries out of the Backend's
	// groupMapping.anyOf and the impersonator's resourceNames
	// (groupGrantsOnly), and the atespace hook Job out of each claim's render
	// (atespacesOnly). Set each in a change of its own after its version has
	// synced: in one change with the version the shared entry could leave
	// before the claim's own object arrives, as the two are in different
	// Applications. cue vet refuses either on an older release.
	//
	// From holosAuthenticator 0.25.0 a person is oidc:<email>, which the
	// Backends take only from a token whose email_verified is true, and a
	// group oidc:<group> (PlatformAuthenticator.oidcNames). Nothing in the
	// platform sets a realm user's emailVerified: holos-controller's User has
	// no field for it, and every User adopts the realm's user as it is. So
	// before the bump, list each cluster's realm users whose email is not
	// verified, and fix the people among them, or they lose kubectl, Headlamp
	// and the console (README.md, holos-authenticator, Bumping to 0.25.0).
	HA=holosAuthenticator: {
		#Image
		groupGrantsOnly?: bool

		// viewers gives each project's viewers read-only kubectl in its
		// namespace (ProjectViewer, components/project-viewer.cue). Their
		// names and group are in each project's own objects alone, so it needs
		// groupGrantsOnly.
		viewers?: bool

		let Viewers = [if HA.viewers != _|_ {HA.viewers}, false][0]
		_viewers: "agrees with groupGrantsOnly"
		if Viewers && !Only {
			_viewers: "holosAuthenticator.viewers is set without groupGrantsOnly: the viewers are in the projects' own GroupGrants alone, so set groupGrantsOnly first (pins.cue)"
		}

		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, HA.version)
		let Only = [if HA.groupGrantsOnly != _|_ {HA.groupGrantsOnly}, false][0]
		_groupGrantsOnly: "agrees with the version"
		if Only && !(strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 23) {
			_groupGrantsOnly: "holosAuthenticator.groupGrantsOnly is set, but holos-authenticator \(HA.version) is before 0.23.0, whose claims grant their owners kubectl with a GroupGrant of their own: unset it, or set it once 0.23.0 has synced (pins.cue)"
		}
	}
	HC=holosController: {
		#Image
		atespacesOnly?: bool

		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, HC.version)
		let Only = [if HC.atespacesOnly != _|_ {HC.atespacesOnly}, false][0]
		_atespacesOnly: "agrees with the version"
		if Only && !(strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 25) {
			_atespacesOnly: "holosController.atespacesOnly is set, but holos-controller \(HC.version) is before 0.25.0, which makes a claim's atespace from an Atespace: unset it, or set it once 0.25.0 has synced (pins.cue)"
		}
	}

	// istio is the release of the four charts and of the images.
	istio: {
		version: #Version
		digests: {
			pilot:         #Digest
			proxyv2:       #Digest
			"install-cni": #Digest
			ztunnel:       #Digest
		}
	}

	// kagent is the holos-run fork's commit, the version its charts and images
	// are published under, and their digests, which components read as Kagent.
	// The fork builds against Substrate e54c359a, the newest commit it builds
	// against, so it does not move with substrate's commit (docs/forks.md).
	kagent: {
		commit:  #Commit
		version: #Version
		charts: {
			crds:   #Digest
			kagent: #Digest
		}
		digests: {
			controller: #Digest
			ui:         #Digest
		}
		// upstream is the kagent-dev release the agents' images are from.
		upstream: {
			release: #Version
			harnesses: {
				kagent: #Digest
				claude: #Digest
				codex:  #Digest
			}
			guest: #Digest
		}
		// tools is the tool server's image.
		tools: #Image
		// authorizer, from the fork's b5cc6d46 (holos-2026-12-16 at
		// 92142503 and later, docs/forks.md), turns on the controller's
		// group-to-namespace authorizer and its verification of the ID
		// token oauth2-proxy forwards (Kagent.authorization,
		// components/kagent.cue). A commit before it has no such flags, and
		// the chart before it ignores the values, so the pin and the commit
		// move together.
		authorizer?: bool
		// liveNamespaces says that the commit follows a list of namespaces that
		// changes while the controller runs (--namespaces-file, docs/forks.md),
		// from the fork's holos-2026-12-16 at 7eaadfd0. It lets an owner of a
		// project turn agents on (Kagent.projects). It needs the authorizer.
		liveNamespaces?: bool
		// viewers says that the commit knows two lists of groups for each
		// namespace, those that change its agents and those that only talk to
		// them (docs/forks.md), so the policy and the list of projects name a
		// project's viewers too (Kagent.viewerRoles). A commit before it refuses
		// such a policy and does not start. It needs the authorizer.
		viewers?: bool
		// stops says that the commit obeys the stops of agents (docs/stops.md,
		// docs/forks.md): it ends the work of a stopped agent and refuses more
		// (Kagent.stops). A commit before it has no such flag, and lets a stopped
		// agent run. A cluster without the broker has no list to obey.
		stops?: bool
	}

	// keycloak is the operator's release and the server's, and postgresql the
	// tag of its database's image.
	keycloak: {
		version: #Version
		digests: {
			operator: #Digest
			server:   #Digest
		}
		postgresql: #Version
	}

	// kro is KRO's release, written without its v: the version of its chart
	// and, with a v, its image's tag, and the image's index digest, which the
	// kro component runs (components/kro.cue, the Claim_Records_On_KRO planning
	// project). It is the platform's, not a provider's: KRO expands the
	// compositions of every provider that has them (the
	// Deployment_Provider_Interface planning project,
	// kro-pinned-and-guarded-per-provider). KRO is never in the platform base:
	// a cluster takes the component when it names kro in its components, and
	// cue vet refuses one that names it without this pin (clusters.cue), so the
	// pin is optional. Its minor version is 0.10: the write guard reads the
	// applyset label 0.10 puts on each child it writes, and another minor needs
	// the guard read again before the version moves.
	KR=kro?: {
		#Image

		_kro: "agrees with the write guard"
		if KR.version !~ #"^0\.10\.[0-9]+$"# {
			_kro: "kro is \(KR.version), but the kro component's write guard is written for KRO 0.10's applyset labels: read the guard against the new release, then widen this check (pins.cue)"
		}
	}

	// kargo is Akuity's Kargo release, written without its v: the version of
	// its chart, which numbers with the release, and with a v its image's
	// tag; digest is the image's index digest, and chart the chart's digest,
	// for the reader, since holos pulls a chart by version
	// (components/kargo.cue). Optional, as only a cluster that names the
	// component pins it, and cue vet refuses one that names it without this
	// pin (clusters.cue).
	kargo?: {
		#Image
		chart: #Digest
	}

	// kyverno is Kyverno's release, written without its v: with a v the tag
	// of both its images, the admission controller's, whose index digest is
	// digest, and its init container's, kyvernopre, whose index digest is
	// pre; and its chart, which numbers apart from the release, by version
	// and digest, the digest for the reader, since holos pulls a chart by
	// version (components/kyverno.cue). Optional, as only a cluster that
	// names the component pins it, and cue vet refuses one that names it
	// without this pin (clusters.cue).
	kyverno?: {
		#Image
		pre: #Digest
		chart: {
			version: #Version
			digest:  #Digest
		}
	}

	// kubectl is alpine/kubectl's, which keycloak-realm's Job runs.
	kubectl: #Image

	// localPath is the release whose manifest components/local-path vendors.
	localPath: version: #Version

	// metricsServer is metrics-server: chart is its chart, and version and
	// digest the image.
	metricsServer: {
		#Image
		chart: #Version
	}

	// oauth2Proxy is the login's in front of kagent's UI.
	oauth2Proxy: #Image

	// quay is Quay's release, its Redis, and the tag of its database's image.
	quay: {
		#Image
		postgresql: #Version
		redis:      #Image
	}

	// rustfs is the chart's version, the server's, the init container's busybox
	// tag, and the tag of rc, the client the register Job runs.
	rustfs: {
		version: #Version
		busybox: #Version
		rc:      #Version
	}

	// dataStore is the RustFS of the data-store component: the version of its
	// chart and server, which are one release, the version of rc, the client that
	// its Job runs, and the index digests of both images and of the init
	// container's busybox. 1.1.0 is the first release whose size limit on a bucket
	// works. Optional, as only a cluster that names the component pins it, and cue
	// vet refuses one that names it without this pin (clusters.cue).
	dataStore?: {
		#Image
		busybox: #Image
		rc:      #Image
	}

	// headlamp is ghcr.io/headlamp-k8s/headlamp's, a release of
	// kubernetes-sigs/headlamp (components/headlamp.cue). Its version keeps
	// the tag's v.
	headlamp: #Image

	// secretsManager is the holos-run/secrets-manager release.
	//
	// authorizationMode is the install's authorization mode from 0.22.0
	// (SecretsManager.rbac, components/secrets-manager.cue): annotations,
	// shadow or kubernetes, annotations where it is unset. It moves one step
	// at a time, in a change of its own (README.md, Secrets Manager RBAC,
	// Moving the mode). cue vet refuses any but annotations on a release
	// before 0.22.0, which has no modes, and shadow or kubernetes on a
	// holos-authenticator before 0.25.0, which has no Backend for the
	// console (PlatformAuthenticator.secretsManager).
	//
	// consoleRights is whose rights the console's ServiceAccount holds, the
	// release's console overlay of that mode (config/deploy/console/<mode>),
	// authorizationMode where it is unset. It is set only for a move between
	// shadow and kubernetes, to shadow while the mode is kubernetes, so the
	// ServiceAccount keeps or gets its rights on Namespaces and Secrets while
	// the mode moves without them (README.md, Secrets Manager RBAC, Moving
	// the mode). cue vet refuses any other value but the mode's.
	SM=secretsManager: {
		#Image
		authorizationMode?: "annotations" | "shadow" | "kubernetes"
		consoleRights?:     "annotations" | "shadow" | "kubernetes"

		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, SM.version)
		let A = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, HA.version)
		let Mode = [if SM.authorizationMode != _|_ {SM.authorizationMode}, "annotations"][0]
		_authorizationMode: "agrees with the versions"
		if Mode != "annotations" && !(strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 22) {
			_authorizationMode: "secretsManager.authorizationMode is \(Mode), but secrets-manager \(SM.version) is before 0.22.0, which has no authorization modes: unset it (pins.cue)"
		}
		if Mode != "annotations" && !(strconv.Atoi(A[1]) > 0 || strconv.Atoi(A[2]) >= 25) {
			_authorizationMode: "secretsManager.authorizationMode is \(Mode), but holos-authenticator \(HA.version) is before 0.25.0, which has no Backend for the console to call the Kubernetes API through as the person: unset it, or set it once 0.25.0 has synced (pins.cue)"
		}

		let Rights = [if SM.consoleRights != _|_ {SM.consoleRights}, Mode][0]
		_consoleRights: "agrees with the mode"
		if Rights != Mode && !(Mode == "kubernetes" && Rights == "shadow") {
			_consoleRights: "secretsManager.consoleRights is \(Rights), but the mode is \(Mode): the console's rights are the mode's, or shadow's while the mode is kubernetes, for a move between the two (README.md, Secrets Manager RBAC, Moving the mode): unset it (pins.cue)"
		}
	}

	// start is ghcr.io/holos-run/start's, the start page's server
	// (components/start), a release of holos-run/container-builder. Its
	// release is not a GitHub attestation, so cmd/verify-pins does not check
	// it: a bump checks the release's digests and their signature by the
	// Holos project co-signing key, digests.asc, and the image's cosign
	// signature at the digest, as that repository's README.md, Verify, says.
	start: #Image

	// substrate is the holos-run fork's commit, whose files
	// vendor/substrate/<commit> holds (go generate ./...,
	// cmd/vendor-substrate) and the substrate component renders from, the
	// version its images are published under, and their digests, which
	// components read as Substrate.
	substrate: {
		commit:  #Commit
		version: #Version
		digests: {
			"ate-idp-server":     #Digest
			ateapi:               #Digest
			atecontroller:        #Digest
			atelet:               #Digest
			atenet:               #Digest
			"ateworker-gvisor":   #Digest
			"ateworker-microvm":  #Digest
			"envoy-dataplane":    #Digest
			"kubernetes-secrets": #Digest
			"objectstore-plugin": #Digest
			podcertcontroller:    #Digest
		}
		// grpcurl is the image of every Job that calls the API.
		grpcurl: #Image
		// postgresql is the tag of substrate-db's image.
		postgresql: #Version
	}

	// toolhive is the release of the two charts and of three images, and the
	// registry API and the MCP server everything, with versions of their own.
	toolhive: {
		version: #Version
		charts: {
			crds:     #Digest
			operator: #Digest
		}
		digests: {
			operator:    #Digest
			proxyrunner: #Digest
			vmcp:        #Digest
		}
		registryAPI: #Image
		everything:  #Image
	}

	// temporal is the Temporal server the temporal component runs
	// (components/temporal.cue): the version of temporalio's temporal chart,
	// the server's release, which the chart's appVersion names and which is
	// also the admin tools' tag, the web UI's release, the tag the chart's
	// web.image names, the tag of the distro's server image,
	// ghcr.io/holos-run/temporal-server, <version>-holos.<n> (docs/forks.md,
	// Images), the index digests of the server's, the admin tools' and the
	// UI's images, and the tag of its database's image. Optional, as
	// only a cluster that names temporal pins it, and cue vet refuses one that
	// names it without this pin (clusters.cue).
	temporal?: #Temporal

	// temporalTest and temporalProduction are the servers of the two instances
	// for projects, which the temporal-test and temporal-production components
	// run (Temporals), each with a pin of its own, so a release reaches the
	// test one first. The server is 1.33.0-holos.1 or later, the first that
	// knows more than one issuer of tokens (clusters.cue).
	temporalTest?:       #Temporal
	temporalProduction?: #Temporal

	#Temporal: {
		chart:   #Version
		version: #Version
		server:  =~"^[0-9]+\\.[0-9]+\\.[0-9]+-holos\\.[1-9][0-9]*$"
		ui:      #Version
		digests: {
			server:     #Digest
			adminTools: #Digest
			ui:         #Digest
		}
		postgresql: #Version
	}

	// kubePrometheusStack is the platform's monitoring, which the
	// prometheus-operator-crds and kube-prometheus-stack components run
	// (components/monitoring.cue): version and digest are the
	// kube-prometheus-stack OCI chart's, crds the prometheus-operator-crds
	// chart's, whose CRDs are the same release of the Prometheus Operator, and
	// images the image of each part by index digest. The chart names a version
	// of each image, so a bump of the chart moves them all together. The chart
	// digests are for the reader, since holos pulls a chart by version.
	// Optional, as only a cluster that names the components pins it, and cue
	// vet refuses one that names them without this pin (clusters.cue).
	kubePrometheusStack?: {
		version: #Version
		digest:  #Digest
		crds:    #Image
		images: {
			operator:         #Image
			configReloader:   #Image
			prometheus:       #Image
			alertmanager:     #Image
			kubeStateMetrics: #Image
			nodeExporter:     #Image
			kubeRBACProxy:    #Image
		}
	}

	// victoriaLogs is the image docker.io/victoriametrics/victoria-logs and
	// openTelemetryCollector the image
	// ghcr.io/open-telemetry/opentelemetry-collector-releases/opentelemetry-collector-contrib,
	// each a release and its index digest, which the components of the same names
	// run to keep the cluster's logs (Monitoring.logs, components/monitoring.cue).
	// Optional, as only a cluster that names the components pins them, and cue vet
	// refuses one that names them without these pins (clusters.cue).
	victoriaLogs?:           #Image
	openTelemetryCollector?: #Image

	// barmanCloud is CloudNativePG's Barman Cloud plugin
	// (components/barman-cloud): the version of its chart, plugin-barman-cloud,
	// its release, the chart's appVersion without its v, and the index digests of
	// that release's two images, the plugin's and the sidecar's that it puts
	// beside a database. Optional, as only a cluster that names the component
	// pins it, and cue vet refuses one that names it without this pin
	// (clusters.cue).
	barmanCloud?: {
		chart:   #Version
		version: #Version
		digests: {
			plugin:  #Digest
			sidecar: #Digest
		}
	}

	// clair is the image ghcr.io/holos-run/clair, a tag and its digest, and the
	// tag of its database's image (Clair, components/clair.cue). It is upstream's
	// nightly build of 2026-12-23 with one fix, for amd64 alone, built by
	// holos-run/container-images, whose clair/readme.md says when upstream's own
	// image serves again. Release 4.9.0 crashes in its first import. Optional, as
	// only a cluster that names the component pins it, and cue vet refuses one that
	// names it without this pin (clusters.cue).
	clair?: {
		#Image
		postgresql: #Version
	}

	// telemetryReader is the image of telemetry-reader, by which a project reads its
	// own telemetry, in the capabilities' organization of the cluster's own Quay
	// (Capabilities.registry): its tag is the commit of holos-run/capabilities.
	// Optional, as only a cluster that names the component pins it (clusters.cue).
	telemetryReader?: #Image

	// perses is persesdev/perses, the server of the dashboards, and operator
	// persesdev/perses-operator (Perses, components/perses.cue), each a release
	// without its v and the index digest of its image. The dashboards that the
	// platform gives are checked against the schemas of one release
	// (../dashboards/cue.mod/module.cue), so move that with it. Perses 0.56 reads
	// traces through an API that VictoriaTraces does not have: before that release
	// serves traces, their data source has to be Tempo's. Optional, as only a cluster
	// that names the components pins it (clusters.cue).
	perses?: {
		#Image
		operator: #Image
	}

	// temporalWorkerController is temporalio's temporal-worker-controller
	// the temporal-worker-controller and temporal-worker-controller-crds
	// components run (components/temporal-worker-controller.cue): version is
	// the release, without its v, the chart's appVersion and, with a v, the
	// image's tag; chart is the version of its two OCI charts, which have a
	// numbering of their own; digest is the image's index digest, and charts
	// the two charts' digests, for the reader, since holos pulls a chart by
	// version. Optional, as only a cluster that names the components pins
	// it, and cue vet refuses one that names them without this pin
	// (clusters.cue).
	temporalWorkerController?: {
		version: #Version
		chart:   #Version
		digest:  #Digest
		charts: {
			crds:       #Digest
			controller: #Digest
		}
	}

	// renderWorker is the render worker's image, ghcr.io/holos-run/render-worker
	// (components/render-worker.cue): version is images/render-worker/VERSION
	// as the Publish images workflow built it, the image's tag, and digest
	// its index digest from the run's summary (docs/forks.md, Images).
	// Optional, as only a cluster that names render-worker pins it, and cue
	// vet refuses one that names it without this pin (clusters.cue).
	renderWorker?: {
		version: #Version
		digest:  #Digest
	}

	// holosAPI is the Holos API server (components/holos-api.cue), from the
	// private holos-run/holos-api. config is the commit whose config/, the
	// api.holos.run CRDs, the writers' admission policy and the server's
	// RBAC, the component vendors in vendor/<config>/ (vendor.sh there).
	// enabled turns the component on: the cluster then names holos-api
	// (clusters.cue), and needs version and digest, the image's tag and its
	// index digest in the cluster's own Quay, holos-api/holos-api, which is
	// private and which the pin's presence alone makes (HolosAPI.registry).
	// So a pin with enabled false makes the organization to push the first
	// image to, and nothing else. Optional, as only a cluster that runs it
	// pins it.
	holosAPI?: {
		config:   #Commit
		enabled:  bool
		version?: #Version
		digest?:  #Digest
		// staticSites is the static site server's image, tag and index
		// digest, in the cluster's own Quay (HolosAPI.staticSites). Setting
		// it installs what static sites need on the cluster, the
		// sign-in gate among it, and the pinned holos-api must serve them.
		staticSites?: #Image
		// impersonation says the pinned image writes a request's records
		// as the request's caller (--kubernetes-backend-url), through the
		// authenticator's Backend of the Holos API
		// (PlatformAuthenticator.holosAPI), which then renders, and that
		// the vendored config's writers' policy admits such a write.
		// False or unset writes them as the server's ServiceAccount.
		impersonation?: bool
		// forms says the pinned image takes the record of a form of the
		// console (--console-issuer) and changes a static site as the person
		// it names, through a Backend of the authenticator
		// (PlatformAuthenticator.formChanges), which then renders. It needs
		// impersonation. False or unset, no form changes a static site, and
		// the forms of other kinds, which the broker writes, work as before.
		forms?: bool
		// deletes says the pinned image takes the record of a delete too
		// (PlatformAuthenticator.formChanges.deletes). False or unset, nobody
		// deletes a static site in the console.
		deletes?: bool
	}

	// capabilities is the commit of the private holos-run/capabilities whose
	// config/ the component capabilities vendors (components/capabilities.cue):
	// the kinds of capabilities.holos.run, their roles, their rules and the
	// definition of each capability. enabled turns the component on: the
	// cluster then names capabilities, and needs holos-api. Optional, as only a
	// cluster that runs it pins it.
	capabilities?: {
		config:  #Commit
		enabled: bool
		// worker is the image of the Temporal worker, capabilities-worker,
		// in the cluster's own Quay (Capabilities.registry). Unset, no worker
		// runs. It needs the system Temporal instance (clusters.cue).
		worker?: #Image
		// controller is the image of capabilities-controller, which makes the
		// workloads real on Agent Substrate, in the same Quay. Unset, nothing
		// does. It needs Substrate and its shim (clusters.cue).
		controller?: #Image
		// repositories is the image of capabilities-repositories, which connects
		// the repositories that projects ask for (Capabilities.repositories), in the
		// same Quay. It is set exactly where the cluster sets
		// capabilities.previews.connect (clusters.cue).
		repositories?: #Image
		// projects is the image of capabilities-projects, which puts in place what
		// a capability needs in each project that uses it (Capabilities.projects),
		// in the same Quay. Unset, an owner of a project cannot turn on a
		// capability that needs something there.
		projects?: #Image
		// temporal is the image of capabilities-temporal, which makes the Temporal
		// namespaces of projects (Capabilities.temporal), in the same Quay. It is set
		// exactly where temporal is the provider of temporal (clusters.cue).
		temporal?: #Image
		// temporalWorkers is the image of capabilities-temporal-workers, which runs
		// the Temporal workers of the projects (Capabilities.temporal.workers), in
		// the same Quay. It is set exactly where temporal is.
		temporalWorkers?: #Image
		// hosts is the image of capabilities-hosts, which opens the hosts outside
		// the cluster that a project may use for its pods (Capabilities.hosts), in
		// the same Quay. Set, the cluster also closes every other way out for the
		// pods of its projects, but for those in outsideHosts.watched
		// (clusters.cue). Unset, the lists hold what an object says alone.
		hosts?: #Image
		// access is the image of capabilities-access, which turns the lists of
		// callers and addresses into policies of the mesh (Capabilities.access), in
		// the same Quay. A cluster with such a list sets it (projectAccess,
		// clusters.cue).
		access?: #Image
		// signer is the image of capabilities-signer, which checks the images that a
		// pull request brings to a production project and signs them
		// (Capabilities.signer), in the same Quay. It needs worker and repositories
		// of the same commit or later, and a key pair (docs/production-images.md).
		// Unset, nothing checks them.
		signer?: #Image
		// backups is the image of capabilities-backups, which backs up the PostgreSQL
		// servers of production projects (Capabilities.backups), in the same Quay. A
		// cluster that marks projects as production and offers postgres sets it.
		backups?: #Image
		// postgresql and valkey are the images of the databases' and the caches'
		// servers (Capabilities.data): the tag of
		// ghcr.io/cloudnative-pg/postgresql, whose major version is the one that a
		// Database may ask for, and docker.io/valkey/valkey's tag and index digest.
		// Each is set exactly where in-cluster is the provider (clusters.cue). A
		// new major version of PostgreSQL does not move the databases that are
		// there, so do not change it while there is one.
		postgresql?: #Version
		valkey?:     #Image
		// rustfs is the image of each project's store of buckets
		// (Capabilities.buckets), docker.io/rustfs/rustfs's tag and index digest,
		// set exactly where in-cluster is the provider of buckets (clusters.cue).
		rustfs?: #Image
		// opensearch is the image of each search index (Capabilities.search),
		// docker.io/opensearchproject/opensearch's tag and index digest, set exactly
		// where in-cluster is the provider of search-indexes (clusters.cue). A new
		// one starts each search index again on its files.
		opensearch?: #Image
	}

	// trustManager is the chart's version, its image's, and the public CA
	// package its Bundles can include.
	trustManager: {
		#Image
		packages: #Image
	}
}

// pins is the collection, keyed by cluster.
pins: [string]: #Pins

// pinned has no entry, since every cluster sets every pin: an entry for one
// left unset conflicts here, which is what names the cluster and the pin. CUE's
// own required fields do not, since cue vet reports a field left unset as an
// incomplete instance, unnamed. A pin is unset when it still takes a value of
// its shape that no pin has.
pinned: [string]: "set in the cluster's file"

let Unset = "unset" | "sha256:\(strings.Repeat("0", 64))" | strings.Repeat("0", 40)

for C, P in pins for A, PA in P {
	if (PA & Unset) != _|_ {
		pinned: "\(C).\(A)": "unset"
	}
	if (PA & {...}) != _|_ for B, PB in PA {
		if (PB & Unset) != _|_ {
			pinned: "\(C).\(A).\(B)": "unset"
		}
		if (PB & {...}) != _|_ for D, PD in PB {
			if (PD & Unset) != _|_ {
				pinned: "\(C).\(A).\(B).\(D)": "unset"
			}
			if (PD & {...}) != _|_ for E, PE in PD {
				if (PE & Unset) != _|_ {
					pinned: "\(C).\(A).\(B).\(D).\(E)": "unset"
				}
			}
		}
	}
}
