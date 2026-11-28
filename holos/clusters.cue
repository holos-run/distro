package holos

import (
	"list"
	"net"
	"strings"
	"struct"

	pin "go.holos.run/distro/holos/pins"
	proj "go.holos.run/distro/holos/projects"
)

// Sites and clusters are the platform's per-site and per-cluster data. A
// component reads its cluster as Cluster (components/component.cue), so
// adding a cluster starts with a new entry here (README.md, "Adding a
// cluster"); platform/platform.cue renders each cluster's own list of
// components, clusterRegistry (registry.cue).

// #Site is a place clusters run: the people who own the platform there, the
// domains its hostnames and its emails are in, and the network services its
// clusters share.
#Site: {
	name: string
	// privateDomain is the site's private DNS zone. Every platform hostname
	// is under it, in its cluster's ingressDomain (#Cluster), and dns, below,
	// is how a pod resolves one. Email addresses are identities, not
	// hostnames, and are no part of it: they are in emailDomain.
	privateDomain: string

	// emailDomain is the domain of the email addresses the platform derives
	// on every cluster of the site, <user>@<emailDomain>: Quay's controller
	// user's (components/quay.cue), each Quay organization's,
	// quay+<organization>@<emailDomain> (components/quay, components/project),
	// the automation organization's, which cmd/quay-bootstrap is given as
	// -email-domain, and the planning agent's of a claim bound to planboard,
	// planboard-agent@<emailDomain> (components/product-planboard). It is
	// required and has no default, privateDomain least of all: a zone need
	// not be a domain anyone has mail in, as localhost is not. It is the
	// domain half of an email (proj.#Email), in lower case and dotted. A
	// person's email is their own, an owner's below as a claim's member's,
	// and need not be in it.
	emailDomain!: =~"^[^@[:space:]A-Z]+\\.[^@[:space:]A-Z]+$"

	// owners are the platform's people on the site, keyed by email, at least
	// one. On every cluster of the site keycloak-realm's import creates each
	// of them in the realm, with their name and a generated password, and the
	// platform controller puts them in the platform's owner group
	// (Keycloak.users and Keycloak.groups.owners, components/keycloak.cue),
	// whose members are Argo CD admins and cluster admins;
	// holos-authenticator lets each use kubectl
	// (PlatformAuthenticator.users), and Quay makes each a superuser
	// (Quay.superUsers). No component names a person: an owner is here, and
	// anyone else is in the people collection or a claim.
	owners: [EMAIL=string]: #SiteOwner & {email: EMAIL}
	owners: struct.MinFields(1)

	// dns is how a pod resolves the names under privateDomain, where the
	// ingress Gateway's hostnames are, and a site states which of the two: it
	// has no default.
	//
	// forward is for a site whose own resolvers serve the zone, as the
	// garage's router does. They hold a *.<ingressDomain> record for each
	// cluster, pointing at its ingress Gateway, and one for the name of a
	// named API endpoint (serviceAccountIssuer), pointing at the control
	// plane, and CoreDNS forwards privateDomain to them (components/coredns).
	//
	// rewrite is for a site with no resolver to forward to, such as a laptop.
	// CoreDNS answers every name under the cluster's ingressDomain itself,
	// with the address of the ingress Gateway's Service. It is scoped to
	// ingressDomain and never to privateDomain: with a zone of localhost it
	// would otherwise answer for localhost. itself, and for every other
	// cluster's names. It serves pods alone, so whatever else must resolve a
	// name, a browser or kubectl on the host, does so by its own means. It
	// has no exception for a named API endpoint: a serviceAccountIssuer under
	// ingressDomain would resolve, for a pod, to the ingress Gateway and not
	// the control plane, so a cluster on such a site names its API endpoint
	// outside ingressDomain or by address.
	dns!: {
		forward!: {
			// resolvers serve privateDomain.
			resolvers!: [...net.IPv4 & string] & [_, ...]
		}
	} | {
		rewrite!: {}
	}

	// ceph is the Ceph cluster the site's hosts run, which ceph-csi-rbd
	// provisions volumes from. The driver creates no pool and no user. A site
	// with no Ceph cluster leaves it out, and a cluster whose volumes are in
	// Ceph cannot run there (clusterCeph).
	ceph?: {
		// fsid names the Ceph cluster; ceph-csi calls it the clusterID.
		fsid: =~"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"
		// monitors are the monitors' v1 addresses, port 6789. The kernel
		// RBD client maps an image with the msgr1 protocol unless told
		// otherwise, so these work for the provisioner and the node plugin.
		monitors: [...string] & [_, ...]
	}
}

