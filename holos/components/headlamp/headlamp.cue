package holos

import "encoding/yaml"

// headlamp is Headlamp, the Kubernetes SIG UI project's web UI, at
// https://headlamp.<domain>, a link on the start page. Headlamp
// (components/headlamp.cue) holds the release, the names and the URL.
//
// A person signs in through Keycloak, with the public client headlamp and
// PKCE, and Headlamp keeps their tokens in an HTTP-only cookie. Every
// request to the cluster goes, with the person's access token as its
// bearer, to holos-authenticator at k8s.<domain>, which verifies the token
// and forwards the request to the API server as an impersonation of them
// (PlatformAuthenticator). So:
//
//   - Kubernetes RBAC is the only authorization. A site owner is
//     cluster-admin through /platform/owners; a claim's owner or editor sees
//     what the claim's RoleBindings grant them. Who may use Headlamp at all
//     is who may use kubectl: the people PlatformAuthenticator.users names.
//   - Headlamp's ServiceAccount has no RBAC and no token: the pod does not
//     mount one. Nothing a person does in Headlamp acts as Headlamp.
//   - The audit log names the person, oidc:<username>, as for kubectl.
//
// The access token is sent rather than the ID token because Keycloak's
// audience mappers write to the access token alone: the Client's
// ownAudience and audiences put headlamp and kubectl in its aud, the first
// for Headlamp's own check of the token and the second for the
// authenticator's Backend (oidc.clientID, Keycloak.clients.kubectl). The ID
// token's aud is headlamp alone, which the authenticator refuses.
//
// Every kind's CRD comes from an earlier component: Client and the
// security.holos.run ReferenceGrant from the platform controller, HTTPRoute
// from gateway-api. The Instance the Client names is keycloak-realm's.

let H = Headlamp
let NS = H.namespace
let Name = H.name
let Labels = {"app.kubernetes.io/name": Name}

// CAMount is where trust-manager's private-ca ConfigMap is mounted, and
// CACert the private root's path in it: the issuer of the certificates on
// keycloak.<domain> and k8s.<domain>, which the kubeconfig names for both.
let CAMount = "/etc/ssl/private-ca"
let CACert = "\(CAMount)/\(PrivateCA.bundleKey)"

// KubeconfigMount is where the kubeconfig ConfigMap is mounted.
let KubeconfigMount = "/etc/headlamp"
let Kubeconfig = "\(KubeconfigMount)/kubeconfig"

// KubeconfigData is the kubeconfig Headlamp reads: one cluster, the
// authenticator's host, and one user, an oidc auth-provider with the public
// client and no secret. Headlamp reads the auth-provider's client-id,
// idp-issuer-url, idp-certificate-authority and scope (comma-separated) to
// run the login; client-go's oidc auth-provider, which kubectl removed, is
// never loaded.
let KubeconfigData = {
	apiVersion: "v1"
	kind:       "Config"
	clusters: [{
		name: H.context
		cluster: {
			server:                  "https://\(PlatformAuthenticator.host)"
			"certificate-authority": CACert
		}
	}]
	users: [{
		name: "oidc"
		user: "auth-provider": {
			name: "oidc"
			config: {
				"client-id":                 H.clientId
				"idp-issuer-url":            Keycloak.issuer
				"idp-certificate-authority": CACert
				scope:                       "profile,email,\(Keycloak.groupsClaim)"
			}
		}
	}]
	contexts: [{
		name: H.context
		context: {
			cluster: H.context
			user:    "oidc"
		}
	}]
	"current-context": H.context
}

