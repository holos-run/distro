package holos

import "list"

// The platform AppProject and an Argo CD Application for every component this
// cluster takes (clusterRegistry, registry.cue), each syncing the
// component's directory in deploy/ from main. This component's own
// Application is among them: it is the root Application, which syncs the
// directory these are rendered to, so an Application rendered for a new
// component is created by Argo CD from the merge alone, and so is a change to
// any of them. It is applied by hand once (README.md, "Bootstrap Argo CD").
//
// holos has no Argo CD support of its own: its author schemas' ArgoConfig
// ended with v1alpha4, neither v1alpha6 nor v1beta1 has one, and the
// documented v1alpha5 pattern mixes an Application artifact into each
// BuildPlan. Rendering them all here, from
// the registry, keeps the components unchanged and puts the sync order and
// sync options next to the order's reasons.

// SyncOptions apply to every Application. Server-side apply, because a
// client-side apply's last-applied annotation cannot hold the Gateway API's
// 429KB HTTPRoute CRD, and because the hand applies are server-side too.
// Argo CD applies as field manager argocd-controller and forces conflicts,
// so it takes over objects applied by hand with the same manifests without
// a conflict (README.md, "Taking objects over from the hand applies").
let SyncOptions = ["ServerSideApply=true"]

// Source is where the cluster syncs from and the keys it requires: its git
// source (#Cluster.source, clusters.cue), or its artifacts in cmd/render's
// second pass (Sync, components/promotion.cue).
let Source = Sync

// ExampleTree is whether the cluster's committed render holds example values:
// a render worker renders it with a site directory (renderWorkers,
// render-targets.cue), whose values the public CUE holds only as
// example defaults. Its tree then carries a README.md saying so. The render of a
// cluster that a site owns (site: owns, registry.cue) is committed there, with
// the site's own values, so it has no such note.
let ExampleTree = len([for W in renderWorkers if W.sites[Cluster.name] != _|_ {W}]) > 0 && !list.Contains(site.owns, Cluster.name)

// The note of a tree of example values, cluster-readme.md, written as it is
// to README.md at the root of the cluster's tree, beside components/ and
// projects/. It is no manifest: Argo CD reads no markdown, and no
// Application syncs the tree's root. cmd/render and promote compare it byte
// for byte as a file of the components artifact (docs/render-worker.md).
if ExampleTree {
	holos: spec: tasks: {
		"readme-file": {
			kind:   "File"
			output: "cluster-readme.md"
			file: source: "cluster-readme.md"
		}
		"readme-deploy": {
			kind: "Artifact"
			inputs: ["cluster-readme.md"]
			artifact: path: "clusters/\(Cluster.name)/README.md"
		}
	}
}

holos: spec: tasks: (#ResourcesTasks & {
	resources: {
		// The project every platform Application belongs to. Argo CD syncs a
		// commit only if it is signed by one of signatureKeys, the cluster's
		// keys (Cluster.source), whose public keys the argocd component puts
		// in Argo CD's keyring; a cluster with none renders no signatureKeys,
		// and any commit syncs. Wave -1, so the root Application creates it
		// before the Applications that name it.
		AppProject: (ArgoCD.project): {
			metadata: {
				namespace: ArgoCD.namespace
				annotations: "argocd.argoproj.io/sync-wave": "-1"
			}
			spec: {
				description: "The \(Brand.name) platform's components, synced from \(Source.repoURL)"
				sourceRepos: Source.sourceRepos
				destinations: [{
					server:    "https://kubernetes.default.svc"
					namespace: "*"
				}]
				clusterResourceWhitelist: [{group: "*", kind: "*"}]
				if len(Source.signingKeys) > 0 {
					signatureKeys: [for K in Source.signingKeys {keyID: K.id}]
				}
			}
		}

		// The sync wave is the place of the entry's level among those this
		// cluster takes an entry of (clusterWaves, registry.cue), so the
		// Applications of one level sync together.
		//
		// A render of the cluster's artifacts holds no root Application,
		// this component's own (Sync.root): bootstrap applies it. A site's
		// own component has one only where the site adds it (Rendered,
		// registry.cue), at the wave it holds either way. One whose package the site
		// turned off has none, and leaves its wave unused (PackageOff,
		// components/packages.cue).
		for C in clusterRegistry[Cluster.name]
		if Rendered[C.name] && !PackageOff[C.name]
		if Source.root || C.component != "argocd-apps" {
			// The broker's Application leaves an emergency image alone, unless
			// the platform opts out of the emergency update
			// (HolosBroker.emergencyUpdate).
			let Emergency = [
				if C.component == "holos-broker" for I in HolosBroker.emergencyUpdate.ignore {I},
			]
			let Ignore = list.Concat([C.ignoreDifferences, Emergency])

			// A claim's Application renders a GroupGrant where the
			// authenticator's pin gate is on (PlatformAuthenticator.groupGrants,
			// components/project), a kind whose CRD the authenticator's own
			// Application installs: skip its dry run while the CRD is not
			// established, so a missing CRD holds back the one grant and not
			// the whole claim's sync.
			let Grant = [
				if C.component == "project"
				if PlatformAuthenticator.groupGrants.enabled {"SkipDryRunOnMissingResource=true"},
			]
			let Options = list.Concat([SyncOptions, C.syncOptions, Grant])

			// No resources-finalizer: deleting an Application, or the root
			// pruning one the platform stopped rendering, leaves the
			// component's objects in place rather than deleting them.
			Application: (C.name): {
				metadata: {
					namespace: ArgoCD.namespace
					annotations: "argocd.argoproj.io/sync-wave": "\(clusterWaves[Cluster.name].waves[C.name])"
				}
				spec: {
					project: ArgoCD.project
					destination: server: "https://kubernetes.default.svc"
					source: {
						repoURL:        Source.repoURL
						targetRevision: Source.targetRevision
						// The component's OutputDir (components/component.cue).
						path: (Source.#Path & {deploy: "clusters/\(Cluster.name)/components/\(C.name)"}).path
					}
					if len(Ignore) > 0 {
						ignoreDifferences: Ignore
					}
					syncPolicy: {
						// Every commit on the source's revision is synced as
						// it is seen, and a change made by hand is reverted.
						// Pruning deletes only objects carrying this
						// Application's tracking annotation, so taking over
						// objects applied by hand deletes nothing.
						// With #Cluster.autoSync false there is no automated
						// block, and a sync runs only when asked.
						if Cluster.autoSync {
							automated: {
								prune:    true
								selfHeal: true
							}
						}
						syncOptions: Options
						// An automated sync is not retried for a commit it
						// failed on, and after bootstrap the components sync in
						// parallel, so a component whose dependency is not
						// ready yet (cert-manager's CRDs and webhook for
						// private-ca, the Bundle CRD for private-ca-bundle, a CRD
						// the Cilium operator registers when it starts) retries
						// until it is: 10 attempts, 5s doubling to 3m, about 17
						// minutes, enough for a cold cluster's image pulls and
						// controller starts several times over. Bounded,
						// because a retrying sync holds its commit: a fix merged
						// meanwhile waits for it to end, or for `argocd app
						// terminate-op`.
						retry: {
							limit: 10
							backoff: {
								duration:    "5s"
								factor:      2
								maxDuration: "3m"
							}
						}
					}
				}
			}
		}
	}
}).tasks
