package pins

// tidepool-large's versions: tidepool's, with the ones of holos-authenticator and
// holos-controller that the packages need, and KRO's.
pins: "tidepool-large": {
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

	// The fork's holos-2026-11-25 branch: upstream v1.0.1 and the one commit
	// that builds it against Substrate e54c359a, which substrate.commit is past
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
		version: "0.23.1"
		digest:  "sha256:07402d4f19ce8b8d3dd8f551fbcc02a3e0f1b56fef7cf33ce6249468632e317f"
	}

	start: {
		version: "v0.3.1"
		digest:  "sha256:73ebaf16b8e2ec101c3ae3ae4bc3e62392db3a97b9d553468364cdaf058d0afd"
	}

	// The fork's holos-2026-12-29 branch: upstream's v1.1.0, the commit that
	// sizes a DurableDir, the one that lets an egress rule set a header, the
	// one that backs off the wakeup probe and the one that restarts an Envoy
	// left draining (docs/forks.md). kagent's
	// replace stays on e54c359a, the newest commit it builds against.
	substrate: {
		commit:  "682b19fa0891321fce6f02d5d3761537d5cf7648"
		version: "v0.0.0-holos.20261229.682b19f"
		digests: {
			"ate-idp-server":     "sha256:41a8558b9d1ce635260d76280900f266c2d72f97ae24c363fdcb03a7bdd999ae"
			ateapi:               "sha256:93858001bf4ece01e3d9995d0f1387906d2973d6e81a1f9c04bb2372ff6716cf"
			atecontroller:        "sha256:4ce1d39c40bed098b991cbd39baaedb79d489b4f84d88f137bf104b0e6e4287d"
			atelet:               "sha256:0007c5987263dcdfa1f07c925122c23e59242424e11dd00eb3f8bd2b38bb52e3"
			atenet:               "sha256:587dd52db6f384789294aea59ca45be0f0b3806d5b25c3edce3d8753759d1d1c"
			"ateworker-gvisor":   "sha256:d3006960ff4f82440aa45634ff64bb87ba37bc5fc287290a3bea20489da4a259"
			"ateworker-microvm":  "sha256:344a15b7cc87c17b1baad2ffbd99c7defacacdce5ba1e774f4bf5b394bb58b82"
			"envoy-dataplane":    "sha256:87574cbdbf23caf52f1a3350784001175f37dd83364a93da86caff3cad841698"
			"kubernetes-secrets": "sha256:192460ed11ab75188b61b1bcd56db9589454627cc590ce9b41f9b75ced8f2f58"
			"objectstore-plugin": "sha256:1b6658324e802a4e0be6f0ac8c57953fd04ad37a3670277e397507791ecba3b6"
			podcertcontroller:    "sha256:bffd1b9503906a9a8df9ec814fde287489cd08214a1735bc646f3cb148f0f662"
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
