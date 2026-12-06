package holos

import "list"

// MachinesAPIClaims are the objects each opted-in claim stands for in
// machines-api's namespace (MachinesAPI.appRoles.claims), by claim, in three
// groups, here so that the component that renders them reads them from one
// place: the machines-api component (components/machines-api) before the
// pin gate MachinesAPI.claimObjects, and the claim's own project-<claim>
// (components/project) from it.
//
//   - signin is the app's sign-in: its route, its Keycloak client, and its
//     oauth2-proxy with its cookie secret. The machines-api component has
//     rendered these since appRoles (0.11.0); the claim renders them from the
//     gate, unchanged in name and content.
//   - policy is the waypoint's check of the app's host as objects of the
//     claim's own: an AuthorizationPolicy with the host's two rules (rules)
//     and a RequestAuthentication with the app's audiences. Rendered by the
//     claim alone, from the gate.
//   - robot is the server's get on the claim's robot Secret, by name, as a
//     Role and RoleBinding of the claim's own. Rendered by the claim alone,
//     from the gate, with registryFront.
//
// rules are the claim's two rules of the waypoint's ALLOW policy, which the
// machines-api component's shared policy also lists for every claim until a
// later change removes them (the-shared-entries-and-the-hook-job-removed).
MachinesAPIClaims: {
	for APP, _ in MachinesAPI.appRoles.claims {(APP): #MachinesAPIClaim & {app: APP}}
}

// #MachinesAPIClaim is one opted-in claim's entry in MachinesAPIClaims from the
// app's name alone (MachinesAPI.appRoles.#AppClaim), so that the claim's render
// (#ClaimRender, components/project/claim.cue) builds it for a claim outside the
// collection too, such as the placeholder (#ClaimPlaceholder, collections.cue).
#MachinesAPIClaim: {
	app: string
	let MA = MachinesAPI
	let NS = MA.namespace
	let AR = MA.appRoles
	let APP = app
	let C = AR.#AppClaim & {"app": app}
	RULES=rules: [for R in [
		{
			to: [{operation: {hosts: C.hosts, methods: AR.reads}}]
			groups: [C.owner, C.editor, C.viewer]
		},
		{
			to: [{operation: {hosts: C.hosts, notMethods: AR.reads}}]
			groups: [C.owner, C.editor]
		},
	] {
		from: [{source: {
			principals: [C.proxy.principal]
			requestPrincipals: ["\(Keycloak.issuer)/*"]
		}}]
		to: R.to
		when: [
			{key: "request.auth.audiences", values: C.audiences},
			{key: "request.auth.claims[\(Keycloak.groupsClaim)]", values: list.SortStrings(R.groups)},
		]
	}]

	signin: #Resources & {
		// The app's own route: its host alone, in the apps' zone, to its
		// sign-in proxy, which removes a client's identity headers first.
		// On the ingress Gateway's apps listener (MachinesAPI.parentRef),
		// which admits routes from the server's namespace alone, where
		// this one is, though the claim's own Application renders it.
		HTTPRoute: (C.proxy.name): {
			metadata: namespace: NS
			spec: {
				parentRefs: [MA.parentRef]
				hostnames: [C.host]
				rules: [{
					filters: [{
						type: "RequestHeaderModifier"
						requestHeaderModifier: remove: MachinesAPIIdentityHeaders
					}]
					backendRefs: [{name: C.proxy.name, port: AR.proxyPort}]
				}]
			}
		}

		// The app's own client: public, standard flow to the app's
		// callback alone, with PKCE. It gets the realm's default
		// scopes.
		Client: (C.client): {
			metadata: namespace: NS
			spec: {
				clientId:    C.client
				type:        "public"
				description: "App \(APP) on the Machines API"
				instanceRef: PlatformController.instance
				redirectUris: [C.callback]
			}
		}

		// The proxy's own identity, which the waypoint's rules for the
		// app name. It calls no Kubernetes API.
		ServiceAccount: (C.proxy.name): {
			metadata: namespace: NS
			automountServiceAccountToken: false
		}

		// The app's sign-in proxy, one replica, as the board's: the
		// image kagent's runs (OAuth2Proxy), the chart's user, probes
		// and security context. The cookie secret is generated
		// (below) and the private root is trust-manager's ConfigMap.
		Deployment: (C.proxy.name): {
			metadata: namespace: NS
			spec: {
				replicas: 1
				selector: matchLabels: C.proxy.pods
				template: {
					metadata: labels: C.proxy.pods
					spec: {
						serviceAccountName:           C.proxy.name
						automountServiceAccountToken: false
						securityContext: {
							runAsNonRoot: true
							runAsUser:    2000
							runAsGroup:   2000
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  "oauth2-proxy"
							image: OAuth2Proxy.image
							args: (#MachinesAPIProxyArgs & {"C": C}).out
							env: [
								{
									name: "OAUTH2_PROXY_COOKIE_SECRET"
									valueFrom: secretKeyRef: {name: C.proxy.cookie, key: "cookie-secret"}
								},
								{name: "SSL_CERT_FILE", value: "\(MachinesAPIProxyCAMount)/\(PrivateCA.bundleKey)"},
							]
							ports: [{name: "http", containerPort: AR.proxyPort, protocol: "TCP"}]
							livenessProbe: httpGet: {path: "/ping", port: "http"}
							readinessProbe: httpGet: {path: "/ready", port: "http"}
							volumeMounts: [{name: "private-ca", mountPath: MachinesAPIProxyCAMount, readOnly: true}]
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
						volumes: [{name: "private-ca", configMap: name: PrivateCA.bundle}]
					}
				}
			}
		}

		Service: (C.proxy.name): {
			metadata: namespace: NS
			spec: {
				selector: C.proxy.pods
				ports: [{name: "http", port: AR.proxyPort, targetPort: AR.proxyPort, protocol: "TCP"}]
			}
		}

		// The proxy's cookie secret, 32 letters and digits, generated
		// here, where only platform owners read Secrets, one for each
		// app.
		(#GeneratedSecret & {
			name:      C.proxy.cookie
			namespace: NS
			generator: spec: secretKeys: ["cookie-secret"]
		}).resources
	}

	policy: #Resources & {
		// The host's two rules (rules, above), from the app's own
		// proxy with a token for the app's client or kubectl. ALLOW
		// policies on one target add up: a request is allowed when
		// any rule of any of them matches, so this policy beside the
		// shared one changes no answer, and once the shared one has
		// no rules of the app's, this is the whole of the app's.
		AuthorizationPolicy: (C.policy): {
			metadata: namespace: NS
			spec: {
				targetRefs: [AR.waypoint.ref]
				action: "ALLOW"
				rules:  RULES
			}
		}

		// The app's audiences, its own client's and kubectl's, as a
		// jwtRule of their own on the waypoint. istiod joins the
		// jwtRules of every RequestAuthentication on a target into
		// one Envoy filter, a provider for each, and passes a token
		// that any one of them verifies, or none at all
		// (pilot/pkg/security/authn/policy_applier.go,
		// convertToEnvoyJwtConfig, Istio 1.31). So a token for an
		// audience no rule on the waypoint names is a 403, which the
		// waypoint's log gives as
		// jwt_authn_access_denied{Audiences_in_Jwt_are_not_allowed}
		// (marina, 2026-11-30), but one
		// app's token passes this step on every app's host: the
		// AuthorizationPolicy's audiences condition (rules, above)
		// is what keeps it off another app's host.
		RequestAuthentication: (C.policy): {
			metadata: namespace: NS
			spec: {
				targetRefs: [AR.waypoint.ref]
				jwtRules: [{
					issuer:    Keycloak.issuer
					audiences: C.audiences
					fromHeaders: [{name: "Authorization", prefix: "Bearer "}]
					forwardOriginalToken: false
				}]
			}
		}
	}

	robot: #Resources & {
		let N = "\(MA.registryFront.rbac)-\(APP)"
		Role: (N): {
			metadata: namespace: NS
			rules: [{
				apiGroups: [""]
				resources: ["secrets"]
				resourceNames: ["\(MA.registryFront.secretPrefix)\(APP)"]
				verbs: ["get"]
			}]
		}
		RoleBinding: (N): {
			metadata: namespace: NS
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "Role"
				name:     N
			}
			subjects: [{kind: "ServiceAccount", name: MA.server, namespace: NS}]
		}
	}
}

