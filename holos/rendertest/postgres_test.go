package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// webhookFills is what CloudNativePG 1.30.1's webhook adds to a Cluster, as a
// cluster with the operator showed it. envtest has no webhook, so the test
// adds it. Read it again at each upgrade of the operator: write a Cluster with
// kubectl apply --dry-run=server, and compare.
const webhookFills = `{
	"affinity":{"podAntiAffinityType":"preferred"},
	"imageName":"ghcr.io/cloudnative-pg/postgresql:18.6-system-trixie",
	"monitoring":{"customQueriesConfigMap":[{"key":"queries","name":"cnpg-default-monitoring"}],"disableDefaultQueries":false,"enablePodMonitor":false},
	"postgresql":{"parameters":{"archive_mode":"on","archive_timeout":"5min","dynamic_shared_memory_type":"posix","full_page_writes":"on","log_destination":"csvlog","log_directory":"/controller/log","log_filename":"postgres","log_rotation_age":"0","log_rotation_size":"0","log_truncate_on_rotation":"false","logging_collector":"on","max_parallel_workers":"32","max_replication_slots":"32","max_worker_processes":"32","shared_memory_type":"mmap","shared_preload_libraries":"","ssl_max_protocol_version":"TLSv1.3","ssl_min_protocol_version":"TLSv1.3","wal_keep_size":"512MB","wal_level":"logical","wal_log_hints":"on","wal_receiver_timeout":"5s","wal_sender_timeout":"5s"},"syncReplicaElectionConstraint":{"enabled":false}},
	"probes":{"liveness":{"isolationCheck":{"connectionTimeout":1000,"enabled":true,"requestTimeout":1000}}},
	"replicationSlots":{"highAvailability":{"enabled":true,"slotPrefix":"_cnpg_"},"synchronizeReplicas":{"enabled":true},"updateInterval":30},
	"resources":{}
}`

// fillIn adds the fields of more that o does not have, as the webhook does.
func fillIn(o, more map[string]any) {
	for k, v := range more {
		if have, ok := o[k].(map[string]any); ok {
			if v, ok := v.(map[string]any); ok {
				fillIn(have, v)
			}
		} else if o[k] == nil {
			o[k] = v
		}
	}
}

