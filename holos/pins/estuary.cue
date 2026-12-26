package pins

// estuary's versions. It is the example cluster (clusters.cue), so no cluster
// runs these pins: each is a version that a cluster of the distro runs, and moves
// in the change that moves it there.
pins: estuary: {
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

	clair: {
		version:    "20261224.2"
		digest:     "sha256:4a2f404a2090f6415194c0c19fe4fa19dad2fa3d24d166f3eda23f68c178553e"
		postgresql: "18.6-system-trixie"
	}

	cloudNativePG: chart: "0.29.1"

	coredns: {
		chart:   "1.50.2"
		version: "v1.14.7"
		digest:  "sha256:7efd3c635b03efd68c4e8398fc45f0d993d0e9ab016f72c1cefb0fd6d01aa286"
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

	externalSecrets: version: "2.14.0"

	gatewayAPI: version: "v1.6.3"

	headlamp: {
		version: "v0.46.0"
		digest:  "sha256:8a0ef97527544baa2b35825940ddf4db6e2d09c30cd5aa31fd269ff604cc8b75"
	}

	hello: {
		version: "v1.11.0"
		digest:  "sha256:200689790a0a0ea48ca45992e0450bc26ccab5307375b41c84dfc4f2475937ab"
	}

	// Each claim grants its own people access with a GroupGrant (pins.cue).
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

	// Upstream v1.0.1 with the one commit that builds it against Agent Substrate
	// (docs/forks.md).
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

	kargo: {
		version: "1.12.8"
		digest:  "sha256:dabac45522c7ff54fdf18bb984e3c0b107044b5259fed09be0c066999933a46f"
		chart:   "sha256:1ff8384afc5799bc915cdf2fb097263407580013ebb16d087ccad6879ffe1da3"
	}

	keycloak: {
		version: "26.8.2"
		digests: {
			operator: "sha256:3faeeb34df8da88bb0cacb0a8012f2f517d1b2f3a19e1f8f6884a3c1c67ce7ee"
			server:   "sha256:3879c623248408de29a5303178b5816c77e8dfef3890c361f8c0bbeaa979ba3b"
		}
		postgresql: "18.6-system-trixie"
	}

	kro: {
		version: "0.10.0"
		digest:  "sha256:ec329ba111448553ca9f77f020c875a6348caa0382de79620414bb14a227395e"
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

	kubectl: {
		version: "1.37.1"
		digest:  "sha256:a5d0fbecab3f7b6c2ab7398f1daa73a3e0ed6ece18556d21698233e9e3759cc7"
	}

	kyverno: {
		version: "1.20.0"
		digest:  "sha256:9de49c5416ea536f00a205527197ac048abdf32c5a75d633cd9afff8928f359d"
		pre:     "sha256:339067e083430e0c97007541bef9cfdbac89bee13f7228772c77ae8aead14b8b"
		chart: {
			version: "3.10.0"
			digest:  "sha256:290ff54d4b7d015ce2ffe5be84b60e2db5a59d8c5dcea772a8f6e32475c2eba2"
		}
	}

	localPath: version: "v0.0.37"

	metricsServer: {
		chart:   "3.14.0"
		version: "v0.9.0"
		digest:  "sha256:d9862115e7c7881280d3d75ca26bda8ffc0fc213315979575bf23ce9826205c0"
	}

	oauth2Proxy: {
		version: "v7.15.6"
		digest:  "sha256:c3415e8660af553f5e18f5d90db050614c02493c0ac6260ac59442f6d9b12048"
	}

	openTelemetryCollector: {
		version: "0.167.0"
		digest:  "sha256:f563e1c93442c64c14b6922c9ec92ef611b74af509987e17014e685d64f2b8d0"
	}

	perses: {
		version: "0.55.2"
		digest:  "sha256:b1a0392cf8b04d2d45e1635ec7a743da90ec26c77d3b212106b1d6c887c5a55d"
		operator: {
			version: "0.6.1"
			digest:  "sha256:eacf3b8a2d0a03c93569aee3b711a11618e192ff7afacdcddf2c391ba49f8909"
		}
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

	renderWorker: {
		version: "0.5.0"
		digest:  "sha256:021e1c0299c26f3c7f45659336707ea2c7b3869efdd5dbf051b01d31722f3ba2"
	}

	rustfs: {
		version: "1.0.4"
		busybox: "1.37.0"
		rc:      "v0.1.36"
	}

	secretsManager: {
		version: "0.23.1"
		digest:  "sha256:07402d4f19ce8b8d3dd8f551fbcc02a3e0f1b56fef7cf33ce6249468632e317f"
	}

	start: {
		version: "v0.3.1"
		digest:  "sha256:73ebaf16b8e2ec101c3ae3ae4bc3e62392db3a97b9d553468364cdaf058d0afd"
	}

	// The fork's branch: upstream's v1.1.0 with three commits of its own
	// (docs/forks.md).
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

	victoriaLogs: {
		version: "1.56.0"
		digest:  "sha256:66f069eca6c23ac2480e4344df62e70875834d90659d54897ab8ab46380ab673"
	}
}
