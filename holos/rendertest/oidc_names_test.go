package rendertest

import (
	"path/filepath"
	"strings"
	"testing"
)

// oidcNames is how a cluster's platform authenticator names a person and a
// group (PlatformAuthenticator.#User and #Group,
// components/holos-authenticator.cue), read from its render: prefixed is
// whether kubectl's Backend sets requirePrefix, which it does where the pinned
// release has it (PlatformAuthenticator.oidcNames). Then a person is
// oidc:<email> and a group oidc:<group>, lowercased; before it a person is
// oidc:<username> and a group its full path.
type oidcNames struct{ prefixed bool }

// clusterOIDCNames reads the names from the kubectl Backend in the committed
// render of cluster.
func clusterOIDCNames(t *testing.T, cluster string) oidcNames {
	t.Helper()
	return renderOIDCNames(t, filepath.Join("..", "deploy", "clusters", cluster, "components", "seabank-authenticator"))
}

// renderOIDCNames reads the names from the kubectl Backend in dir, a render of
// the holos-authenticator component.
func renderOIDCNames(t *testing.T, dir string) oidcNames {
	t.Helper()
	backend := find(readDocs(t, dir), "Backend", "kubernetes")
	if backend == nil {
		t.Fatalf("%s: no Backend kubernetes", dir)
	}
	return oidcNames{prefixed: field(backend, "spec", "requirePrefix") == true}
}

// user is the Kubernetes user a person with username and email signs in as.
func (n oidcNames) user(username, email string) string {
	if n.prefixed {
		return "oidc:" + strings.ToLower(email)
	}
	return "oidc:" + username
}

// group is the Kubernetes group a realm group, by its claim, the full path,
// is forwarded as.
func (n oidcNames) group(claim string) string {
	if n.prefixed {
		return "oidc:" + strings.ToLower(claim)
	}
	return claim
}

// exampleIdentities are a platform owner and the owner of the tides claim, as
// the example cluster's committed authenticator names them: the identities the
// admission tests impersonate.
func exampleIdentities(t *testing.T) (owner, person identity) {
	t.Helper()
	n := clusterOIDCNames(t, exampleCluster)
	owner = identity{user: n.user("pat", "pat@example.internal"), groups: []string{n.group("/platform/owners")}}
	person = identity{user: n.user("lena", "lena@example.internal"), groups: []string{n.group("/projects/tides/roles/owner")}}
	return owner, person
}

// identitiesOn are the identities of the admission tests on cluster, the example
// cluster or marina.
func identitiesOn(t *testing.T, cluster string) (owner, person identity) {
	t.Helper()
	if cluster == "marina" {
		return marinaIdentities(t)
	}
	return exampleIdentities(t)
}

// marinaIdentities are a platform owner and a person who owns the choria
// claim, as marina's committed authenticator names them: the identities the
// admission tests impersonate.
func marinaIdentities(t *testing.T) (owner, person identity) {
	t.Helper()
	n := clusterOIDCNames(t, "marina")
	owner = identity{user: n.user("jeff", "jeff@bank.internal"), groups: []string{n.group("/platform/owners")}}
	person = identity{user: n.user("bob", "bob@bank.internal"), groups: []string{n.group("/projects/choria/roles/owner")}}
	return owner, person
}
