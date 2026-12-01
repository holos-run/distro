package products

// buildkit is BuildKit's buildkitd, the claim's image builder, as one actor of
// Substrate's microVM class in the claim's atespace: a Kata guest on Cloud
// Hypervisor with a kernel of its own, where buildkitd runs as root with the
// capabilities an ActorTemplate allows and none other (README.md, The builder).
// The component that renders it is components/product-buildkit.
products: buildkit: {
	components: ["substrate"]
	// Its image is in the claim's Quay organization, in a repository the
	// binding makes there, and what it builds is pushed there too.
	requires: registry: "quay"
	// The builder holds no registry credential. Its client does, and fetches
	// each push's token itself (README.md, The builder): this robot, in the
	// claim's namespace, is that client's credential.
	pushRobot: {
		name:   "builder"
		secret: "quay-builder"
	}
	#Values: {}
}