// MachinesAPIIdentityHeaders are the request headers an auth proxy names a
// person with, which each app's route removes from every request before the
// sign-in proxy, as the board's route does (components/product-planboard):
// the four the proxy sets for the app, also spelled with underscores for
// their dashes, and the rest (OAuth2Proxy.identityHeaders). A filter takes
// at most 16 names, so other spellings that mix dashes and underscores are
// left to the server, which takes off every spelling of these with an
// underscore, and the token headers, again.
MachinesAPIIdentityHeaders: OAuth2Proxy.identityHeaders

// MachinesAPIProxyCAMount is where the private-ca ConfigMap is mounted in the
// sign-in proxies, which reach Keycloak at its public name through the
// ingress gateway.
MachinesAPIProxyCAMount: "/etc/private-ca"

// #MachinesAPIProxyArgs are a sign-in proxy's arguments for one claim C,
// every one stated, with no configuration file, as the board's are
// (components/product-planboard):
//
//   - The claim's own client, public, with PKCE, so there is no client
//     secret; a secret file of /dev/null gets past oauth2-proxy's check for
//     one. The scopes are the realm's defaults, groups among them. The
//     callback is the app's own.
//   - The upstream is the app plane's Service, dialed by its name so
//     ztunnel sends it through the waypoint, with the Host kept, which the
//     server reads the app from. It sends the session's ID token as the
//     bearer, which the waypoint checks and removes, and the person's
//     identity in the X-Forwarded user, email, preferred username and
//     groups headers, which the app receives (pass-user-headers); never the
//     access token.
//   - skip-jwt-bearer-tokens with kubectl's audience: a request that brings
//     a realm ID token for kubectl, or for this claim's client, as a bearer
//     passes without a session, so curl reaches an app with the token a
//     person signs in to kubectl with. A token for another app's client is
//     refused here, and again by the waypoint.
//   - Any realm user may sign in: the waypoint decides. cookie-refresh
//     renews the five-minute ID token once the session is a minute old. The
//     provider button is skipped, so a request with no session goes
//     straight to Keycloak. Not reverse-proxy, so a client's
//     X-Forwarded-Host is not read.
#MachinesAPIProxyArgs: {
	let AR = MachinesAPI.appRoles
	C: _
	out: [
		"--http-address=0.0.0.0:\(AR.proxyPort)",
		"--provider=oidc",
		"--oidc-issuer-url=\(Keycloak.issuer)",
		"--client-id=\(C.client)",
		"--client-secret-file=/dev/null",
		"--code-challenge-method=S256",
		"--scope=openid profile email groups",
		"--redirect-url=\(C.callback)",
		"--upstream=\(AR.upstream)",
		"--pass-host-header=true",
		"--pass-authorization-header=true",
		"--set-authorization-header=false",
		"--pass-access-token=false",
		"--pass-user-headers=true",
		"--pass-basic-auth=false",
		"--skip-jwt-bearer-tokens=true",
		"--extra-jwt-issuers=\(Keycloak.issuer)=\(Keycloak.clients.kubectl)",
		"--cookie-refresh=1m",
		"--cookie-secure=true",
		"--cookie-samesite=lax",
		"--email-domain=*",
		"--skip-provider-button=true",
	]
}
