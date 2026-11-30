package holos

import (
	"list"
	"strings"
)

// OAuth2Proxy is oauth2-proxy, the login in front of every browser-facing
// service the platform renders behind Keycloak: kagent's UI, through the
// kagent chart's subchart (components/kagent), each Planboard binding's
// board, in plain CUE (components/product-planboard), since a product's
// component renders only its two buckets and no chart, each Machines API
// app's name (components/machines-api) and each claim's route
// (ClaimRoute, components/project.cue). All read the image here, so they
// cannot drift apart. To bump a cluster, move its pins.oauth2Proxy to
// the new release and its index digest, and re-read the subchart's templates
// against the board's Deployment.
OAuth2Proxy: {
	// repository is the image's, the subchart's default registry and
	// repository, which kagent's values leave as they are.
	repository: "quay.io/oauth2-proxy/oauth2-proxy"
	// tag is the release, with the index digest it pointed to when pinned.
	// The subchart puts a tag with an @digest after the colon as it is.
	tag:   "\(Cluster.pins.oauth2Proxy.version)@\(Cluster.pins.oauth2Proxy.digest)"
	image: "\(repository):\(tag)"

	// caMount is where a proxy that reaches Keycloak at its public name,
	// through the ingress Gateway, mounts trust-manager's copy of the
	// private root (PrivateCA.bundle).
	caMount: "/etc/private-ca"

	// identityHeaders are the request headers an auth proxy names a person
	// with, which a route in front of a proxy that sets them for its
	// upstream removes from every request first: an app's on the Machines
	// API (components/machines-api) and a claim's (ClaimRoute). The four
	// oauth2-proxy sets with pass-user-headers are also removed spelled
	// with underscores for their dashes, which a server may read as the
	// same header. A filter takes at most 16 names.
	identityHeaders: list.Concat([userHeaders, [
		"X-Auth-Request-User",
		"X-Auth-Request-Email",
		"X-Auth-Request-Groups",
		"X-Auth-Request-Preferred-Username",
		"X-Auth-Request-Access-Token",
		"X-Forwarded-Access-Token",
	], [for H in userHeaders {strings.Replace(H, "-", "_", -1)}]])
	identityHeaders: list.MaxItems(16)

	// userHeaders are the headers oauth2-proxy names the person in for its
	// upstream with pass-user-headers.
	userHeaders: [
		"X-Forwarded-User",
		"X-Forwarded-Email",
		"X-Forwarded-Groups",
		"X-Forwarded-Preferred-Username",
	]
}
