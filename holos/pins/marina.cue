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

	// groupGrantsOnly and atespacesOnly: each claim's GroupGrant, impersonator
	// ClusterRole and Atespace were verified Ready here on 2026-11-30, so the
	// shared lists drop the claims' entries and the claims drop the atespace
	// hook Job (pins.cue).
	holosAuthenticator: {
		version:         "0.23.0"
		digest:          "sha256:fec5bd3fc3f81ff3e841cea75a0d37e1647e0b57dfae44d35faf6b91e1fc2994"
		groupGrantsOnly: true
	}

	holosController: {
		version:       "0.32.1"
		digest:        "sha256:4d6e07d0c5356d0d54580bdbebc2dbdd2e3dba72f4f9633b973c8931bd2ba989"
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

	// The fork's holos-2026-11-25 branch: upstream v1.0.1 and the one commit
	// that builds it against Substrate e54c359a, which substrate.commit is past
	// (docs/forks.md).
	kagent: {
		commit:  "c1dbae1b45eefc7d9f8872e660bc5eec6612f09f"
		version: "0.0.0-holos.20261125.c1dbae1"
		charts: {
			crds:   "sha256:953969c4ce578c9fa362bd32c4d2568ad42b30167f1261ae8ff7ff8d539288d8"
			kagent: "sha256:4e38f415d0a7174c3ab37156cc1ba9fc96e1f7fca32bfa7c5dffdeac6ab3b673"
		}
		digests: {
			controller: "sha256:953404be230941ea667307650f7663c49220a89aeaed89790d9c42a9eb3e34c5"
			ui:         "sha256:81456ebc02822a0d678144cfbe3734ab892e4ca3a99ed2b69906bac06f898af3"
		}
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
	// for up to five minutes, since KRO takes 2 to 2.5 minutes to make one on marina.
	machinesAPI: {
		version:       "0.50.0"
		digest:        "sha256:8e96517fcfb150939dbbeb93bab507fd6e1b001e1cc18f1e9e4b55b992ee95dd"
		initDigest:    "sha256:b9c2ab70015d941414e28ebc9fb902ffe21a1aee6a46f8fb0c0d54b950b11a9e"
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

	// Planboard v0.0.1, and the agent on kagent.upstream.harnesses.claude.
	planboard: {
		board:  "sha256:b5a72ab690dd0a7e7eed6804765825a846ec04cc54680bdb54322892818dd069"
		agent:  "sha256:b9d207e18537098c064364a1012c5a10a7dd3d7a219a152058ee0a20ad73a2c5"
		plugin: "sha256:f04a6b7f1680999d7eab2a97c4df14b988ead486fcc520db64e779c82a58e4bf"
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

	// The fork's holos-2026-12-10 branch: upstream's v1.1.0-rc.2, the commit
	// that sizes a DurableDir and the one that lets an egress rule set a header
	// (docs/forks.md). kagent's replace stays on e54c359a, the newest commit it
	// builds against.
	substrate: {
		commit:  "3cf0b79945ac16e1c7eb1e76ac3946149707efcc"
		version: "v0.0.0-holos.20261210.3cf0b79"
		digests: {
			"ate-idp-server":     "sha256:8eba815c72d812cb0c1623a388186439fddfeca1883f636cf723d256b6c7d85a"
			ateapi:               "sha256:c8c39858e0128fa5a20625cf7e1d21c492864502540e4ba34ace9959ed06aed3"
			atecontroller:        "sha256:90b40100108ab988b0c4779e0591eec5ded77167a4bf557c25f68429e4f55aeb"
			atelet:               "sha256:85c625d78fdf38b8866ca11ad60c8d9560d360c6d23af2760afeac546c5bf47f"
			atenet:               "sha256:854c7a1f71734c27d82663127a86a5a1a5234356390e4c010c2bd4b3361ad476"
			"ateworker-gvisor":   "sha256:e057c392a0f45b3cfef78dc4658dc0ea4b65b34cf3a6c1deec7d832f0283cbc0"
			"ateworker-microvm":  "sha256:c6b16fb6397bf8795003e5ff3376bcd758af5e4f88ee269623e4bd9de7884c3d"
			"envoy-dataplane":    "sha256:951937ecabd8a87cb27374c7a303d0de57e62a01e1242ea481d217f8625a16da"
			"kubernetes-secrets": "sha256:1d74bc645e56353739eaf22b2f8972a9e095e2d8ae31c284d7af5cfa2250bd53"
			"objectstore-plugin": "sha256:31195ed53106f1a35d94c741c821f4aeacc14375276a585ef632863bbdab7fd9"
			podcertcontroller:    "sha256:4908dbc7262601d2d92d9249f05378138d85c1a1285d587495bde9b64a8d1aa4"
		}
		grpcurl: {
			version: "v1.9.3-alpine"
			digest:  "sha256:4614424ed58e9b9837c48b6b8eadb9ef40491d5af3499bcc8b378e9c64a9e4a9"
		}
		postgresql: "18.6-system-trixie"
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
