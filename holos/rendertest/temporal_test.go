package rendertest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// temporalCluster is the one cluster whose Temporal serves the projects, and temporalClaim
// the claim TestClaimTemporal adds to a copy of the collection, never to the
// tree, since a real claim on shipyard would make a Temporal namespace nobody
// asked for.
const (
	temporalCluster = "shipyard"
	temporalClaim   = "temporal-claim"

	// temporalSystemCluster runs the system instance (#Cluster.temporal,
	// clusters.cue), named temporalSystem, which serves no project, and
	// temporalPreviews is the platform's Temporal namespace there.
	temporalSystemCluster = "marina"
	temporalSystem        = "temporal-system"
	temporalPreviews      = "seabank-previews"
)

// temporalInstance is the name of cluster's Temporal, which its objects, its
// hosts, its clients and its audience are named after (Temporal.id,
// components/temporal.cue).
func temporalInstance(cluster string) string {
	if cluster == temporalSystemCluster {
		return temporalSystem
	}
	return "temporal"
}

// temporalObject is a rendered object, decoded as a map, with the file it is in.
type temporalObject struct {
	file string
	obj  map[string]any
}

func (o temporalObject) kind() string { return tstr(o.obj["kind"]) }
func (o temporalObject) name() string { return tstr(tdig(o.obj, "metadata", "name")) }

func tstr(v any) string {
	s, _ := v.(string)
	return s
}

// tdig follows keys through nested maps, and returns nil where one is missing.
func tdig(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

// readTemporalObjects decodes every object in the YAML files of dir as a map.
func readTemporalObjects(t *testing.T, dir string) []temporalObject {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var objects []temporalObject
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		for {
			var o map[string]any
			if err := dec.Decode(&o); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			if o != nil {
				objects = append(objects, temporalObject{file: path, obj: o})
			}
		}
	}
	return objects
}

// committedTemporalClaims are the claims the committed render's namespace Job
// makes on cluster, none when the cluster has no temporal component or no
// claim on it opts in.
func committedTemporalClaims(t *testing.T, cluster string) []string {
	t.Helper()
	dir := filepath.Join("..", "deploy", "clusters", cluster, "components", "temporal")
	if _, err := os.Stat(dir); err != nil {
		return nil
	}
	var claims []string
	for _, names := range namespaceJobs(t, readTemporalObjects(t, dir)) {
		claims = append(claims, names...)
	}
	return claims
}

// namespaceJobs are the namespace Jobs among the temporal component's objects,
// and the Temporal namespaces each makes, from its init containers' names,
// create-<namespace>-namespace.
func namespaceJobs(t *testing.T, objects []temporalObject) map[string][]string {
	t.Helper()
	jobs := map[string][]string{}
	for _, o := range objects {
		if o.kind() != "Job" || !strings.Contains(o.name(), "-namespaces-") {
			continue
		}
		var names []string
		inits, _ := tdig(o.obj, "spec", "template", "spec", "initContainers").([]any)
		for _, c := range inits {
			n := tstr(tdig(c, "name"))
			names = append(names, strings.TrimSuffix(strings.TrimPrefix(n, "create-"), "-namespace"))
		}
		jobs[o.name()] = names
	}
	return jobs
}

