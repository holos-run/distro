package holos

import (
	"encoding/json"
	"encoding/yaml"
	"list"
)

// holos-authenticator puts the Kubernetes API server at https://k8s.<domain>
// behind a Keycloak login (overview §4, interview Q60 to Q63): a person's
// kubeconfig carries the ID token kubelogin prints for the kubectl client,
// and the API server sees the request as an impersonation of them, with their
// groups, as PlatformAuthenticator.#User and #Group name them: oidc:<username>
// with their groups by full path, or from 0.25.0 (oidcNames) oidc:<email>
// with oidc:<full path>, so Kubernetes RBAC does the rest.
// PlatformAuthenticator (components/holos-authenticator.cue) holds the
// release, the names, and the users and groups that may be impersonated.
//
// holos-authenticator is an Envoy external authorization server, gRPC
// on 9000, and a controller that reads Backend resources in its own
// namespace. It is not a proxy: Envoy asks it about each request, and it
// verifies the bearer token as an ID token (signature against the realm's
// JWKS, iss, aud the Backend's client ID, exp, nbf) and answers OK with three
// headers to set, or 401 or 403. A request takes this path:
//
//	kubectl
//	  -> <gateway address>:443, the ingress Gateway's k8s listener (TLS passthrough)
//	  -> this namespace's TLSRoute, to this component's Gateway's ClusterIP
//	     Service
//	  -> the Gateway's listener for k8s.<domain>, which terminates TLS
//	  -> ext_authz (the CUSTOM AuthorizationPolicy) to the manager, which
//	     denies a request carrying any Impersonate-* or x-impersonate-groups
//	     header, verifies the token and overwrites Impersonate-User,
//	     x-impersonate-groups (the forwarded groups, joined by |) and
//	     Authorization (the impersonator's token)
//	  -> TrafficExtension: Lua splits x-impersonate-groups into one
//	     Impersonate-Group each, and removes it
//	  -> the HTTPRoute to the kubernetes Service in default, with TLS to the
//	     API server (DestinationRule)
//	  -> the API server, which authenticates the impersonator, checks that it
//	     may impersonate that user and each group, and authorizes the request
//	     as the impersonated user
//
// The Gateway is its own, as the Substrate shim's is, so the impersonator's
// token and the Lua never touch the ingress Gateway: a client cannot have an
// x-impersonate-groups header turned into Impersonate-Group on its way to any
// other backend.
//
// It comes after keycloak-realm in the registry: the Backend verifies tokens
// against the realm's issuer, and it impersonates the realm's users and
// groups. It needs istiod's extension provider and ingress-gateway's k8s
// listener, both earlier, and the Gateway API CRDs and the private-ca
// ClusterIssuer and ConfigMap. The manager registers no admission webhook.

let HA = PlatformAuthenticator
let SMB = HA.secretsManager
let DW = HA.delegatedWrites
let DN = DelegatedWrites
let HAB = HA.holosAPI
let FC = HA.formChanges

