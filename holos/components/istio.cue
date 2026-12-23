package holos

import (
	"strconv"
	"strings"
)

// Istio's release on this cluster, from its pins (pins/<cluster>.cue). The
// names are in istio.cue at the platform root.
Istio: {
	let Pins = Cluster.pins.istio

	// version is the release of all four charts, from
	// oci://ghcr.io/istio/release/charts, and of the images. It is of the
	// minor the gateway-api component's CRDs match, or the next. 1.31 lists
	// Kubernetes 1.32 to 1.36, and 1.32 lists 1.33 to 1.37.
	version: Pins.version

	// images are the ambient profile's distroless images on docker.io/istio,
	// pinned by digest (the tag is kept for the reader). proxyv2 runs every
	// gateway and waypoint istiod deploys, so it is pinned in istiod's values,
	// from which istiod renders their Deployments.
	images: {for NAME, DIGEST in Pins.digests {(NAME): "docker.io/istio/\(NAME):\(version)-distroless@\(DIGEST)"}}

	// reconcilesEnrollment is whether istio-cni can re-enrol a pod whose
	// network namespace was replaced, as when a pod outlives its node's
	// reboot (istio/istio#61183). 1.31.5 is the first 1.31 release with it,
	// and 1.32.1 the first 1.32; 1.32.0 lacks it.
	let V = [for N in strings.Split(version, ".") {strconv.Atoi(N)}]
	reconcilesEnrollment: V[0] > 1 || V[1] > 32 ||
		(V[1] == 32 && V[2] >= 1) || (V[1] == 31 && V[2] >= 5)
}