// checkNamespaceJob checks the one namespace Job of the temporal component
// makes exactly claims, sorted, and is the plain Job the component patches
// the chart's into: named for a hash, with no TTL, as the ServiceAccount the
// internal frontend admits, through the internal frontend, after the
// Deployments' wave. With no claims there is no Job.
func checkNamespaceJob(t *testing.T, cluster string, objects []temporalObject, claims []string) {
	t.Helper()
	id := temporalInstance(cluster)
	jobs := namespaceJobs(t, objects)
	if len(claims) == 0 {
		if len(jobs) > 0 {
			t.Errorf("%s: temporal has namespace Jobs %v, want none: no claim opts in", cluster, jobs)
		}
		return
	}
	if len(jobs) != 1 {
		t.Fatalf("%s: temporal has namespace Jobs %v, want one making %v", cluster, jobs, claims)
	}
	for _, o := range objects {
		if o.kind() != "Job" || jobs[o.name()] == nil {
			continue
		}
		if got := jobs[o.name()]; !slices.Equal(got, claims) {
			t.Errorf("%s: Job %s makes %v, want %v", cluster, o.name(), got, claims)
		}
		if !regexp.MustCompile(`^` + id + `-namespaces-[0-9a-f]{10}$`).MatchString(o.name()) {
			t.Errorf("%s: namespace Job is %s, want %s-namespaces-<hash>", cluster, o.name(), id)
		}
		if v := tdig(o.obj, "spec", "ttlSecondsAfterFinished"); v != nil {
			t.Errorf("%s: Job %s has ttlSecondsAfterFinished %v, want none", cluster, o.name(), v)
		}
		if v := tstr(tdig(o.obj, "spec", "template", "spec", "serviceAccountName")); v != id+"-namespaces" {
			t.Errorf("%s: Job %s runs as %q, want %s-namespaces", cluster, o.name(), v, id)
		}
		if v := tstr(tdig(o.obj, "metadata", "annotations", "argocd.argoproj.io/sync-wave")); v != "2" {
			t.Errorf("%s: Job %s is in wave %q, want 2, after the Deployments", cluster, o.name(), v)
		}
		if a := tdig(o.obj, "metadata", "annotations"); a != nil {
			for k := range a.(map[string]any) {
				if strings.HasPrefix(k, "helm.sh/") {
					t.Errorf("%s: Job %s has the Helm hook annotation %s", cluster, o.name(), k)
				}
			}
		}
		inits, _ := tdig(o.obj, "spec", "template", "spec", "initContainers").([]any)
		for _, c := range inits {
			for _, e := range tdig(c, "env").([]any) {
				if tstr(tdig(e, "name")) == "TEMPORAL_ADDRESS" && tstr(tdig(e, "value")) != id+"-internal-frontend:7236" {
					t.Errorf("%s: Job %s reaches %s, want the internal frontend", cluster, o.name(), tstr(tdig(e, "value")))
				}
			}
			args := fmt.Sprint(tdig(c, "args"))
			name := strings.TrimSuffix(strings.TrimPrefix(tstr(tdig(c, "name")), "create-"), "-namespace")
			if !strings.Contains(args, "namespace describe -n "+name+" || temporal operator namespace create -n "+name+" --retention 3d") {
				t.Errorf("%s: Job %s's container for %s runs %s, want describe or create with retention 3d", cluster, o.name(), name, args)
			}
		}
	}
}

// temporalPieces are the names of what an opted-in claim renders for Temporal
// in its platform Application, by kind (README.md, A claim opts in to
// Temporal).
func temporalPieces(claim string) map[string][]string {
	return map[string][]string{
		"GroupAttribute": {
			claim + "-temporal-editor", claim + "-temporal-owner", claim + "-temporal-viewer",
			claim + "-temporal-workers-worker", claim + "-temporal-workers-write",
		},
		"Client":          {"temporal-worker-" + claim},
		"Group":           {claim + "-temporal-workers"},
		"GroupMembership": {claim + "-temporal-workers"},
		"SecretStore":     {"temporal-worker"},
		"ExternalSecret":  {claim + "-temporal-token", "temporal-worker-" + claim + "-webhook"},
		"Webhook":         {claim + "-temporal-token"},
		"ConfigMap":       {"temporal"},
	}
}

