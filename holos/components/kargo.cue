package holos

// Kargo is Akuity's Kargo on a cluster that names it (the Attested_Promotion
// planning project): one Kargo per cluster, which watches the cluster's own
// registry and promotes what it finds into the cluster's own Argo CD by
// digest. The names the kargo component and the private CA's entry for its
// webhook share, and its web UI's.
//
// To bump a cluster, set its pins.kargo to the release's version, which the
// chart's version and appVersion both are, the image's index digest and the
// chart's digest, re-read the chart's values.yaml and its templates against
// the component's values, and re-render: holos pulls the chart by version
// into the component's vendor/ cache, which is committed.
Kargo: {
	// version is the release's, without its v: the chart's version, and with
	// a v the image's tag.
	version?: string

	// chart is the release's OCI chart, as a component's chart takes it,
	// with its Helm release. holos pulls it by version; its digest is for
	// the reader, in the pin.
	chart: {
		name:     "oci://ghcr.io/akuity/kargo-charts/kargo"
		version?: string
		release:  Kargo.release
	}
	image: {
		repository: "ghcr.io/akuity/kargo"
		tag?:       string
	}

	// namespace holds Kargo's controllers, webhook server and API server,
	// outside the mesh, but for the API server's pod (api, below): the
	// controller reaches the API server and the cluster's Quay
	// through the ingress gateway, over TLS, and the API server reaches the
	// webhook. release is the Helm release, which the chart names nothing
	// after: its objects are kargo-<part> whatever the release is called.
	namespace: "kargo"
	release:   "kargo"

	// The chart's two namespaces of its own (global.systemResources and
	// global.sharedResources, the chart's defaults): the system one for
	// Kargo's cluster-wide Secrets and the shared one for the credentials
	// every Project may read. No project may take either name
	// (Projects.reserved, components/project.cue).
	systemNamespace: "kargo-system-resources"
	sharedNamespace: "kargo-shared-resources"

	// controller is the controller's ServiceAccount, by the user name the
	// API server knows it by: it alone runs argocd-update, so it alone moves
	// the root Application (Promotion.policy, components/promotion.cue).
	controller: user: "system:serviceaccount:\(namespace):kargo-controller"

	// webhook is the webhook server's Service, by the name the API server
	// dials, the Certificate the chart's configurations take their caBundle
	// from (cert-manager's inject-ca-from, which the chart always writes),
	// and the Secret the chart's Deployment mounts its serving certificate
	// from (webhooksServer.tls.secretName, the chart's default).
	webhook: {
		service:     "kargo-webhooks-server"
		certificate: "kargo-webhooks-server"
		secret:      "kargo-webhooks-server-cert"
	}

	// externalWebhooks is the server that receives registries' webhooks, on
	// a cluster that promotes (Promotion.enabled): the cluster's Quay posts
	// each push to it (Promotion.kargo.receiver). host is its Service's
	// cluster name, which Quay dials and its Certificate, the private CA's,
	// names: nothing outside the cluster reaches it. secret is what the
	// chart's Deployment mounts (externalWebhooksServer.tls.secretName, the
	// chart's default).
	externalWebhooks: {
		service:     "kargo-external-webhooks-server"
		certificate: service
		secret:      "kargo-external-webhooks-server-cert"
		host:        "\(service).\(namespace).svc"
	}

	// api is Kargo's API server, which serves the web UI at
	// kargo.<ingressDomain>, a link on the start page. It names its Service,
	// whose port 80 is the chart's, the pod's port, the public Keycloak
	// client a person signs in through and its callback, the page the UI
	// finishes the sign-in on, and admins, the group whose members are
	// Kargo's admins, who may approve and promote Freight: the platform's
	// owners, by full path as the groups claim has it. Nobody else is given a
	// role, so Kargo refuses every request of anyone else who signs in.
	api: {
		service:  "kargo-api"
		port:     80
		podPort:  8080
		clientId: "kargo"
		admins:   Keycloak.groups.owners.path
		if Takes.kargo {
			host:     IngressGateway.hosts.kargo
			url:      "https://\(host)"
			callback: "\(url)/login"
		}
	}

	// The versions, from the cluster's pin, which only a cluster that names
	// the component sets (clusters.cue): elsewhere they are left open, and
	// the component renders nothing.
	let P = Cluster.pins.kargo
	if P != _|_ {
		version: P.version
		chart: version: P.version
		image: tag:     "v\(version)@\(P.digest)"
	}
}
