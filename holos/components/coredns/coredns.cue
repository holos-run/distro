package holos

import (
	"regexp"
	"strings"
)

// CoreDNS is the cluster DNS server. Talos deploys CoreDNS itself unless
// told not to, but its KubeCoreDNSConfig sets only enabled and image, and
// talosctl upgrade-k8s re-applies Talos's own Corefile. The Corefile is
// platform policy, so the platform owns CoreDNS: the control plane patch
// (providers/talos/patches/controlplane.yaml) disables Talos's, and
// this component deploys it from the CoreDNS project's chart, as the same
// kube-dns Service at the address every kubelet was given.
//
// The pin is Cluster.pins.coredns. Chart 1.50.2 ships CoreDNS 1.14.7, the
// version Talos 1.14.4 deploys. 1.15 stays held until after Agent Substrate
// Day.
let Pins = Cluster.pins.coredns

// CoreDNS stays in kube-system, where Talos put it and where clients and
// network policies expect the kube-dns Service.
CoreDNSNamespace: "kube-system"

let Net = Cluster.network
let Site = Cluster.site

// DNS is how the site resolves the names under its private zone
// (#Site.dns, clusters.cue), where the ingress Gateway's hostnames are: by
// forwarding the zone to the site's resolvers, or by a rewrite here.
let DNS = Site.dns

// GatewayService is the ingress Gateway's Service, by its cluster name, and
// IngressNames the regular expression matching every name under the
// cluster's ingressDomain, of any number of labels, as a query's name
// arrives: in lower case, with its trailing dot. Not the domain itself,
// which is no service's hostname, and not the site's private zone: with a
// zone of localhost that would answer for localhost. too.
let GatewayService = "\(IngressGateway.service).\(IngressGateway.namespace).svc.\(Net.dnsDomain)"
let IngressNames = "\\.\(regexp.ReplaceAll("\\.", Cluster.ingressDomain, "\\."))\\.$"

// PublicHosts are the cluster's public names, if it has any (PublicNames).
let PublicHosts = [if PublicNames.enabled for S in PublicNames.services {PublicNames.hosts[S]}]

