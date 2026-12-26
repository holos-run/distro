package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestProjectBackups loads the policies of the backups of production projects
// (holos/components/cloudnative-pg/project-backups.cue), with the rules of a Cluster,
// from marina's render into a real API server, and writes in a production project and in
// another one: as a person, as Argo CD, as CloudNativePG, as KRO and as the program.
//
// Everybody holds cluster-admin there, so each refusal is a policy's.
func TestProjectBackups(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd or kube-apiserver is missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	objects := committed(t, "cloudnative-pg")
	s := startAPIServer(t, assets)
	s.create(findKind(t, objects, "CustomResourceDefinition", "clusters.postgresql.cnpg.io"))
	s.create(findKind(t, committed(t, "barman-cloud"), "CustomResourceDefinition", "objectstores.barmancloud.cnpg.io"))
	for _, path := range []string{"postgresql.cnpg.io/v1/clusters", "barmancloud.cnpg.io/v1/objectstores"} {
		waitFor(t, path+" to be served", func() bool {
			code, _ := s.call("GET", "/apis/"+path, nil, nil, false)
			return code == 200
		})
	}
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	namespace := func(name, project string) map[string]any {
		o := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": name}}
		if project != "" {
			setLabel(o, "holos.run/project", project)
		}
		return o
	}
	for _, n := range []string{"prod", "test"} {
		s.create(namespace(n, n))
	}
	s.create(namespace("other-prod", "prod"))
	s.create(namespace("platform", ""))
	mark := func(ns, value string) {
		o := s.get(namespace(ns, ns))
		setLabel(o, productionLabel, value)
		if code, msg := s.call("PUT", objectPath(o, true), o, nil, false); code != 200 {
			t.Fatal(code, msg)
		}
	}
	mark("prod", "true")

	decode := func(js string) map[string]any {
		t.Helper()
		var o map[string]any
		if err := json.Unmarshal([]byte(js), &o); err != nil {
			t.Fatalf("%s: %v", js, err)
		}
		return o
	}
	cluster := func(ns, name, more string) map[string]any {
		t.Helper()
		sp := decode(`{"instances":1,"enablePDB":false,"storage":{"size":"1Gi"}` + more + `}`)
		fillIn(sp, decode(webhookFills))
		if sp["bootstrap"] == nil {
			sp["bootstrap"] = decode(`{"initdb":{"database":"app","encoding":"UTF8","localeCType":"C","localeCollate":"C","owner":"app"}}`)
		}
		return map[string]any{"apiVersion": "postgresql.cnpg.io/v1", "kind": "Cluster", "metadata": map[string]any{"name": name, "namespace": ns}, "spec": sp}
	}
	object := func(apiVersion, kind, ns, name string, more map[string]any) map[string]any {
		o := map[string]any{"apiVersion": apiVersion, "kind": kind, "metadata": map[string]any{"name": name, "namespace": ns}}
		for k, v := range more {
			o[k] = v
		}
		return o
	}
	secret := func(ns, name string) map[string]any {
		return object("v1", "Secret", ns, name, map[string]any{"stringData": map[string]any{"a": "b"}})
	}
	store := func(ns, name string) map[string]any {
		return object("barmancloud.cnpg.io/v1", "ObjectStore", ns, name, map[string]any{"spec": map[string]any{"configuration": map[string]any{"destinationPath": "s3://a/", "s3Credentials": map[string]any{"inheritFromIAMRole": true}}}})
	}
	managed := func(o map[string]any) map[string]any {
		setLabel(o, "app.kubernetes.io/managed-by", "capabilities-backups")
		return o
	}

	// From before the policies.
	s.create(cluster("prod", "before", ""))
	s.create(cluster("prod", "operators", ""))
	s.create(secret("test", "postgres-backups"))
	platforms := func(o map[string]any) bool {
		name := fmt.Sprint(meta(o)["name"])
		return strings.HasPrefix(name, "project-backups") || name == "capabilities-backups" || name == "capability-postgres-clusters.postgresql.cnpg.io"
	}
	for _, o := range objects {
		if platforms(o) {
			s.create(o)
		}
	}

	as := func(user string, groups ...string) identity {
		return identity{user: user, groups: append(groups, "system:authenticated")}
	}
	ann, argoCD, kro := as("oidc:ann@example.com"), as(asArgoCD.user), as(asKRO.user)
	operator := as("system:serviceaccount:cnpg-system:cloudnative-pg")
	program := as("system:serviceaccount:capabilities-backups:capabilities-backups")
	siteOwner := as("oidc:jeff@example.com", "oidc:/platform/owners")
	collector := as("system:serviceaccount:kube-system:namespace-controller")

	waitFor(t, "the policies to hold", func() bool {
		a, _ := s.call("POST", objectPath(secret("prod", "postgres-backups"), false), secret("prod", "postgres-backups"), &ann, true)
		b, _ := s.call("POST", objectPath(store("platform", "x"), false), store("platform", "x"), &program, true)
		c, _ := s.call("POST", objectPath(cluster("test", "x", ""), false), cluster("test", "x", `,"env":[]`), &ann, true)
		return a == 403 && b == 403 && c == 403
	})

	plugins := func(name string) string {
		return `[{"enabled":true,"isWALArchiver":true,"name":"barman-cloud.cloudnative-pg.io","parameters":{"barmanObjectName":"` + name + `-backup","serverName":"` + name + `"}}]`
	}
	// has checks the plugins of a Cluster.
	has := func(o map[string]any, want string) {
		t.Helper()
		got, _ := json.Marshal(s.get(o)["spec"].(map[string]any)["plugins"])
		if string(got) != want {
			t.Errorf("%s has the plugins %s, want %s", objectKey(o), got, want)
		}
	}
	// call checks that a request is admitted, or refused with a message that holds refuse.
	call := func(method string, o map[string]any, id identity, refuse string) {
		t.Helper()
		body := any(o)
		if method == "DELETE" {
			body = nil
		}
		code, msg := s.call(method, objectPath(o, method != "POST"), body, &id, false)
		if refuse == "" && code >= 300 || refuse != "" && (code != 403 || !strings.Contains(msg, refuse)) {
			t.Errorf("%s %s as %s: %d %s, want %q", method, objectKey(o), id.user, code, msg, refuse)
		}
	}
	change := func(o map[string]any, id identity, refuse string, f func(o, spec map[string]any)) {
		t.Helper()
		got := s.get(o)
		f(got, got["spec"].(map[string]any))
		call("PUT", got, id, refuse)
	}
	note := func(k string) func(o, _ map[string]any) {
		return func(o, _ map[string]any) { setAnnotation(o, k, "x") }
	}
	size := func(to string) func(_, spec map[string]any) {
		return func(_, spec map[string]any) { spec["storage"].(map[string]any)["size"] = to }
	}
	const other = `[{"name":"barman-cloud.cloudnative-pg.io","enabled":false}]`
	set := func(js string) func(_, spec map[string]any) {
		return func(_, spec map[string]any) {
			var v []any
			if err := json.Unmarshal([]byte(js), &v); err != nil {
				t.Fatal(err)
			}
			spec["plugins"] = v
		}
	}

	// backed makes the store of a server, with the first moment it goes back to.
	backed := func(ns, name, server, first string) map[string]any {
		t.Helper()
		o := managed(store(ns, name))
		setAnnotation(o, "holos.run/backup-server", server)
		s.create(o)
		if first != "" {
			got := s.get(o)
			got["status"] = map[string]any{"serverRecoveryWindow": map[string]any{server: map[string]any{"firstRecoverabilityPoint": first}}}
			if code, msg := s.call("PUT", objectPath(o, true)+"/status", got, nil, false); code != 200 {
				t.Fatal(code, msg)
			}
		}
		return o
	}
	backed("prod", "src-backup", "src", "")

	t.Run("in production", func(t *testing.T) {
		db := cluster("prod", "db", "")
		call("POST", db, argoCD, "")
		has(db, plugins("db"))
		own := cluster("prod", "own", `,"plugins":`+other)
		call("POST", own, ann, "")
		has(own, plugins("own"))
		change(db, ann, "", set(other))
		has(db, plugins("db"))
		change(db, ann, "", func(_, spec map[string]any) { delete(spec, "plugins") })
		has(db, plugins("db"))
		change(db, ann, "", size("2Gi"))
		has(db, plugins("db"))
		restored := cluster("prod", "restored", `,"bootstrap":{"recovery":{"source":"old","database":"app","owner":"app"}},"externalClusters":[{"name":"old","plugin":{"name":"barman-cloud.cloudnative-pg.io","parameters":{"barmanObjectName":"src-backup","serverName":"src"}}}]`)
		call("POST", restored, ann, "")
		has(restored, plugins("restored"))
		generated := cluster("prod", "x", "")
		meta(generated)["generateName"] = "x-"
		delete(meta(generated), "name")
		if code, msg := s.call("POST", objectPath(db, false), generated, &ann, false); code != 403 || !strings.Contains(msg, "generateName") {
			t.Errorf("a generated name: %d %s", code, msg)
		}
	})

	t.Run("a restore", func(t *testing.T) {
		backed("prod", "late-gone-0a1b2c3d", "late", "2026-12-24T10:00:00Z")
		backed("test", "theirs-backup", "theirs", "")
		restore := func(ns, store, server, moment string) map[string]any {
			target := ""
			if moment != "" {
				target = `,"recoveryTarget":{"targetTime":"` + moment + `"}`
			}
			return cluster(ns, "back", `,"bootstrap":{"recovery":{"source":"old","database":"app","owner":"app"`+target+`}},"externalClusters":[{"name":"old","plugin":{"name":"barman-cloud.cloudnative-pg.io","parameters":{"barmanObjectName":"`+store+`","serverName":"`+server+`"}}}]`)
		}
		// The API server follows the stores, and may not have seen the last one yet.
		waitFor(t, "the stores to be seen", func() bool {
			a, _ := s.call("POST", objectPath(restore("prod", "", "", ""), false), restore("prod", "late-gone-0a1b2c3d", "late", ""), &ann, true)
			b, _ := s.call("POST", objectPath(restore("test", "", "", ""), false), restore("test", "theirs-backup", "theirs", ""), &ann, true)
			c, _ := s.call("POST", objectPath(restore("prod", "", "", ""), false), restore("prod", "late-gone-0a1b2c3d", "late", "2026-12-24T09:00:00Z"), &ann, true)
			return a == 201 && b == 201 && c == 403
		})
		const entry = "parameters: {barmanObjectName: main-backup, serverName: main}"
		for _, c := range []struct{ name, store, server, moment, want string }{
			{"the newest state", "src-backup", "src", "", ""},
			{"a moment, with no first one known", "src-backup", "src", "2026-12-24T09:30:00Z", ""},
			{"a deleted server", "late-gone-0a1b2c3d", "late", "2026-12-24T10:00:00Z", ""},
			{"a moment in another zone", "late-gone-0a1b2c3d", "late", "2026-12-24T02:00:01.5-08:00", ""},
			{"before the first moment", "late-gone-0a1b2c3d", "late", "2026-12-24T09:59:59Z", "goes back to 2026-12-24T10:00:00Z and not to 2026-12-24T09:59:59Z"},
			{"the same, in another zone", "late-gone-0a1b2c3d", "late", "2026-12-24T10:30:00+01:00", "goes back to 2026-12-24T10:00:00Z"},
			{"a moment with no zone", "src-backup", "src", "2026-12-24T09:30:00", "with its zone"},
			{"a day", "src-backup", "src", "2026-12-24", "with its zone"},
			{"a store that is not there", "nobody-backup", "nobody", "", entry},
			{"another project's store", "theirs-backup", "theirs", "", "the project prod has no store theirs-backup"},
			{"another project's store, by a path", "test/theirs-backup", "theirs", "", entry},
			{"the backups of another server", "src-backup", "late", "", "no store src-backup with the backups of the server late"},
			{"its own store, which is empty", "back-backup", "back", "", entry},
			{"no server", "src-backup", "", "", entry},
		} {
			for _, id := range []identity{ann, argoCD} {
				o := restore("prod", c.store, c.server, c.moment)
				code, msg := s.call("POST", objectPath(o, false), o, &id, true)
				if c.want == "" && code != 201 || c.want != "" && (code != 403 || !strings.Contains(msg, c.want)) {
					t.Errorf("%s as %s: %d %s, want %q", c.name, id.user, code, msg, c.want)
				}
			}
		}
		// The store of a deleted server goes after its days, and the restored one stays.
		o := restore("prod", "late-gone-0a1b2c3d", "late", "")
		call("POST", o, argoCD, "")
		call("DELETE", store("prod", "late-gone-0a1b2c3d"), program, "")
		change(o, argoCD, "", size("2Gi"))
	})

	// The manifest that the instructions of postgres-restore show.
	t.Run("the instructions", func(t *testing.T) {
		text, err := os.ReadFile("../postgres-restore/SKILL.md")
		if err != nil {
			t.Fatal(err)
		}
		shown := regexp.MustCompile("(?s)```yaml\n(.*?)```").FindAllSubmatch(text, -1)
		if len(shown) != 1 {
			t.Fatalf("the instructions have %d manifests, want 1", len(shown))
		}
		var o map[string]any
		if err := yaml.Unmarshal(shown[0][1], &o); err != nil {
			t.Fatal(err)
		}
		meta(o)["namespace"] = "prod"
		fillIn(o["spec"].(map[string]any), decode(webhookFills))
		backed("prod", "my-db-backup", "my-db", "2026-12-20T00:00:00Z")
		waitFor(t, "the manifest to be admitted", func() bool {
			code, msg := s.call("POST", objectPath(o, false), o, &argoCD, true)
			t.Log(code, msg)
			return code == 201
		})
	})

	t.Run("from before the mark", func(t *testing.T) {
		o := cluster("prod", "operators", "")
		change(o, operator, "", note("a"))
		has(o, "null")
		change(o, ann, "", size("2Gi"))
		has(o, "null")
		o = cluster("prod", "before", "")
		change(o, program, "", note("holos.run/backup"))
		has(o, plugins("before"))
		change(o, program, "", note("holos.run/backup-tried"))
	})

	t.Run("a Database", func(t *testing.T) {
		o := cluster("prod", "db-a", "")
		setLabel(o, "kro.run/owned", "true")
		call("POST", o, kro, "")
		has(o, "null")
		meta(o)["name"] = "db-b"
		call("POST", o, ann, "the label kro.run/owned")
	})

	t.Run("not in production", func(t *testing.T) {
		db := cluster("test", "db", "")
		call("POST", cluster("test", "own", `,"plugins":`+plugins("own")), ann, "spec.plugins is the platform's")
		call("POST", db, ann, "")
		has(db, "null")
		change(db, ann, "spec.plugins is the platform's", set(plugins("db")))
		mark("test", "true")
		change(db, program, "", note("holos.run/backup"))
		has(db, plugins("db"))
		mark("test", "false")
		change(db, program, "", func(o, _ map[string]any) { delete(meta(o)["annotations"].(map[string]any), "holos.run/backup") })
		has(db, "null")
	})

	t.Run("the login", func(t *testing.T) {
		const no = "The Secret postgres-backups is the platform's"
		login := managed(secret("prod", "postgres-backups"))
		call("POST", login, program, "")
		for _, id := range []identity{ann, argoCD, kro} {
			call("PUT", login, id, no)
			call("DELETE", login, id, no)
			if code, msg := s.call("DELETE", objectPath(login, false), nil, &id, false); code != 403 || !strings.Contains(msg, no) {
				t.Errorf("a delete of them all as %s: %d %s", id.user, code, msg)
			}
		}
		call("POST", secret("prod", "mine"), ann, "")
		call("PUT", login, siteOwner, "")
		call("PUT", managed(secret("test", "postgres-backups")), program, "")
		call("DELETE", login, collector, "")
	})

	t.Run("the program", func(t *testing.T) {
		const alone, label, only = "writes in projects alone", "writes only what has the label", "changes only its own annotations"
		call("POST", managed(store("prod", "db-backup")), program, "")
		call("POST", store("prod", "x"), program, label)
		call("POST", store("prod", "platforms"), siteOwner, "")
		call("DELETE", store("prod", "platforms"), program, label)
		for _, ns := range []string{"platform", "other-prod"} {
			call("POST", managed(store(ns, "x")), program, alone)
			call("POST", managed(secret(ns, "x")), program, alone)
		}
		s.create(namespace("capabilities-backups", ""))
		call("POST", managed(secret("capabilities-backups", "bucket-x")), program, "")
		s.create(secret("capabilities-backups", "bucket-far"))
		call("PUT", managed(secret("capabilities-backups", "bucket-far")), program, "")
		db := cluster("prod", "db", "")
		change(db, program, only, size("3Gi"))
		change(db, program, only, note("cnpg.io/hibernation"))
		change(db, program, only, func(o, _ map[string]any) { setLabel(o, "a", "b") })
		change(db, program, only, func(o, _ map[string]any) { meta(o)["finalizers"] = []any{"example.com/a"} })
		s.create(cluster("platform", "theirs", ""))
		change(cluster("platform", "theirs", ""), program, alone, note("holos.run/backup"))
		call("DELETE", store("prod", "db-backup"), program, "")
	})
}

