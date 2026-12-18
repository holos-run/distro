package holos

// site: clusters names the clusters whose values this site directory sets
// (cmd/render --site-dir). cmd/render renders only these, with the files of
// this cue/ added to a copy of the distro's holos/ module.
site: clusters: ["marina"]

// The garage site's shared values, which every cluster of the site renders
// and the distro's holos/clusters.cue holds as example defaults: the resolver
// CoreDNS forwards the private zone to, network.json's nameserver here, and
// the Ceph cluster's fsid and monitors. Each is an example too, an RFC 5737
// address or a UUID of the module's examples, and none is the module's own
// default, so the render's example check names each as the site's.
sites: garage: {
	dns: forward: resolvers: ["198.51.100.53"]
	ceph: {
		fsid:     "00000000-0000-4000-8000-0000000000aa"
		monitors: ["198.51.100.231:6789", "198.51.100.232:6789", "198.51.100.233:6789"]
	}
}
