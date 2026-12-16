package holos

import "strings"

// pr-previews is the PR previews controller (PRPreviews,
// components/pr-previews.cue; docs/pr-previews.md) on a cluster that pins it:
// its namespace, outside the mesh; one Deployment in poll mode, with no route;
// its Keycloak client, whose service account user is an editor of the
// previews' project; its GitHub App installation token, minted in the
// platform's management namespace and copied here; and its NetworkPolicy.
//
// Every kind's CRD comes from an earlier component: ExternalSecret,
// SecretStore and GithubAccessToken from external-secrets, and Client, Group,
// GroupAttribute, GroupMembership and the security.holos.run ReferenceGrant
// from holos-controller.
let PP = PRPreviews
// NS is the namespace, through the component's checks (PRPreviews.checked).
let NS = PP.namespace & PP.checked
let Name = PP.name
let C = PP.client
let T = PP.token
let Labels = {"app.kubernetes.io/name": Name}

// Platform is the management namespace, where the App's Secret is and the
// token is minted (SecretsManager.platform).
let Platform = SecretsManager.platform.namespace

// Repo is the fork's name, without its owner, whose installation the token
// is of.
let Repo = {name: strings.Split(PP.github.repository, "/")[1]}

// CAMount is where the private root is mounted, a directory SSL_CERT_DIR adds
// to the image's own, so the controller trusts Keycloak's and the Holos
// API's certificates, which the private CA issued, through the ingress
// Gateway, as it trusts GitHub's.
let CAMount = "/etc/holos/private-ca"

