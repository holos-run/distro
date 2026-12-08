package projects

// ateone is a claim on ate1 for Evan to try Substrate in. Its name was picked
// at random and means nothing more. On a cluster that takes substrate and
// substrate-shim, a claim gets its own atespace, whose actors run in the
// gVisor class, the one ate1 runs (README.md, Substrate).
projects: "ateone": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "ate1"
	owners: "evan@bank.internal": _
}
