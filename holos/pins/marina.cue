package pins

// marina's versions.
pins: marina: {
	approverPolicy: {
		version: "v0.29.0"
		digest:  "sha256:b516dba9e41d8e29957fa8f16479fb109741f7d3f418ef6aa2b47221dfdd5ef3"
	}

	argocd: {
		chart:   "10.11.7"
		version: "v3.5.7"
		digest:  "sha256:16df57da6f223808d204cd94c67c929b931fa01670b91b0b3a2298c4647de0db"
		redis: {
			version: "8.6.4-alpine"
			digest:  "sha256:2cc044fc5a07c9b701f8f1255a309ae9ad7856e694ac03513bf3648c01e40763"
		}
	}

	cephCSI: {
		version: "3.17.2"
		digest:  "sha256:e93b8b689179bf4f5b501563e85780d2bc127b19bd9bbe36c52a6ceb0c51092d"
	}

	certManager: {
		version: "v1.21.3"
		digests: {
			controller: "sha256:9f4f96a33c7774cef24466fcd85031997531a03a8d117f151126baa8d1290dcc"
			cainjector: "sha256:083d0e906f8eb44e255fe4ff817ae54e49f9ed82e22f1011bb4e9e4f4b8a641f"
			webhook:    "sha256:055ac8e9de6a0ba6763794838fe38944acc650f68ebe1b01dd8be079e580f458"
		}
	}

	cilium: version: "1.20.4"

	cloudNativePG: chart: "0.29.1"

	// Coder v2.39.7, the release GitHub marks latest on 2026-12-15, its
	// stable channel, from Coder's own image. The workspace's dev container
	// is the digest onyx-foss's holos branch pins in
	// .devcontainer/devcontainer.json; OpenSearch's and the model server's
	// are the ones its deployment/fly composes pin.
	coder: {
		version:    "2.39.7"
		digest:     "sha256:f85a816ed6834bd4831252e8ba69977fbf95bc0316897c8656a4f2f383dd901e"
		postgresql: "18.6-system-trixie"
		workspace: {
			dev: digest: "sha256:ea6b8ca8423c6aa793239df5f2a4e6122ab370659647742242edc8011f521107"
			postgres: {
				version: "16.16-bookworm"
				digest:  "sha256:8689d381567b857f523c0ec651a5b9143b352dc8b6c96c6823c566ba54a7458a"
			}
			valkey: {
				version: "8.1.13-alpine"
				digest:  "sha256:bed06242130285d540e3ab29a3a4128b72a05aeef0753d89320d5c1bd9a3998f"
			}
			opensearch: {
				version: "3.10.1"
				digest:  "sha256:02358b2be62b268a404a54581184d027ac0dfa8f875be15fe4c4fa3f8884f464"
			}
			model: {
				version: "sha-df396d1cc14261f3a8399fae875fcc03a02c0062"
				digest:  "sha256:90ac988aec1f7e054f4ad50a702a2fb8bdedb3592c92e19d5e7c10f5364c949c"
			}
		}
	}

	coredns: {
		chart:   "1.50.2"
		version: "v1.14.7"
		digest:  "sha256:7efd3c635b03efd68c4e8398fc45f0d993d0e9ab016f72c1cefb0fd6d01aa286"
	}

	externalSecrets: version: "2.14.0"

	gatewayAPI: version: "v1.6.3"

	hello: {
		version: "v1.11.0"
		digest:  "sha256:200689790a0a0ea48ca45992e0450bc26ccab5307375b41c84dfc4f2475937ab"
	}

	// The Machine Room agent's HolosAgent kind, from holos-run/agent's
	// v0.18.0. Brokers before 0.19.0 seeded one in each claim, and a release
	// deletes it. It renews its identity before it expires and sends only
	// what its allowlist allows (components/holos-agent.cue).
	holosAgent: version: "0.18.0"

	// The platform broker's image, from holos-run/agent's v0.22.0, which acts
	// on claims, releases and owner changes, with a project's editors,
	// viewers, name and description, makes no project agent and deletes
	// the one an older broker made at the release, removes everyone's
	// access to a released project, also what people granted by hand, and holds it until
	// its hold ends, then deletes it, with the Secret of its static sites'
	// certificate, adopts a namespace made by hand on proof, takes an
	// emergency update of its own image signed offline, renews its
	// identity before it expires, reports what the cluster offers its
	// projects and the projects claimed in git, and sends the console only
	// what its allowlist allows
	// (components/holos-broker.cue).
	holosBroker: {
		version: "0.22.0"
		digest:  "sha256:29d315c5e0db074cac0a38d4a29ab74e315d58315b295ba2bb9df034f80c1654"
	}

	// groupGrantsOnly and atespacesOnly: each claim's GroupGrant, impersonator
	// ClusterRole and Atespace were verified Ready here on 2026-11-30, so the
	// shared lists drop the claims' entries and the claims drop the atespace
	// hook Job (pins.cue).
	holosAuthenticator: {
		version:         "0.26.0"
		digest:          "sha256:6dae0c76c1a120e11c93bd9312da27d4bdafee575a4a274cd5cccd15806a4aca"
		groupGrantsOnly: true
	}

	holosController: {
		version:       "0.33.5"
		digest:        "sha256:9aef7f798c0b877884581fb3044efcfa6d07002319520ecfc50fbfc31ac3b689"
		atespacesOnly: true
	}

	istio: {
		version: "1.31.5"
		digests: {
			pilot:         "sha256:b3d290737ee7ef8544996c1a6ff4af9bc5820e65e261bfbaa3ef22cda1e4caa9"
			proxyv2:       "sha256:5c753ad862d8f1f8a22951c88d7a1056f87c824086cfb19fb41f200c713e1eb1"
			"install-cni": "sha256:07d2acdc8551e1e56b68c77fea32793096f85f2793894d11ca7809687712bef5"
			ztunnel:       "sha256:d2275a43de4c945af5fb0358e217d10cbe63c4b521224f487fa34fd9337e7b29"
		}
	}

	// The fork's holos-2026-12-16 branch at the merge of holos-run/kagent#2:
	// upstream v1.0.2, the commit that builds it against Substrate e54c359a,
	// which substrate.commit is past, Vite 8.3.8 in the UI, and the
	// group-to-namespace authorizer, which authorizer turns on
	// (docs/forks.md). Published by run 49962637255. v1.0.2 changes no Go
	// harness, so upstream stays on v1.0.1's images.
	kagent: {
		commit:  "921425039b5798562204f46aff2b604a3fd4ab7e"
		version: "0.0.0-holos.20261217.9214250"
		charts: {
			crds:   "sha256:69004c1fc2e6a6764915c9a93ba9ffb73b5d9eb6ecbc7c10b263648ab860cd10"
			kagent: "sha256:f84809b85f856b5285c8dc2657c57b64f19a6f23ea000e9fe4aa4498539f8030"
		}
		digests: {
			controller: "sha256:bedb3d5af502a2f58ae84ab243825d62e206000762a89e7afe7a06c0c179825d"
			ui:         "sha256:b170a74d1b0f0a0f5331f94c6d6bc16d18888c486285a4069893b9412cd19b4b"
		}
		authorizer: true
		upstream: {
			release: "1.0.1"
			harnesses: {
				kagent: "sha256:d3b1151d39c529a6f921a58a995ff699963012001d2e5075f69bf613abebc24d"
				claude: "sha256:111d28bc8552469b028d91ecd2352c9d44811aba07be12b1e6868db7948f904e"
				codex:  "sha256:6885f229b4ee70c9babf37f89ef5d93438eab049875e5bc129799fef6e4cfd19"
			}
			guest: "sha256:16e84a2285119ce02cc6ba45ea7f68181eb1527335de85477614fb9a6b5ecf03"
		}
		tools: {
			version: "0.3.0"
			digest:  "sha256:cb89eb76216195a90cac73846b447525b6e6e33e45154d1ded9621bf11340315"
		}
	}

	keycloak: {
		version: "26.8.2"
		digests: {
			operator: "sha256:3faeeb34df8da88bb0cacb0a8012f2f517d1b2f3a19e1f8f6884a3c1c67ce7ee"
			server:   "sha256:3879c623248408de29a5303178b5816c77e8dfef3890c361f8c0bbeaa979ba3b"
		}
		postgresql: "18.6-system-trixie"
	}

	// Kargo 1.12.8, ghcr.io/akuity/kargo and its chart
	// oci://ghcr.io/akuity/kargo-charts/kargo, the first cluster to run it
	// (the Attested_Promotion planning project).
	kargo: {
		version: "1.12.8"
		digest:  "sha256:dabac45522c7ff54fdf18bb984e3c0b107044b5259fed09be0c066999933a46f"
		chart:   "sha256:1ff8384afc5799bc915cdf2fb097263407580013ebb16d087ccad6879ffe1da3"
	}

	// Kyverno 1.20.0, ghcr.io/kyverno/kyverno and ghcr.io/kyverno/kyvernopre,
	// from its chart oci://ghcr.io/kyverno/charts/kyverno 3.10.0: the engine
	// of the check before the sync (the Attested_Promotion planning project).
	kyverno: {
		version: "1.20.0"
		digest:  "sha256:9de49c5416ea536f00a205527197ac048abdf32c5a75d633cd9afff8928f359d"
		pre:     "sha256:339067e083430e0c97007541bef9cfdbac89bee13f7228772c77ae8aead14b8b"
		chart: {
			version: "3.10.0"
			digest:  "sha256:290ff54d4b7d015ce2ffe5be84b60e2db5a59d8c5dcea772a8f6e32475c2eba2"
		}
	}

	// KRO v0.10.0, registry.k8s.io/kro/kro, which the kro component runs
	// with aggregated roles for its children's kinds alone (pins.cue).
	kro: {
		version: "0.10.0"
		digest:  "sha256:ec329ba111448553ca9f77f020c875a6348caa0382de79620414bb14a227395e"
	}

	kubectl: {
		version: "1.37.1"
		digest:  "sha256:a5d0fbecab3f7b6c2ab7398f1daa73a3e0ed6ece18556d21698233e9e3759cc7"
	}

	localPath: version: "v0.0.37"

	metricsServer: {
		chart:   "3.14.0"
		version: "v0.9.0"
		digest:  "sha256:d9862115e7c7881280d3d75ca26bda8ffc0fc213315979575bf23ce9826205c0"
	}

	// The PR previews controller (components/pr-previews.cue), 0.2.0 from
	// the Publish images workflow: it previews the Onyx fork's pull requests
	// as onyx-app stacks on the tax-assistant claim's layers data-r1 and
	// workers-r1 (AI_Native_Lifecycle_With_Coder on the planning board).
	prPreviews: {
		version: "0.2.0"
		digest:  "sha256:9f67373473d06a78b783fedb7c2315d693b44d1039ebf8f555eb4765ea9570a2"
	}

	// The machines-api release that version names maps each Machine onto a Substrate actor, and the
	// machines-api component runs it here. initDigest is the index digest of the same release's
	// machines-init image, which every actor mounts; with it the server answers the Machine calls
	// on Substrate. The release that answers each app's own name takes requestPath: true with
	// its version, which puts the server on the apps' request path (pins.cue). The release that
	// answers fly logs takes workerLogs: true with its version, which points the server at the
	// worker pods' logs; the grant to read them is already rendered. From 0.8.0, which follows
	// only the pools the Machines' worker selector matches, the version takes workerPools: true,
	// which narrows the grant and drops the pod selector; cue vet refuses either without the
	// other (pins.cue). The release that stores and delivers secrets (0.9.0) takes
	// secrets: true with its version and initDigest, which opens the server's secrets listener
	// and points it at Substrate's actor JWT issuer; cue vet refuses it on an older release.
	// 0.31.0 sizes each [mounts] DurableDir, which only substrate.commit 5768593 and later
	// apply, and 0.32.0 copies the API of daccfce3, which adds set_headers, so a cluster
	// takes each together with its commit (docs/forks.md). 0.45.0 reads the DataServiceKinds,
	// the managed Postgres and Valkey (DataServices, components/data-services.cue), which marina
	// registers first; shipyard stays on 0.44.0. 0.46.0 attaches an app to the managed services
	// its secrets name: their CA secrets and egress rules (holos-run/machines-api, README
	// Attachments), with the patch on their records that distro #399 granted. 0.47.0 serves
	// fly mpg users and fly mpg databases through a managed Postgres's spec.postgres.users and
	// spec.postgres.databases (holos-run/machines-api, README Users and databases), which the
	// managed-postgres definition makes, grants and reports on in the same change. 0.48.0 answers
	// stock fly redis with a managed Valkey (holos-run/machines-api, README fly redis), and reads
	// the platform's reserved names from the policy app-record, granted in the same change. 0.49.0
	// lets a set member attach the root-less managed services its root's set secret names, when the
	// root's creator made them (holos-run/machines-api, README Attachments), as the members of
	// onyx-root-v2 need, and answers an add-on's password only to a query that selects it. 0.49.1 holds a new app's create
	// for up to five minutes, since KRO takes 2 to 2.5 minutes to make one on marina. 0.51.0
	// copies a set member's compose images once into its live root's organization, which the
	// layer's members share, so a preview's first deploy finds them there (Thomson_Reuters_Demo,
	// copy-a-preview-kinds-images-once-for-each-layer). Marina takes it before treasury.
	// The Holos API (Holos_API, register-holos-api-as-a-deployment-provider-
	// in-the-distro), on, from its image in marina's Quay, the private
	// organization holos-api the pin makes; config is the same commit's
	// config/, vendored (components/holos-api, vendor.sh). From 094e710 it
	// serves Postgres and Valkey instances through the data service graphs
	// (managed-postgres-and-valkey-on-namespaced-graphs). From d34cc0e it
	// serves buckets, each project's on a RustFS actor of its own
	// (buckets-on-a-rustfs-actor-per-project). From b8a0a2b it serves layers
	// that stacks share, each a Substrate actor beside its data services
	// (stacks-as-ordered-layers). From df6f3b4 it serves stacks, each a
	// Substrate actor on the layers it lists, with a host in the stacks zone.
	// From 4d2e576 it packs a container's env into HOLOS_ENV when it passes
	// Substrate's limit of 32, which the onyx kinds' commands eval first.
	// Its config/ is e42ce5c's, which lets a kind be graph-backed (the
	// Kind's graph) and a stack depend on stacks; the platform's Claude kinds
	// need an image of e42ce5c or later (claude, below), which it runs. From
	// a2351ae it publishes static sites (staticSites, below). From b50da5e it
	// registers MCP clients and names the cluster (HolosAPI.registration).
	// From bcad9cc it tells them which scopes to ask Keycloak for, and
	// from 702220f it keeps the groups of every project on the cluster
	// (HolosAPI.oidc.projectGroups). From 82e528b a site is published
	// through a single-use URL, and is many files. It sends them in a form
	// that only a site server from the same commit takes, so the two pins
	// move together. From 8b56097 a project says what it is for, from its
	// namespace's annotations. From 551307a only a role in a site's project,
	// or a place on the site's list, opens the site, for the platform's
	// owners too. From e47c4c9 it has an MCP client renew a token from
	// before a person's role changed. From 6f08e4f a Capability says who may
	// use it, how and what it offers, which needs that commit's config/. From
	// 331fa28 it answers for each project which capabilities it may use, for
	// whom the roles read capabilities/api. From 93df4c0 the pages of a chosen
	// project's sites may keep data in the browser (sitePageData,
	// clusters.cue). From 8531b86 a site is up to 10 MiB, may come as a zip
	// file, and its page loads its own files. A large site's actor runs the
	// site server with that commit's flags, so both pins move to it. From
	// d416e11 a record's update time moves when a change only removes
	// something. From 5ce75d0 a site is shared with a person until a time,
	// which needs that commit's config/; its site server is 8531b86's.
	holosAPI: {
		config:  "5ce75d0f173f457146b749af4623d5d0dcb6b633"
		enabled: true
		// Writes a request's records as its caller through the
		// authenticator's Backend of the Holos API (Delegated_Writes,
		// moving the Holos API to impersonation).
		impersonation: true
		version: "5ce75d0"
		digest:  "sha256:e2d9638fe961fb405b41ba2b52dcd18540660eb31ddb17cd1faf3daba641202a"
		// The API's own Postgres and Valkey instances
		// (HolosAPI.dataServices), each pinned here apart from any other
		// component's.
		postgresql: "18.6-system-trixie"
		valkey: {
			version: "8.1.12-alpine"
			digest:  "sha256:c3b7a10e8080c9de0c61791a78c791b293fa440e791d7b67bcd2be968f3446a7"
		}
		// The RustFS of each project's buckets (HolosAPI.buckets), the
		// platform's RustFS release (rustfs, below) by its index digest.
		rustfs: {
			version: "1.0.4"
			digest:  "sha256:ed9210d6411d77ffceb70d94b964a3cb7d225983368bc25bebe01e995293dcc2"
		}
		// The actor plane, the actors' egress and the credential provider
		// (HolosAPI.actors).
		actorPlane: true
		// Layers and the platform's layer kinds (HolosAPI.layers).
		layers: true
		// Stacks and the platform's stack kinds (HolosAPI.stacks).
		stacks: true
		// The sign-in gate on the stacks zone (HolosAPI.gate).
		gate: true
		// The platform's Claude kinds and their graphs (HolosAPI.claude).
		claude: true
		// The static site server, whose presence installs static sites
		// (HolosAPI.staticSites). clusters.cue offers them.
		staticSites: {
			version: "8531b86"
			digest:  "sha256:077cadca57bdf62a94c77542911705181878aaedd878f06547f3ff1446ffad6d"
		}
	}

	// The kinds of holos-run/capabilities, what a project asks for with an
	// object of its own (components/capabilities.cue, docs/project-capabilities.md).
	// clusters.cue says who may use each, and the limits.
	capabilities: {
		config:  "8e0bcca195b2d3a4a1f990c98932ad3af840b5b5"
		enabled: true
		worker: {
			version: "8e0bcca"
			digest:  "sha256:03c6648abdd45b05b8ca523d51ac5873da943aac34adadec4e9d10ea65a00fdf"
		}
		// Runs each Workload as an actor on Agent Substrate.
		controller: {
			version: "8e0bcca"
			digest:  "sha256:0a610992b95b2d569b710b187fb3e376c400b3a55c9e69256505257d69faf022"
		}
		// The servers of the databases and the caches: the images of holos-api's
		// data services, above.
		postgresql: "18.6-system-trixie"
		valkey: {
			version: "8.1.12-alpine"
			digest:  "sha256:c3b7a10e8080c9de0c61791a78c791b293fa440e791d7b67bcd2be968f3446a7"
		}
	}

	machinesAPI: {
		version:       "0.51.0"
		digest:        "sha256:35b0197adc0cda54135d4e111d5aba5f58fc6a4ddce5c12c4a65841deba4bdfc"
		initDigest:    "sha256:d5650cccb517a4c19645b67dc4a3422b2cb4725608d387a65529de54fc32cc40"
		requestPath:   true
		workerLogs:    true
		workerPools:   true
		secrets:       true
		registryFront: true
		login:         true
		// The web view at /ui/ (MachinesAPI.login.webView), from 0.50.0.
		webView:       true
		appRoles:      true
		// Sets of related claims (MachinesAPI.sets): the set's Service and
		// each member's policy on the waypoint, from 0.33.0.
		sets: true
		// The creator client previews-worker of shipyard's realm, the layer
		// workflow's identity (MachinesAPI.creatorClient), from 0.34.0.
		creatorClient: true
		// Members that serve their root's other members, the root's set
		// secrets at boot and the kinds' egress (MachinesAPI.setApps), from
		// 0.35.0: the onyx-root-v2, onyx-data and onyx-app kinds.
		setApps: true
		// A persistence layer's previews get credentials scoped to its
		// data, and only its own apps the owner's
		// (MachinesAPI.ownerSetSecrets), from 0.42.0.
		ownerSetSecrets: true
		// The layer's background runs exactly while the layer has
		// previews (MachinesAPI.memberWorkers), from 0.36.0.
		memberWorkers: true
		// The claims' own objects were verified here on 2026-11-30, so the
		// shared entries and MACHINES_API_APPS go (pins.cue).
		claimObjectsOnly: true
		// The managed Postgres's image (DataServices.postgres,
		// components/data-services.cue): CloudNativePG 1.30.1's default,
		// PostgreSQL 18.6, as keycloak's, quay's and substrate's here, which
		// the onyx-foss fork's drivers reach with direct TLS
		// (Preview_Environments, the-onyx-standalone-kind).
		postgresql: "18.6-system-trixie"
		// The managed Valkey's image (DataServices.valkey,
		// components/data-services.cue): 8.1, which the TLS passthrough
		// proof ran (Preview_Environments,
		// actors-reach-postgresql-and-valkey-through-tls-passthrough).
		valkey: {
			version: "8.1.12-alpine"
			digest:  "sha256:c3b7a10e8080c9de0c61791a78c791b293fa440e791d7b67bcd2be968f3446a7"
		}
	}

	oauth2Proxy: {
		version: "v7.15.6"
		digest:  "sha256:c3415e8660af553f5e18f5d90db050614c02493c0ac6260ac59442f6d9b12048"
	}

	quay: {
		version:    "3.17.6"
		digest:     "sha256:e1f7407f90b169247c9a0714ed2cfdd61b24292ed708a12385fd89a762f004a2"
		postgresql: "18.6-system-trixie"
		redis: {
			version: "8.6.8-alpine"
			digest:  "sha256:7d8d9a58ab3ef32025b06c9f9aeb273d0fb82a79f13d63658e7d7e56ee2f032c"
		}
	}

	rustfs: {
		version: "1.0.4"
		busybox: "1.37.0"
		rc:      "v0.1.36"
	}

	headlamp: {
		version: "v0.46.0"
		digest:  "sha256:8a0ef97527544baa2b35825940ddf4db6e2d09c30cd5aa31fd269ff604cc8b75"
	}

	secretsManager: {
		version: "0.20.0"
		digest:  "sha256:e33d995aa4f21d4861b5e7715e9674f8bf305278cf359ad32f9ea55d38272d5c"
	}

	start: {
		version: "v0.3.1"
		digest:  "sha256:73ebaf16b8e2ec101c3ae3ae4bc3e62392db3a97b9d553468364cdaf058d0afd"
	}

	// The fork's holos-2026-12-17 branch: upstream's v1.1.0, the commit that
	// sizes a DurableDir, the one that lets an egress rule set a header and
	// the one that backs off the wakeup probe (docs/forks.md). kagent's
	// replace stays on e54c359a, the newest commit it builds against.
	substrate: {
		commit:  "b3b3685255cd5e21a1fb66bddf92d342d2fa40e0"
		version: "v0.0.0-holos.20261217.b3b3685"
		digests: {
			"ate-idp-server":     "sha256:c1dd52415ddb2eda6ff2236c06d81431ea696f1f98f58ded5f7556b20c096363"
			ateapi:               "sha256:a2c26ead62373f383516d25fccca747974f3232499499068239d4aa72bca3666"
			atecontroller:        "sha256:c4e2cc2a5bd3833ac25b46905cca84ff815c142eed89a19a303742f2b7ae696c"
			atelet:               "sha256:c247bc66100bfc5b5b5fd53ff87ce23050f4606c2b15b25f9ff4728f9cea217b"
			atenet:               "sha256:f13dc0a5f833a6d49b6bae8489ba04e6bb0023b1ec8e6a8ce9fe4eb12a5ca7c1"
			"ateworker-gvisor":   "sha256:af3a9726bc6ed13e69ce196a98b8a206a91785ebc18bd651889b253aced004fb"
			"ateworker-microvm":  "sha256:2612bb7af67b5b1040322c0fd4f27ef68ce4c236ce727718590fd4480656f9f5"
			"envoy-dataplane":    "sha256:7a688fd8ed56831719a5c160555376565a485ec671a8f65b6a1cb3c89d9ca4c0"
			"kubernetes-secrets": "sha256:7e4e56e81790ecd3ae6d9d7ea2328628e1d4be5308ce690219a077de1b58b07f"
			"objectstore-plugin": "sha256:2f66cb3fa7c6fa331088190de320d2728d99ab09a8d5903c3b4ce688e410f153"
			podcertcontroller:    "sha256:c07a08479adfc8fb62dea00a518524df9d1be48b5f134a3a95c4fc52693a2bf1"
		}
		grpcurl: {
			version: "v1.9.3-alpine"
			digest:  "sha256:4614424ed58e9b9837c48b6b8eadb9ef40491d5af3499bcc8b378e9c64a9e4a9"
		}
		postgresql: "18.6-system-trixie"
	}

	// The Temporal server of the system instance (clusters.cue), its admin
	// tools and its web UI, and the controller that releases its workers:
	// shipyard's versions, whose comments say why each.
	temporal: {
		chart:   "1.8.0"
		version: "1.32.2"
		server:  "1.32.2-holos.2"
		ui:      "2.58.1"
		digests: {
			server:     "sha256:cf33058e19b1e63523f68d6ea83742e0fe0379d9e0628cf16c7d94ab44abce07"
			adminTools: "sha256:4a95866efba29d7e17ab012df5232795e8b0ad0f7d5f9d1ec4df321f7792a754"
			ui:         "sha256:ac3c13eddb4547d830991bb5eee93a5d97140134522b7297fdb2be1fe25ef925"
		}
		postgresql: "18.6-system-trixie"
	}

	temporalWorkerController: {
		version: "1.15.0"
		chart:   "0.34.0"
		digest:  "sha256:5e6943f0f624f2c56f4943034880bba70902d713ff3fa2cac37bd6194caa8261"
		charts: {
			crds:       "sha256:6a975e9f3243dc10cea8c0c2d76ad949abf2feb2fd4de0f0c0a08ecf5f7cc1ee"
			controller: "sha256:81f1369bc5d367a54a374a7666e8e444acb867c79752ae87d97e030bc69b250b"
		}
	}

	toolhive: {
		version: "0.63.0"
		charts: {
			crds:     "sha256:88d683797fdd9c76cb8171e2c4962bf3b0c43f8da21a6d2ad22cff250eb04163"
			operator: "sha256:710fd900c96c4edb12e3a91b8beeea7709d1034194e31d664aac2fb15eb6d175"
		}
		digests: {
			operator:    "sha256:3cfc741dbb0e37724b4f316ea3e6d0f5a3df36c0ac76cc534952c906525158bd"
			proxyrunner: "sha256:d2bfa6a3c19712eec4c87599696e69ed9234254414754d9dbb3953af383ce4af"
			vmcp:        "sha256:7d07294e3f78995c9f1e7fde7ec34135ad505503b0ab521847625bffe592f72d"
		}
		registryAPI: {
			version: "v1.5.3"
			digest:  "sha256:323652f7bd195a0a6a84815e749f52a809633a07d911580abb2d58945abc78f3"
		}
		everything: {
			version: "2026.8.31"
			digest:  "sha256:cb2e2287d4b6a7d25affee2cde10265bfbf91f9dc38d5cbc8165c6b23fd0cded"
		}
	}

	trustManager: {
		version: "v0.26.0"
		digest:  "sha256:783afe31d39f122a811b96ac3aedab9f358488088df21622ae5b057b4a38b5c2"
		packages: {
			version: "20250419-deb13u1.1"
			digest:  "sha256:477cc69ef6a026b90a6d67d4ac7114735c5f66edf1cc97e68b9da599adf231af"
		}
	}
}
