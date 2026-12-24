package holos

// Quay names the platform's registry (interview Q13, Q56, Q57 and Q59):
// the release the quay component runs, its namespace and URL, its Keycloak
// client, its superusers and the organizations the platform controller makes in it. Anything
// that pushes to, pulls from or reconciles Quay reads it here, as
// cmd/quay-bootstrap's defaults do by hand.
//
// Quay runs only on a cluster whose registry is quay (#Cluster.registry,
// clusters.cue), which alone takes the quay entry (registry.cue). What couples
// to Quay elsewhere renders only where enabled: the realm's controller user
// (components/keycloak-realm), a claim's Organization (components/project),
// the names Quay reserves (Projects, components/project.cue), RustFS's quay
// bucket (components/rustfs) and the gateway's quay host. On a plain cluster
// host, organizations and superUsers are absent or empty, so a component that
// reads them anyway fails rather than names a Quay that is not there.
Quay: {
	// enabled is whether the cluster runs Quay.
	enabled: Cluster.variant.registry == "quay"

	// version is Quay's release, and image the projectquay image, the tag
	// kept for the reader and the index digest the tag pointed to. The tag
	// has no leading v. 3.18 is for version-bump-before-the-day to weigh.
	version: Cluster.pins.quay.version
	image:   "quay.io/projectquay/quay:\(version)@\(Cluster.pins.quay.digest)"

	// namespace holds Quay, its Redis and its database, in the mesh.
	namespace: "quay"
	name:      "quay"
	// port is Quay's plain HTTP port, behind the ingress gateway, which
	// terminates TLS as it does for Keycloak.
	port: 8080

	// host and url are Quay's one public name, its SERVER_HOSTNAME, which
	// pods, the workers' kubelets and the laptop resolve alike, to the
	// gateway. Every image is named host/<organization>/<repository>.
	if enabled {
		host: IngressGateway.hosts.quay
		url:  "https://\(host)"
	}

	// clientId is the confidential client Quay logs in through, which a
	// platform controller Client in Quay's namespace creates in the realm, and
	// oidcSecret the Secret there the controller delivers its secret to.
	clientId: "quay"
	oidcSecret: {
		name: "quay-oidc"
		key:  "client-secret"
	}

	// controller is the realm user Quay's superuser credential acts as: the
	// keycloak-realm component renders its User, with a generated password in
	// Secret <username> in keycloak, and cmd/quay-bootstrap logs in as it to
	// mint the platform controller's OAuth token (Q57). Its email is in the
	// site's emailDomain, as every email the platform makes up is
	// (#Site.emailDomain, clusters.cue).
	controller: {
		username:  "svc-quay-controller"
		email:     "\(username)@\(Cluster.site.emailDomain)"
		firstName: "Quay"
		lastName:  "Controller"
	}

	// superUsers are Quay's SUPER_USERS, matched on preferred_username: the
	// controller's user, and the platform's people, the site's owners
	// (Keycloak.users).
	superUsers: [...string]
	if enabled {
		superUsers: [controller.username, for U, _ in Keycloak.users {U}]
	}

	// organizations are the platform controller's Organizations in Quay's
	// namespace. demo holds the actor's public repository (Q13); the
	// Substrate and kagent images are on ghcr.io, not here (docs/forks.md).
	// Each syncs one team, platformowners, from the platform owners' group,
	// as admin. A name here is reserved on every cluster that runs Quay
	// (Projects.reserved), and there are none where Quay does not run;
	// rendered is whether the quay component makes the Organization on this
	// one, so demo, whose image only Substrate's actors run, renders where the
	// cluster names substrate.
	//
	// candidates and trusted are the promotion organizations, with their
	// robots (Promotion, components/promotion.cue), which render where the
	// cluster promotes from trusted, and are reserved wherever Quay runs.
	organizations: [NAME=string]: {
		name:     NAME
		rendered: bool | *true
		// robots are the Organization's spec.robots, by short name, each
		// with the Secrets its credential is delivered to: never into
		// Kargo's shared namespace, which every Kargo Project reads.
		robots: [string]: {
			name: string
			role: "read" | "write"
			secrets: [...{
				namespace: string & !=Kargo.sharedNamespace
				name:      string
				format:    "DockerConfigJSON" | "ArgoCD" | "Kargo"
			}]
		}
	}
	if enabled {
		organizations: demo: rendered: Takes.substrate
		for K, O in Promotion.organizations {
			organizations: (K): {
				rendered: Promotion.enabled
				robots:   O.robots
			}
		}

		// holos-api's private organization (HolosAPI.registry), where the
		// cluster pins holos-api: push writes the image, with its
		// credential in the management project, and pull reads it, with
		// its credential in holos-api's namespace as the server's
		// imagePullSecret, once the pin enables the component, whose
		// namespace that is and which renders the Secret's ReferenceGrant.
		let HR = HolosAPI.registry
		organizations: (HR.org): {
			rendered: HR.rendered
			robots: push: {
				name: "push"
				role: "write"
				secrets: [{namespace: Promotion.tokens.namespace, name: HR.pushSecret, format: "DockerConfigJSON"}]
			}
			if HolosAPI.enabled {
				robots: pull: {
					name: "pull"
					role: "read"
					secrets: [{namespace: HolosAPI.namespace, name: HR.pullSecret, format: "DockerConfigJSON"}]
				}
			}
		}

		// The private organization of the capabilities' images
		// (Capabilities.registry), in the same shape: push for whoever
		// pushes, and pull for the worker and the controller, where the
		// cluster runs each.
		let CR = Capabilities.registry
		organizations: (CR.org): {
			rendered: CR.rendered
			robots: push: {
				name: "push"
				role: "write"
				secrets: [{namespace: Promotion.tokens.namespace, name: CR.pushSecret, format: "DockerConfigJSON"}]
			}
			if len(CR.pulls) > 0 {
				robots: pull: {
					name: "pull"
					role: "read"
					secrets: [for _, NS in CR.pulls {namespace: NS, name: CR.pullSecret, format: "DockerConfigJSON"}]
				}
			}
		}
	}

	// ownersTeam is the synced team every organization has. It is not
	// owners: Quay makes a team owners in every new organization, with its
	// creator in it, and the platform controller reports a team it did not make as
	// a conflict, so the Organization would never be Ready. Adopting owners
	// instead would sync its members from OIDC and drop the creator,
	// svc-quay-controller. Quay team names take no dash.
	ownersTeam: "platformowners"

	// credentials is the platform secret cmd/quay-bootstrap writes the
	// controller's token to, in the management project
	// (SecretsManager.platform.namespace, seabank-prj-platform), and
	// the copy in the platform controller's namespace its Quay reconcilers
	// read. The copy's name is the distribution's, <slug>-controller-quay-creds,
	// not the CRDs' default, holos-controller-quay-creds, so every
	// Organization and Repository names it in credentialsSecretRef.
	credentials: {
		platform:   "quay-controller-token"
		controller: "\(PlatformController.name)-quay-creds"
	}
}
