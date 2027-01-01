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
				// The sizes of the saved sites. The component copies the Secret into the
				// program's namespace (#SnapshotsKeyTasks). Without it the sites work, and
				// the console says that it cannot read the size.
				storage: s3: {
					bucket:   Substrate.snapshots.bucket
					endpoint: "http://rustfs-svc.rustfs.svc:9000"
					secret:   "rustfs-\(Substrate.snapshots.lister)"
				}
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

	// broker is the platform broker, which acts on the projects that people claim in
	// the Holos console (HolosBroker).
	if HolosBroker.enabled {
		broker: {
			name:            Name
			clusterID:       Cluster.name
			endpoints:       Cluster.broker.endpoints
			trustBundle:     Trust
			emergencyUpdate: Cluster.broker.emergencyUpdate
			if Cluster.broker.releaseKey != _|_ {
				releaseKey: Cluster.broker.releaseKey
			}
			if Cluster.broker.publishRule != _|_ {
				publishRule: Cluster.broker.publishRule
			}
			claims: {
				let PA = PlatformAuthenticator
				cluster:                  Cluster.delegatedWrites.audience
				issuer:                   Cluster.delegatedWrites.issuer
				policy:                   Cluster.broker.claimPolicy
				constrainedImpersonation: Cluster.constrainedImpersonation
				backends: {
					gateway: {
						namespace: PA.namespace
						name:      PA.gateway.name
					}
					writes: {
						url:  PA.delegatedWrites.writes.url
						port: PA.delegatedWrites.writes.port
					}
					firstWrite: {
						url:  PA.delegatedWrites.firstWrite.url
						port: PA.delegatedWrites.firstWrite.port
					}
				}
				projects: {
					roleBindings:          ProjectRoot.cut
					reservedNames:         ProjectRoot.reserved
					reservedPrefixes:      ProjectRoot.prefixes
					reservedLabels:        KRO.namespaceLabels
					reservedLabelPrefixes: KRO.namespaceLabelPrefixes
				}
				kroUser: KRO.username

				// The projects claimed in git on the cluster (clusterProjects,
				// collections.cue), with their members. A claim made as an App object
				// is not in git's collection, so not here.
				gitProjects: {
					if !Cluster.broker.reportGitProjects {withheld: true}
					if Cluster.broker.reportGitProjects {
						let P = clusterProjects[Cluster.name]
						projects: [for NAME in list.SortStrings([for NAME, _ in P {NAME}]) {
							id: NAME
							if P[NAME].displayName != _|_ {displayName: P[NAME].displayName}
							if P[NAME].description != _|_ {description: P[NAME].description}
							if P[NAME].icon != _|_ {icon: P[NAME].icon}
							owners: list.SortStrings([for EMAIL, _ in P[NAME].owners {EMAIL}])
							editors: list.SortStrings([for EMAIL, _ in P[NAME].editors {EMAIL}])
							viewers: list.SortStrings([for EMAIL, _ in P[NAME].viewers {EMAIL}])
						}]
					}
				}
				limits: {
					quota: ProjectRoot.names.quota
					figures: {
						for K, D in Cluster.claimQuota.default {
							(K): {
								default: (#QuotaQuantity & {figure: K, in: D}).canonical
								maximum: (#QuotaQuantity & {figure: K, in: Cluster.claimQuota.max[K]}).canonical
							}
						}
					}
				}

				// Where a root has a part of the sites' zone. The Secrets of the
				// projects claimed in git have the same form of name, and cert-manager
				// keeps them too on a cluster that turned static sites off.
				if ProjectRoot.sites.owned {
					let Certificate = {
						name:   string
						secret: (HolosAPI.staticSites.#Project & {"name": name}).certificate.secretName
					}
					sites: {
						namespace: IngressGateway.namespace
						secret:    (Certificate & {name: "%s"}).secret
						keep: list.SortStrings([for NAME, _ in clusterProjects[Cluster.name] {(Certificate & {name: NAME}).secret}])
					}
				}

				if HolosAPI.enabled {
					holosAPI: {
						url: HolosAPI.url
						if Cluster.broker.connector.url != _|_ {
							connector: Cluster.broker.connector.url
						}
						cloudReachable: Cluster.broker.connector.cloudReachable
						for FIELD, KINDS in {lists: HolosBroker.projectObjects.kinds, counts: HolosBroker.usage.kinds} if len(KINDS) > 0 {
							(FIELD): {for GROUP, R in KINDS {(GROUP): [for RESOURCE, _ in R {RESOURCE}]}}
						}
						if PA.formChanges.enabled {
							forms: {
								gateway: {
									namespace: IngressGateway.namespace
									name:      IngressGateway.name
								}
								backend: {
									url:  PA.formChanges.writes.url
									port: PA.formChanges.writes.port
								}

								// The kinds are those of the rights of the authenticator's Backend, so
								// the two agree.
								if PA.formChanges.deletes.enabled {
									deletes: {
										kinds:           PA.formChanges.deletes.all
										argoCDNamespace: ArgoCD.namespace
									}
								}
							}
						}
					}
				}
			}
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
//
// The broker is here only where the cluster names it, so that a cluster without one
// can call a release of the metapackage from before it. The cluster's components turn
// it off.
_MetaPackages: {
	let Sites = HolosAPI.staticSites.installed
	api: {component: "holos-api", enabled: true}
	for Package in ["actors", "static-sites"] {
		(Package): {
			component: Package
			enabled:   *(Sites && list.Contains(Cluster.components, Package)) | false
		}
	}
	if list.Contains(Cluster.components, "holos-broker") {
		broker: {component: "holos-broker", enabled: true}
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
	for Package, P in _MetaPackages if Package != "api" && Package != "broker" {
		(P.component): P.enabled && !_Artifacts.config.packages[Package].enabled
	}
}

// #PackageParentRef is the parentRef in as a package takes it: the package writes
// the group itself.
#PackageParentRef: {
	in:  {...}
	out: {for K, V in in if K != "group" {(K): V}}
}