// checkClaimTemporal checks a claim's platform objects have every piece of the
// opt-in, with the values the README names, or, where it does not opt in,
// none of them, and that the claim's ReferenceGrant lets GroupAttribute name
// the Instance whether or not it opts in.
func checkClaimTemporal(t *testing.T, cluster, claim string, objects []temporalObject, optedIn bool) {
	t.Helper()
	want := temporalPieces(claim)
	found := map[string][]string{}
	grantsAttribute := false
	for _, o := range objects {
		k := o.kind()
		if names, ok := want[k]; ok && slices.Contains(names, o.name()) {
			found[k] = append(found[k], o.name())
		}
		if k == "ReferenceGrant" && o.name() == "project-"+claim {
			from, _ := tdig(o.obj, "spec", "from").([]any)
			for _, f := range from {
				grantsAttribute = grantsAttribute || tstr(tdig(f, "kind")) == "GroupAttribute"
			}
		}
		if !optedIn {
			continue
		}
		switch {
		case k == "GroupAttribute" && slices.Contains(want[k], o.name()):
			role := strings.TrimPrefix(o.name(), claim+"-temporal-")
			value := map[string]string{
				"owner": claim + ":admin", "editor": claim + ":write", "viewer": claim + ":read",
				"workers-worker": claim + ":worker", "workers-write": claim + ":write",
			}[role]
			group := claim + "-roles-" + role
			if strings.HasPrefix(role, "workers-") {
				group = claim + "-temporal-workers"
			}
			if got := tstr(tdig(o.obj, "spec", "value")); got != value {
				t.Errorf("%s/%s: GroupAttribute %s value %q, want %q", cluster, claim, o.name(), got, value)
			}
			if got := tstr(tdig(o.obj, "spec", "key")); got != "temporal-permissions" {
				t.Errorf("%s/%s: GroupAttribute %s key %q, want temporal-permissions", cluster, claim, o.name(), got)
			}
			if got := tstr(tdig(o.obj, "spec", "groupRef", "name")); got != group {
				t.Errorf("%s/%s: GroupAttribute %s names group %q, want %q", cluster, claim, o.name(), got, group)
			}
		case k == "Client" && o.name() == "temporal-worker-"+claim:
			spec := tdig(o.obj, "spec")
			for field, want := range map[string]any{
				"type": "confidential", "serviceAccounts": true, "fullScopeAllowed": false,
				"accessTokenLifespan": "15m", "clientId": "temporal-worker-" + claim, "standardFlow": false,
			} {
				if got := tdig(spec, field); got != want {
					t.Errorf("%s/%s: Client %s %s is %v, want %v", cluster, claim, o.name(), field, got, want)
				}
			}
			if got := fmt.Sprint(tdig(spec, "audiences")); got != "[temporal]" {
				t.Errorf("%s/%s: Client %s audiences %s, want [temporal]", cluster, claim, o.name(), got)
			}
			if got := fmt.Sprint(tdig(spec, "userAttributeClaims")); got != "[map[aggregate:true attribute:temporal-permissions claim:permissions multivalued:true]]" {
				t.Errorf("%s/%s: Client %s userAttributeClaims %s", cluster, claim, o.name(), got)
			}
		case k == "Group" && o.name() == claim+"-temporal-workers":
			if got := tstr(tdig(o.obj, "spec", "path")); got != "projects/"+claim+"/temporal/workers" {
				t.Errorf("%s/%s: Group %s path %q", cluster, claim, o.name(), got)
			}
		case k == "GroupMembership" && o.name() == claim+"-temporal-workers":
			if got := fmt.Sprint(tdig(o.obj, "spec", "serviceAccountMembers")); got != "[map[clientRef:map[name:temporal-worker-"+claim+"]]]" {
				t.Errorf("%s/%s: GroupMembership %s serviceAccountMembers %s", cluster, claim, o.name(), got)
			}
		case k == "Webhook":
			spec := tdig(o.obj, "spec")
			if got := tstr(tdig(spec, "url")); !strings.HasSuffix(got, "/realms/default/protocol/openid-connect/token") {
				t.Errorf("%s/%s: Webhook url %q, want the realm's token endpoint", cluster, claim, got)
			}
			if got := tstr(tdig(spec, "body")); !strings.Contains(got, "grant_type=client_credentials&client_id=temporal-worker-"+claim+"&") {
				t.Errorf("%s/%s: Webhook body %q, want the client credentials grant", cluster, claim, got)
			}
			if got := fmt.Sprint(tdig(spec, "caProvider")); got != "map[key:ca.crt name:private-ca type:ConfigMap]" {
				t.Errorf("%s/%s: Webhook caProvider %s, want trust-manager's private-ca", cluster, claim, got)
			}
			secrets, _ := tdig(spec, "secrets").([]any)
			if len(secrets) != 1 {
				t.Errorf("%s/%s: Webhook has secrets %v, want one", cluster, claim, secrets)
			} else if got := tstr(tdig(secrets[0], "secretRef", "name")); got != "temporal-worker-"+claim+"-webhook" {
				t.Errorf("%s/%s: Webhook reads %q, want the labelled copy", cluster, claim, got)
			}
		case k == "ExternalSecret" && o.name() == claim+"-temporal-token":
			if got := tstr(tdig(o.obj, "spec", "refreshInterval")); got != "5m" {
				t.Errorf("%s/%s: token refreshInterval %q, want 5m", cluster, claim, got)
			}
			if got := tstr(tdig(o.obj, "spec", "target", "template", "data", "token")); got != "{{ .access_token }}" {
				t.Errorf("%s/%s: token template %q", cluster, claim, got)
			}
		case k == "ExternalSecret" && o.name() == "temporal-worker-"+claim+"-webhook":
			if got := tstr(tdig(o.obj, "spec", "target", "template", "metadata", "labels", "external-secrets.io/type")); got != "webhook" {
				t.Errorf("%s/%s: the client secret's copy is labelled %q, want webhook", cluster, claim, got)
			}
		case k == "ConfigMap" && o.name() == "temporal":
			for key, want := range map[string]string{
				"namespace":   claim,
				"address":     "temporal-grpc." + cluster + ".bank.internal:443",
				"ui":          "https://temporal." + cluster + ".bank.internal/namespaces/" + claim + "/workflows",
				"connection":  "temporal",
				"tokenSecret": claim + "-temporal-token",
				"tokenKey":    "token",
				"caConfigMap": "private-ca",
				"caKey":       "ca.crt",
			} {
				if got := tstr(tdig(o.obj, "data", key)); got != want {
					t.Errorf("%s/%s: ConfigMap temporal %s is %q, want %q", cluster, claim, key, got, want)
				}
			}
		}
	}
	for k, names := range want {
		slices.Sort(found[k])
		w := slices.Clone(names)
		slices.Sort(w)
		switch {
		case optedIn && !slices.Equal(found[k], w):
			t.Errorf("%s/%s: %s %v, want %v", cluster, claim, k, found[k], w)
		case !optedIn && len(found[k]) > 0:
			t.Errorf("%s/%s: does not opt in to Temporal, but renders %s %v", cluster, claim, k, found[k])
		}
	}
	if !grantsAttribute {
		t.Errorf("%s/%s: ReferenceGrant does not let GroupAttribute name the Instance; every claim's must, so that opting out can remove the values", cluster, claim)
	}
}