// TestPostgres loads the rules of the capability postgres
// (holos/components/cloudnative-pg/postgres.cue) from marina's render into a real API server,
// beside CloudNativePG's definitions, and writes a Cluster and a DatabaseRole as
// a person, as Argo CD and as KRO. Who may use the capability is
// TestCapabilityAdmission's, and that each field exists is
// TestKindRulesFields's.
func TestPostgres(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd or kube-apiserver is missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	objects := committed(t, "cloudnative-pg")
	s := startAPIServer(t, assets)
	crds := ofKind(objects, "CustomResourceDefinition")
	for _, r := range []string{"clusters", "databaseroles"} {
		s.create(findKind(t, crds, "CustomResourceDefinition", r+".postgresql.cnpg.io"))
		waitFor(t, r+" to be served", func() bool {
			code, _ := s.call("GET", "/apis/postgresql.cnpg.io/v1/"+r, nil, nil, false)
			return code == 200
		})
	}
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	ns := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "acme"}}
	setLabel(ns, "holos.run/project", "acme")
	s.create(ns)

	decode := func(js string) map[string]any {
		t.Helper()
		var o map[string]any
		if err := json.Unmarshal([]byte(js), &o); err != nil {
			t.Fatalf("%s: %v", js, err)
		}
		return o
	}
	of := func(kind, name, spec string) map[string]any {
		t.Helper()
		sp := decode(spec)
		if kind == "Cluster" {
			fillIn(sp, decode(webhookFills))
			if sp["imageCatalogRef"] != nil {
				delete(sp, "imageName")
			}
			if sp["bootstrap"] == nil {
				sp["bootstrap"] = decode(`{"initdb":{"database":"app","encoding":"UTF8","localeCType":"C","localeCollate":"C","owner":"app"}}`)
			}
		}
		o := map[string]any{"apiVersion": "postgresql.cnpg.io/v1", "kind": kind,
			"metadata": map[string]any{"name": name, "namespace": "acme"}, "spec": sp}
		if strings.Contains(spec, `"recovery"`) {
			// What the policy project-backups-restore writes for a store of the project
			// (TestProjectBackups).
			setAnnotation(o, "holos.run/restore-from", "my-store ")
		}
		return o
	}
	as := func(user string) identity { return identity{user: user, groups: []string{"system:authenticated"}} }
	ann, argoCD, kro := as("oidc:ann@example.com"), as(asArgoCD.user), as(asKRO.user)

	const small = `"instances":1,"enablePDB":false,"storage":{"size":"1Gi"}`
	cluster := func(more string) string { return `{` + small + more + `}` }
	restore := func(entry string) string {
		return cluster(`,"bootstrap":{"recovery":{"source":"old","database":"app","owner":"app","recoveryTarget":{"targetTime":"2026-12-24T00:00:00Z"}}},"externalClusters":[{"name":"old",` + entry + `}]`)
	}
	const store = `"plugin":{"name":"barman-cloud.cloudnative-pg.io","parameters":{"barmanObjectName":"my-store","serverName":"my-db"}}`

	// One with an image from before the platform's next one.
	old := of("Cluster", "old", cluster(`,"imageName":"ghcr.io/cloudnative-pg/postgresql:18.5-system-trixie"`))
	s.create(old)
	s.create(of("Cluster", "good", cluster("")))

	// The rules of the kinds alone, whose names have the group in them.
	for _, o := range objects {
		if strings.HasPrefix(fmt.Sprint(meta(o)["name"]), "capability-postgres-") && strings.Contains(fmt.Sprint(meta(o)["name"]), ".") {
			s.create(o)
		}
	}
	for _, o := range []map[string]any{
		of("Cluster", "new", cluster(`,"env":[]`)),
		of("DatabaseRole", "new", `{"cluster":{"name":"my-db"},"name":"a","superuser":true}`),
	} {
		waitFor(t, "the rules of "+fmt.Sprint(o["kind"]), func() bool {
			code, _ := s.call("POST", objectPath(o, false), o, &ann, true)
			return code == 403
		})
	}

	role := func(more string) string {
		return `{"cluster":{"name":"my-db"},"name":"writer","login":true` + more + `}`
	}
	for _, c := range []struct{ name, kind, spec, want string }{
		{"the least", "Cluster", cluster(""), ""},
		{"three instances", "Cluster", `{"instances":3,"storage":{"size":"20Gi"},"postgresql":{"synchronous":{"method":"any","number":1,"dataDurability":"required"}}}`, ""},
		{"settings and resources", "Cluster", cluster(`,"resources":{"requests":{"cpu":"250m","memory":"1Gi"},"limits":{"memory":"1Gi"}},"postgresql":{"parameters":{"max_connections":"200","shared_buffers":"256MB","pg_stat_statements.max":"1000"},"pg_hba":["hostnossl all all all reject"]}`), ""},
		{"a database of another name", "Cluster", cluster(`,"bootstrap":{"initdb":{"database":"orders","owner":"orders","secret":{"name":"orders"},"encoding":"UTF8"}}`), ""},
		{"a restore", "Cluster", restore(store), ""},

		{"four instances", "Cluster", `{"instances":4,"storage":{"size":"1Gi"}}`, "spec.instances may be at most 3"},
		{"a budget for one instance", "Cluster", `{"instances":1,"storage":{"size":"1Gi"}}`, "spec.enablePDB has to be false with one instance"},
		{"too much storage", "Cluster", `{"instances":1,"enablePDB":false,"storage":{"size":"21Gi"}}`, "spec.storage.size may be at most 20Gi"},
		{"no size", "Cluster", `{"instances":1,"enablePDB":false}`, "spec.storage.size is required"},
		{"a storage class", "Cluster", `{"instances":1,"enablePDB":false,"storage":{"size":"1Gi","storageClass":"x"}}`, "a project may not set spec.storage.storageClass"},
		{"a volume for the log", "Cluster", cluster(`,"walStorage":{"size":"1Gi"}`), "a project may not set spec.walStorage"},
		{"tablespaces", "Cluster", cluster(`,"tablespaces":[{"name":"a","storage":{"size":"1Gi"}}]`), "a project may not set spec.tablespaces"},

		{"another image", "Cluster", cluster(`,"imageName":"example.com/postgresql:18"`), "spec.imageName is the platform's to choose"},
		{"an image that begins as the platform's", "Cluster", cluster(`,"imageName":"ghcr.io/cloudnative-pg/postgresql:18.6-system-trixie-x"`), "spec.imageName is the platform's to choose"},
		{"a catalog", "Cluster", cluster(`,"imageCatalogRef":{"apiGroup":"postgresql.cnpg.io","kind":"ImageCatalog","name":"a","major":18}`), "a project may not set spec.imageCatalogRef"},
		{"an extension's image", "Cluster", cluster(`,"postgresql":{"extensions":[{"name":"a","image":{"reference":"example.com/a"}}]}`), "a project may not set spec.postgresql.extensions"},
		{"a pull Secret", "Cluster", cluster(`,"imagePullSecrets":[{"name":"a"}]`), "a project may not set spec.imagePullSecrets"},

		{"a superuser", "Cluster", cluster(`,"enableSuperuserAccess":true`), "spec.enableSuperuserAccess may only be false"},
		{"the superuser's Secret", "Cluster", cluster(`,"superuserSecret":{"name":"a"}`), "a project may not set spec.superuserSecret"},
		{"the superuser as the owner", "Cluster", cluster(`,"bootstrap":{"initdb":{"database":"app","owner":"postgres"}}`), "the owner in spec.bootstrap may not be postgres"},
		{"a role of PostgreSQL's as the owner", "Cluster", cluster(`,"bootstrap":{"initdb":{"database":"app","owner":"pg_execute_server_program"}}`), "the owner in spec.bootstrap may not be postgres"},
		{"the superuser as the owner of a restore", "Cluster", strings.Replace(restore(store), `"owner":"app"`, `"owner":"postgres"`, 1), "the owner in spec.bootstrap may not be postgres"},
		{"the server's own database", "Cluster", cluster(`,"bootstrap":{"initdb":{"database":"postgres","owner":"app"}}`), "the database in spec.bootstrap may not be postgres"},
		{"SQL after the start", "Cluster", cluster(`,"bootstrap":{"initdb":{"database":"app","owner":"app","postInitSQL":["select 1"]}}`), "a project may not set spec.bootstrap.initdb.postInitSQL; take out the SQL"},
		{"SQL from a ConfigMap", "Cluster", cluster(`,"bootstrap":{"initdb":{"database":"app","owner":"app","postInitApplicationSQLRefs":{"configMapRefs":[{"name":"a","key":"a"}]}}}`), "a project may not set spec.bootstrap.initdb.postInitApplicationSQLRefs"},
		{"options of initdb", "Cluster", cluster(`,"bootstrap":{"initdb":{"database":"app","owner":"app","options":["--auth=trust"]}}`), "a project may not set spec.bootstrap.initdb.options"},
		{"an import", "Cluster", cluster(`,"bootstrap":{"initdb":{"database":"app","owner":"app","import":{"type":"microservice","databases":["a"],"source":{"externalCluster":"a"}}}}`), "a project may not set spec.bootstrap.initdb.import"},
		{"a login with no password", "Cluster", cluster(`,"postgresql":{"pg_hba":["host all postgres all trust"]}`), "spec.postgresql.pg_hba[] may only be hostnossl all all all reject"},
		{"a map of names", "Cluster", cluster(`,"postgresql":{"pg_ident":["local a postgres"]}`), "a project may not set spec.postgresql.pg_ident"},
		{"LDAP", "Cluster", cluster(`,"postgresql":{"ldap":{"server":"ldap.example.com"}}`), "a project may not set spec.postgresql.ldap"},
		{"a library", "Cluster", cluster(`,"postgresql":{"shared_preload_libraries":["a"]}`), "a project may not set spec.postgresql.shared_preload_libraries"},
		{"a library by its parameter", "Cluster", cluster(`,"postgresql":{"parameters":{"session_preload_libraries":"a"}}`), "a project may not set spec.postgresql.parameters.session_preload_libraries"},
		{"a program", "Cluster", cluster(`,"postgresql":{"parameters":{"ssl_passphrase_command":"sh"}}`), "a project may not set spec.postgresql.parameters.ssl_passphrase_command"},
		{"the archive's mode", "Cluster", cluster(`,"postgresql":{"parameters":{"archive_mode":"off"}}`), "spec.postgresql.parameters.archive_mode may only be on"},
		{"managed roles", "Cluster", cluster(`,"managed":{"roles":[{"name":"a","superuser":true}]}`), "a project may not set spec.managed; take out spec.managed: write a DatabaseRole"},
		{"a service outside", "Cluster", cluster(`,"managed":{"services":{"additional":[{"selectorType":"rw","serviceTemplate":{"metadata":{"name":"a"},"spec":{"type":"LoadBalancer"}}}]}}`), "a project may not set spec.managed"},

		{"a variable", "Cluster", cluster(`,"env":[{"name":"A","value":"b"}]`), "a project may not set spec.env"},
		{"a ServiceAccount", "Cluster", cluster(`,"serviceAccountName":"a"`), "a project may not set spec.serviceAccountName"},
		{"the ServiceAccount's metadata", "Cluster", cluster(`,"serviceAccountTemplate":{"metadata":{"annotations":{"a":"b"}}}`), "a project may not set spec.serviceAccountTemplate"},
		{"the security of its pods", "Cluster", cluster(`,"securityContext":{"privileged":true},"podSecurityContext":{"runAsUser":0}`), "spec.securityContext"},
		{"another user", "Cluster", cluster(`,"postgresUID":0`), "spec.postgresUID may only be 26"},
		{"a node", "Cluster", cluster(`,"affinity":{"nodeSelector":{"a":"b"}}`), "a project may not set spec.affinity.nodeSelector"},
		{"a tolerance", "Cluster", cluster(`,"affinity":{"tolerations":[{"operator":"Exists"}]}`), "a project may not set spec.affinity.tolerations"},
		{"a priority", "Cluster", cluster(`,"priorityClassName":"system-node-critical"`), "a project may not set spec.priorityClassName"},
		{"metadata for its pods", "Cluster", cluster(`,"inheritedMetadata":{"labels":{"istio.io/dataplane-mode":"none"}}`), "a project may not set spec.inheritedMetadata"},
		{"volumes for its pods", "Cluster", cluster(`,"projectedVolumeTemplate":{"sources":[]}`), "a project may not set spec.projectedVolumeTemplate"},
		{"a long wait for a new primary", "Cluster", cluster(`,"failoverDelay":86400`), "spec.failoverDelay may be at most 3600"},
		{"a long stop", "Cluster", cluster(`,"stopDelay":86400`), "spec.stopDelay may be at most 1800"},
		{"updates by hand", "Cluster", cluster(`,"primaryUpdateStrategy":"supervised"`), "spec.primaryUpdateStrategy may only be unsupervised"},
		{"a monitor", "Cluster", cluster(`,"monitoring":{"enablePodMonitor":true}`), "spec.monitoring.enablePodMonitor may only be false"},
		{"queries of its own", "Cluster", cluster(`,"monitoring":{"customQueriesSecret":[{"name":"a","key":"b"}]}`), "a project may not set spec.monitoring.customQueriesSecret"},

		{"a backup", "Cluster", cluster(`,"backup":{"retentionPolicy":"1d"}`), "a project may not set spec.backup"},
		{"a plugin", "Cluster", cluster(`,"plugins":[{"name":"barman-cloud.cloudnative-pg.io"}]`), "spec.plugins is the platform's"},
		{"a replica of another server", "Cluster", cluster(`,"replica":{"source":"a"}`), "a project may not set spec.replica"},
		{"a copy of a running server", "Cluster", cluster(`,"bootstrap":{"pg_basebackup":{"source":"a"}}`), "a project may not set spec.bootstrap.pg_basebackup"},
		{"another server, beside a new one", "Cluster", cluster(`,"externalClusters":[{"name":"old",` + store + `}]`), "spec.externalClusters is for a restore alone"},
		{"a restore from nowhere", "Cluster", cluster(`,"bootstrap":{"recovery":{"database":"app","owner":"app"}}`), "spec.externalClusters is for a restore alone"},
		{"a restore from another name", "Cluster", strings.Replace(restore(store), `"source":"old"`, `"source":"new"`, 1), "spec.externalClusters is for a restore alone"},
		{"a restore from a second entry", "Cluster", strings.Replace(restore(store), `"externalClusters":[`, `"externalClusters":[{"name":"b",`+store+`},`, 1), "spec.externalClusters is for a restore alone"},
		{"a restore from a Backup", "Cluster", strings.Replace(restore(store), `"source":"old"`, `"source":"old","backup":{"name":"a"}`, 1), "a project may not set spec.bootstrap.recovery.backup"},
		{"a restore from a snapshot", "Cluster", strings.Replace(restore(store), `"source":"old"`, `"source":"old","volumeSnapshots":{"storage":{"kind":"a","name":"b"}}`, 1), "a project may not set spec.bootstrap.recovery.volumeSnapshots"},
		{"a restore with an address", "Cluster", restore(store + `,"connectionParameters":{"host":"a.example.com"}`), "a project may not set spec.externalClusters[].connectionParameters"},
		{"a restore with no plugin", "Cluster", restore(`"connectionParameters":{"host":"a.example.com"}`), "spec.externalClusters[].plugin.name is required"},
		{"a restore from a store of its own words", "Cluster", restore(`"barmanObjectStore":{"destinationPath":"s3://a"}`), "a project may not set spec.externalClusters[].barmanObjectStore"},
		{"a restore with another plugin", "Cluster", restore(strings.Replace(store, "barman-cloud.", "a.", 1)), "spec.externalClusters[].plugin.name may only be barman-cloud.cloudnative-pg.io"},
		{"a restore with an image", "Cluster", restore(strings.Replace(store, `"serverName"`, `"sidecarImage":"example.com/a","serverName"`, 1)), "a project may not set spec.externalClusters[].plugin.parameters.sidecarImage"},
		{"a restore from no server", "Cluster", restore(strings.Replace(store, `,"serverName":"my-db"`, "", 1)), "spec.externalClusters[].plugin.parameters.serverName is required"},
		{"a restore from a store that the project has not", "Cluster", restore(strings.Replace(store, "my-store", "a-store", 1)), "the project acme has no store a-store with the backups of the server my-db"},
		{"a restore that writes to the store", "Cluster", restore(strings.Replace(store, `"parameters"`, `"isWALArchiver":true,"parameters"`, 1)), "spec.externalClusters[].plugin.isWALArchiver may only be false"},

		{"a login that writes data", "DatabaseRole", role(`,"inRoles":["pg_read_all_data","pg_write_all_data"],"passwordSecret":{"name":"a"},"connectionLimit":5,"validUntil":"2030-01-01T00:00:00Z","databaseRoleReclaimPolicy":"delete"`), ""},
		{"rights that it does not have", "DatabaseRole", role(`,"superuser":false,"createrole":false,"replication":false,"bypassrls":false`), ""},
		{"a superuser", "DatabaseRole", role(`,"superuser":true`), "spec.superuser may only be false"},
		{"a login that makes logins", "DatabaseRole", role(`,"createrole":true`), "spec.createrole may only be false"},
		{"a login that copies the server", "DatabaseRole", role(`,"replication":true`), "spec.replication may only be false"},
		{"a login past the rules of a row", "DatabaseRole", role(`,"bypassrls":true`), "spec.bypassrls may only be false"},
		{"a login that runs programs", "DatabaseRole", role(`,"inRoles":["pg_read_all_data","pg_execute_server_program"]`), "spec.inRoles[] may only be one of: pg_read_all_data, pg_write_all_data"},
		{"a login that is the owner", "DatabaseRole", role(`,"inRoles":["app"]`), "spec.inRoles[] may only be one of"},
		{"a client certificate", "DatabaseRole", role(`,"clientCertificate":{"enabled":true}`), "a project may not set spec.clientCertificate"},
	} {
		t.Run(c.kind+" "+c.name, func(t *testing.T) {
			o := of(c.kind, "new", c.spec)
			for _, id := range []identity{ann, argoCD} {
				code, got := s.call("POST", objectPath(o, false), o, &id, true)
				switch {
				case c.want == "" && code != 201:
					t.Errorf("%s: %d %s, want it admitted", id.user, code, got)
				case c.want != "" && (code != 403 || !strings.Contains(got, c.want)):
					t.Errorf("%s: %d %s, want it refused with %q", id.user, code, got, c.want)
				}
			}
			if c.kind == "Cluster" {
				if code, got := s.call("POST", objectPath(o, false), o, &kro, true); code != 201 {
					t.Errorf("KRO: %d %s, want it admitted", code, got)
				}
			}
		})
	}

	put := func(o map[string]any, change func(map[string]any)) string {
		t.Helper()
		got := s.get(o)
		change(got)
		code, msg := s.call("PUT", objectPath(o, true), got, &ann, true)
		if code == 200 {
			return ""
		}
		return msg
	}
	good := of("Cluster", "good", cluster(""))
	image := func(to string) func(map[string]any) {
		return func(o map[string]any) {
			sp := o["spec"].(map[string]any)
			sp["imageName"], sp["storage"].(map[string]any)["size"] = to, "2Gi"
		}
	}
	for _, c := range []struct{ name, got, want string }{
		{"an image from before stays", put(old, image("ghcr.io/cloudnative-pg/postgresql:18.5-system-trixie")), ""},
		{"and moves to the platform's", put(old, image("ghcr.io/cloudnative-pg/postgresql:18.6-system-trixie")), ""},
		{"and to no other", put(old, image("ghcr.io/cloudnative-pg/postgresql:18.4-system-trixie")), "spec.imageName is the platform's"},
		{"the platform's does not go back", put(good, image("ghcr.io/cloudnative-pg/postgresql:18.5-system-trixie")), "spec.imageName is the platform's"},
		{"hibernation", put(good, func(o map[string]any) { setAnnotation(o, "cnpg.io/hibernation", "on") }), ""},
		{"a restart", put(good, func(o map[string]any) { setAnnotation(o, "kubectl.kubernetes.io/restartedAt", "now") }), ""},
		{"a patch of its pods", put(good, func(o map[string]any) { setAnnotation(o, "cnpg.io/podPatch", "[]") }), "the annotation cnpg.io/podPatch"},
		{"no AppArmor", put(good, func(o map[string]any) {
			setAnnotation(o, "container.apparmor.security.beta.kubernetes.io/postgres", "unconfined")
		}), "the annotation container.apparmor.security.beta.kubernetes.io/postgres"},
		{"no checks", put(good, func(o map[string]any) { setAnnotation(o, "cnpg.io/validation", "disabled") }), "the annotation cnpg.io/validation"},
		{"no archive", put(good, func(o map[string]any) { setAnnotation(o, "cnpg.io/skipWalArchiving", "enabled") }), "the annotation cnpg.io/skipWalArchiving"},
		{"no check of the archive", put(good, func(o map[string]any) { setAnnotation(o, "cnpg.io/skipEmptyWalArchiveCheck", "enabled") }), "the annotation cnpg.io/skipEmptyWalArchiveCheck"},
		{"a label of the operator's", put(good, func(o map[string]any) { setLabel(o, "cnpg.io/cluster", "a") }), "the label cnpg.io/cluster"},
	} {
		if (c.want == "") != (c.got == "") || !strings.Contains(c.got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, c.got, c.want)
		}
	}
}