// #SiteOwner is one of a site's owners (#Site.owners): the email and the
// username a claim's member has, with the same derivation (proj.#Owner), so
// the username is the email's local part unless set, and the name the realm
// import gives the user. The name is required because the realm requires it:
// Keycloak's VERIFY_PROFILE form stops a user with no name at first login.
#SiteOwner: {
	proj.#Owner

	firstName!: strings.MinRunes(1)
	lastName!:  strings.MinRunes(1)
}

#Cluster: {
	name: =~"^[a-z][a-z0-9-]{0,30}$"
	site: #Site

	// metadata.labels are what a ProjectClaim's clusterSelector selects on,
	// under Kubernetes' rules for a label. Two are set from the data, as
	// Kubernetes sets kubernetes.io/metadata.name, so any cluster can be named
	// without declaring anything; a cluster adds its own here. name stays a
	// top-level field: it is the label's source, and moving it would rewrite
	// every reader for no gain (Second_Cluster interview Q12).
	metadata: labels: proj.#Labels & {
		"holos.run/cluster-name": name
		"holos.run/site":         site.name
	}

	// components names the optional entries of the registry the cluster
	// takes, beside the stack up to standard, which every cluster takes
	// (#Registration.priority). A name outside #OptionalComponents, whether a
	// typo, an entry further down the stack, a claim or a binding, fails cue
	// vet. The order here does not matter: a cluster syncs them in the registry's
	// order (clusterRegistry, registry.cue).
	components: [...or(#OptionalComponents)]

	// sandboxClasses are the Substrate sandbox classes the cluster runs, ate-setup's
	// --sandbox-classes, on a cluster that names substrate. gvisor is always one:
	// the platform's pool is gVisor (Substrate.workerPool), and so is every
	// claim's that does not ask otherwise. microvm adds the class's
	// SandboxConfig and its test pool to the substrate component, and its asset
	// bucket to rustfs (Substrate.microvm), and lets a claim's runtime ask for
	// it (#Project.runtime), which a cluster without it refuses
	// (claimSandboxClasses, collections.cue). It needs nodes with /dev/kvm that
	// carry the admin label the pool selects, and the assets staged by hand
	// (README.md, Substrate, The microVM class).
	sandboxClasses: *["gvisor"] | ["gvisor", "microvm"]
	if list.Contains(sandboxClasses, "microvm") {
		_microvmNeedsSubstrate: true & list.Contains(components, "substrate")
	}

	// ingressDomain is the zone the cluster's hostnames are in: every
	// service is <service>.<ingressDomain>, by default
	// <service>.<cluster>.<privateDomain> (the Cluster_Qualified_Hostnames
	// planning project), so two clusters on one site never claim the same
	// name. The ingress Gateway's wildcard certificate is *.<ingressDomain>
	// (components/ingress.cue).
	ingressDomain: string | *"\(name).\(site.privateDomain)"

	// pins are the versions and digests of everything the cluster runs, from its
	// own file, pins/<cluster>.cue (package pins). They are required, closed and
	// without defaults, so no bump moves a cluster but the one whose file it
	// edits, and components read their cluster's as Cluster.pins.
	pins: pin.#Pins

	// kubernetesVersion is the version Talos runs: kubernetesVersion in the
	// cluster's talosvm.json, or else DefaultKubernetesVersion in
	// providers/talos/cluster.go. Charts see it as
	// Capabilities.KubeVersion.
	kubernetesVersion: string | *"1.37.1"

	// serviceAccountIssuer is the iss of the cluster's ServiceAccount tokens,
	// as the API server's discovery document (/.well-known/openid-configuration)
	// gives it. Talos sets it to the control plane endpoint, not the in-cluster
	// https://kubernetes.default.svc, so a component that verifies those
	// tokens itself, as Substrate's API server does, is told it here. Recorded,
	// not chosen: it is the endpoint talosvm gen (providers/talos) generates the
	// cluster with, https://<name>:6443 with the DNS name endpoint in the
	// cluster's talosvm.json gives, or else the control plane's address.
	serviceAccountIssuer: =~"^https://"

	// apiServer is the address and port the API server listens on, the
	// endpoints of the default/kubernetes Service, which a NetworkPolicy
	// admitting a pod's egress to the API server names: the API server is a
	// host-network static pod, so no pod selector reaches it, and Cilium
	// matches its node's address against an ipBlock under
	// policyCIDRMatchMode nodes (components/cilium). Recorded, not chosen,
	// as serviceAccountIssuer is, but always the control plane's address,
	// also where the issuer is a name.
	apiServer: {
		address: string
		port:    int | *6443
	}

	// The Kubernetes networks, as Talos configures them (KubeNetworkConfig
	// in the control plane's machine config). Recorded here, not chosen
	// here: Cilium allocates pod addresses from the node podCIDRs the
	// controller manager assigns (ipam.mode=kubernetes), and CoreDNS must
	// take the address the kubelets were given as clusterDNS.
	network: {
		dnsDomain:     string | *"cluster.local"
		podSubnet:     net.IPCIDR & string | *"10.244.0.0/16"
		serviceSubnet: net.IPCIDR & string | *"10.96.0.0/12"
		// dnsServiceIP is the tenth address of serviceSubnet, the address
		// Talos gives every kubelet as clusterDNS.
		dnsServiceIP: net.IPv4 & string | *"10.96.0.10"
		// nodeInterface is the node's uplink, the interface L2
		// announcements answer ARP on.
		nodeInterface: string | *"eth0"
	}

	// loadBalancer is the cluster's block of the site's ingress range
	// (10.20.0.30 to .49 in the garage, five blocks of four addresses).
	// Cilium LB IPAM hands these out to LoadBalancer Services and announces
	// them with ARP.
	loadBalancer: {
		start: net.IPv4 & string
		stop:  net.IPv4 & string
		// gateway is the ingress Gateway's address (components/ingress.cue),
		// the block's first unless set. It is reserved, not left to LB IPAM:
		// cilium-resources gives it a pool of its own that only the gateway's
		// Service draws from, so the private zone's *.<ingressDomain> record
		// stays right across a recreate of the Gateway or the cluster.
		gateway: net.IPv4 & string | *start

		// The block runs from start to stop and gateway lies in it, so a bad
		// value fails cue vet rather than leaving the gateway's Service
		// Pending. The addresses are compared as numbers.
		_n: {
			start: (#IPv4Number & {ip: loadBalancer.start}).n
			stop: (#IPv4Number & {ip: loadBalancer.stop}).n
			gateway: (#IPv4Number & {ip: loadBalancer.gateway}).n
		}
		_stopNotBeforeStart: true & _n.start <= _n.stop
		_gatewayInBlock:     true & _n.start <= _n.gateway && _n.gateway <= _n.stop
	}

	// ceph is the cluster's share of the site's Ceph cluster: the RBD pool
	// its volumes are images in and the Ceph client it authenticates as,
	// whose caps are profile rbd on that pool. The client's key is never in
	// git. It is a platform secret, <secret>, in the management namespace,
	// put there once per cluster at bootstrap from ceph auth get-key, and an
	// ExternalSecret copies it into the driver's namespace under the same
	// name (README.md, "Storage"). Each cluster on the site takes a pool and
	// a user of its own, <cluster>-rbd and <cluster>; treasury's are the
	// exception recorded on its entry. The site must have a Ceph cluster for
	// the pool to be in (clusterCeph).
	ceph: {
		pool:   string
		user:   string
		secret: string | *"ceph-client-\(user)"
	}
}

// #IPv4Number is an IPv4 address as a number, to compare addresses by: as
// strings, 10.20.0.4 sorts after 10.20.0.30. (net.CompareIP is newer than
// the CUE that holos v0.106.0 evaluates with.)
#IPv4Number: {
	ip: net.IPv4 & string
	let B = net.ToIP4(ip)
	n: ((B[0]*256+B[1])*256+B[2])*256 + B[3]
}

sites: [NAME=string]: #Site & {name: NAME}
clusters: [NAME=string]: #Cluster & {name: NAME, pins: pin.pins[NAME]}

// pinFiles is whether each cluster has a file of pins and each file is a
// cluster's, and every one has to: otherwise pinFiles.<name> conflicts here. A
// pin the file leaves out is refused in package pins.
pinFiles: [string]: true
pinFiles: {
	for NAME, _ in clusters {(NAME): pin.pins[NAME] != _|_}
	for NAME, _ in pin.pins {(NAME): clusters[NAME] != _|_}
}

// clusterCeph is the Ceph cluster each cluster's volumes are in, by cluster
// name: its site's (#Site.ceph), which a site may leave out. Every cluster
// takes ceph-csi-rbd (registry.cue) and states its share (#Cluster.ceph), so
// one on a site with no Ceph cluster cannot work, and its entry here is also
// a sentence naming the cluster and the site, which conflicts with the Ceph
// cluster's shape and fails cue vet, as claimSandboxClasses does
// (collections.cue):
//
//	clusterCeph.example: conflicting values {fsid:string,monitors:[...string]}
//	and "cluster example provisions its volumes from Ceph, which its site lab
//	does not have: sites.lab states no ceph (clusters.cue)"
//
// ceph-csi-rbd reads its cluster's entry (components/ceph-csi-rbd), so the
// render of that component fails with the sentence too, where holos render
// platform passes over a root field alone.
clusterCeph: {
	for NAME, C in clusters {
		(NAME): {
			fsid: string
			monitors: [...string]
		}
		if C.site.ceph != _|_ {
			(NAME): C.site.ceph
		}
		if C.site.ceph == _|_ {
			(NAME): "cluster \(NAME) provisions its volumes from Ceph, which its site \(C.site.name) does not have: sites.\(C.site.name) states no ceph (clusters.cue)"
		}
	}
}

sites: garage: {
	privateDomain: "bank.internal"
	emailDomain:   "bank.internal"
	owners: "jeff@bank.internal": {
		firstName: "Jeff"
		lastName:  "McCune"
	}
	// The router, an OpenWRT dnsmasq, serves the zone
	// (providers/proxmox/README.md, "DNS").
	dns: forward: resolvers: ["192.168.2.1"]
	// The Proxmox hosts' Ceph: r620a to c, monitors on the hosts'
	// 10.15.15.0/24 mesh, which the k8s vnet routes to through the hosts.
	ceph: {
		fsid: "c9eeedfd-1b9d-4796-aff3-1e6a0e994ff1"
		monitors: ["10.15.15.1:6789", "10.15.15.2:6789", "10.15.15.3:6789"]
	}
}

// treasury is the first garage cluster: treasury-cp-1 at 10.20.0.50 and
// treasury-general-1 to -3 at .51 to .53 on the k8s vnet. It takes the first
// four addresses of the ingress range, and every optional component.
clusters: treasury: {
	site: sites.garage
	components: [
		"substrate",
		"substrate-shim",
		"kagent-crds",
		"kagent",
		"toolhive-crds",
		"toolhive-operator",
		"toolhive",
	]
	loadBalancer: {
		start: "10.20.0.30"
		stop:  "10.20.0.33"
	}
	// The control plane endpoint, treasury-cp-1.
	serviceAccountIssuer: "https://10.20.0.50:6443"
	apiServer: address: "10.20.0.50"
	// Volumes are images in k8s-rbd, as client.k8s. These names are a recorded
	// exception to <cluster>-rbd and <cluster>: they came first, and the rename
	// planned in the Talos_Kubernetes_Layer planning project died with it.
	ceph: {
		pool: "k8s-rbd"
		user: "k8s"
	}
}

// cartography is the second garage cluster, in slot 2: cartography-cp-1 at
// 10.20.0.60 and cartography-general-1 to -3 at .61 to .63 on the k8s vnet. It
// takes the second block of the ingress range and every optional component, and
// shares only the site with treasury.
clusters: cartography: {
	site: sites.garage
	components: [
		"substrate",
		"substrate-shim",
		"kagent-crds",
		"kagent",
		"toolhive-crds",
		"toolhive-operator",
		"toolhive",
	]
	loadBalancer: {
		start: "10.20.0.34"
		stop:  "10.20.0.37"
	}
	// The control plane endpoint, cartography-cp-1.
	serviceAccountIssuer: "https://10.20.0.60:6443"
	apiServer: address: "10.20.0.60"
	// Volumes are images in cartography-rbd, as client.cartography.
	ceph: {
		pool: "cartography-rbd"
		user: "cartography"
	}
}

// marina is the third garage cluster, in slot 3: marina-cp-1 at 10.20.0.70,
// marina-general-1 to -3 at .71 to .73 on the k8s vnet, one worker on each R620,
// and the microvm pool's marina-microvm-1 and -2 at .74 and .75, on r620b and r620c.
// It takes the third block of the ingress range and every optional component,
// and shares only the site with the other two. It is the first whose endpoint is
// a name.
clusters: marina: {
	site: sites.garage
	components: [
		"substrate",
		"substrate-shim",
		"kagent-crds",
		"kagent",
		"toolhive-crds",
		"toolhive-operator",
		"toolhive",
	]
	// The microvm pool's nodes run the microVM class beside gVisor.
	sandboxClasses: ["gvisor", "microvm"]
	// kubernetesVersion in its talosvm.json.
	kubernetesVersion: "1.37.2"
	loadBalancer: {
		start: "10.20.0.38"
		stop:  "10.20.0.41"
	}
	// The control plane endpoint, endpoint in its talosvm.json: a name, which the
	// router answers with marina-cp-1's address. apiServer.address stays the
	// address, since ToolHive's NetworkPolicy takes an ipBlock.
	serviceAccountIssuer: "https://api.marina.bank.internal:6443"
	apiServer: address: "10.20.0.70"
	// Volumes are images in marina-rbd, as client.marina.
	ceph: {
		pool: "marina-rbd"
		user: "marina"
	}
}