// TestProjectBackupsNeeded checks that a cluster that marks projects as production and
// offers postgres does not render without what backs up the servers.
func TestProjectBackupsNeeded(t *testing.T) {
	needsCue(t)
	for name, c := range map[string]struct{ cluster string }{
		"marina":              {"marina"},
		"a cluster with none": {"ate1"},
	} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command("cue", "export", "-t", "clusterName="+c.cluster, "./components/cloudnative-pg", "-e", "Capabilities.backups.needed == Capabilities.backups.enabled", "--out", "json")
			cmd.Dir = module(t, nil)
			out, err := cmd.CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != "true" {
				t.Errorf("%v %s", err, out)
			}
		})
	}
	t.Run("no image", func(t *testing.T) {
		pins, err := os.ReadFile("../pins/marina.cue")
		if err != nil {
			t.Fatal(err)
		}
		without := regexp.MustCompile(`(?s)\t\tbackups: \{.*?\n\t\t\}\n`).ReplaceAllString(string(pins), "")
		if without == string(pins) {
			t.Fatal("marina pins no capabilities.backups")
		}
		// Without the backups the cluster may not offer postgres-restore either (clusters.cue).
		clusters, err := os.ReadFile("../clusters.cue")
		if err != nil {
			t.Fatal(err)
		}
		unoffered := regexp.MustCompile(`(?s)\n\tproviders: holosAPI: capabilities: "postgres-restore": _PostgresRestore & \{\n.*?\n\t\}\n`).ReplaceAllString(string(clusters), "\n")
		if unoffered == string(clusters) {
			t.Fatal("marina offers no postgres-restore")
		}
		cmd := exec.Command("cue", "eval", "-t", "clusterName=marina", "./components/cloudnative-pg", "-e", "_ProjectBackups.resources")
		cmd.Dir = module(t, map[string]string{"pins/marina.cue": without, "clusters.cue": unoffered})
		if out, _ := cmd.CombinedOutput(); !strings.Contains(string(out), "pin the image capabilities.backups") {
			t.Errorf("the render takes it: %s", out)
		}
	})
}
