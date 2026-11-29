package holos

// machines-api is the server that answers a stock fly CLI on the cluster
// (the Machines_Service_On_Marina planning project), at
// https://machines-api.<ingressDomain>: one Deployment of the release's
// distroless image, serving plain HTTP on 8080 behind the ingress gateway,
// which terminates TLS, in the mesh namespace machines-api. It is deployed the
// way the Secrets Manager is (components/secrets-manager).
//
// Every call carries one token, a Kubernetes ServiceAccount token of the
// app's ServiceAccount with the server's own audience, which
// `kubectl machines token` mints: the bearer on the API planes and the
// password of registry user x. The server verifies it against the cluster's
// issuer, accepts it only for MachinesAPI.appServiceAccount, and lets it act
// on the app its namespace names and no other (interview Q23, Q25, Q26). It
// acts under its own ServiceAccount and impersonates no one. It holds no
// grant of its own: a claim that opts in grants it what it needs in the
// claim's namespace and atespace (#Project.machinesAPI, components/project).
//
// MachinesAPI (components/machines-api.cue) holds the release, the names, the
// host, the issuer and the audience.

let MA = MachinesAPI
let NS = MA.namespace
let Name = MA.name
let Labels = {"app.kubernetes.io/name": Name}

// SATokenDir is the pod's own ServiceAccount mount, whose ca.crt is the
// cluster's CA, which signed the API server's certificate, and whose token is
// the bearer of the server's calls to the issuer's host for discovery and the
// JWKS, as for Substrate's API server (Authentication, components/substrate).
// The server sends it to no other host. The kubelet rotates the token in
// place, and the server reads the file for each call.
let SATokenDir = "/var/run/secrets/kubernetes.io/serviceaccount"

holos: spec: artifacts: [(#ResourcesArtifact & {
	resources: {
		Namespace: (NS): metadata: labels: Istio.ambient & Substrate.api.access

		// The server's own identity: its mesh identity, and the account
		// every Kubernetes call it makes is audited under. Fetching the
		// issuer's discovery document and JWKS needs no grant of its own:
		// the API server's default ClusterRoleBinding
		// system:service-account-issuer-discovery admits every
		// ServiceAccount.
		ServiceAccount: (Name): metadata: namespace: NS

		Deployment: (Name): {
			metadata: namespace: NS
			spec: {
				// One replica, replaced rather than rolled: later releases
				// keep each Machine's lease in memory (the project's
				// section 5), and two replicas would each hold their own.
				replicas: 1
				strategy: type:        "Recreate"
				selector: matchLabels: Labels
				template: {
					metadata: labels: Labels
					spec: {
						serviceAccountName:           Name
						automountServiceAccountToken: true
						securityContext: {
							runAsNonRoot: true
							runAsUser:    65532
							runAsGroup:   65532
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  Name
							image: MA.image
							env:   Env
							ports: [{name: "http", containerPort: MA.port}]
							// The kubelet's probes reach an ambient pod from
							// 169.254.7.127, which cilium-resources' policy
							// admits.
							livenessProbe: httpGet: {
								path: "/healthz"
								port: "http"
							}
							readinessProbe: httpGet: {
								path: "/healthz"
								port: "http"
							}
							resources: {
								requests: {cpu: "10m", memory: "32Mi"}
								limits: memory: "128Mi"
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
						}]
					}
				}
			}
		}

		Service: (Name): {
			metadata: namespace: NS
			spec: {
				selector: Labels
				ports: [{name: "http", port: MA.port, targetPort: "http"}]
			}
		}

		// Every path goes to the server: the Machines API under /v1, uiex
		// under /api/v1, GraphQL at /graphql, the registry under /v2, and
		// /healthz, which tells only the version.
		HTTPRoute: (Name): {
			metadata: namespace: NS
			spec: {
				parentRefs: [IngressGateway.parentRef]
				hostnames: [MA.host]
				rules: [{backendRefs: [{name: Name, port: MA.port}]}]
			}
		}
	}
}).artifact]

// Env is the server's configuration (cmd/machines-api at the release). It is
// the environment rather than flags, so a release older than the one that
// reads a setting still starts: the server refuses an unknown flag and
// ignores an unknown variable.
//
//   - MACHINES_API_LISTEN, the plain HTTP port, since TLS ends at the gateway.
//   - MACHINES_API_ISSUER, the cluster's ServiceAccount issuer. It must be
//     set: the server refuses to start without one.
//   - MACHINES_API_ISSUER_CA_FILE and MACHINES_API_ISSUER_TOKEN_FILE, the CA
//     the issuer's certificate is checked against and the bearer of calls
//     to the issuer's host, both from the pod's ServiceAccount mount.
//   - MACHINES_API_AUDIENCE, the aud every token must carry.
//   - MACHINES_API_SERVICE_ACCOUNT, the one ServiceAccount name a token may
//     be for.
//   - MACHINES_API_ORGANIZATION, the slug of the one organization flyctl is
//     shown.
let Env = [
	{name: "MACHINES_API_LISTEN", value: ":\(MA.port)"},
	{name: "MACHINES_API_ISSUER", value: MA.issuer},
	{name: "MACHINES_API_ISSUER_CA_FILE", value: "\(SATokenDir)/ca.crt"},
	{name: "MACHINES_API_ISSUER_TOKEN_FILE", value: "\(SATokenDir)/token"},
	{name: "MACHINES_API_AUDIENCE", value: MA.audience},
	{name: "MACHINES_API_SERVICE_ACCOUNT", value: MA.appServiceAccount},
	{name: "MACHINES_API_ORGANIZATION", value: MA.organization},
]