// TestClaimTemporalRender checks the committed tree: on every cluster, each
// claim has every piece of the Temporal opt-in or none, and the temporal
// component's namespace Job makes exactly the namespaces of the claims that
// have them, or there is no Job where none does.
func TestClaimTemporalRender(t *testing.T) {
	clusters, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range clusters {
		cluster := filepath.Base(dir)
		projects, err := filepath.Glob(filepath.Join(dir, "components", "project-*"))
		if err != nil {
			t.Fatal(err)
		}
		var opted []string
		for _, p := range projects {
			claim := strings.TrimPrefix(filepath.Base(p), "project-")
			objects := readTemporalObjects(t, p)
			in := slices.ContainsFunc(objects, func(o temporalObject) bool {
				return o.kind() == "ConfigMap" && o.name() == "temporal" && tstr(tdig(o.obj, "metadata", "namespace")) == claim
			})
			checkClaimTemporal(t, cluster, claim, objects, in)
			if in {
				opted = append(opted, claim)
			}
		}
		temporal := filepath.Join(dir, "components", "temporal")
		if _, err := os.Stat(temporal); err != nil {
			if len(opted) > 0 {
				t.Errorf("%s: claims %v opt in to Temporal, but the cluster has no temporal component", cluster, opted)
			}
			continue
		}
		// The platform's workers' namespaces too (Temporal.platform): the
		// render worker's, named for its Kubernetes namespace, which holds
		// its workers' Client, temporal-worker-<namespace>. The hook's
		// namespace beside it holds a client on the worker's Temporal
		// namespace, not a Temporal namespace of its own.
		if worker := filepath.Join(dir, "components", "render-worker"); dirExists(worker) {
			for _, o := range readTemporalObjects(t, worker) {
				ns := tstr(tdig(o.obj, "metadata", "namespace"))
				if o.kind() == "Client" && o.name() == "temporal-worker-"+ns {
					opted = append(opted, ns)
				}
			}
		}
		// The system instance serves no claim, and makes the namespace of
		// the platform's workflows.
		if cluster == temporalSystemCluster {
			if len(opted) > 0 {
				t.Errorf("%s: claims %v opt in to the system instance, which serves no project", cluster, opted)
			}
			opted = append(opted, temporalPreviews)
		}
		slices.Sort(opted)
		checkNamespaceJob(t, cluster, readTemporalObjects(t, temporal), opted)
	}
}

