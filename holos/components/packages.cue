package holos

import (
	"list"
	"strings"
)

// Packages are the values that the platform gives each package it knows how to
// call, by the package's name: a signed CUE module below packages.holos.run
// (docs/packages.md). The module imports none of them. A component that does passes
// its values on, and adds what only a site can say:
//
//	_api: api.#Component & {config: Packages.api}
//	holos: spec: tasks: _api.taskSet.spec.tasks
//
// Each is there on a cluster that can use it alone, so a component asks first
// whether the cluster takes it. The package checks every name and value here.
Packages: {
	// The fields that are the same in more than one package.
	let Name = OutputDir
	let Trust = {
		configMap: PrivateCA.bundle
		key:       PrivateCA.bundleKey
	}
	let Realm = {
		namespace: PlatformController.instance.namespace
		instance:  PlatformController.instance.name
	}

	if HolosAPI.enabled {
		api: {
			name:      Name
			clusterID: Cluster.name
			url:       HolosAPI.url
			owners:    Keycloak.groups.owners.path
			// A person has the name that the API server gives them through
			// holos-authenticator, so a RoleBinding matches.
			oidc: {
				issuer:         Keycloak.issuer
				usernameClaim:  PlatformAuthenticator.usernameClaim
				usernamePrefix: PlatformAuthenticator.usernamePrefix
				groupsClaim:    Keycloak.groupsClaim
				groupsPrefix:   PlatformAuthenticator.oidcNames.group
			}
			keycloak: Realm
			// Claude's hosted apps reach the API through the second Gateway alone.
			mcpRedirectURIs: [
				"http://127.0.0.1/*",
				"http://localhost/*",
				if PublicNames.open {"https://claude.ai/api/mcp/auth_callback"},
			]
			routes: {
				let Refs = [
					(#PackageParentRef & {in: IngressGateway.parentRef}).out,
					if PublicNames.enabled {(#PackageParentRef & {in: PublicNames.parentRef}).out},
				]
				api: {
					parentRefs: Refs
					hostnames:  [HolosAPI.host, if PublicNames.enabled {PublicNames.hosts["holos-api"]}]
				}
				registration: {
					parentRefs: Refs
					hostnames:  [IngressGateway.hosts.keycloak, if PublicNames.enabled {PublicNames.hosts.keycloak}]
				}
			}
			if PublicNames.open {
				publicRoutes: {
					api: {
						parentRefs: [(#PackageParentRef & {in: PublicNames.gateway.#ParentRef & {sectionName: "holos-api"}}).out]
						hostnames:  [PublicNames.hosts["holos-api"]]
					}
					registration: {
						parentRefs: [(#PackageParentRef & {in: PublicNames.gateway.#ParentRef & {sectionName: "keycloak"}}).out]
						hostnames:  [PublicNames.hosts.keycloak]
					}
				}
			}
			trustBundle: Trust
			if PlatformAuthenticator.holosAPI.enabled {
				backend: PlatformAuthenticator.holosAPI.url
			}
			argoCDUser: ArgoCD.applicationController.user
			namespaceLabels: IngressGateway.routes & {
				if HolosAPI.staticSites.installed {Substrate.api.access}
			}
			capabilities: HolosAPI.capabilities
		}
	}

	// actors is the program that serves the static sites
	// (providers.holosAPI.siteServer, clusters.cue). The component adds
	// imagePrefixes, the images that it may run.
	if HolosAPI.staticSites.installed {
		actors: {
			name:      Name
			clusterID: Cluster.name
			domain:    HolosAPI.staticSites.zone.domain
			oidc: issuer: Keycloak.issuer
			keycloak: Realm
			routes: {
				signIn: parentRefs: [{
					namespace:   IngressGateway.namespace
					name:        IngressGateway.name
					sectionName: HolosAPI.staticSites.signin.listener
				}]
				uploads: {
					if PublicNames.upload {
						parentRefs: [(#PackageParentRef & {in: PublicNames.parentRef}).out]
						hostnames:  [PublicNames.hosts.upload]
					}
					if !PublicNames.upload {
						parentRefs: [(#PackageParentRef & {in: IngressGateway.parentRef}).out]
						hostnames:  ["upload.\(IngressGateway.domain)"]
					}
				}
			}
			if PublicNames.upload && PublicNames.open {
				publicRoutes: uploads: {
					parentRefs: [(#PackageParentRef & {in: PublicNames.gateway.#ParentRef & {sectionName: "upload"}}).out]
					hostnames:  [PublicNames.hosts.upload]
				}
			}
			trustBundle:     Trust
			namespaceLabels: IngressGateway.routes
			substrate: {
				namespace: Substrate.namespace
				// The distro has the label and its value as one string.
				let Worker = strings.SplitN(Substrate.holosAPIPool.workerSelector, "=", 2)
				workerSelector: (Worker[0]): Worker[1]
			}
			if AteGateway.servesClaims {
				otherGateway: {
					namespace: AteGateway.namespace
					name:      AteGateway.name
				}
			}
			makers: [KRO.username]
		}

		// static-sites is the kind that a project publishes with. The component
		// adds actors, the platform of the package actors.
		"static-sites": {
			name:      Name
			clusterID: Cluster.name
			broker:    HolosBroker.enabled
		}
	}

	// artifacts configures the packages above once, for a cluster that takes them
	// from packages.holos.run/artifacts, and connects them itself. So the component
	// adds no imagePrefixes and no actors. Each package has the directory of its own
	// component, since one call has them all.
	if HolosAPI.enabled {
		artifacts: {
			clusterID: Cluster.name
			oidc: issuer: Keycloak.issuer
			keycloak:        Realm
			trustBundle:     Trust
			namespaceLabels: IngressGateway.routes
			packages: {
				for Package, P in _MetaPackages {
					(Package): {
						enabled: P.enabled
						if P.enabled {
							config: {
								for K, V in Packages[Package] if K != "name" {(K): V}
								name: "clusters/\(clusterName)/components/\(P.component)"
							}
						}
					}
				}

				// static-sites says which images actors may run. Without it this does,
				// since actors takes no empty list, and the sites that are there
				// keep their image.
				if packages.actors.enabled && !packages["static-sites"].enabled {
					actors: config: imagePrefixes: *["ghcr.io/holos-run/static-site-server:"] | [...string]
				}
			}
		}
	}
}

// _MetaPackages are the packages of the metapackage, by name: component is the one
// that takes the TaskSet of the package, and enabled is whether the cluster has the
// package. A default of true is one that a site can turn off in its call of the
// metapackage. The Holos API is on wherever there is a call, and the cluster's pin
// turns it off. The others are on where the cluster has static sites and names the
// component: one with a server of its own (siteServer, clusters.cue) can name neither.
// This reads the names themselves, since Takes reads what is on.
_MetaPackages: {
	let Sites = HolosAPI.staticSites.installed
	api: {component: "holos-api", enabled: true}
	for Package in ["actors", "static-sites"] {
		(Package): {
			component: Package
			enabled:   *(Sites && list.Contains(Cluster.components, Package)) | false
		}
	}
}

// _Artifacts is the call of the metapackage, which a site adds (docs/packages.md). The
// module reads from it only which packages are on.
_Artifacts: {
	config: packages: {
		actors: enabled:         bool | *true
		"static-sites": enabled: bool | *true
	}
	...
}

// PackageOff says, for each entry of the registry, whether the site turned off its
// package in _Artifacts. The cluster then takes no such component (Takes), and offers
// no capability of its name (HolosAPI.capabilities). Every entry has a value, and that
// of holos-api reads no call: whether there is a call depends on holos-api.
//
// The platform (platform/platform.cue) cannot read this, so it still renders the
// component, which then has no task and writes no file.
PackageOff: {
	for C in registry {(C.name): bool | *false}
	for Package, P in _MetaPackages if Package != "api" {
		(P.component): P.enabled && !_Artifacts.config.packages[Package].enabled
	}
}

// #PackageParentRef is the parentRef in as a package takes it: the package writes
// the group itself.
#PackageParentRef: {
	in:  {...}
	out: {for K, V in in if K != "group" {(K): V}}
}
