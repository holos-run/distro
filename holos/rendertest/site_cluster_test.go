package rendertest

import "testing"

// site is what a site directory (docs/sites.md) adds to the tests of this
// package for the cluster that it owns. In this repository it is empty, and the
// tests read the example cluster.
//
// A site that owns a cluster runs this package itself: in a copy of the
// distro, with the files of its cue/ over holos/, those of its deploy/clusters/
// over holos/deploy/clusters/, and its own test files beside these. One of those
// files sets site in an init function. The tests here then read the site's
// cluster too, and call what the site checks beside them, each in place, since
// they share one API server, one collector or one render.
var site siteTests

type siteTests struct {
	// name is the site that its clusters are on, in sites, and domain the zone
	// that the names of each cluster are in, as <cluster>.<domain>.
	name, domain string
	// cluster is the site's cluster that the tests read, and claim a claim on it.
	cluster, claim string
	// identities are a platform owner and the owner of claim, as the cluster's
	// authenticator names them.
	identities func(t *testing.T) (owner, person identity)

	// projectKinds are the kinds, as <group>/<Kind>, that a claim there may have
	// beside those of the foundation, and quotaFigures the figures of its quota.
	projectKinds, quotaFigures []string
	// owns are the clusters whose render in the tree is the site's.
	owns []string
	// byHand are the clusters of the site that promote by hand and only warn.
	byHand []string
	// waits are the clusters of the site that refuse as the others do, and promote
	// only when someone asks (#Cluster.promotion.autoPromote alone is false).
	waits []string

	// unwatched are the namespaces of the site's own components that the platform's
	// Prometheus does not read (TestMonitoringNamespaces).
	unwatched []string
	// syncOrder are the orders that the site's own components break, as TestSyncLevels
	// says them.
	syncOrder []string

	// kroCRDs are the CRDs that KRO made there before the policies hold.
	kroCRDs func() []map[string]any
	// kroCRDGuard checks which CRDs KRO may write there, and returns what the
	// refusal of another says.
	kroCRDGuard func(s *apiServer, check func(policyWrite)) string
	// sharedGuards checks the guards that the cluster has beside those of the
	// foundation (TestSharedGuards).
	sharedGuards func(t *testing.T, r sharedGuardsRun)
	// meshPods checks which pods there may leave the mesh
	// (TestProjectPodsStayInTheMesh).
	meshPods func(t *testing.T, r meshRun)
	// logLines writes more pod logs, and logRecords are the records they give
	// (TestLogCollectorRules).
	logLines   func(write func(pod, container string, lines ...string))
	logRecords []wantRecord
	// workerController checks the Temporal worker controller of the cluster, in
	// place of the roles that claims have elsewhere.
	workerController func(t *testing.T, cluster string, objects []temporalObject)
	// temporal is the name of the cluster's Temporal, and temporalNamespaces the
	// namespaces in it that no claim opts in to.
	temporal           string
	temporalNamespaces []string
}

// isSite says that cluster is the one the site's own tests are for.
func isSite(cluster string) bool { return site.cluster != "" && cluster == site.cluster }

// testClusters are the clusters that the tests of the foundation read one by
// one: the example cluster, and the site's.
func testClusters() []string {
	if site.cluster == "" {
		return []string{exampleCluster}
	}
	return []string{exampleCluster, site.cluster}
}

// policyWrite is one write of a test of admission: who sends which object, and
// what a refusal says.
type policyWrite struct {
	name   string
	as     identity
	method string
	obj    map[string]any
	path   string // the object's own path, or a subresource's, when set
	refuse string // "" admits; otherwise a part of the refusal's message
}

// sharedGuardsRun is what TestSharedGuards gives the site's part: its API
// server, a namespace of an instance of KRO, and a claim's Atespace and GroupGrant
// that the guards admit.
type sharedGuardsRun struct {
	s               *apiServer
	names           oidcNames
	namespace       string
	atespace, grant map[string]any
	check           func(policyWrite)
	refusedBy       func(policy string, id identity, o map[string]any)
}

// meshRun is what TestProjectPodsStayInTheMesh gives the site's part.
type meshRun struct {
	s        *apiServer
	asPerson identity
	pod      func(field, key, value string) map[string]any
	object   func(kind, ns, name string, pod map[string]any) map[string]any
	write    func(what, method string, o map[string]any, id identity, want string)
	refuse   string
}