// DWB are the delegated writes' Backends where the cluster has them, by
// their names in PlatformAuthenticator.delegatedWrites, and the forms', formWrites
// and siteWrites (PlatformAuthenticator.formChanges), each with what differs:
// the groups it forwards, the extras it stamps and the pods it admits.
let DWB = {
	let Record = [for X, C in DN.claims {key: X, valueClaim: C}]
	let Owners = (HA.#Group & {claim: Keycloak.groups.owners.path}).out
	let Broker = {
		namespace: DN.broker.namespace
		labels:    DN.broker.labels
	}
	if DW.enabled {
		writes: DW.writes & {
			groups: {
				anyOf: [DN.nobody]
				noneOf: list.SortStrings([Owners, DN.claimers])
			}
			extra: Record
			from:  Broker
		}
		firstWrite: DW.firstWrite & {
			groups: {
				anyOf: [DN.claimers]
				noneOf: [Owners]
			}
			extra: Record
			from:  Broker
		}
	}
	if FC.enabled {
		// A form's record names one group, its project's owners or editors,
		// which the console wrote. No list of projects is kept here: the
		// impersonators' few rights and the policy below hold the write. Purpose
		// lets the policy tell the record of a delete from the record of a form.
		let Purpose = [if FC.deletes.enabled {{key: FC.deletes.extra, valueClaim: "holos_purpose"}}]
		formWrites: FC.writes & {
			groups: noneOf: list.SortStrings([Owners, DN.claimers])
			extra: list.Concat([Record, Purpose])
			from: Broker
		}
		if FC.sites.enabled {siteWrites: FC.sites & {
			groups: noneOf: list.SortStrings([Owners, DN.claimers])
			extra: list.Concat([Record, Purpose, [{key: HAB.extra.key, valueClaim: "holos_purpose"}]])
			from: {
				namespace: HolosAPI.namespace
				labels: "app.kubernetes.io/name": HolosAPI.server
			}
		}}
	}
}

// ClaimersOff is whether kubectl's and the Secrets Manager's Backends drop the
// claimers group (DelegatedWrites.claimers): where the cluster serves the
// ProjectRoot, whose creation that group admits, or has the delegated
// writes' Backends. A realm group of that path, or a console role, must not
// make a person a claimer through either. Elsewhere the group means nothing,
// and the Backends are unchanged.
let ClaimersOff = ProjectRoot.enabled || DW.enabled

// RestrictedPorts are the gateway's listener ports that a NetworkPolicy
// admits only some pods to, each a Backend's that only one workload may
// reach. OpenPorts are every other TCP port, as ranges, which the Secrets
// Manager's policy admits from every source: NetworkPolicies add up, so a
// port one policy left open no other could close.
let RestrictedPorts = list.Sort([if SMB.enabled {SMB.port}, for _, B in DWB {B.port}, if HAB.enabled {HAB.port}], list.Ascending)
let OpenPorts = [
	for i, P in RestrictedPorts
	let From = [if i == 0 {1}, RestrictedPorts[i-1] + 1][0]
	if From < P {{port: From, endPort: P - 1, protocol: "TCP"}},
	if len(RestrictedPorts) > 0 && RestrictedPorts[len(RestrictedPorts)-1] < 65535 {
		{port: RestrictedPorts[len(RestrictedPorts)-1] + 1, endPort: 65535, protocol: "TCP"}
	},
]
let GW = HA.gateway
let IG = IngressGateway
let NS = HA.namespace
let Name = HA.name
let Labels = {"app.kubernetes.io/name": Name}

// The vendored release (vendor/<version>/crd), for each version a cluster pins
// (Cluster.pins.holosAuthenticator): the Backend CRD from
// holos-run/authenticator at tag v<version>,
// config/crd/holos-authenticator/bases, unmodified. 0.22.0's:
//
//	crd/authenticator.holos.run_backends.yaml      sha256:c05dfcc287b92800e8f5d56979b897fe0b27080304bebcbca31fef056644211f
//
// 0.23.0's: the Backend CRD, whose anyOf description now names the
// GroupGrant, and the GroupGrant CRD, which only a release from 0.23.0
// vendors (PlatformAuthenticator.groupGrants):
//
//	crd/authenticator.holos.run_backends.yaml      sha256:8ea3a74b031ec1c13e49ec8670d740fb7a3168ade5cf5648e56b24ea1f0c7dff
//	crd/authenticator.holos.run_groupgrants.yaml   sha256:eca341e0759b869b39818be3c0266706c97b37379fda7e9d85da49ccf60d5564
//
// 0.25.0's, from commit 5acb525, vendored before the tag is pushed and as the
// release ships it: the Backend CRD, with oidc.requireEmailVerified,
// oidc.lowercaseUsername, oidc.lowercaseGroups and requirePrefix
// (PlatformAuthenticator.oidcNames), and the GroupGrant CRD, unchanged:
//
//	crd/authenticator.holos.run_backends.yaml      sha256:abb120e357fa0363f200895c272520cf59dc752c078efabd0213b48357fea26a
//	crd/authenticator.holos.run_groupgrants.yaml   sha256:eca341e0759b869b39818be3c0266706c97b37379fda7e9d85da49ccf60d5564
//
// 0.25.1's are 0.25.0's, byte for byte: the release only adds a signer.
//
// 0.26.0's, from holos-run/authenticator commit 7e9040d on its branch
// delegated-backends, vendored before the tag is pushed: the Backend CRD, with
// oidc.requiredClaims and extra keys that may hold '/'
// (PlatformAuthenticator.delegatedWrites), and the GroupGrant CRD, unchanged.
// Vendor it again from the tag if the release differs:
//
//	crd/authenticator.holos.run_backends.yaml      sha256:48f81d31ab0ac7af1679ab0a4de49bfd404f28ad2db6edc48f8d7b1f8ace9ea7
//	crd/authenticator.holos.run_groupgrants.yaml   sha256:eca341e0759b869b39818be3c0266706c97b37379fda7e9d85da49ccf60d5564
//
// The manager's Deployment and RBAC are written here rather than vendored
// from the release's config/deploy, so they carry the brand's names and the
// mesh's needs.
let Vendor = "vendor/\(HA.version)"

// GatewayRef is this component's Gateway, as the policies' targetRefs name
// it, so that each applies to this Gateway alone.
let GatewayRef = {
	group: "gateway.networking.k8s.io"
	kind:  "Gateway"
	name:  GW.name
}

// APIServer is the kubernetes Service in default, the API server as pods
// reach it, and host its name in Istio's registry. Its endpoint is the
// control plane's address on 6443, a host-network static pod, which pods
// reach as they always do.
let APIServer = {
	namespace: "default"
	name:      "kubernetes"
	port:      443
	host:      "\(name).\(namespace).svc.\(Cluster.network.dnsDomain)"
	// sni is the name the API server's serving certificate is checked for,
	// one of the names Talos issues it for.
	sni: "\(name).\(namespace).svc"
}

// GroupsHeader is the header the manager writes the forwarded groups into,
// joined by Separator, its --impersonate-groups-header default and the
// Backend's groupsHeaderSeparator default. Envoy's ext_authz drops an
// appended header the request did not carry, so the manager overwrites one
// header and the Lua below splits it.
let GroupsHeader = "x-impersonate-groups"
let Separator = "|"

// Lua is the TrafficExtension's filter, with the header and the separator
// from here. It removes GroupsHeader and adds one Impersonate-Group per group
// in it, trimmed. The manager has
// already refused a request that carried the header, and refuses a group
// holding the separator or leading or trailing space, so what the Lua reads
// is the manager's own value. Unphased, it runs after ext_authz (README.md,
// holos-authenticator).
let Lua = """
	-- \(GroupsHeader): g1\(Separator)g2 to Impersonate-Group: g1, Impersonate-Group: g2.
	function envoy_on_request(handle)
	  local sep = "\(Separator)"
	  local class = sep:gsub("%W", "%%%0")
	  local joined = handle:headers():get("\(GroupsHeader)")
	  if joined == nil or joined == "" then
	    return
	  end
	  handle:headers():remove("\(GroupsHeader)")
	  for group in string.gmatch(joined, "([^" .. class .. "]+)") do
	    local g = group:gsub("^%s*(.-)%s*$", "%1")
	    if g ~= "" then
	      handle:headers():add("Impersonate-Group", g)
	    end
	  end
	end
	"""

// OIDCNames are a Backend's oidc fields that make PlatformAuthenticator's
// names (oidcNames), beside usernameClaim and usernamePrefix: the groups
// prefix, and the email_verified and lowercase options. The Backend that sets
// them sets requirePrefix too.
let OIDCNames = {
	groupsPrefix:         HA.groupsPrefix
	requireEmailVerified: true
	lowercaseUsername:    true
	lowercaseGroups:      true
}

// CAMount is where the manager mounts the private root, which it adds to
// Go's system trust (Deployment, below).
let CAMount = "/etc/ssl/private-ca"

holos: spec: tasks: (#FileTasks & {
	files: [for F in [
		"authenticator.holos.run_backends",
		if HA.groupGrants.released {"authenticator.holos.run_groupgrants"},
	] {"\(Vendor)/crd/\(F).yaml"}]

	// Argo CD does not prune the CRDs: deleting one deletes every Backend, and
	// kubectl through k8s.<domain> with them, or every GroupGrant, and with
	// them the groups the claims add to the Backend.
	patches: [{
		target: {
			group: "apiextensions.k8s.io"
			kind:  "CustomResourceDefinition"
		}
		patch: yaml.Marshal({
			apiVersion: "apiextensions.k8s.io/v1"
			kind:       "CustomResourceDefinition"
			metadata: {
				name: "any"
				annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
			}
		})
	}]

	resources: {
		// In the mesh, so ztunnel enforces the gRPC policy below. The
		// gateway's pods are not captured: istiod labels every gateway it
		// deploys istio.io/dataplane-mode: none.
		Namespace: (NS): metadata: labels: Istio.ambient

		// The manager's own identity. It reads Backends, writes their
		// status and events, holds its leader election Lease, and mints
		// the impersonator's token, all in this namespace: it watches only
		// its own namespace, by POD_NAMESPACE, so a Backend anywhere else
		// is never served. So one Role, from the release's RBAC markers
		// (cmd/holos-authenticator/main.go), without their secrets get,
		// which only a Backend's credentialsSecretRef needs. From 0.23.0
		// (PlatformAuthenticator.groupGrants) it also reads GroupGrants and
		// writes their status: the manager watches them and does not start
		// without that right.
		ServiceAccount: (Name): metadata: namespace: NS
		Role: (Name): {
			metadata: namespace: NS
			rules: [
				{
					apiGroups: ["authenticator.holos.run"]
					resources: ["backends"]
					verbs: ["get", "list", "watch"]
				},
				{
					apiGroups: ["authenticator.holos.run"]
					resources: ["backends/status"]
					verbs: ["get", "patch", "update"]
				},
				{
					apiGroups: ["authenticator.holos.run"]
					resources: ["backends/finalizers"]
					verbs: ["update"]
				},
				if HA.groupGrants.released {
					apiGroups: ["authenticator.holos.run"]
					resources: ["groupgrants"]
					verbs: ["get", "list", "watch"]
				},
				if HA.groupGrants.released {
					apiGroups: ["authenticator.holos.run"]
					resources: ["groupgrants/status"]
					verbs: ["get", "patch", "update"]
				},
				{
					apiGroups: [""]
					resources: ["events"]
					verbs: ["create", "patch"]
				},
				{
					apiGroups: ["coordination.k8s.io"]
					resources: ["leases"]
					verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
				},
				{
					apiGroups: [""]
					resources: ["serviceaccounts/token"]
					resourceNames: [HA.impersonator, if SMB.enabled {SMB.impersonator}, for _, B in DWB {B.impersonator}, if HAB.enabled {HAB.impersonator}]
					verbs: ["create"]
				},
			]
		}
		RoleBinding: (Name): {
			metadata: namespace: NS
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "Role"
				name:     Name
			}
			subjects: [{
				kind:      "ServiceAccount"
				name:      Name
				namespace: NS
			}]
		}

		// The impersonator: the identity the API server authenticates every
		// forwarded request as, with a token the manager mints for an hour
		// and renews. It may impersonate the users and the groups
		// PlatformAuthenticator lists, by name, and do nothing else, so a
		// stolen token can become only those. The API server adds
		// system:authenticated to an impersonated user itself, which needs
		// no grant. resourceNames are never empty: an empty list would allow
		// every name. Where PlatformAuthenticator.groupGrants is on, each
		// claim adds a ClusterRole of its own for its owner group and its
		// owners (components/project), so these rules can later shrink to
		// the platform's own names.
		ServiceAccount: (HA.impersonator): metadata: namespace: NS
		ClusterRole: (HA.impersonator): rules: [
			{
				apiGroups: [""]
				resources: ["users"]
				verbs: ["impersonate"]
				resourceNames: HA.users & [_, ...]
			},
			{
				apiGroups: [""]
				resources: ["groups"]
				verbs: ["impersonate"]
				resourceNames: list.SortStrings(HA.groups) & [_, ...]
			},
		]
		ClusterRoleBinding: (HA.impersonator): {
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "ClusterRole"
				name:     HA.impersonator
			}
			subjects: [{
				kind:      "ServiceAccount"
				name:      HA.impersonator
				namespace: NS
			}]
		}

		// /platform/owners is cluster-admin (interview Q63), as it is Argo
		// CD's role:admin. The subject is the group, as the Backend forwards
		// it (PlatformAuthenticator.#Group), so access follows membership in
		// the realm, not this file.
		ClusterRoleBinding: "platform-owners-cluster-admin": {
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "ClusterRole"
				name:     "cluster-admin"
			}
			subjects: [{
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "Group"
				name: (HA.#Group & {claim: Keycloak.groups.owners.path}).out
			}]
		}

		// The manager: the ext_authz server and the Backend controller in one
		// process. Two replicas, preferably on two nodes, as the gateway has:
		// every replica answers ext_authz from its own copy of the Backends,
		// and leader election decides only which one writes their status.
		// The ext_authz provider does not fail open, so with no replica up
		// every request through k8s.<domain> gets 403; the talosconfig
		// kubeconfig still works. A cluster may run one (#Cluster.sizing),
		// and is then without k8s.<domain> while it restarts.
		Deployment: (Name): {
			metadata: namespace: NS
			spec: {
				replicas: Cluster.sizing.replicas.authenticator
				selector: matchLabels: Labels
				template: {
					metadata: labels: Labels
					spec: {
						serviceAccountName: Name
						securityContext: {
							runAsNonRoot: true
							runAsUser:    65532
							runAsGroup:   65532
							seccompProfile: type: "RuntimeDefault"
						}
						topologySpreadConstraints: [{
							maxSkew:           1
							topologyKey:       "kubernetes.io/hostname"
							whenUnsatisfiable: "ScheduleAnyway"
							labelSelector: matchLabels: Labels
						}]
						containers: [{
							name:  "manager"
							image: HA.image
							args:  Args
							env: [
								// The namespace it watches, mints tokens in and
								// holds its Lease in.
								{
									name: "POD_NAMESPACE"
									valueFrom: fieldRef: fieldPath: "metadata.namespace"
								},
								// The private root, for OIDC discovery and the
								// JWKS at Keycloak's public URL, through the
								// ingress Gateway, whose certificate the private
								// CA issues. The root is minted in the cluster
								// and is not in git (Q52), so the Backend's
								// oidc.caBundle, base64 PEM, stays empty, and an
								// empty caBundle uses Go's system pool. With
								// SSL_CERT_DIR set, Go reads every file in the
								// directory after the image's SSL_CERT_FILE, as
								// holos-controller's manager does. Go reads the
								// pool once, so a new root needs a restart.
								{name: "SSL_CERT_DIR", value: CAMount},
							]
							ports: [
								{name: "grpc", containerPort: HA.grpcPort},
								{name: "health", containerPort: HealthPort},
							]
							// The kubelet's probes reach an ambient pod from
							// 169.254.7.127, which cilium-resources' policy
							// admits and ztunnel's policy does not see.
							livenessProbe: httpGet: {
								path: "/healthz"
								port: "health"
							}
							readinessProbe: httpGet: {
								path: "/readyz"
								port: "health"
							}
							volumeMounts: [{name: "private-ca", mountPath: CAMount, readOnly: true}]
							resources: {
								requests: {cpu: "10m", memory: "64Mi"}
								limits: memory: "128Mi"
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
						}]
						// Not optional: trust-manager comes earlier in the
						// registry, and without the root no Backend is
						// ready.
						volumes: [{name: "private-ca", configMap: name: PrivateCA.bundle}]
						terminationGracePeriodSeconds: 10
					}
				}
			}
		}

		// The extension provider's Service (components/istiod), the gRPC
		// port alone.
		Service: (Name): {
			metadata: namespace: NS
			spec: {
				selector: Labels
				ports: [{name: "grpc", port: HA.grpcPort, targetPort: "grpc", appProtocol: "grpc"}]
			}
		}

		// The Check response carries the impersonator's token, so only the
		// gateway may call the gRPC port: ztunnel admits the gateway's mesh
		// identity, over HBONE, and refuses every other pod and every other
		// port. The gateway's pods are not in ambient but speak HBONE to an
		// ambient workload themselves, with that identity. istio-cni lets the
		// manager's node's own network namespace through unchecked, for the
		// kubelet's probes, so a hostNetwork pod on that node is not refused:
		// only cilium and the ceph-csi node plugin run there today.
		AuthorizationPolicy: "\(Name)-grpc": {
			metadata: namespace: NS
			spec: {
				selector: matchLabels: Labels
				action: "ALLOW"
				rules: [{
					from: [{source: principals: [GW.principal]}]
					to: [{operation: ports: ["\(HA.grpcPort)"]}]
				}]
			}
		}

		// kubectl's Backend: k8s.<domain> to this cluster's API server. The
		// token's aud must be the kubectl client (interview Q61, ADR 0002),
		// whose ID token kubelogin already caches for the Substrate shim.
		// The user and the groups are PlatformAuthenticator's names: from
		// 0.25.0 (oidcNames) oidc:<email>, with email_verified required,
		// and oidc:<group>, both lowercased, and a name without its prefix
		// refused; before it oidc:<preferred_username> and the groups' full
		// paths. Only HA.groups are forwarded. server.url is what the
		// manager reports; Envoy dials the API server by the HTTPRoute.
		Backend: (HA.backend): {
			metadata: namespace: NS
			spec: {
				host: HA.host
				server: url: "https://\(APIServer.sni)"
				oidc: {
					issuerURL:      Keycloak.issuer
					clientID:       Keycloak.clients.kubectl
					usernameClaim:  HA.usernameClaim
					usernamePrefix: HA.usernamePrefix
					groupsClaim:    Keycloak.groupsClaim
					if HA.oidcNames.released {OIDCNames}
				}
				if HA.oidcNames.released {requirePrefix: true}
				groupMapping: {
					anyOf: list.SortStrings(HA.groups)
					// The claimers group reaches the cluster through the
					// first-write Backend alone (ClaimersOff).
					if ClaimersOff {noneOf: [DN.claimers]}
				}
				groupsHeaderSeparator: Separator
				serviceAccountRef: name: HA.impersonator
			}
		}

		// The Secrets Manager console's Backend (PlatformAuthenticator.secretsManager)
		// and what serves it: its impersonator, its Service, its
		// Certificate, the Gateway's second listener, below, and the
		// policies that keep every pod but the console's off its host.
		if SMB.enabled {
			// The console's impersonator. requirePrefix makes the Backend
			// refuse any name without its prefix, so a forwarded user is
			// always oidc:<email> and a group oidc:<group>, and this
			// ClusterRole may impersonate any users and groups, with no
			// resourceNames: RBAC cannot limit impersonate to a prefix, and
			// the console serves every person of the realm, not only the
			// ones the kubectl allowlists name. Nothing else: no
			// serviceaccounts, which would let a name reach a
			// ServiceAccount's rights, no uids, as the Backend sets no
			// uidClaim, and no userextras, as it maps no extra. A person
			// with no binding signs in and is refused by the API server.
			ServiceAccount: (SMB.impersonator): metadata: namespace: NS
			ClusterRole: (SMB.impersonator): rules: [{
				apiGroups: [""]
				resources: ["users", "groups"]
				verbs: ["impersonate"]
			}]
			ClusterRoleBinding: (SMB.impersonator): {
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     SMB.impersonator
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      SMB.impersonator
					namespace: NS
				}]
			}

			// The console's Backend: its own host to this cluster's API
			// server, for an ID token of the console's client, whose aud
			// the console's own server requires too, with the console's
			// roles claim as the groups. The names are kubectl's
			// Backend's, so one binding serves a person through either.
			// No anyOf: every group is forwarded, prefixed, but the
			// claimers group where ClaimersOff, and the impersonator may
			// impersonate any. spec.impersonation stays
			// unset, which requirePrefix requires.
			Backend: (SMB.backend): {
				metadata: namespace: NS
				spec: {
					host: SMB.host
					server: url: "https://\(APIServer.sni)"
					oidc: {
						issuerURL:      Keycloak.issuer
						clientID:       SecretsManager.clientId
						usernameClaim:  HA.usernameClaim
						usernamePrefix: HA.usernamePrefix
						groupsClaim:    SecretsManager.rolesClaim
						OIDCNames
					}
					// The claimers group reaches the cluster through the
					// first-write Backend alone (ClaimersOff).
					if ClaimersOff {groupMapping: noneOf: [DN.claimers]}
					requirePrefix:         true
					groupsHeaderSeparator: Separator
					serviceAccountRef: name: SMB.impersonator
				}
			}

			// The host's name in the cluster: the gateway's pods, as
			// istiod's k8s-istio Service selects them, on 443, to the
			// listener's port.
			Service: (SMB.service): {
				metadata: namespace: NS
				spec: {
					selector: "gateway.networking.k8s.io/gateway-name": GW.name
					ports: [{name: "https", port: 443, targetPort: SMB.port}]
				}
			}

			// The host's certificate, as k8s.<domain>'s, below. Its entry
			// in PrivateCA.requesters names the host.
			Certificate: (SMB.certificate): {
				metadata: namespace: NS
				spec: {
					PrivateCA.requesters[NS][SMB.certificate]
					secretName: "\(SMB.certificate)-tls"
					privateKey: {
						algorithm: "ECDSA"
						size:      256
					}
					issuerRef: {
						group: "cert-manager.io"
						kind:  "ClusterIssuer"
						name:  PrivateCA.issuer
					}
				}
			}

			// The console's ID token is now a Kubernetes credential, so
			// only the console's pods may present one at its host. The
			// gateway terminates plain TLS and is not in the mesh, so no
			// policy of its own sees who called; the network does. The
			// console's listener has a port of its own, and this admits
			// the console's pods to that port and no other pod. Every
			// other port of the gateway's pods stays open to every
			// source, as it is with no policy: the second rule admits
			// every TCP port but the listener's, since a policy that
			// selects a pod refuses whatever no rule admits. The gateway
			// serves TCP alone. The ingress Gateway's connections to 443
			// and the kubelet's probes are unchanged.
			NetworkPolicy: (SMB.backend): {
				metadata: namespace: NS
				spec: {
					podSelector: matchLabels: "gateway.networking.k8s.io/gateway-name": GW.name
					policyTypes: ["Ingress"]
					ingress: [{
						from: [{
							namespaceSelector: matchLabels: "kubernetes.io/metadata.name": SecretsManager.namespace
							podSelector: matchLabels: SecretsManager.labels
						}]
						ports: [{port: SMB.port, protocol: "TCP"}]
					}, {
						// Every port but the restricted ones (RestrictedPorts),
						// the delegated writes' among them, where the cluster
						// has them.
						ports: OpenPorts
					}]
				}
			}

			// The console's host on its listener alone, and its listener
			// for its host alone. The CUSTOM policy below sends every
			// request to the manager, which picks the Backend by
			// :authority, so without this a request for the console's
			// host on kubectl's listener, which every pod may reach, would
			// meet the console's Backend. The gateway refuses a request
			// for the host, with or without a port in Host, on any port
			// but the listener's, and a request for any other host on the
			// listener's port. Istio matches hosts without case.
			let Hosts = [SMB.host, "\(SMB.host):*"]
			AuthorizationPolicy: (SMB.backend): {
				metadata: namespace: NS
				spec: {
					targetRefs: [GatewayRef]
					action: "DENY"
					rules: [{
						to: [{operation: {hosts: Hosts, notPorts: ["\(SMB.port)"]}}]
					}, {
						to: [{operation: {notHosts: Hosts, ports: ["\(SMB.port)"]}}]
					}]
				}
			}
		}

		// The delegated writes' two Backends (PlatformAuthenticator.delegatedWrites)
		// and what serves each: its impersonator, Service, Certificate,
		// listener, below, and the policies that keep every pod but the
		// broker's off its host, as the Secrets Manager's are. Each verifies a
		// delegation record the Holos Console signed for this cluster, with
		// the keys it finds by OIDC discovery at the console's issuer
		// (Cluster.delegatedWrites.issuer). The authenticator's pods must
		// reach that host on 443, or the Backend is Programmed=False with
		// reason DiscoveryFailed (README.md, holos-authenticator, Delegated
		// writes).
		// Every gateway port but the restricted ones open to every source,
		// where some port is restricted (RestrictedPorts) and the Secrets
		// Manager's policy, which holds the same rule where it renders, does
		// not. A policy that selects a pod refuses whatever no rule admits,
		// so without this a cluster with the delegated writes' policies and
		// no Secrets Manager's would close kubectl's 443.
		if len(RestrictedPorts) > 0 && !SMB.enabled {
			NetworkPolicy: "k8s-open-ports": {
				metadata: namespace: NS
				spec: {
					podSelector: matchLabels: "gateway.networking.k8s.io/gateway-name": GW.name
					policyTypes: ["Ingress"]
					ingress: [{ports: OpenPorts}]
				}
			}
		}

		for _, B in DWB {
			// The Backend's impersonator. No ClusterRole here: its
			// constrained grants are the console-project-root component's
			// (DelegatedWrites.roles), and on a cluster that does not name
			// it the API server refuses every request the Backend forwards,
			// with 403.
			ServiceAccount: (B.impersonator): metadata: namespace: NS

			// The record's names are kubectl's Backend's: the person is
			// oidc:<email>, which the Backend takes only with
			// email_verified true, and the group oidc:<group>, with
			// requirePrefix refusing a name without its prefix.
			// requiredClaims takes a record of this Backend's purposes
			// alone. An empty group allowlist forwards every group a record
			// names, so it is never empty but for the forms', whose
			// impersonators and policy hold them instead (DWB): the writes Backend
			// forwards a project's owner group only by the GroupGrant
			// <project>.delegated-writes (components/project/app_admission.cue)
			// beside an entry that names nobody, and the first-write Backend
			// the claimers group alone, which no GroupGrant may widen.
			// Neither ever forwards /platform/owners (interview Q4). The
			// extras carry the record's project, kind, name and request id,
			// which the binding policy matches against the request
			// (interview Q13).
			Backend: (B.backend): {
				metadata: namespace: NS
				spec: {
					host: B.host
					server: url: "https://\(APIServer.sni)"
					oidc: {
						issuerURL:      Cluster.delegatedWrites.issuer
						clientID:       Cluster.delegatedWrites.audience
						usernameClaim:  "email"
						usernamePrefix: HA.usernamePrefix
						groupsClaim:    "groups"
						OIDCNames
						requiredClaims: [{claim: "holos_purpose", values: B.purposes}]
						extra: B.extra
					}
					requirePrefix:         true
					groupMapping:          B.groups
					groupsHeaderSeparator: Separator
					serviceAccountRef: name: B.impersonator
				}
			}

			Service: (B.service): {
				metadata: namespace: NS
				spec: {
					selector: "gateway.networking.k8s.io/gateway-name": GW.name
					ports: [{name: "https", port: 443, targetPort: B.port}]
				}
			}

			Certificate: (B.certificate): {
				metadata: namespace: NS
				spec: {
					PrivateCA.requesters[NS][B.certificate]
					secretName: "\(B.certificate)-tls"
					privateKey: {
						algorithm: "ECDSA"
						size:      256
					}
					issuerRef: {
						group: "cert-manager.io"
						kind:  "ClusterIssuer"
						name:  PrivateCA.issuer
					}
				}
			}

			// A record is a bearer token for 10 minutes, so only the
			// broker's pods, and at the sites' Backend the Holos API's alone,
			// may present one at the Backend's port. The
			// Secrets Manager's policy leaves every other port open and
			// this one closed (OpenPorts).
			NetworkPolicy: (B.backend): {
				metadata: namespace: NS
				spec: {
					podSelector: matchLabels: "gateway.networking.k8s.io/gateway-name": GW.name
					policyTypes: ["Ingress"]
					ingress: [{
						from: [{
							namespaceSelector: matchLabels: "kubernetes.io/metadata.name": B.from.namespace
							podSelector: matchLabels: B.from.labels
						}]
						ports: [{port: B.port, protocol: "TCP"}]
					}]
				}
			}

			// The Backend's host on its listener alone, and its listener for
			// its host alone, as the Secrets Manager's.
			let Hosts = [B.host, "\(B.host):*"]
			AuthorizationPolicy: (B.backend): {
				metadata: namespace: NS
				spec: {
					targetRefs: [GatewayRef]
					action: "DENY"
					rules: [{
						to: [{operation: {hosts: Hosts, notPorts: ["\(B.port)"]}}]
					}, {
						to: [{operation: {notHosts: Hosts, ports: ["\(B.port)"]}}]
					}]
				}
			}
		}

		// The rights of the forms' two impersonators (FC), all constrained:
		// whom each may name, and on what it may act as them. The person's
		// own rights decide too.
		if FC.enabled {
			let Identity = {
				extras: [...string]
				out: [{
					apiGroups: ["authentication.k8s.io"]
					resources: ["users", "groups"]
					verbs: ["impersonate:user-info"]
				}, {
					apiGroups: ["authentication.k8s.io"]
					resources: [for X in extras {"userextras/\(X)"}]
					verbs: ["impersonate:user-info"]
				}]
			}
			let Extras = list.Concat([DN.extras, [if FC.deletes.enabled {FC.deletes.extra}]])
			ClusterRole: (FC.writes.impersonator): rules: list.Concat([
				(Identity & {extras: Extras}).out,
				[for G in list.SortStrings([for G, _ in FC.kinds {G}]) {
					apiGroups: [G]
					resources: list.SortStrings([for R, _ in FC.kinds[G] {R}])
					verbs: [for V in ["create", "get", "patch"] {"impersonate-on:user-info:\(V)"}]
				}],
				[for G in list.SortStrings([for G, _ in FC.deletes.kinds {G}]) {
					apiGroups: [G]
					resources: list.SortStrings([for R, _ in FC.deletes.kinds[G] {R}])
					verbs: ["impersonate-on:user-info:delete"]
				}],
			])
			if FC.sites.enabled {
				ClusterRole: (FC.sites.impersonator): rules: list.Concat([
					(Identity & {extras: list.Concat([Extras, [HAB.extra.key]])}).out,
					[{
						apiGroups: [FC.site.group]
						resources: [FC.site.resource]
						verbs: ["impersonate-on:user-info:update", if FC.deletes.sites {"impersonate-on:user-info:delete"}]
					}],
				])
			}
			for A in [FC.writes.impersonator, if FC.sites.enabled {FC.sites.impersonator}] {
				ClusterRoleBinding: (A): {
					roleRef: {
						apiGroup: "rbac.authorization.k8s.io"
						kind:     "ClusterRole"
						name:     A
					}
					subjects: [{
						kind:      "ServiceAccount"
						name:      A
						namespace: NS
					}]
				}
			}

			// Two policies hold a write that carries a record's extras, and no
			// other. FC.policy.object holds it to the one object the record
			// names, in the namespace of a project. FC.policy.member holds the
			// person to the owners and editors that the project lists now, in the
			// ConfigMap project of its namespace, which a console project and one
			// claimed in Git both have. RBAC decides by the group, which the
			// record says; the list decides whether that is still so.
			//
			// The record's kind is the plural name of the kind, as a form names
			// it. A record of delegatedWrites carries the same extras and can
			// name none of these kinds.
			let Kinds = [
				if FC.sites.enabled {group: FC.site.group, resource: FC.site.resource},
				for G in list.SortStrings([for G, _ in FC.kinds {G}]) for R in list.SortStrings([for R, _ in FC.kinds[G] {R}]) {
					{group: G, resource: R}
				},
			]
			let Matches = [
				for K in Kinds {
					apiGroups: [K.group]
					apiVersions: ["*"]
					operations: ["CREATE", "UPDATE"]
					resources: [K.resource]
					scope: "Namespaced"
				},
				for K in FC.deletes.all {
					apiGroups: [K.group]
					apiVersions: ["*"]
					operations: ["DELETE"]
					resources: [K.resource]
					scope: "Namespaced"
				},
			]
			let Delegated = [{
				name:       "delegated"
				expression: "\(json.Marshal(DN.extras)).exists(k, k in request.userInfo.?extra.orValue({}))"
			}, if FC.deletes.enabled {
				// A record of delegatedWrites deletes a contract kind too, and has no
				// purpose here. The binding policy of the project's root holds it.
				name:       "not-a-contract-delete"
				expression: "request.operation != 'DELETE' || '\(FC.deletes.extra)' in request.userInfo.?extra.orValue({})"
			}]
			ValidatingAdmissionPolicy: (FC.policy.object): {
				metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
				spec: {
					failurePolicy: "Fail"
					matchConstraints: resourceRules: Matches
					matchConditions: Delegated
					variables: [for V, X in {project: "project", kind: "kind", name: "name", if FC.deletes.enabled {purpose: "purpose"}} {
						name:       V
						expression: "request.userInfo.extra[?'delegated.holos.run/\(X)'].orValue([]).join(',')"
					}]
					validations: [{
						expression:        "variables.project == request.namespace && variables.kind == request.resource.resource && variables.name == request.name"
						message:           "A change of a form is for the one object its record names."
						messageExpression: "'form: the record is for ' + variables.kind + ' ' + variables.project + '/' + variables.name + ', not ' + request.resource.resource + ' ' + request.namespace + '/' + request.name + '.'"
						reason:            "Forbidden"
					}, {
						expression:        "namespaceObject.metadata.?labels['holos.run/project'].orValue('') == request.namespace"
						message:           "A form changes only what is in the namespace of a project."
						messageExpression: "'form: the namespace ' + request.namespace + ' is not a project.'"
						reason:            "Forbidden"
					}, if FC.deletes.enabled {
						// Without a purpose the record is one of delegatedWrites, whose
						// Backend takes no form's, or a Backend is not up to date.
						expression:        "request.operation == 'DELETE' ? variables.purpose == '\(FC.deletes.purpose)' : variables.purpose in ['', 'form-write']"
						message:           "The record of a delete deletes, and the record of a form does not."
						messageExpression: "'form: a record of the purpose ' + variables.purpose + ' may not ' + request.operation.lowerAscii() + ' ' + request.resource.resource + '.'"
						reason:            "Forbidden"
					}]
				}
			}
			ValidatingAdmissionPolicyBinding: (FC.policy.object): {
				metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
				spec: {
					policyName: FC.policy.object
					validationActions: ["Deny"]
				}
			}
			ValidatingAdmissionPolicy: (FC.policy.member): {
				metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
				spec: {
					failurePolicy: "Fail"
					paramKind: {apiVersion: "v1", kind: "ConfigMap"}
					matchConstraints: resourceRules: Matches
					matchConditions: Delegated
					// An owner's record needs an owner, so somebody who became an
					// editor does not keep an owner's rights.
					variables: [{
						name:       "lists"
						expression: "request.userInfo.groups.exists(g, g == '\(HA.groupsPrefix)/projects/' + request.namespace + '/roles/owner') ? ['owners'] : ['owners', 'editors']"
					}, {
						name:       "members"
						expression: "variables.lists.map(l, params.?data[?l].orValue('').split('\\n')).flatten().filter(e, e != '').map(e, '\(HA.usernamePrefix)' + e.lowerAscii())"
					}]
					validations: [{
						expression:        "request.userInfo.username in variables.members"
						message:           "Only an owner or an editor of the project may change what it made with a form."
						messageExpression: "'form: ' + request.userInfo.username + ' is not an owner or an editor of project ' + request.namespace + ' with the role of the record.'"
						reason:            "Forbidden"
					}]
				}
			}
			// The API server finds the ConfigMap before it reads the policy's
			// conditions, so what a binding does without one, it does to
			// everyone: it must be Allow, or no controller could write such an
			// object in a namespace without the ConfigMap, or take its finalizer
			// off while the namespace is deleted. The broker reads the list for
			// itself, and refuses without one.
			ValidatingAdmissionPolicyBinding: (FC.policy.member): {
				metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
				spec: {
					policyName: FC.policy.member
					validationActions: ["Deny"]
					paramRef: {
						name:                    ProjectRoot.configMap
						parameterNotFoundAction: "Allow"
					}
				}
			}
		}

		// The Holos API's Backend (PlatformAuthenticator.holosAPI) and what
		// serves it, as the Secrets Manager's: its impersonator, Service,
		// Certificate, listener, above, and the policies that keep every
		// pod but the API's off its host.
		if HAB.enabled {
			// The API's impersonator. requirePrefix keeps every forwarded
			// name to its prefix, so, as the Secrets Manager's, it may
			// impersonate any user and any group, with no resourceNames,
			// and the user extra the Backend stamps, by its key alone. No
			// serviceaccounts and no uids. The writers' policy of
			// api.holos.run admits a person's write of a record only with
			// that extra, so this impersonator alone can make one.
			ServiceAccount: (HAB.impersonator): metadata: namespace: NS
			ClusterRole: (HAB.impersonator): rules: [{
				apiGroups: [""]
				resources: ["users", "groups"]
				verbs: ["impersonate"]
			}, {
				apiGroups: ["authentication.k8s.io"]
				resources: ["userextras/\(HAB.extra.key)"]
				verbs: ["impersonate"]
			}]
			ClusterRoleBinding: (HAB.impersonator): {
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     HAB.impersonator
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      HAB.impersonator
					namespace: NS
				}]
			}

			// The API's Backend: its own host to this cluster's API
			// server, for an access token whose aud is the API's, which
			// the API's server requires too. The names are kubectl's
			// Backend's, so one binding serves a person through either.
			// No anyOf: every group is forwarded, prefixed, but the
			// claimers group where ClaimersOff. The extra carries the
			// client the person called the API with.
			Backend: (HAB.backend): {
				metadata: namespace: NS
				spec: {
					host: HAB.host
					server: url: "https://\(APIServer.sni)"
					oidc: {
						issuerURL:      Keycloak.issuer
						clientID:       HolosAPI.audience
						usernameClaim:  HA.usernameClaim
						usernamePrefix: HA.usernamePrefix
						groupsClaim:    Keycloak.groupsClaim
						OIDCNames
						extra: [HAB.extra]
					}
					if ClaimersOff {groupMapping: noneOf: [DN.claimers]}
					requirePrefix:         true
					groupsHeaderSeparator: Separator
					serviceAccountRef: name: HAB.impersonator
				}
			}

			Service: (HAB.service): {
				metadata: namespace: NS
				spec: {
					selector: "gateway.networking.k8s.io/gateway-name": GW.name
					ports: [{name: "https", port: 443, targetPort: HAB.port}]
				}
			}

			Certificate: (HAB.certificate): {
				metadata: namespace: NS
				spec: {
					PrivateCA.requesters[NS][HAB.certificate]
					secretName: "\(HAB.certificate)-tls"
					privateKey: {
						algorithm: "ECDSA"
						size:      256
					}
					issuerRef: {
						group: "cert-manager.io"
						kind:  "ClusterIssuer"
						name:  PrivateCA.issuer
					}
				}
			}

			// A person's access token is a Kubernetes credential at this
			// host, so only the API's pods may present one there. Every
			// other port stays as the other policies leave it
			// (OpenPorts).
			NetworkPolicy: (HAB.backend): {
				metadata: namespace: NS
				spec: {
					podSelector: matchLabels: "gateway.networking.k8s.io/gateway-name": GW.name
					policyTypes: ["Ingress"]
					ingress: [{
						from: [{
							namespaceSelector: matchLabels: "kubernetes.io/metadata.name": HolosAPI.namespace
							podSelector: matchLabels: "app.kubernetes.io/name":            HolosAPI.server
						}]
						ports: [{port: HAB.port, protocol: "TCP"}]
					}]
				}
			}

			// The Backend's host on its listener alone, and its listener
			// for its host alone, as the Secrets Manager's.
			let Hosts = [HAB.host, "\(HAB.host):*"]
			AuthorizationPolicy: (HAB.backend): {
				metadata: namespace: NS
				spec: {
					targetRefs: [GatewayRef]
					action: "DENY"
					rules: [{
						to: [{operation: {hosts: Hosts, notPorts: ["\(HAB.port)"]}}]
					}, {
						to: [{operation: {notHosts: Hosts, ports: ["\(HAB.port)"]}}]
					}]
				}
			}
		}

		// k8s.<domain>'s certificate, from the private CA, ECDSA P-256 as the
		// other gateways', renewed by cert-manager, which istiod hands to
		// the gateway as it changes. Its name is its entry's in
		// PrivateCA.requesters (components/private-ca.cue).
		Certificate: (GW.name): {
			metadata: namespace: NS
			spec: {
				PrivateCA.requesters[NS][GW.name]
				secretName: "\(GW.name)-tls"
				privateKey: {
					algorithm: "ECDSA"
					size:      256
				}
				issuerRef: {
					group: "cert-manager.io"
					kind:  "ClusterIssuer"
					name:  PrivateCA.issuer
				}
			}
		}

		// The gateway Deployment's customization, which istiod merges into
		// the Deployment it generates: two replicas, preferably on two
		// nodes, as the ingress Gateway's, unless the cluster runs fewer
		// (#Cluster.sizing).
		ConfigMap: (GW.parameters): {
			metadata: namespace: NS
			data: deployment: yaml.Marshal({
				spec: {
					replicas: Cluster.sizing.replicas.authenticatorGateway
					template: spec: topologySpreadConstraints: [{
						maxSkew:           1
						topologyKey:       "kubernetes.io/hostname"
						whenUnsatisfiable: "ScheduleAnyway"
						labelSelector: matchLabels: "gateway.networking.k8s.io/gateway-name": GW.name
					}]
				}
			})
		}

		Gateway: (GW.name): {
			metadata: {
				namespace: NS
				annotations: {
					// The ServiceAccount istiod creates for the gateway and
					// runs it as, the identity the gRPC policy admits.
					"gateway.istio.io/service-account": GW.serviceAccount
					// No address of its own: it is reached only through the
					// ingress Gateway's k8s listener.
					"networking.istio.io/service-type": "ClusterIP"
				}
			}
			spec: {
				gatewayClassName: "istio"
				infrastructure: parametersRef: {
					group: ""
					kind:  "ConfigMap"
					name:  GW.parameters
				}
				// One listener for each host, kubectl's on 443 and the
				// console's on a port of its own (SMB.port), each admitting
				// only HTTPRoutes from this namespace, where only git
				// writes.
				listeners: [{
					name:     "https"
					hostname: HA.host
					port:     443
					protocol: "HTTPS"
					tls: {
						mode: "Terminate"
						certificateRefs: [{kind: "Secret", name: Certificate[GW.name].spec.secretName}]
					}
					allowedRoutes: {
						kinds: [{group: "gateway.networking.k8s.io", kind: "HTTPRoute"}]
						namespaces: from: "Same"
					}
				}, if SMB.enabled {
					name:     SMB.listener
					hostname: SMB.host
					port:     SMB.port
					protocol: "HTTPS"
					tls: {
						mode: "Terminate"
						certificateRefs: [{kind: "Secret", name: Certificate[SMB.certificate].spec.secretName}]
					}
					allowedRoutes: {
						kinds: [{group: "gateway.networking.k8s.io", kind: "HTTPRoute"}]
						namespaces: from: "Same"
					}
				}, for _, B in DWB {
					name:     B.listener
					hostname: B.host
					port:     B.port
					protocol: "HTTPS"
					tls: {
						mode: "Terminate"
						certificateRefs: [{kind: "Secret", name: Certificate[B.certificate].spec.secretName}]
					}
					allowedRoutes: {
						kinds: [{group: "gateway.networking.k8s.io", kind: "HTTPRoute"}]
						namespaces: from: "Same"
					}
				}, if HAB.enabled {
					name:     HAB.listener
					hostname: HAB.host
					port:     HAB.port
					protocol: "HTTPS"
					tls: {
						mode: "Terminate"
						certificateRefs: [{kind: "Secret", name: Certificate[HAB.certificate].spec.secretName}]
					}
					allowedRoutes: {
						kinds: [{group: "gateway.networking.k8s.io", kind: "HTTPRoute"}]
						namespaces: from: "Same"
					}
				}]
			}
		}

		// The ingress Gateway's k8s listener passes k8s.<domain> through to
		// this Gateway's Service. In this namespace, the only one the
		// listener admits TLSRoutes from, and the Service's, so no
		// ReferenceGrant. Rendered here rather than by ingress-gateway, which
		// comes before this namespace exists.
		TLSRoute: (GW.name): {
			metadata: namespace: NS
			spec: {
				parentRefs: [{
					group:       IG.parentRef.group
					kind:        IG.parentRef.kind
					namespace:   IG.namespace
					name:        IG.name
					sectionName: IG.listeners.k8s
				}]
				hostnames: [HA.host]
				rules: [{backendRefs: [{name: GW.service, port: 443}]}]
			}
		}

		// Every request to the API server, for either host. In this
		// namespace, on the listeners that admit only this namespace's
		// routes, so the route
		// to the kubernetes Service in default needs the ReferenceGrant
		// below. No timeout: Istio sets none on a route unless asked, which
		// watches, logs -f, exec and port-forward need. The gateway appends to
		// a client's X-Forwarded-For rather than replacing it, and the API
		// server records every entry in the audit log's sourceIPs, so the
		// route drops it, and X-Real-IP: the address the gateway sees is the
		// ingress pod's anyway.
		HTTPRoute: (APIServer.name): {
			metadata: namespace: NS
			spec: {
				parentRefs: [GatewayRef & {namespace: NS}]
				hostnames: [HA.host, if SMB.enabled {SMB.host}, for _, B in DWB {B.host}, if HAB.enabled {HAB.host}]
				rules: [{
					filters: [{
						type: "RequestHeaderModifier"
						requestHeaderModifier: remove: ["X-Forwarded-For", "X-Real-IP"]
					}]
					backendRefs: [{
						namespace: APIServer.namespace
						name:      APIServer.name
						port:      APIServer.port
					}]
				}]
			}
		}

		// Lets the HTTPRoute above, and only HTTPRoutes in this namespace,
		// name the kubernetes Service in default, and no other Service.
		ReferenceGrant: "\(Name)-kubernetes": {
			metadata: namespace: APIServer.namespace
			spec: {
				from: [{
					group:     "gateway.networking.k8s.io"
					kind:      "HTTPRoute"
					namespace: NS
				}]
				to: [{
					group: ""
					kind:  "Service"
					name:  APIServer.name
				}]
			}
		}

		// The gateway terminates the client's TLS, and the API server speaks
		// only TLS, so this originates it again: one-way, the API server's
		// certificate checked against the cluster's CA, which every pod has
		// at the ServiceAccount path, for the Service's name, which is also
		// the SNI. The API server is not a mesh workload, so there is no
		// mutual TLS. Exported to this namespace alone, where the gateway is
		// the only proxy.
		DestinationRule: (APIServer.name): {
			metadata: namespace: NS
			spec: {
				host: APIServer.host
				exportTo: ["."]
				trafficPolicy: tls: {
					mode:           "SIMPLE"
					caCertificates: "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
					sni:            APIServer.sni
					subjectAltNames: [APIServer.sni]
				}
			}
		}

		// Every request on the gateway goes to the manager first (the
		// extension provider in istiod's mesh configuration). Every host
		// the gateway serves is a Backend's, so there is nothing to scope
		// the rule to: a request for another host gets 404 from the
		// gateway, or 403 from the manager, which matches :authority
		// against each Backend's host with the default port removed.
		AuthorizationPolicy: (GW.name): {
			metadata: namespace: NS
			spec: {
				targetRefs: [GatewayRef]
				action: "CUSTOM"
				provider: name: HA.provider.name
				rules: [{}]
			}
		}

		// The groups header to Impersonate-Group (Lua, above). No phase,
		// so istiod puts it after the authorization filters, ext_authz
		// among them.
		TrafficExtension: "impersonate-groups": {
			metadata: namespace: NS
			spec: {
				targetRefs: [GatewayRef]
				lua: inlineCode: Lua
			}
		}
	}
}).tasks

// HealthPort is the manager's probe port, its --health-probe-bind-address
// default.
let HealthPort = 8081

// Args are the manager's flags (cmd/holos-authenticator/main.go at the
// release):
//
//   - --grpc-bind-address, the ext_authz server, plaintext; only the gateway
//     reaches it, over HBONE.
//   - --health-probe-bind-address, /healthz and /readyz.
//   - --metrics-bind-address=0: nothing scrapes Prometheus metrics here, so
//     the endpoint is off rather than open on the pod.
//   - --leader-elect, so one replica writes the Backends' status.
//   - --impersonate-groups-header, the default, stated, since the Lua names
//     it.
let Args = [
	"--grpc-bind-address=:\(HA.grpcPort)",
	"--health-probe-bind-address=:\(HealthPort)",
	"--metrics-bind-address=0",
	"--leader-elect",
	"--impersonate-groups-header=\(GroupsHeader)",
]