// temporalTestClaim is the test's claim named name on cluster, which opts in to
// Temporal or does not.
func temporalTestClaim(name, cluster string, optIn bool) string {
	field := ""
	if optIn {
		field = "temporal: true"
	}
	return `package projects

projects: "` + name + `": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "` + cluster + `"
	owners: "temporal-owner@bank.internal": _
	` + field + `
}
`
}

// TestClaimTemporal renders a claim that opts in to Temporal, and one that
// does not, on shipyard, in a copy of the module: the opted-in claim's
// platform Application has every piece (checkClaimTemporal) and the temporal
// component's namespace Job makes its namespace (checkNamespaceJob); the other
// has none, and temporal renders no namespace Job, as it does for the
// committed tree, where no claim opts in. A claim that opts in on treasury,
// which does not take temporal, and one on shipyard whose name is too long for
// the Job's container, fail cue vet and the claim's render with the claim and
// what is wrong in the message (claimTemporal, collections.cue). A claim named
// temporal-system, whose admin role would be Temporal's over the whole server,
// fails the render as a reserved name (Projects.reserved).
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does, for the
// same reasons.
func TestClaimTemporal(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	const prefix = `opts in to Temporal, which needs temporal on each of its clusters and a name of at most 46 characters: `
	long := "temporal-" + strings.Repeat("x", 38) // 47 characters
	for _, tc := range []struct {
		name, claim, cluster string
		optIn, renderOnly    bool
		message              string
	}{
		{name: "opted in on shipyard", claim: temporalClaim, cluster: temporalCluster, optIn: true},
		{name: "not opted in on shipyard", claim: temporalClaim, cluster: temporalCluster},
		{name: "opted in on treasury", claim: temporalClaim, cluster: "treasury", optIn: true,
			message: "claim " + temporalClaim + " " + prefix + `cluster treasury does not take temporal (clusters.cue, projects/)`},
		{name: "opted in on marina, the system instance", claim: temporalClaim, cluster: temporalSystemCluster, optIn: true,
			message: "claim " + temporalClaim + " " + prefix + `cluster marina runs the system Temporal instance, which serves no project (clusters.cue, projects/)`},
		{name: "not opted in on marina", claim: temporalClaim, cluster: temporalSystemCluster},
		{name: "not opted in on treasury", claim: temporalClaim, cluster: "treasury"},
		{name: "name too long", claim: long, cluster: temporalCluster, optIn: true,
			message: "claim " + long + " " + prefix + `its name is 47 characters (clusters.cue, projects/)`},
		// temporal-system is reserved (Projects.reserved), which the render
		// of the claim's component reports and cue vet does not.
		{name: "temporal-system", claim: "temporal-system", cluster: temporalCluster, optIn: true, renderOnly: true,
			message: `invalid value "temporal-system" (out of bound !="temporal-system")`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := module(t, map[string]string{
				filepath.Join("projects", "temporal-claim.cue"): temporalTestClaim(tc.claim, tc.cluster, tc.optIn),
				testPeopleFile: testPerson("temporal-owner@bank.internal"),
			})
			fails := tc.message != ""
			for _, args := range [][]string{
				{"cue", "vet", "."},
				{"holos", "render", "component", "./components/project",
					"-t", "project=" + tc.claim, "-t", "clusterName=" + tc.cluster,
					"-t", "holos_component_name=project-" + tc.claim, "--write-to", "rendered"},
			} {
				got, err := run(dir, args...)
				command := strings.Join(args[:min(len(args), 4)], " ")
				if tc.renderOnly && args[0] == "cue" {
					if err != nil {
						t.Errorf("%s: %v:\n%s", command, err, got)
					}
					continue
				}
				switch {
				case fails && err == nil:
					t.Errorf("%s: passed, want it to fail with %q", command, tc.message)
				case fails && !strings.Contains(got, tc.message):
					t.Errorf("%s: failed without %q:\n%s", command, tc.message, got)
				case !fails && err != nil:
					t.Fatalf("%s: %v:\n%s", command, err, got)
				}
			}
			if fails {
				return
			}
			base := filepath.Join(dir, "rendered", "clusters", tc.cluster, "components")
			claimObjects := readTemporalObjects(t, filepath.Join(base, "project-"+tc.claim))
			checkClaimTemporal(t, tc.cluster, tc.claim, claimObjects, tc.optIn)
			// shipyard takes the worker controller, so the claim that opts
			// in there has its Connection (checkClaimConnection).
			if tc.optIn {
				checkClaimConnection(t, tc.cluster, tc.claim, claimObjects, tc.cluster == temporalCluster)
			}
			if tc.cluster != temporalCluster {
				return
			}
			args := []string{"holos", "render", "component", "./components/temporal",
				"-t", "clusterName=" + tc.cluster, "-t", "holos_component_name=temporal", "--write-to", "rendered"}
			if got, err := run(dir, args...); err != nil {
				t.Fatalf("%s: %v:\n%s", strings.Join(args, " "), err, got)
			}
			// The Job makes the committed claims that opt in on the
			// cluster, such as temporal-smoke on shipyard, and the test's
			// claim when it opts in.
			claims := committedTemporalClaims(t, tc.cluster)
			if tc.optIn && !slices.Contains(claims, tc.claim) {
				claims = append(claims, tc.claim)
			}
			slices.Sort(claims)
			checkNamespaceJob(t, tc.cluster, readTemporalObjects(t, filepath.Join(base, "temporal")), claims)
		})
	}
}

