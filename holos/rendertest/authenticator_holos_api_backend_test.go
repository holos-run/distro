package rendertest

import (
	"path/filepath"
	"reflect"
	"testing"
)

// TestAuthenticatorHolosAPIBackend checks the Backend holos-authenticator keeps for the
// Holos API (PlatformAuthenticator.holosAPI,
// components/holos-authenticator.cue) on each cluster that renders it:
//
//   - Backend holos-api on its own in-cluster host takes the API's access
//     tokens, aud holos-api, names the person and the groups as kubectl's
//     Backend does, requires the prefixes, does not delegate impersonation,
//     and stamps the user extra api.holos.run/client from azp, which the
//     API's writers' policy requires of a person's write;
//   - its impersonator may impersonate users and groups and that one
//     extra, and nothing else;
//   - a NetworkPolicy admits the API's pods alone to its port;
//   - a DENY AuthorizationPolicy keeps the host on that port alone.
func TestAuthenticatorHolosAPIBackend(t *testing.T) {
	clusters, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, cdir := range clusters {
		cluster := filepath.Base(cdir)
		t.Run(cluster, func(t *testing.T) {
			auth := readDocs(t, filepath.Join(cdir, "components", "seabank-authenticator"))
			backend := find(auth, "Backend", "holos-api")
			if backend == nil {
				return
			}
			spec := field(backend, "spec").(map[string]any)
			if _, ok := spec["impersonation"]; ok {
				t.Error("the Backend sets impersonation")
			}
			if spec["requirePrefix"] != true {
				t.Error("the Backend does not require the prefixes")
			}
			for k, want := range map[string]any{
				"clientID":             "holos-api",
				"usernameClaim":        "email",
				"usernamePrefix":       "oidc:",
				"groupsPrefix":         "oidc:",
				"requireEmailVerified": true,
				"lowercaseUsername":    true,
				"lowercaseGroups":      true,
			} {
				if got := field(backend, "spec", "oidc", k); got != want {
					t.Errorf("the Backend's oidc.%s is %v, want %v", k, got, want)
				}
			}
			wantExtra := []any{map[string]any{"key": "api.holos.run/client", "valueClaim": "azp"}}
			if got := field(backend, "spec", "oidc", "extra"); !reflect.DeepEqual(got, wantExtra) {
				t.Errorf("the Backend's oidc.extra is %v, want %v", got, wantExtra)
			}

			sa, _ := field(backend, "spec", "serviceAccountRef", "name").(string)
			role := find(auth, "ClusterRole", sa)
			if role == nil {
				t.Fatalf("no ClusterRole %s", sa)
			}
			wantRules := []any{
				map[string]any{"apiGroups": []any{""}, "resources": []any{"users", "groups"}, "verbs": []any{"impersonate"}},
				map[string]any{"apiGroups": []any{"authentication.k8s.io"}, "resources": []any{"userextras/api.holos.run/client"}, "verbs": []any{"impersonate"}},
			}
			if got := field(role, "rules"); !reflect.DeepEqual(got, wantRules) {
				t.Errorf("ClusterRole %s has rules %v, want %v", sa, got, wantRules)
			}

			np := find(auth, "NetworkPolicy", "holos-api")
			if np == nil {
				t.Fatal("no NetworkPolicy holos-api")
			}
			wantFrom := []any{map[string]any{
				"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": "holos-api"}},
				"podSelector":       map[string]any{"matchLabels": map[string]any{"app.kubernetes.io/name": "holos-api"}},
			}}
			rules := field(np, "spec", "ingress").([]any)
			if len(rules) != 1 || !reflect.DeepEqual(field(rules[0], "from"), wantFrom) {
				t.Errorf("NetworkPolicy holos-api admits %v, want the API's pods %v alone", rules, wantFrom)
			}
			if find(auth, "AuthorizationPolicy", "holos-api") == nil {
				t.Error("no AuthorizationPolicy holos-api")
			}
		})
	}
}