// GatewayPods are the ingress Gateway's pods, as a NetworkPolicy peer;
// DNSEgress is the cluster's DNS, and InternetEgress the internet on 443 and
// no private address: GitHub's API and ghcr.io, whose manifests the
// controller reads anonymously.
let GatewayPods = {
	namespaceSelector: matchLabels: "kubernetes.io/metadata.name":      IngressGateway.namespace
	podSelector: matchLabels: "gateway.networking.k8s.io/gateway-name": IngressGateway.name
}
let DNSEgress = {
	to: [{
		namespaceSelector: matchLabels: "kubernetes.io/metadata.name": "kube-system"
		podSelector: matchLabels: "k8s-app":                           "kube-dns"
	}]
	ports: [{protocol: "UDP", port: 53}, {protocol: "TCP", port: 53}]
}
let InternetEgress = {
	to: [{ipBlock: {
		cidr: "0.0.0.0/0"
		except: ["10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "169.254.0.0/16"]
	}}]
	ports: [{protocol: "TCP", port: 443}]
}

// The artifact, only where the cluster takes the component, which it names
// only where the pin is set (clusters.cue); cue vet's instance, for the
// default cluster, renders nothing.
holos: spec: artifacts: [if PP.enabled {(#ResourcesArtifact & {
	resources: {
		// Outside the mesh: nothing calls the controller, and its
		// NetworkPolicy, below, is its boundary.
		Namespace: (NS): metadata: labels: "pod-security.kubernetes.io/enforce": "restricted"

		// The controller's own ServiceAccount. It calls no Kubernetes API,
		// so its token is not mounted.
		ServiceAccount: (Name): {
			metadata: {
				namespace: NS
				labels:    Labels
			}
			automountServiceAccountToken: false
		}

		Deployment: (Name): {
			metadata: {
				namespace: NS
				labels:    Labels
			}
			spec: {
				// One replica: the cap's lock is in the process, and the
				// controller has no leader election (docs/pr-previews.md).
				// Recreate, so two never run at once.
				replicas: 1
				strategy: type:        "Recreate"
				selector: matchLabels: Labels
				template: {
					metadata: labels: Labels
					spec: {
						serviceAccountName:           Name
						automountServiceAccountToken: false
						enableServiceLinks:           false
						securityContext: {
							runAsNonRoot: true
							runAsUser:    65532
							runAsGroup:   65532
							fsGroup:      65532
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  Name
							image: PP.image
							args:  PP.flags
							env: [
								// The private root beside the image's roots.
								{name: "SSL_CERT_DIR", value: "/etc/ssl/certs:\(CAMount)"},
							]
							ports: [{name: "http", containerPort: PP.port}]
							readinessProbe: httpGet: {path: "/readyz", port: "http"}
							livenessProbe: httpGet: {path: "/healthz", port: "http"}
							resources: {
								requests: {cpu: "10m", memory: "64Mi"}
								limits: memory: "256Mi"
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								privileged:               false
								capabilities: drop: ["ALL"]
							}
							volumeMounts: [
								{name: "oidc", mountPath: PP.mounts.oidc, readOnly: true},
								{name: "github", mountPath: PP.mounts.github, readOnly: true},
								{name: "private-ca", mountPath: CAMount, readOnly: true},
							]
						}]
						// The Secrets as files: the client's secret, which
						// the controller reads at start, and the token, which
						// it reads for every request, so the kubelet's update
						// of the mounted copy reaches it with no restart.
						volumes: [
							{name: "oidc", secret: {
								secretName:  C.secret.name
								defaultMode: 0o440
								items: [{key: C.secret.key, path: C.secret.key}]
							}},
							{name: "github", secret: {
								secretName:  T.secret
								defaultMode: 0o440
								items: [{key: T.key, path: T.key}]
							}},
							{name: "private-ca", configMap: {
								name: PrivateCA.bundle
								items: [{key: PrivateCA.bundleKey, path: "private-ca.crt"}]
							}},
						]
					}
				}
			}
		}

		// The controller's boundary: it admits nothing, and may reach the
		// cluster's DNS, the ingress Gateway, through which it reaches
		// Keycloak and the Holos API at their names, and the internet on
		// 443, for api.github.com and ghcr.io, and no private address. The
		// Gateway's Service address is translated to its pods before the
		// policy applies. The kubelet's probes come from the node, which
		// Cilium always admits.
		NetworkPolicy: (Name): {
			metadata: namespace: NS
			spec: {
				podSelector: matchLabels: Labels
				policyTypes: ["Ingress", "Egress"]
				ingress: []
				egress: [
					DNSEgress,
					{
						to: [GatewayPods]
						ports: [{protocol: "TCP", port: 443}]
					},
					InternetEgress,
				]
			}
		}

		// The controller's client: confidential, with a service account
		// and no standard flow, full scope off, the Holos API's audience,
		// and, where the API reads email, that claim from the identity
		// group's attribute (PRPreviews.client). The controller generates
		// the secret once and delivers it here.
		Client: (Name): {
			metadata: {
				namespace: NS
				labels:    Labels
			}
			spec: {
				clientId:         C.id
				type:             "confidential"
				description:      "The PR previews controller, which makes preview stacks through the Holos API"
				instanceRef:      PlatformController.instance
				standardFlow:     false
				serviceAccounts:  true
				fullScopeAllowed: false
				secretRef:        C.secret
				audiences: [HolosAPI.audience]
				if C.usernameClaim != "preferred_username" {
					userAttributeClaims: [{
						attribute: C.usernameAttribute
						claim:     C.usernameClaim
					}]
				}
			}
		}

		// The identity group, with the service account user alone, whose
		// attribute is the user's name in the Holos API.
		if C.usernameClaim != "preferred_username" {
			Group: "\(Name)-identity": {
				metadata: {
					namespace: NS
					labels:    Labels
				}
				spec: {
					path:        C.identityGroup
					instanceRef: PlatformController.instance
				}
			}
			GroupAttribute: "\(Name)-identity-username": {
				metadata: {
					namespace: NS
					labels:    Labels
				}
				spec: {
					groupRef: name: "\(Name)-identity"
					instanceRef: PlatformController.instance
					key:         C.usernameAttribute
					value:       C.username
				}
			}
			GroupMembership: "\(Name)-identity": {
				metadata: {
					namespace: NS
					labels:    Labels
				}
				spec: {
					instanceRef: PlatformController.instance
					groupRef: name: "\(Name)-identity"
					serviceAccountMembers: [{clientRef: name: Name}]
				}
			}
		}

		// The service account user in the previews' project's editor
		// group, beside the claim's own membership of its people, which
		// leaves the user alone: a GroupMembership removes only the members
		// it added. It is in the claim's namespace, beside the Group, and
		// names the Client here, which the ReferenceGrant below allows.
		GroupMembership: "\(C.editorResource)-\(Name)": {
			metadata: {
				namespace: PP.stacks.project
				labels:    Labels
			}
			spec: {
				instanceRef: PlatformController.instance
				groupRef: name: C.editorResource
				serviceAccountMembers: [{clientRef: {name: Name, namespace: NS}}]
			}
		}
		ReferenceGrant: "\(Name)-editor-membership": {
			apiVersion: "security.holos.run/v1alpha1"
			metadata: namespace: NS
			spec: {
				from: [{
					group:     "keycloak.holos.run"
					kind:      "GroupMembership"
					namespace: PP.stacks.project
				}]
				to: [{
					group: "keycloak.holos.run"
					kind:  "Client"
					name:  Name
				}]
			}
		}

		// The Keycloak kinds here name the Instance in keycloak, another
		// namespace, which the platform controller allows only with a
		// ReferenceGrant there.
		ReferenceGrant: "\(Name)-keycloak": {
			apiVersion: "security.holos.run/v1alpha1"
			metadata: namespace: PlatformController.instance.namespace
			spec: {
				from: [for K in ["Client", "Group", "GroupAttribute", "GroupMembership"] {
					group:     "keycloak.holos.run"
					kind:      K
					namespace: NS
				}]
				to: [{
					group: "keycloak.holos.run"
					kind:  "Instance"
					name:  PlatformController.instance.name
				}]
			}
		}

		// The installation token, minted in the management namespace from
		// the App's Secret, of the fork alone, with the permissions the
		// controller needs (PRPreviews.token), every refresh.
		GithubAccessToken: (T.minted): {
			metadata: {
				namespace: Platform
				labels:    Labels
			}
			spec: {
				appIDRef: {name: T.appSecret, key: "appId"}
				installIDRef: {name: T.appSecret, key: "installationId"}
				auth: privateKey: secretRef: {name: T.appSecret, key: "privateKey"}
				repositories: [Repo.name]
				permissions: T.permissions
			}
		}
		ExternalSecret: (T.minted): {
			metadata: {
				namespace: Platform
				labels:    Labels
			}
			spec: {
				refreshInterval: T.refresh
				target: {
					name:           T.minted
					creationPolicy: "Owner"
				}
				dataFrom: [{
					sourceRef: generatorRef: {
						apiVersion: "generators.external-secrets.io/v1alpha1"
						kind:       "GithubAccessToken"
						name:       T.minted
					}
				}]
			}
		}

		// Its copy here, through a store that may get that one Secret in
		// the management namespace and nothing else.
		ExternalSecret: (T.secret): {
			metadata: {
				namespace: NS
				labels:    Labels
			}
			spec: {
				refreshInterval: T.copyRefresh
				secretStoreRef: {kind: "SecretStore", name: T.store}
				target: {
					name:           T.secret
					creationPolicy: "Owner"
				}
				dataFrom: [{extract: key: T.minted}]
			}
		}
	}
	resources: (#ScopedSecretStore & {
		name:      T.store
		namespace: NS
		source:    Platform
		secrets: [T.minted]
	}).resources
}).artifact}]
