package holos

// estuary's own values, which the distro's holos/clusters.cue holds as example
// defaults. Its ingress Gateway takes the first address of its block of the
// site's ingress reservation (network.json), and its API server's address is
// its control plane's, the first address of its talosvm.json, which
// ToolHive's NetworkPolicy takes as an ipBlock.
//
// Every value here is an example too, in RFC 5737's 198.51.100.0/24, so a
// render of this directory as it is fails the example check, as it should:
// set your site's own values.
clusters: estuary: {
	ingress: loadBalancer: {
		start: "198.51.100.204"
		stop:  "198.51.100.207"
	}
	apiServer: address: "198.51.100.120"
}