// TestTemporalSystemInstance checks the committed system instance: its tokens'
// audience and permissions attribute are its own, on the server, on both
// clients and on the platform's worker; the public frontend admits the
// gateway, the web UI and the server's own services alone; and the platform's
// owners read it, and nobody else holds a permission but the worker.
func TestTemporalSystemInstance(t *testing.T) {
	components := filepath.Join("..", "deploy", "clusters", temporalSystemCluster, "components")
	objects := readTemporalObjects(t, filepath.Join(components, "temporal"))
	objects = append(objects, readTemporalObjects(t, filepath.Join(components, twcComponent))...)
	const attribute = temporalSystem + "-permissions"
	clients, server := []string{}, false
	values := map[string]string{}
	for _, o := range objects {
		switch {
		case o.kind() == "Client":
			clients = append(clients, o.name())
			if got := fmt.Sprint(tdig(o.obj, "spec", "audiences")); got != "["+temporalSystem+"]" {
				t.Errorf("Client %s audiences %s, want [%s]", o.name(), got, temporalSystem)
			}
			if got := fmt.Sprint(tdig(o.obj, "spec", "userAttributeClaims")); !strings.Contains(got, "attribute:"+attribute+" ") {
				t.Errorf("Client %s userAttributeClaims %s, want the attribute %s", o.name(), got, attribute)
			}
		case o.kind() == "GroupAttribute":
			if got := tstr(tdig(o.obj, "spec", "key")); got != attribute {
				t.Errorf("GroupAttribute %s key %q, want %s", o.name(), got, attribute)
			}
			values[tstr(tdig(o.obj, "spec", "value"))] = tstr(tdig(o.obj, "spec", "groupRef", "name"))
		case o.kind() == "ConfigMap" && o.name() == temporalSystem+"-config":
			server = strings.Contains(fmt.Sprint(o.obj["data"]), "audience: "+temporalSystem+"\n")
		case o.kind() == "AuthorizationPolicy" && o.name() == temporalSystem+"-frontend":
			rules, _ := tdig(o.obj, "spec", "rules").([]any)
			for _, r := range rules {
				from, _ := tdig(r, "from").([]any)
				if len(from) == 0 {
					t.Errorf("AuthorizationPolicy %s has a rule that admits every pod", o.name())
				}
				for _, f := range from {
					for _, p := range strs(tdig(f, "source", "principals")) {
						if !strings.Contains(p, "/ns/"+temporalSystem+"/sa/") && !strings.Contains(p, "/ns/istio-ingress/sa/") {
							t.Errorf("AuthorizationPolicy %s admits %s", o.name(), p)
						}
					}
				}
			}
		}
	}
	slices.Sort(clients)
	if want := []string{temporalSystem, temporalSystem + "-ui", "temporal-worker-" + temporalPreviews}; !slices.Equal(clients, want) {
		t.Errorf("Clients %v, want %v", clients, want)
	}
	if !server {
		t.Errorf("the server's configuration does not check the audience %s", temporalSystem)
	}
	want := map[string]string{
		"temporal-system:read":       "platform-owners",
		temporalPreviews + ":worker": temporalPreviews + "-temporal-workers",
		temporalPreviews + ":write":  temporalPreviews + "-temporal-workers",
	}
	if fmt.Sprint(values) != fmt.Sprint(want) {
		t.Errorf("permissions %v, want %v", values, want)
	}
}

func dirExists(dir string) bool {
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}