// TestPostgresOffer checks that the rules, the roles and the entry for Git go
// together, and that marina has them: where one is missing, a project could
// write the kinds with nothing to hold what is in them. The offer itself, the
// Capability, is in the private render of holos-api.
func TestPostgresOffer(t *testing.T) {
	clusters, err := os.ReadDir("../deploy/clusters")
	if err != nil {
		t.Fatal(err)
	}
	parts := []string{"capability-postgres", "capability-postgres-clusters.postgresql.cnpg.io", "capability-postgres-databaseroles.postgresql.cnpg.io", "capability-postgres-edit", "capability-postgres-view", "git"}
	for _, c := range clusters {
		have := map[string]bool{}
		for _, o := range decodeAll(t, "../deploy/clusters/"+c.Name()) {
			name := fmt.Sprint(meta(o)["name"])
			switch {
			case (o["kind"] == "ValidatingAdmissionPolicy" || o["kind"] == "ClusterRole") && slices.Contains(parts, name):
				have[name] = true
			case o["kind"] == "AppProject" && strings.Contains(asJSON(o["spec"]), `"DatabaseRole"`):
				have["git"] = true
			}
		}
		if len(have) != 0 && len(have) != len(parts) || c.Name() == "marina" && len(have) == 0 {
			t.Errorf("%s has %v, want all of %v or none", c.Name(), have, parts)
		}
	}
}
