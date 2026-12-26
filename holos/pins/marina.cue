package pins

// marina's versions.
pins: marina: {
	// agentgateway 1.8.1, the latest release on 2026-12-23. Before a new version,
	// run holos/rendertest's TestAgentGatewayRefusals with it
	// (docs/project-capabilities.md, Models through a gateway).
	agentgateway: {
		version: "v1.8.1"
		digest:  "sha256:d6298255637ec9712b02287d7eb097dc419dd2093b0946567714b51838b9b695"
	}

	approverPolicy: {
		version: "v0.29.0"
		digest:  "sha256:b516dba9e41d8e29957fa8f16479fb109741f7d3f418ef6aa2b47221dfdd5ef3"
	}

	callerLookup: {
		version: "5747a50"
		digest:  "sha256:add27207e433d4dbab008ed195335b1b972acbce20ac29070f80283a69a77856"
	}

	modelBudgets: {
		version: "a51858b"
		digest:  "sha256:d2f2e25ebf0c14505ba5d84420ed20e62e306dc80172f50e1a115de49de1e58a"
		ratelimit: {
			version: "2dcfc283"
			digest:  "sha256:51af66c82b4849c4d2fe7d24839e04018a0c5663c9facc5c5aefd0aa8afa18d7"
		}
		valkey: {
			version: "8.1.13-alpine"
			digest:  "sha256:bed06242130285d540e3ab29a3a4128b72a05aeef0753d89320d5c1bd9a3998f"
		}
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

	barmanCloud: {
		chart:   "0.9.0"
		version: "0.16.0"
		digests: {
			plugin:  "sha256:6404a416718bd7aad943c67a25a7bb20d0558b43edfeab0bf167f013ca435882"
			sidecar: "sha256:c669259e20ed1e11fad821f735c396c19d929985aa05b9544b13ecc8b5a386d0"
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

	cloudNativePG: {
		chart:      "0.29.1"
		postgresql: "18.6-system-trixie"
	}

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

	// The platform broker's image, from holos-run/agent's v0.35.0, which acts
	// on claims, releases and owner changes, with a project's editors,
	// viewers, name and description, makes no project agent and deletes
	// the one an older broker made at the release, removes everyone's
	// access to a released project, also what people granted by hand, and holds it until
	// its hold ends, then deletes it, with the Secret of its static sites'
	// certificate, adopts a namespace made by hand on proof, takes an
	// emergency update of its own image signed offline, renews its
	// identity before it expires, reports what the cluster offers its
	// projects, with the lists and forms the console draws, and the
	// projects claimed in git, and says how each capability is used as the
	// Holos API does, takes which capabilities a
	// project's owners enabled, which hosts outside the cluster they
	// approved, but for the ones that outsideHosts denies, which paths of
	// their apps they opened to programs, but for the ones that
	// capabilities.programPaths denies, whom of other projects and which
	// addresses they let in, which limits
	// they raised, up to claimQuota.max, reports what each may spend on
	// models in a day, and what people stopped (Stops), of
	// the kinds whose controllers obey, deletes one object of a capability
	// as the person who asked, and sends the console only what its
	// allowlist allows (components/holos-broker.cue).
	holosBroker: {
		version: "0.36.0"
		digest:  "sha256:19fbcce952f9a16d419c93b64b8620690e8c76786bd05ff9a428eb7261e440ed"
	}

	// groupGrantsOnly and atespacesOnly: each claim's GroupGrant, impersonator
	// ClusterRole and Atespace were verified Ready here on 2026-11-30, so the
	// shared lists drop the claims' entries and the claims drop the atespace
	// hook Job (pins.cue).
	holosAuthenticator: {
		version:         "0.26.0"
		digest:          "sha256:6dae0c76c1a120e11c93bd9312da27d4bdafee575a4a274cd5cccd15806a4aca"
		groupGrantsOnly: true
		viewers:         true
	}

	holosController: {
		version:       "0.33.5"
		digest:        "sha256:9aef7f798c0b877884581fb3044efcfa6d07002319520ecfc50fbfc31ac3b689"
		atespacesOnly: true
	}

	istio: {
		version: "1.32.2"
		digests: {
			pilot:         "sha256:7cb5829019fb2deca57842492375d535e8b1167a2885e9de56c63b061f7d1e5c"
			proxyv2:       "sha256:20152bbfbfb0f07f1c7f97d9ad3ef3d8989ecf9dc25b6ce4ce0b1da7af391d65"
			"install-cni": "sha256:b0bd3cd19a21eddb8c776d7a7f79d00eec00c71a78e4b996d7f6147f4e01e419"
			ztunnel:       "sha256:11bcd50b992c7ef3b446d356b8b0b39259cd7e3c046e21eb3a63f204e2d6c538"
		}
	}

	// The fork's holos-2026-12-16 branch at the merge of holos-run/kagent#13:
	// upstream v1.0.2, the commit that builds it against Substrate e54c359a,
	// which substrate.commit is past, Vite 8.3.8 in the UI, the
	// group-to-namespace authorizer, which authorizer turns on, the check that
	// holds an Agent whose harness does not declare approval or the tool list
	// that it needs, or that could pass by an approval through a second server
	// with the same address, the list of namespaces that changes while the
	// controller runs, which liveNamespaces turns on, the second list of
	// groups, which viewers turns on, and the stops of agents, which stops
	// turns on (docs/forks.md). Published by run 51895465993. v1.0.2 changes no Go harness, so upstream stays on v1.0.1's
	// images.
	kagent: {
		commit:  "05d85879bbc03ac85dcc0fd9bf0a305f9fddc137"
		version: "0.0.0-holos.20261226.05d8587"
		charts: {
			crds:   "sha256:361a1628d08829b97b1563d1c1f97e50f3b697e83cee830a0ac25e340b77318f"
			kagent: "sha256:9f8622a9c2779e408fce0fec9f0e63e387c5ce65b6f645c1f22d7fb6d032e9e0"
		}
		digests: {
			controller: "sha256:1767d54d4e2728a5c770fa459745ebae0040e86b537bfa17628389ebcf8735c7"
			ui:         "sha256:617623f3749b64c43a0abb1e5957a1d255b9b31c9c968961d20b07194e095319"
		}
		authorizer:     true
		liveNamespaces: true
		viewers:        true
		stops:          true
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

	// The Holos API (Holos_API, register-holos-api-as-a-deployment-provider-
	// in-the-distro), on, from its image in marina's Quay, the private
	// organization holos-api the pin makes; config is the same commit's
	// config/, vendored (components/holos-api, vendor.sh). From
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
	// From 2dbfaf2 it counts a capability that a project's owners enabled as
	// one the project may use. From 1c70445 a Capability may have lists and
	// forms, which holos-api does not read. From a1a05bb it takes the record of a
	// form of the console for the viewers of a static site. From d59bd41 it
	// has tools for the objects of every capability, and says in a
	// Capability's status.useMethod how the capability is used, which needs
	// that commit's config/ and a broker from 0.28.0. From d617bd0 the layers,
	// stacks, kinds and data services are gone, with their flags, and the
	// sign-in gate serves the static sites alone, on a port of its own
	// (HolosAPI.gate). From d6e3d21 a Capability may offer Kubernetes' own CronJob,
	// which needs that commit's config/. From f8e49ef its connector takes the
	// CronJob's name; config/ did not change.
	// From 0adbf7f it takes the record of a delete for a static site.
	holosAPI: {
		config:  "d6e3d21a7a2bea4e9008a321799e3ff2ed90d112"
		enabled: true
		// Writes a request's records as its caller through the
		// authenticator's Backend of the Holos API (Delegated_Writes,
		// moving the Holos API to impersonation).
		impersonation: true
		forms:         true
		deletes:       true
		version:       "0adbf7f"
		digest:        "sha256:a52adcd243cdec239add9efdc421458506a63365811bff359ba80c17bb82393a"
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
		config:  "07eae59f9373473c6c78ae5877bb4443231488de"
		enabled: true
		worker: {
			version: "323a406"
			digest:  "sha256:287df35beed4e4dd23d1844e2924d5ca77668805be8e0b0216389d8093baac6b"
		}
		// Runs each Workload as an actor on Agent Substrate.
		// From 9232379 it opens the way to opentelemetry-gateway for each one, and
		// from 2b45b89 it reads how to connect to the kinds of others
		// (#ProvidesConnect), which the component gives it with a flag. From 8597f47 it
		// runs a pod template, which needs the kind of that commit or later (config).
		// From 3829c17 it takes a server with no TLS and a token (tls none), and an
		// older one does not start with a map that has it. From e5d2dc2 its gate takes
		// programs, for which an older one has no flag. From 323a406 it writes the budgets of
		// model-budgets with the shares of the apps (ModelShares), for which an older one
		// has no flag. From 07eae59 it takes the paths that programs call
		// (capabilities.programPaths) with a flag that an older one does not have.
		controller: {
			version: "07eae59"
			digest:  "sha256:c9528f2ca48cb0852cc112a9c4fed72fb14cd7410d4ea57d2e0a0b481b1fce9d"
		}
		// Connects the repositories that the owners of a project ask for.
		repositories: {
			version: "323a406"
			digest:  "sha256:1f03bd8fdd204867ee26f5a2d5103882562959877cdcce9950461c3a30cb8608"
		}
		// Sets up a project when its owners turn a capability on, and marks one as
		// production when Git asks.
		projects: {
			version: "d7404ef"
			digest:  "sha256:11941fdc3eb90b03e9c705ce61e5e2f2a77acd31b022eb6a93834e7eb08b0179"
		}
		// Checks the images of a production project and signs them.
		signer: {
			version: "323a406"
			digest:  "sha256:5a17cf92da82fa6babfa74000b2d72241e6b7e031365969f6c2dd17a14ac03bf"
		}
		// Makes the Temporal namespace that a project asks for.
		temporal: {
			version: "0bdcfb1"
			digest:  "sha256:08139e3eb057064de03a1b203c2bca5a0bccdd30a045c7322807271cd7f39fae"
		}
		// Holds who may call the projects, and from which addresses. From 3c02e62 it takes
		// whom the owners let in (ProjectRoot.approvedAccess), and an older one does not
		// start with the settings that have the limits of that.
		access: {
			version: "3c02e62"
			digest:  "sha256:c4558451e2a0f647d2242fe8d064fcb4fcee9435b9f5d1823d3cb3e85fdb3d69"
		}
		// Backs up the PostgreSQL servers of the production projects.
		// From e50c8a6 it serves the metrics that the alerts of the backups read.
		backups: {
			version: "e50c8a6"
			digest:  "sha256:107339df33970dbee902d64344ca9c95337b736e86ecccf983543e1806e865e7"
		}
		// Runs the Temporal workers of the projects.
		temporalWorkers: {
			version: "08a1a4d"
			digest:  "sha256:b33c029b4f7498f50e33a8d3d2b79e3d3d7cb93c9cfcbe25306f666603424fe4"
		}
		// Opens the hosts outside the cluster that a project may use for its pods.
		hosts: {
			version: "d47307c"
			digest:  "sha256:10899ecf8fbd44fc076d3d6327d788e769acd6d8ba37d6ec26b60f1ecfa2cca9"
		}
		// The servers of the databases and the caches: the images of holos-api's
		// earlier data services.
		postgresql: "18.6-system-trixie"
		valkey: {
			version: "8.1.12-alpine"
			digest:  "sha256:c3b7a10e8080c9de0c61791a78c791b293fa440e791d7b67bcd2be968f3446a7"
		}
		// The store of each project's buckets, the platform's RustFS release (rustfs, below)
		// by its index digest.
		rustfs: {
			version: "1.0.4"
			digest:  "sha256:ed9210d6411d77ffceb70d94b964a3cb7d225983368bc25bebe01e995293dcc2"
		}
		// The server of each search index.
		opensearch: {
			version: "3.10.1"
			digest:  "sha256:02358b2be62b268a404a54581184d027ac0dfa8f875be15fe4c4fa3f8884f464"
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

	dataStore: {
		version: "1.1.0"
		digest:  "sha256:2b7ab5b97481d4670de29826b09999ec809ad94e1825cec39642023477742620"
		busybox: {
			version: "1.37.0"
			digest:  "sha256:5b0da975d434fb4475a57a353c505122dffbe8b066b7414a3a4391e20bc41028"
		}
		rc: {
			version: "v0.1.40"
			digest:  "sha256:2efea3a709947d58b6d501aa62272dad09970de8225664875e7b3f733d558f43"
		}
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

	// The test instance, for projects (Temporals), runs 1.33.0, the first release
	// whose build of the distro's knows more than one issuer of tokens.
	temporalTest: {
		chart:   "1.8.0"
		version: "1.33.0"
		server:  "1.33.0-holos.2"
		ui:      "2.58.1"
		digests: {
			server:     "sha256:5e2115ee1d6db9cb24185e8d87104eaa180347a0196c68da96052765ff45cc50"
			adminTools: "sha256:6a92ffde3fd4d949204e3216b0c749bcc536b2902ec808ea665059762fcca27f"
			ui:         "sha256:ac3c13eddb4547d830991bb5eee93a5d97140134522b7297fdb2be1fe25ef925"
		}
		postgresql: "18.6-system-trixie"
	}

	kubePrometheusStack: {
		version: "96.9.5"
		digest:  "sha256:8a035d623b1c7b1064596e6cbb693c70d936101869660d7bb19cb093384da113"
		crds: {
			version: "34.0.0"
			digest:  "sha256:1278dd0907f8826c2062e5d6bc081fd3b41bb6a10ec7e144aedf0dab010fb783"
		}
		images: {
			operator: {
				version: "v0.96.0"
				digest:  "sha256:a723905fc35f36f63aad2cfbf2487d284fc0f5250ab64995581798a4750aabb0"
			}
			configReloader: {
				version: "v0.96.0"
				digest:  "sha256:02d6d5a3370df886addab82bc6c117c7b103899964e886d919a12bdd3a775a2d"
			}
			prometheus: {
				version: "v3.17.0-distroless"
				digest:  "sha256:733d21052814f68f8d65a336342f7f6e946a9c0575cf5a61da8a5f81dec9dba7"
			}
			alertmanager: {
				version: "v0.35.1-distroless"
				digest:  "sha256:5d57a25a99ac084a36319709404298a93cfe6f04b676724828457059aeb82983"
			}
			kubeStateMetrics: {
				version: "v2.21.0"
				digest:  "sha256:f087de8d12aa88c73469aaec9e72371c299bab95ee662144ba7a31ce848b0b47"
			}
			nodeExporter: {
				version: "v1.13.1-distroless"
				digest:  "sha256:dbc46b5381ae47c5634a6ad16d7b4862191979b0ba4f4cfbdee85e5aa2fcd1e3"
			}
			kubeRBACProxy: {
				version: "v0.23.1"
				digest:  "sha256:c280684dd23793fb2f287d1f4efc84b7800b3e01205d770b98694827bfe514cb"
			}
		}
	}

	victoriaLogs: {
		version: "1.56.0"
		digest:  "sha256:66f069eca6c23ac2480e4344df62e70875834d90659d54897ab8ab46380ab673"
	}

	openTelemetryCollector: {
		version: "0.167.0"
		digest:  "sha256:f563e1c93442c64c14b6922c9ec92ef611b74af509987e17014e685d64f2b8d0"
	}

	clair: {
		version:    "20261224.2"
		digest:     "sha256:4a2f404a2090f6415194c0c19fe4fa19dad2fa3d24d166f3eda23f68c178553e"
		postgresql: "18.6-system-trixie"
	}

	telemetryReader: {
		version: "af8f55d"
		digest:  "sha256:2557634165f5eadc1a6268bd5683345340e5b9a0673850ab2a54131c94044d5b"
	}

	perses: {
		version: "0.55.2"
		digest:  "sha256:b1a0392cf8b04d2d45e1635ec7a743da90ec26c77d3b212106b1d6c887c5a55d"
		operator: {
			version: "0.6.1"
			digest:  "sha256:eacf3b8a2d0a03c93569aee3b711a11618e192ff7afacdcddf2c391ba49f8909"
		}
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

	// 0.82.0 is the version that the trial of tool servers in projects ran. From
	// 0.79.0 the ServiceAccount of a proxy may change its own server alone.
	toolhive: {
		version: "0.82.0"
		charts: {
			crds:     "sha256:7f24fb64a7abdc360260ce1ba14d2708203d4c74b25bab4cabfad7418cf2643b"
			operator: "sha256:dd3cc8eb1201a5354f67ff9d8832152ba393de62d2e6a42f5271f51d15189e1d"
		}
		digests: {
			operator:    "sha256:92a50e1feeda4570e23ccac18d31230e0cf3e333e2db708368a5535c3e271f71"
			proxyrunner: "sha256:9fee6b9f9cb50f7fd58d741f9b6963bcb094647db32fa91bcdcda504bc25a50a"
			vmcp:        "sha256:20e22df42dd744307dd1e0deef3aad0daff1c871635ff4defbcc38f0981d937d"
		}
		registryAPI: {
			version: "v1.5.4"
			digest:  "sha256:404b8b8fc3dde3b0a07e5aad1b6ef08d9ecea0c3e5edabd9a701775efb2d16f9"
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
