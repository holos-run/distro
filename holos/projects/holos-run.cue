package projects

// holos-run is where the Holos software is built, on shipyard, as any product
// engineer's work is built in a claim, with Jeff as its product engineer (the
// Build_Cluster planning project, section 6). It starts as a CUE claim so
// shipyard does not wait on the KRO work, and moves to an App record later. It
// names the microvm class itself, since the class is not a cluster default:
// its builders run as microVM actors in its atespace. It does not opt in to
// the Machines API, which shipyard's production guard rails would refuse.
projects: "holos-run": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "shipyard"
	owners: "jeff@bank.internal": _
	runtime: {name: "substrate", sandboxClass: "microvm"}
}
