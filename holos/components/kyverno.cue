package holos

// Kyverno is the policy engine on a cluster that names it (the
// Attested_Promotion planning project, items 11 and 12): the admission
// controller alone, which serves the one webhook the platform runs for a
// rule that CEL in the API server cannot express, a check of a signature
// against a registry (Promotion.policy, components/promotion.cue). The names
// the kyverno component, the quay component and the policies share.
//
// To bump a cluster, set its pins.kyverno to the release's version, the two
// images' index digests and the chart's version and digest, re-read the
// chart's values.yaml and templates against the component's values, and
// re-render: holos pulls the chart by version into the component's vendor/
// cache, which is committed.
Kyverno: {
	// version is the release's, without its v; with a v it is the images'
	// tag.
	version?: string

	// chart is the release's OCI chart, which numbers apart from the
	// release, with its Helm release. holos pulls it by version; its digest
	// is for the reader, in the pin.
	chart: {
		name:     "oci://ghcr.io/kyverno/charts/kyverno"
		version?: string
		release:  Kyverno.release
	}
	// The admission controller's image and its init container's, from
	// ghcr.io, where the chart's default reg.kyverno.io resolves them.
	registry: "ghcr.io"
	image: {
		repository: "kyverno/kyverno"
		tag?:       string
	}
	preImage: {
		repository: "kyverno/kyvernopre"
		tag?:       string
	}

	// namespace holds the admission controller, outside the mesh, as the
	// other webhooks are: the API server reaches it on its pod's 9443, and
	// it reaches the cluster's Quay through the ingress gateway, over TLS
	// from the private CA. release is the Helm release, which names the
	// chart's objects kyverno-<part>.
	namespace: "kyverno"
	release:   "kyverno"

	// admission is the admission controller's Deployment, and webhook the
	// ValidatingWebhookConfiguration it writes at runtime for the resource
	// policies, ours among them: break-glass scales the one and deletes the
	// other (docs/bootstrap-and-break-glass.md, Lifting the webhook).
	admission: "kyverno-admission-controller"
	webhook:   "kyverno-resource-validating-webhook-cfg"

	// The versions, from the cluster's pin, which only a cluster that names
	// the component sets (clusters.cue): elsewhere they are left open, and
	// the component renders nothing.
	let P = Cluster.pins.kyverno
	if P != _|_ {
		version: P.version
		chart: version:    P.chart.version
		image: tag:        "v\(version)@\(P.digest)"
		preImage: tag:     "v\(version)@\(P.pre)"
	}
}
