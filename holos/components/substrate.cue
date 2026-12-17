package holos

import (
	"encoding/yaml"
	"list"
	"regexp"
	"strings"
)

// Substrate's commit and images on this cluster, from its pins
// (pins/<cluster>.cue), and the images of what runs against it. The names are
// in substrate.cue at the platform root.
//
// To bump a cluster, set pins.substrate in its pins/<cluster>.cue, copy the
// substrate component's input to components/substrate/upstream/<commit>, run
// go generate ./... from the repository's root, which writes
// vendor/substrate/<commit>, and re-read components/substrate/ATE-SETUP.md
// against the new ate-setup (README.md, Substrate, Bumping the pin). Each
// cluster renders from the tree of its own pin, so the bump moves that
// cluster alone. The render refuses a pin with no tree
// (platform/platform.cue).
Substrate: {
	let Pins = Cluster.pins.substrate

	// commit is the fork's, whose install tree the substrate component renders.
	commit: Pins.commit
	// tree is the fork's files the platform reads, vendored at commit. There
	// is one per commit a cluster pins, named for it, so two clusters on
	// different commits each render from their own (cmd/vendor-substrate).
	tree: "vendor/substrate/\(commit)"
	// version is the tag publish-images.yaml published every image under, kept
	// for the reader; the components pull by digest alone.
	version: Pins.version

	// digests are the index digests of the images the publish run pushed,
	// public and pulled anonymously, by the image's name: the last element of
	// its ko://go.ate.dev/substrate/cmd/<path> import path, as ko names it, so
	// credential-provider/kubernetes-secrets is kubernetes-secrets.
	// envoy-dataplane is built from a Dockerfile, not by ko, and is the one
	// image whose digest a local build does not reproduce.
	digests: Pins.digests

	// images are the full references, tag and digest, by name.
	images: {for NAME, DIGEST in digests {(NAME): "\(Substrate.registry)/\(NAME):\(version)@\(DIGEST)"}}

	// proxyClient is the identity kubectl ate proxy presents to the router:
	// a pod certificate from the podidentity signer for a ServiceAccount of
	// namespace that does not exist, which the client gets with a
	// PodCertificateRequest of its own in namespace (internal/ateclient,
	// router.go, in tree). The signer takes the identity from the request
	// alone, so whoever may create PodCertificateRequests in namespace may
	// mint it, and any other identity there, ate-api-server's and atelet's
	// included: only cluster admins and Argo CD's application controller,
	// that is, whatever merges to main. serviceAccount is the tree's
	// routerClientServiceAccount, read from the line of code that sets it, so
	// a bump that renames it moves the router's allowed list with it, and one
	// that drops it fails the render. The render test holds the name by hand
	// and fails on a rename (rendertest/router_test.go). The router admits it
	// on every cluster (components/substrate).
	proxyClient: {
		let Source = _ateclientRouters["\(tree)/internal/ateclient/router.go"]
		serviceAccount: regexp.FindSubmatch(#"(?m)^\s*routerClientServiceAccount\s*=\s*"([a-z0-9-]+)""#, Source)[1]
		spiffeID:       "spiffe://\(Substrate.trustDomain)/ns/\(Substrate.namespace)/sa/\(serviceAccount)"
	}

	// The grpcurl the Jobs that call the API run.
	atespaceSetup: image: "docker.io/fullstorydev/grpcurl:\(Pins.grpcurl.version)@\(Pins.grpcurl.digest)"

	// CloudNativePG 1.30.1's default, PostgreSQL 18.6, as keycloak's and quay's
	// are, pinned so an operator upgrade does not move the database to a new
	// major version by itself. The role Jobs, Substrate's and kagent's, run
	// psql from it.
	database: image: "ghcr.io/cloudnative-pg/postgresql:\(Pins.postgresql)"

	// The platform pool's workers, how many and their image, which each
	// claim's copy of the pool takes with its spec.
	workerPool: spec: {
		replicas:    Cluster.sizing.replicas.gvisorWorkers
		workerImage: images["ateworker-gvisor"]
		if Cluster.sizing.gvisorWorkerCPU != _|_ {
			template: resources: {
				requests: cpu: "100m"
				limits: cpu:   Cluster.sizing.gvisorWorkerCPU
			}
		}
		if Cluster.sizing.gvisorWorkerMemory != _|_ {
			template: resources: {
				requests: memory: Cluster.sizing.gvisorWorkerMemory
				limits: memory:   Cluster.sizing.gvisorWorkerMemory
			}
		}
	}

	// holos-api's own pool, on a cluster whose sizing sets holosAPIWorkers:
	// whether it runs, its workers, their image and resources, and the
	// selector holos-api's actors name, the platform pool's where it does not
	// run.
	holosAPIPool: {
		let W = Cluster.sizing.holosAPIWorkers
		enabled: Takes.substrate && Cluster.sizing.holosAPIWorkers != _|_
		workerSelector: [
			if enabled {"holos.run/worker-pool=\(Substrate.holosAPIPool.name)"},
			"kagent.dev/worker-pool-name=\(Substrate.workerPool.name)",
		][0]
		if enabled {
			spec: {
				replicas:    W.replicas
				workerImage: images["ateworker-gvisor"]
				template: resources: {
					requests: {
						cpu:    "100m"
						memory: W.memory
					}
					limits: {
						cpu:    W.cpu
						memory: W.memory
					}
				}
			}
		}
	}

	// The microVM class, on a cluster that takes substrate and names the class
	// in its sandboxClasses: whether it runs, the test pool's worker image, and
	// the SandboxConfig upstream's template makes at the pin.
	microvm: {
		let Assets = Substrate.microvm.assets
		enabled: Takes.substrate && list.Contains(Cluster.sandboxClasses, Substrate.microvm.sandboxClass)
		workerPool: spec: workerImage: images["ateworker-microvm"]

		// sandboxConfig is the template at the cluster's pin with the two
		// variables ate-setup's applyMicroVMSandboxConfig fills: the backend's
		// scheme and the asset bucket. Every asset's URL must end in
		// <prefix>/<arch>/<sha256>, as loadMicroVMAssetDigests requires, since
		// that is where the staging puts each file.
		if enabled {
			let Template = _microvmTemplates["\(tree)/manifests/ate-install/sandboxconfig-microvm.yaml.tmpl"]
			let Schemed = strings.Replace(Template, "${BUCKET_SCHEME}", Assets.scheme, -1)
			let Expanded = strings.Replace(Schemed, "${ASSET_BUCKET_NAME}", Assets.bucket, -1)
			_noPlaceholder: true & !strings.Contains(Expanded, "${")
			sandboxConfig:  yaml.Unmarshal(Expanded)
			for V in sandboxConfig.spec.versions for ARCH, FILES in V.assets for NAME, F in FILES {
				_assetPaths: "\(V.name)/\(ARCH)/\(NAME)": true & strings.HasSuffix(F.url, "/\(Assets.prefix)/\(ARCH)/\(F.sha256)")
			}
		}
	}
}
