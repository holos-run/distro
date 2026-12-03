package holos

import "strings"

// istio-cni is Istio's CNI node agent, a DaemonSet that chains itself after
// Cilium and, for pods in ambient namespaces, redirects their traffic to the
// node's ztunnel. Istio's names are in Istio (istio.cue).
//
// The chart's paths, /opt/cni/bin, /etc/cni/net.d and /var/run/netns, are
// where Talos keeps them, so they are left at their defaults; the Substrate
// spike confirmed its plugin chains into 05-cilium.conflist. The Cilium
// values need nothing for it (README.md, "Cilium").

holos: spec: artifacts: [(#HelmArtifact & {
	namespace: Istio.namespace
	chart: {
		name:    "\(Istio.charts)/cni"
		version: Istio.version
		release: "istio-cni"
	}
	values: {
		profile:  "ambient"
		image:    Istio.images["install-cni"]
		affinity: Istio.offControlPlane
		// A pod that outlives its node's reboot gets a new network
		// namespace under the same UID. istio-cni's startup reconcile then
		// fails with "can't find netns for pod", and the pod runs outside
		// the mesh until it is deleted. From 1.31.5 the agent re-enrols such
		// a pod when its IPs change, and with this interval it also checks
		// every enrolled pod once a minute, which catches a namespace
		// replaced with the same IPs. The variable is a Go duration and is
		// off by default (istio/istio#61183, cni/pkg/nodeagent/options.go).
		if Istio.reconcilesEnrollment {
			env: AMBIENT_RECONCILE_ENROLLMENT_INTERVAL: "1m"
		}

		// A cluster whose names are localhost or under it, as tidepool's
		// are, keeps its ambient pods' DNS off ztunnel. ztunnel's DNS proxy
		// answers every name under .localhost with the loopback itself, as
		// RFC 6761 lets a resolver, so with the capture on a pod in an
		// ambient namespace, the authenticator, the controller and Argo CD
		// among them, dials its own 127.0.0.1 or ::1 for keycloak.<domain>
		// and never reaches CoreDNS, whose rewrite sends the name to the
		// ingress Gateway (components/coredns). Without the capture their
		// queries go to CoreDNS, as a pod's outside the mesh do. The
		// predicate is talos.UnderLocalhost's, which decides the host's
		// /etc/hosts line (providers/talos/root.go).
		//
		// What the capture does besides is answer a ServiceEntry's hosts
		// with the address the mesh gives it, which nothing else resolves.
		// The Planboard product depends on it: its board reaches its actor
		// through the ShimEntry ServiceEntry (components/product-planboard),
		// so a Planboard binding cannot work on such a cluster. It cannot be
		// bound there today, since it requires a quay registry, and
		// holos/rendertest's TestTidepoolNames fails if any cluster with the
		// capture off renders a ServiceEntry.
		if Cluster.ingressDomain == "localhost" || strings.HasSuffix(Cluster.ingressDomain, ".localhost") {
			ambient: dnsCapture: false
		}
	}
}).artifact]