holos: spec: artifacts: [(#ResourcesArtifact & {
	resources: {
		// Its route is on the ingress Gateway's shared listener, which
		// admits the platform's namespaces alone (IngressGateway.routes).
		Namespace: (NS): metadata: labels: Istio.ambient & IngressGateway.routes

		// The server's own identity, which no RoleBinding names and whose
		// token is never mounted.
		ServiceAccount: (Name): {
			metadata: namespace: NS
			automountServiceAccountToken: false
		}

		ConfigMap: "\(Name)-kubeconfig": {
			metadata: namespace: NS
			data: kubeconfig:    yaml.Marshal(KubeconfigData)
		}

		Deployment: (Name): {
			metadata: namespace: NS
			spec: {
				// One replica: Headlamp keeps a login in progress in
				// memory, keyed by its state, so the callback must reach
				// the pod that started it.
				replicas: 1
				selector: matchLabels: Labels
				template: {
					metadata: labels: Labels
					spec: {
						serviceAccountName:           Name
						automountServiceAccountToken: false
						securityContext: {
							runAsNonRoot: true
							// The image's headlamp user is a system user
							// with no fixed ID, so the pod names one.
							runAsUser:  65532
							runAsGroup: 65532
							fsGroup:    65532
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  Name
							image: H.image
							// The image's entrypoint is the server with its
							// frontend and plugins directories; these
							// flags follow them.
							args: Args
							ports: [{name: "http", containerPort: H.port}]
							// The kubelet's probes reach an ambient pod from
							// 169.254.7.127, which cilium-resources' policy
							// admits. The frontend's root answers once the
							// server listens.
							livenessProbe: httpGet: {
								path: "/"
								port: "http"
							}
							readinessProbe: httpGet: {
								path: "/"
								port: "http"
							}
							volumeMounts: [
								{name: "private-ca", mountPath: CAMount, readOnly: true},
								{name: "kubeconfig", mountPath: KubeconfigMount, readOnly: true},
								// The server writes nothing it must keep,
								// but plugins and Go's caches want a home.
								{name: "home", mountPath: "/home/headlamp"},
								{name: "tmp", mountPath: "/tmp"},
							]
							env: [{name: "HOME", value: "/home/headlamp"}]
							resources: {
								requests: {cpu: "10m", memory: "64Mi"}
								limits: memory: "256Mi"
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
						}]
						volumes: [
							// Not optional: without the root the server
							// cannot reach the issuer or the
							// authenticator, so the pod waits for it.
							{name: "private-ca", configMap: name: PrivateCA.bundle},
							{name: "kubeconfig", configMap: name: "\(Name)-kubeconfig"},
							{name: "home", emptyDir: {}},
							{name: "tmp", emptyDir: {}},
						]
					}
				}
			}
		}

		Service: (Name): {
			metadata: namespace: NS
			spec: {
				selector: Labels
				ports: [{name: "http", port: H.port, targetPort: "http"}]
			}
		}

		HTTPRoute: (Name): {
			metadata: namespace: NS
			spec: {
				parentRefs: [IngressGateway.parentRef]
				hostnames: [H.host]
				rules: [{backendRefs: [{name: Name, port: H.port}]}]
			}
		}

		// The login client: public, so no secret, with the standard flow
		// to Headlamp's callback alone. Headlamp's server makes the code
		// exchange, with PKCE (-oidc-use-pkce), so the browser never holds
		// a token and no web origin is needed. ownAudience and audiences
		// put headlamp and kubectl in the access token's aud (above). The
		// client gets the realm's default scopes, groups among them.
		Client: (Name): {
			metadata: namespace: NS
			spec: {
				clientId:    H.clientId
				type:        "public"
				description: "Headlamp"
				instanceRef: PlatformController.instance
				redirectUris: [H.callback]
				ownAudience: true
				audiences: [Keycloak.clients.kubectl]
			}
		}

		// The Client names the Instance in keycloak, another namespace,
		// which the platform controller allows only with a ReferenceGrant
		// there, from Clients in this namespace to that one Instance.
		ReferenceGrant: "\(Name)-clients": {
			apiVersion: "security.holos.run/v1alpha1"
			metadata: namespace: PlatformController.instance.namespace
			spec: {
				from: [{
					group:     "keycloak.holos.run"
					kind:      "Client"
					namespace: NS
				}]
				to: [{
					group: "keycloak.holos.run"
					kind:  "Instance"
					name:  PlatformController.instance.name
				}]
			}
		}
	}
}).artifact]

// Args are the server's flags (backend/pkg/config/config.go at the
// release):
//
//   - -kubeconfig, the one context above, and no -in-cluster.
//   - -oidc-use-pkce, since the client is public.
//   - -oidc-use-access-token, the token with both audiences (above).
//   - -oidc-use-cookie, so the tokens stay in an HTTP-only cookie, as
//     in-cluster mode keeps them, and never in the browser's storage.
//   - -oidc-callback-url, the Client's one redirect URI, rather than one
//     derived from the request's Host.
//
// Never -insecure-ssl or -oidc-skip-tls-verify: the private root is in the
// kubeconfig, for the issuer and for the authenticator alike. Never
// -enable-helm or -allow-kubeconfig-changes: the one cluster is the
// kubeconfig's.
let Args = [
	"-port=\(H.port)",
	"-kubeconfig=\(Kubeconfig)",
	"-oidc-use-pkce",
	"-oidc-use-access-token",
	"-oidc-use-cookie",
	"-oidc-callback-url=\(H.callback)",
]
