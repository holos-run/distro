package holos

// Headlamp names Headlamp, the Kubernetes SIG UI project's web UI for a
// cluster (kubernetes-sigs/headlamp): the release the headlamp component
// runs, its namespace, host and URL, and its Keycloak client.
//
// Headlamp holds no credential of its own for the cluster. A person signs
// in through Keycloak, and Headlamp sends their access token with every
// request to holos-authenticator at k8s.<domain> (PlatformAuthenticator),
// which verifies it and forwards the request as an impersonation of them. So
// Kubernetes RBAC decides what each person sees and may change, the audit
// log names them, and there is no authorization of Headlamp's own to keep
// in step with it.
//
// It runs in in-cluster mode where the authenticator routes a Host with the
// default port (inCluster, below), and out of cluster mode elsewhere. The
// Talos API server is not configured for Keycloak, so a token sent there is
// refused; the authenticator is the cluster's one door for a person's token.
Headlamp: {
	// version is the Headlamp release, and image its image, the tag kept
	// for the reader and the index digest the tag pointed to.
	version: Cluster.pins.headlamp.version
	image:   "ghcr.io/headlamp-k8s/headlamp:\(version)@\(Cluster.pins.headlamp.digest)"

	// namespace holds the server. It is in the mesh: the gateway reaches
	// it over HBONE, and it calls Keycloak and k8s.<domain> at their public
	// names, through the gateway, as any pod does.
	namespace: "headlamp"
	name:      "headlamp"
	// port is the server's plain HTTP port, its default, behind the
	// ingress gateway, which terminates TLS.
	port: 4466

	// host is its hostname on the ingress Gateway, and url its one public
	// URL, the base of its OIDC callback.
	host:     IngressGateway.hosts.headlamp
	url:      "https://\(host)"
	callback: "\(url)/oidc-callback"

	// clientId is the public client Headlamp logs in through, which a
	// platform controller Client in the server's namespace creates in the
	// realm. Its access tokens carry two audiences: its own, which Headlamp
	// checks when it receives one, and kubectl's, which the authenticator's
	// Backend requires (Keycloak.clients.kubectl).
	clientId: "headlamp"

	// inCluster is whether Headlamp runs in in-cluster mode, with the
	// in-cluster API server's address replaced by the authenticator's
	// (components/headlamp). In that mode Headlamp answers a visit with no
	// session with 401, which sends the browser to Keycloak and back
	// (-oidc-auto-login); out of cluster mode answers it with 502, and the
	// person sees an error page with a sign-in button. client-go's
	// in-cluster configuration sends Host k8s.<domain>:443, which only an
	// authenticator that routes the default port matches
	// (PlatformAuthenticator.defaultPort).
	inCluster: PlatformAuthenticator.defaultPort.released

	// context is the name of the in-cluster context, which Headlamp shows
	// as the cluster's name and puts in its URLs.
	context: Cluster.name
}
