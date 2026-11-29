package holos

// MachinesAPI names machines-api (the Machines_Service_On_Marina planning
// project), a Go server from holos-run/machines-api that answers a stock fly
// CLI on the cluster: the release the machines-api component runs, its
// namespace and host, the issuer and audience of the tokens it accepts, and
// the ServiceAccount an app's token must be for. Only marina takes the
// component (clusters.cue).
MachinesAPI: {
	// version is the holos-run/machines-api release, and image its distroless
	// nonroot image, the tag kept for the reader and the index digest the tag
	// pointed to. The release workflow pushes it; a person commits the digest
	// to the cluster's pins (pins/<cluster>.cue, machinesAPI).
	version: Cluster.pins.machinesAPI.version
	image:   "ghcr.io/holos-run/machines-api:v\(version)@\(Cluster.pins.machinesAPI.digest)"

	// namespace holds the server. It is in the mesh, as the Secrets
	// Manager's is: the ingress gateway reaches it over HBONE. It carries
	// Substrate.api.access, which Substrate's API server admits a namespace's
	// pods by, for the item that makes each Machine an actor
	// (machines-onto-substrate-actors).
	namespace: "machines-api"
	name:      "machines-api"
	// port is the server's plain HTTP port, behind the ingress gateway, which
	// terminates TLS.
	port: 8080

	// host is the one name the CLI's every plane points at, the Machines API,
	// uiex, GraphQL and the registry paths: machines-api.<ingressDomain>
	// (interview Q24), on the shared HTTPS listener.
	host: IngressGateway.hosts."machines-api"
	url:  "https://\(host)"

	// appDomain is the domain each app answers in, <app>.<ingressDomain>,
	// on the same wildcard listener (interview Q15). The server reports
	// <app>.<appDomain> as the app's hostname, which fly status prints.
	appDomain: IngressGateway.domain

	// issuer is the iss of the tokens the server accepts: the cluster's
	// ServiceAccount issuer, which on marina is the control plane endpoint,
	// https://api.marina.bank.internal:6443 (interview Q23, Q25). The server
	// verifies a token against the issuer's discovery document and JWKS, as
	// Substrate's API server does (components/substrate): with the pod's own
	// ServiceAccount mount, ca.crt to trust the API server's certificate and
	// the token as the bearer of calls to the issuer's own host, and no
	// other, since Talos has anonymous auth off and discovery answers 401
	// without one.
	issuer: Cluster.serviceAccountIssuer

	// audience is the server's own, the aud every token must carry, which
	// `kubectl machines token` asks the TokenRequest API for.
	audience: name

	// appServiceAccount is the one ServiceAccount name the server accepts a
	// token for (interview Q26). A claim that opts in renders a
	// ServiceAccount of this name in its namespace
	// (a-claim-opts-in-to-the-machines-api); the token's namespace is the app
	// it may act on.
	appServiceAccount: "\(name)-app"

	// principal is the server's own ServiceAccount as Substrate's access
	// policies write a member, with the user: prefix. A claim that opts in
	// makes it editor of the claim's atespace and of no other
	// (components/project, interview Q6).
	principal: "user:system:serviceaccount:\(namespace):\(name)"

	// group is the API group of the server's own kinds, Release and Machine,
	// which its repository ships as CRDs (the project's section 5), and
	// resources their plural names, which the Role an opted-in claim grants
	// the server names. Both kinds are refused in the claim's AppProject, so
	// only the server writes them.
	group: "machines.holos.run"
	kinds: ["Release", "Machine"]
	resources: ["releases", "machines"]

	// appSecret is the one Secret in an opted-in claim's namespace that holds
	// the app's secrets (the project's section 8).
	// The project component renders it, Opaque and with no data, so it
	// exists before the server writes to it, and the server may only get,
	// update and patch it by name: a Secret's type is immutable, so it can
	// never become a ServiceAccount token Secret. Its name is in the root
	// (#MachinesAPISecret, collections.cue), since the claim's registry entry
	// names it too.
	appSecret: #MachinesAPISecret

	// organization is the slug of the one organization the server answers
	// flyctl's organization calls with: the cluster's name.
	organization: Cluster.name
}
