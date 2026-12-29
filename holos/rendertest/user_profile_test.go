package rendertest

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestRealmUserProfile checks that every cluster's realm keeps a user from
// editing their own username or email, which group membership by email trusts
// (components/keycloak-realm, UserProfile): a user who could set their email to
// one a GroupMembership lists, such as a site owner's that no realm user holds
// yet, would be put in /platform/owners. The import gives a new realm the
// profile, and the PostSync Job realm-user-profile puts the same one on a
// running realm, since the import is one-shot.
func TestRealmUserProfile(t *testing.T) {
	trees, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "keycloak-realm"))
	if err != nil || len(trees) == 0 {
		t.Fatalf("no keycloak-realm render: %v, %v", trees, err)
	}
	for _, tree := range trees {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(tree)))
		t.Run(cluster, func(t *testing.T) {
			var imported, configMap string
			var job map[string]any
			for _, o := range decodeAll(t, tree) {
				name, _ := dig(o, "metadata", "name").(string)
				switch kind, _ := o["kind"].(string); {
				case kind == "KeycloakRealmImport":
					providers, _ := dig(o, "spec", "realm", "components", "org.keycloak.userprofile.UserProfileProvider").([]any)
					if len(providers) != 1 {
						t.Fatalf("import: %d user profile providers, want 1", len(providers))
					}
					p, _ := providers[0].(map[string]any)
					if p["providerId"] != "declarative-user-profile" {
						t.Errorf("import: user profile provider %v, want declarative-user-profile", p["providerId"])
					}
					values, _ := dig(p, "config", "kc.user.profile.config").([]any)
					if len(values) != 1 {
						t.Fatalf("import: kc.user.profile.config has %d values, want 1", len(values))
					}
					imported, _ = values[0].(string)
				case kind == "ConfigMap" && name == "realm-user-profile":
					configMap, _ = dig(o, "data", "user-profile.json").(string)
				case kind == "Job" && name == "realm-user-profile":
					job = o
				}
			}
			if imported == "" {
				t.Fatal("the import sets no user profile")
			}
			if configMap != imported {
				t.Errorf("ConfigMap realm-user-profile holds a profile other than the import's")
			}
			checkProfile(t, imported)
			checkProfileJob(t, cluster, job)
		})
	}
}

// checkProfile checks that only an administrator edits username and email,
// and that no attribute the profile does not declare may be set.
func checkProfile(t *testing.T, profile string) {
	t.Helper()
	var p struct {
		Attributes []struct {
			Name        string `json:"name"`
			Permissions struct {
				Edit []string `json:"edit"`
			} `json:"permissions"`
		} `json:"attributes"`
		UnmanagedAttributePolicy string `json:"unmanagedAttributePolicy"`
	}
	if err := json.Unmarshal([]byte(profile), &p); err != nil {
		t.Fatalf("user profile: %v", err)
	}
	locked := map[string]bool{"username": false, "email": false}
	for _, a := range p.Attributes {
		if _, ok := locked[a.Name]; !ok {
			continue
		}
		locked[a.Name] = true
		if !slices.Equal(a.Permissions.Edit, []string{"admin"}) {
			t.Errorf("user profile: %s is edited by %v, want [admin] alone", a.Name, a.Permissions.Edit)
		}
	}
	for name, found := range locked {
		if !found {
			t.Errorf("user profile: no attribute %s", name)
		}
	}
	if p.UnmanagedAttributePolicy != "" {
		t.Errorf("user profile: unmanagedAttributePolicy %q, want none, so a user sets no undeclared attribute", p.UnmanagedAttributePolicy)
	}
}

// checkProfileJob checks that the Job is a PostSync hook that sends the
// ConfigMap's profile to its own cluster's realm with the controller's login.
func checkProfileJob(t *testing.T, cluster string, job map[string]any) {
	t.Helper()
	if job == nil {
		t.Fatal("no Job realm-user-profile")
	}
	if hook := dig(job, "metadata", "annotations", "argocd.argoproj.io/hook"); hook != "PostSync" {
		t.Errorf("Job realm-user-profile: hook %v, want PostSync", hook)
	}
	volumes, _ := dig(job, "spec", "template", "spec", "volumes").([]any)
	var secret, configMap bool
	for _, v := range volumes {
		if dig(v, "secret", "secretName") == "svc-seabank-controller" {
			secret = true
		}
		if dig(v, "configMap", "name") == "realm-user-profile" {
			configMap = true
		}
	}
	if !secret || !configMap {
		t.Errorf("Job realm-user-profile: mounts svc-seabank-controller %v and ConfigMap realm-user-profile %v, want both", secret, configMap)
	}
	containers, _ := dig(job, "spec", "template", "spec", "containers").([]any)
	if len(containers) != 1 {
		t.Fatalf("Job realm-user-profile: %d containers, want 1", len(containers))
	}
	command, _ := dig(containers[0], "command").([]any)
	if len(command) == 0 {
		t.Fatal("Job realm-user-profile: its container has no command")
	}
	script, _ := command[len(command)-1].(string)
	checkProfileScript(t, cluster, script)
}

// checkProfileScript checks that the script PUTs the profile on its own
// cluster's realm, and that every curl in it pins Keycloak's host to the
// address the resolver gives. curl sends any name under .localhost, such as
// tidepool's keycloak.tidepool.localhost, to the loopback without asking DNS,
// so a curl without --resolve fails there. The token must reach curl from a
// file, not from its arguments.
func checkProfileScript(t *testing.T, cluster, script string) {
	t.Helper()
	host := "host=keycloak." + cluster + "."
	path := "/admin/realms/default/users/profile"
	if !strings.Contains(script, "\n"+host) || !strings.Contains(script, "-X PUT") || !strings.Contains(script, path) {
		t.Errorf("Job realm-user-profile: the script does not PUT %s on %s's Keycloak:\n%s", path, cluster, script)
	}
	curls := 0
	for _, line := range strings.Split(script, "\n") {
		if !strings.Contains(line, "curl ") {
			continue
		}
		curls++
		if !strings.Contains(line, `--resolve "$host:443:$ip"`) {
			t.Errorf("Job realm-user-profile: a curl does not pin $host with --resolve, so on a .localhost name it reaches the loopback:\n%s", line)
		}
		if strings.Contains(line, "-k ") || strings.Contains(line, "--insecure") || !strings.Contains(line, `--cacert "$ca"`) {
			t.Errorf("Job realm-user-profile: a curl does not verify Keycloak's certificate against the private root:\n%s", line)
		}
		if strings.Contains(line, "Bearer") {
			t.Errorf("Job realm-user-profile: a curl takes the token in its arguments:\n%s", line)
		}
	}
	// The third is the function that the calls of OfflineScopeScript go through,
	// and PublicRealmScript's with public names (components/keycloak-realm).
	if curls != 3 {
		t.Errorf("Job realm-user-profile: %d curls, want 3, the token, the PUT and the function of the other calls", curls)
	}
	// Without the role, Keycloak refuses the sign-in of a Claude connector.
	if !strings.Contains(script, "/client-scopes/$id/scope-mappings/realm") || !strings.Contains(script, "/roles/offline_access") {
		t.Errorf("Job realm-user-profile: the script does not give the client scope offline_access its role:\n%s", script)
	}
}

// dig follows keys through nested maps, and returns nil where one is missing.
func dig(o any, keys ...string) any {
	for _, k := range keys {
		m, ok := o.(map[string]any)
		if !ok {
			return nil
		}
		o = m[k]
	}
	return o
}