holos: spec: tasks: (#HelmTasks & {
	namespace: CoreDNSNamespace
	chart: {
		name:    "coredns"
		version: Pins.chart
		release: "coredns"
		repository: {
			name: "coredns"
			url:  "https://coredns.github.io/helm"
		}
	}
	values: {
		fullnameOverride:    "coredns"
		k8sAppLabelOverride: "kube-dns"
		service: {
			name:      "kube-dns"
			clusterIP: Net.dnsServiceIP
		}
		replicaCount:      Cluster.sizing.replicas.coredns
		priorityClassName: "system-cluster-critical"
		podDisruptionBudget: maxUnavailable: 1
		// One replica per worker where there are enough workers.
		topologySpreadConstraints: [{
			maxSkew:           1
			topologyKey:       "kubernetes.io/hostname"
			whenUnsatisfiable: "ScheduleAnyway"
			labelSelector: matchLabels: "app.kubernetes.io/instance": "coredns"
		}]
		// Talos's image, from registry.k8s.io rather than the chart's
		// default of Docker Hub, whose anonymous pull limit the garage's one
		// address shares, by index digest. The chart joins repository and
		// tag with a colon, so the digest goes in the tag.
		image: {
			repository: "registry.k8s.io/coredns/coredns"
			tag:        "\(Pins.version)@\(Pins.digest)"
		}
		// Talos's resources: a memory limit and no CPU limit, so DNS is not
		// throttled under load. Helm merges values with the chart's
		// defaults, so the chart's 100m CPU limit is removed with null.
		resources: {
			requests: {cpu: "100m", memory: "70Mi"}
			limits: {cpu: null, memory: "170Mi"}
		}

		servers: [
			{
				zones: [{zone: ".", use_tcp: true}]
				port: 53
				plugins: [
					{name: "errors"},
					{name: "health", configBlock: "lameduck 5s"},
					{name: "ready"},
					{name: "log", parameters: ".", configBlock: "class error"},
					{name: "prometheus", parameters: "0.0.0.0:9153"},
					// Where the site's DNS is a rewrite, every name under
					// the cluster's ingressDomain is asked of the
					// kubernetes plugin as the ingress Gateway's Service,
					// so a pod reaches <service>.<ingressDomain> at the
					// Gateway's cluster IP, and answer auto puts the name
					// asked for back in the answer. The rewrite plugin
					// runs before the kubernetes plugin whatever their
					// order here.
					if DNS.rewrite != _|_ {
						name:       "rewrite"
						parameters: "name regex \(IngressNames) \(GatewayService) answer auto"
					},
					// The cluster's public names (PublicNames) too: a pod
					// reaches them at the ingress Gateway, never through
					// public DNS.
					if DNS.rewrite != _|_ for H in PublicHosts {
						name:       "rewrite"
						parameters: "name exact \(H) \(GatewayService) answer auto"
					},
					{
						name:       "kubernetes"
						parameters: "\(Net.dnsDomain) in-addr.arpa ip6.arpa"
						configBlock: """
							pods insecure
							fallthrough in-addr.arpa ip6.arpa
							ttl 30
							"""
					},
					// Everything else goes to the node's resolver. On Talos
					// that is host DNS (forwardKubeDNSToHost), which forwards
					// to the resolvers the node was given.
					{name: "forward", parameters: ". /etc/resolv.conf", configBlock: "max_concurrent 1000"},
					{
						name:        "cache"
						parameters:  "30"
						configBlock: """
							disable success \(Net.dnsDomain)
							disable denial \(Net.dnsDomain)
							"""
					},
					{name: "loop"},
					{name: "reload"},
					{name: "loadbalance"},
				]
			},
			// Where the site's DNS is forward, the site's private zone goes
			// straight to the site's resolvers, which hold the records for
			// the ingress Gateway's hostnames. Explicit rather than left to
			// host DNS, so it does not depend on how the nodes' resolvers are
			// set.
			if DNS.forward != _|_ {
				// The cluster's public names (PublicNames) go there too, by
				// each whole name: the site's resolvers answer them with the
				// ingress Gateway, and public DNS with the router.
				zones: [{zone: "\(Site.privateDomain).", use_tcp: true}, for H in PublicHosts {zone: "\(H).", use_tcp: true}]
				port: 53
				plugins: [
					{name: "errors"},
					{name: "log", parameters: ".", configBlock: "class error"},
					{name: "prometheus", parameters: "0.0.0.0:9153"},
					{name: "forward", parameters: ". \(strings.Join(DNS.forward.resolvers, " "))"},
					{name: "cache", parameters: "30"},
					{name: "loop"},
					{name: "reload"},
				]
			},
			// A site states one of the two, which cue vet holds it to
			// (#Site.dns). A render that did not vet first fails here on a
			// site that states neither, rather than write a Corefile that
			// resolves no hostname of the ingress Gateway.
			if DNS.forward == _|_ && DNS.rewrite == _|_ {
				zones: [...] & "site \(Site.name) states neither dns.forward nor dns.rewrite, so CoreDNS cannot resolve the names under \(Cluster.ingressDomain) (clusters.cue)"
			},
		]
	}

	// The chart annotates the pod template with checksum/config, a hash of
	// the ConfigMap, to restart CoreDNS when the Corefile changes. Every
	// server block above loads reload, which picks a new Corefile up in
	// place, so the restart is not needed, and the hash would carry a site's
	// values, its resolvers, into the Deployment in a form promote cannot
	// check: the committed render, with the module's example resolver, would
	// differ from a site's render outside its example values
	// (cmd/promote/substitute.go, docs/sites.md). So the annotation is removed.
	patches: [{
		target: {
			group: "apps"
			kind:  "Deployment"
			name:  "coredns"
		}
		patch: """
			- op: remove
			  path: /spec/template/metadata/annotations/checksum~1config
			"""
	}]
}).tasks
