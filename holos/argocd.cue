@extern(embed)
package holos

import "strings"

// ArgoCD names the platform's Argo CD: where it runs and the AppProject every
// platform Application belongs to. The argocd component installs it;
// argocd-apps renders the AppProject and an Application per component its
// cluster takes (clusterRegistry, registry.cue). What it syncs from, and which
// signatures it requires, are each cluster's own (#Cluster.source), or the
// cluster's artifacts in a render of them (Sync, components/promotion.cue).
ArgoCD: {
	namespace: "argocd"

	// applicationController is the ServiceAccount every sync runs as, by
	// the user the API server knows it by: the chart's
	// argocd-application-controller, which holds every verb on every
	// resource (components/argocd).
	applicationController: {
		name: "argocd-application-controller"
		user: "system:serviceaccount:\(namespace):\(name)"
	}

	// project is the AppProject of every platform Application.
	project: "platform"
}

// #Source is where a cluster's Argo CD syncs from and the keys it requires a
// commit to be signed with (#Cluster.source). Every Application and AppProject
// the platform renders on the cluster reads it: argocd-apps' and a claim's
// (components/project), and the argocd component's keyring.
#Source: {
	// repoURL is the repository, read anonymously: it is public, so there
	// is no deploy key or repository Secret.
	repoURL!: #RepoURL

	// targetRevision is the branch Argo CD follows, and syncs within a minute
	// of a push to (README.md, Argo CD).
	targetRevision!: strings.MinRunes(1)

	// signingKeys are the GnuPG keys a commit must be signed with for Argo CD
	// to sync it (interview Q39), keyed by long key ID: each AppProject's
	// signatureKeys, and Argo CD's keyring. Argo CD verifies the commit at
	// targetRevision's head. It is required, so a cluster states its policy:
	// {} is no signature check, every AppProject renders without
	// signatureKeys, and any commit on targetRevision syncs, whoever made it
	// (README.md, Signed commits).
	signingKeys!: [ID=string]: {
		id:        ID
		owner:     string
		publicKey: string
	}
}

// upstream is holos-run/distro's main, which the garage's clusters sync from,
// signed with either key. The head of main is a merge commit made in GitHub's
// UI and signed with GitHub's web-flow key, or a commit pushed straight to
// main and signed by its author. The armored public keys are in
// signing-keys/.
upstream: #Source & {
	repoURL:        "https://github.com/holos-run/distro.git"
	targetRevision: "main"
	signingKeys: {
		"7716CCA9F8F7BE25": {
			owner:     "Jeff McCune <jeff@openinfrastructure.co>"
			publicKey: _ @embed(file="signing-keys/7716CCA9F8F7BE25.asc", type=text)
		}
		// GitHub's current web-flow key, from https://github.com/web-flow.gpg,
		// which also holds the expired 4AEE18F83AFDEB23.
		"B5690EEEBB952194": {
			owner:     "GitHub (web-flow commit signing) <noreply@github.com>"
			publicKey: _ @embed(file="signing-keys/B5690EEEBB952194.asc", type=text)
		}
	}
}

// fork is the clone's own repository, a newcomer's fork of holos-run/distro
// on GitHub, which a cluster that syncs from it names as its source's repoURL
// (source: repoURL: fork.repoURL), and the branch it follows there. It is the
// one value a newcomer sets before the first render, and they set it in no
// file by hand: fork.cue, beside this file, holds only it,
//
//	package holos
//
//	fork: {
//		repoURL:        "https://github.com/<owner>/distro.git"
//		targetRevision: "main"
//	}
//
// and tidepool.sh up writes it from the clone's origin and the branch checked
// out (cmd/tidepool). Upstream has no fork.cue; a fork commits it, since the
// render that Argo CD syncs is made from it. tidepool reads it, guarded, as
// if fork.repoURL != _|_ (clusters.cue), so it follows the fork, unsigned,
// where the file is and upstream, with its keys, where it is not, and the
// upstream render still vets. targetRevision is optional and main when left
// out. A cluster that names fork.repoURL unguarded fails cue vet in a clone
// without the file. A public fork needs no credential in Argo CD.
fork?: {
	repoURL:         #RepoURL
	targetRevision?: strings.MinRunes(1)
}

// #RepoURL is a repository Argo CD reads over HTTPS.
#RepoURL: =~"^https://"

// #OCIRepoURL is an OCI repository Argo CD reads, oci://<host>/<org>/<repo>.
#OCIRepoURL: =~"^oci://[^/]+/[^/]+/[^/]+$"

// #Digest is the digest of an OCI manifest.
#Digest: =~"^sha256:[0-9a-f]{64}$"

// componentsDigest is the digest of the cluster's components artifact, which
// cmd/render injects as a tag, -t componentsDigest=sha256:<hex>, in its second
// pass, when it renders the cluster's Applications into the apps artifact
// (cmd/render, Two artifacts). With it, on a cluster that promotes
// (Promotion.enabled), every Application and AppProject the platform renders
// names that artifact in the cluster's trusted organization, by this digest,
// in place of the cluster's git source (Sync, components/promotion.cue). With
// none, as in render.sh's render, CI's and the committed deploy/, every
// cluster renders from #Cluster.source as before.
componentsDigest: *"" | #Digest @tag(componentsDigest)
