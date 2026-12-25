package rendertest

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	harnessDomain = "harnesses.holos.run/"
	harnessGuard  = "kagent-harness-guard"
	harnessDigest = "@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

// acmeHarness is a new harness, plugged in by one entry.
const acmeHarness = `package holos

Harnesses: entries: acme: {
	type:  "byo"
	image: "registry.example.com/acme` + harnessDigest + `"
	command: ["/acme"]
	modelFormats: ["openai"]
	approval: false
	toolList: false
	memory:   false
	projects: ["tax-assistant"]
}
`

// needsCue skips a test on a machine with no cue, such as the Go job's
// runner. The Render tests job sets toolsVar, which makes it a failure.
func needsCue(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("cue"); err != nil {
		if os.Getenv(toolsVar) == "1" {
			t.Fatalf("%s=1 but cue is not on PATH", toolsVar)
		}
		t.Skip("cue is not on PATH")
	}
}

// harnessRender is what a module renders of the list: each claim's Harnesses,
// and the guard's expressions, on marina.
func harnessRender(t *testing.T, files map[string]string) (map[string]map[string]map[string]any, map[string]any) {
	t.Helper()
	dir := module(t, files)
	var harnesses map[string]map[string]map[string]any
	var guard map[string]any
	for expr, into := range map[string]any{
		"Kagent.harnesses": &harnesses,
		fmt.Sprintf("_Resources.ValidatingAdmissionPolicy[%q]", harnessGuard): &guard,
	} {
		out, err := run(dir, "cue", "export", "-t", "clusterName=marina", "-e", expr, "./components/kagent", "--out", "json")
		if err != nil {
			t.Fatalf("%s: %v\n%s", expr, err, out)
		}
		if err := json.Unmarshal([]byte(out), into); err != nil {
			t.Fatal(err)
		}
	}
	return harnesses, guard
}

// TestHarnessEntry plugs in a harness by one entry and checks that nothing
// else has to change: the claim gets its Harness, and the guard knows its
// name. The tests here do not hold the whole list, so an entry of the
// platform's own changes no test either.
func TestHarnessEntry(t *testing.T) {
	needsCue(t)
	harnesses, guard := harnessRender(t, map[string]string{"zz_harness.cue": acmeHarness})
	claim := harnesses["tax-assistant"]
	for _, name := range []string{"acme", "claude", "kagent"} {
		if claim[name] == nil {
			t.Fatalf("tax-assistant gets the harnesses %v, and not %s", slices.Sorted(maps.Keys(claim)), name)
		}
	}
	acme := claim["acme"]
	// Its agents send their metrics and traces, as those of every entry.
	env := field(claim["kagent"], "spec", "env")
	if env == nil {
		t.Error("the harness kagent has no environment for metrics and traces")
	}
	want := map[string]any{
		"env":      env,
		"byo":      map[string]any{},
		"workload": map[string]any{"image": "registry.example.com/acme" + harnessDigest, "command": []any{"/acme"}},
		"substrate": map[string]any{
			"workerPoolRef":  map[string]any{"name": "agents"},
			"snapshotPolicy": map[string]any{"location": "s3://substrate/tax-assistant/"},
		},
	}
	if mustJSON(t, acme["spec"]) != mustJSON(t, want) {
		t.Errorf("the entry renders the spec\n%s\nwant\n%s", mustJSON(t, acme["spec"]), mustJSON(t, want))
	}
	for key, want := range map[string]string{"approval": "false", "tool-list": "false", "memory": "false", "default": "false", "model-formats": "openai"} {
		if got := meta(acme)["annotations"].(map[string]any)[harnessDomain+key]; got != want {
			t.Errorf("the entry renders %s%s: %v, want %s", harnessDomain, key, got, want)
		}
	}
	if !strings.Contains(mustJSON(t, guard), `\"acme\"`) {
		t.Errorf("the guard does not hold the name acme: %s", mustJSON(t, guard))
	}

	// An entry for another project does not reach this one, and an entry that
	// is off reaches none and keeps its name.
	other := strings.Replace(acmeHarness, `["tax-assistant"]`, `["checkout"]`, 1)
	harnesses, guard = harnessRender(t, map[string]string{"zz_harness.cue": other + "\nHarnesses: entries: claude: enabled: false\n"})
	if claim = harnesses["tax-assistant"]; claim["kagent"] == nil || claim["acme"] != nil || claim["claude"] != nil {
		t.Errorf("tax-assistant gets the harnesses %v, want kagent, and neither acme nor claude", slices.Sorted(maps.Keys(claim)))
	}
	if !strings.Contains(mustJSON(t, guard), `\"claude\"`) {
		t.Error("the guard gives up the name of an entry that is off")
	}
}

// TestHarnessTelemetry checks that the agents of marina's harnesses send to the
// door for metrics and traces, and that the token which the policy puts on the
// request is one that the door takes. On a cluster without the door a harness has no
// environment, and there is no policy.
func TestHarnessTelemetry(t *testing.T) {
	const host = "opentelemetry-gateway.opentelemetry-collector.svc.cluster.local"
	kagent := committed(t, "kagent")
	policy := findKind(t, kagent, "EgressPolicy", "telemetry")
	want := []any{map[string]any{
		"origin": "http://" + host + ":4318",
		"authentication": map[string]any{
			"header": "Authorization", "prefix": "Bearer ",
			"actorJwt": map[string]any{"audiences": []any{host}},
		},
	}}
	if got := mustJSON(t, field(policy, "spec", "destinations")); got != mustJSON(t, want) {
		t.Errorf("the policy leads to %s, want %s", got, mustJSON(t, want))
	}
	if !strings.Contains(mustJSON(t, committed(t, telemetryGateway)), host) {
		t.Errorf("the door does not take the audience %s", host)
	}
	harnesses := 0
	for _, h := range ofKind(kagent, "Harness") {
		if meta(h)["namespace"] == "kagent" {
			continue
		}
		harnesses++
		env := map[string]string{}
		list, _ := field(h, "spec", "env").([]any)
		for _, e := range list {
			env[fmt.Sprint(field(e.(map[string]any), "name"))] = fmt.Sprint(field(e.(map[string]any), "value"))
		}
		if got, want := env, map[string]string{
			"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT":  "http://" + host + ":4318/v1/traces",
			"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT": "http://" + host + ":4318/v1/metrics",
			"OTEL_EXPORTER_OTLP_PROTOCOL":         "http/protobuf",
			"OTEL_EXPORTER_OTLP_HEADERS":          "Authorization=Bearer%20kagent-credential-injected",
		}; !maps.Equal(got, want) {
			t.Errorf("the harness %v has the environment %v, want %v", meta(h)["name"], got, want)
		}
	}
	if harnesses == 0 {
		t.Error("marina has no harness of a claim")
	}
}

// TestHarnessNoTelemetry is TestHarnessTelemetry on a cluster without the door.
func TestHarnessNoTelemetry(t *testing.T) {
	needsCue(t)
	clusters, err := os.ReadFile("../clusters.cue")
	if err != nil {
		t.Fatal(err)
	}
	without := regexp.MustCompile(`(?m)^\s*"opentelemetry-gateway",\n`).ReplaceAllString(string(clusters), "")
	if without == string(clusters) {
		t.Fatal("no cluster takes the door")
	}
	harnesses, _ := harnessRender(t, map[string]string{"clusters.cue": without})
	if harnesses["tax-assistant"]["kagent"] == nil || field(harnesses["tax-assistant"]["kagent"], "spec", "env") != nil {
		t.Errorf("without the door a harness is %s", mustJSON(t, harnesses["tax-assistant"]["kagent"]))
	}
}

// TestHarnessEntryRefused checks what an entry may not be.
func TestHarnessEntryRefused(t *testing.T) {
	needsCue(t)
	entry := func(name, fields string) string {
		return fmt.Sprintf("package holos\n\nHarnesses: entries: %q: {\n%s\n}\n", name, fields)
	}
	const can = "modelFormats: [\"openai\"]\napproval: false\ntoolList: false\nmemory: false\n"
	image := `image: "registry.example.com/acme` + harnessDigest + "\"\n"
	for _, tc := range []struct{ name, source, want string }{
		{"byo without an image", entry("acme", `type: "byo"`+"\n"+`command: ["/acme"]`+"\n"+can), "Harnesses.entries.acme.image"},
		{"byo without a command", entry("acme", `type: "byo"`+"\n"+image+can), "Harnesses.entries.acme.command"},
		{"an image without a digest", entry("acme", `type: "claude"`+"\n"+`image: "registry.example.com/acme:v1"`+"\n"+can), "Harnesses.entries.acme.image"},
		{"a type kagent does not have", entry("acme", `type: "other"`+"\n"+can), "Harnesses.entries.acme.type"},
		{"no word on approval", entry("acme", `type: "claude"`+"\n"+`modelFormats: ["openai"]`+"\ntoolList: false\nmemory: false"), "Harnesses.entries.acme.approval"},
		{"no word on the tool list", entry("acme", `type: "claude"`+"\n"+`modelFormats: ["openai"]`+"\napproval: false\nmemory: false"), "Harnesses.entries.acme.toolList"},
		{"no model format", entry("acme", `type: "claude"`+"\n"+"modelFormats: []\napproval: false\ntoolList: false\nmemory: false"), "Harnesses.entries.acme.modelFormats"},
		{"a second default", entry("acme", `type: "claude"`+"\ndefault: true\n"+can), "Harnesses._oneDefault"},
		{"a default that is off", entry("kagent", "enabled: false"), "Harnesses.entries.kagent.enabled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := run(module(t, map[string]string{"zz_harness.cue": tc.source}), "cue", "vet", "-c", ".")
			if err == nil {
				t.Fatal("cue vet passes")
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("cue vet does not name %s:\n%s", tc.want, out)
			}
		})
	}
}

// TestHarnessWarnings checks what the render warns of: an Agent in a claim's
// own manifests on a harness that the claim cannot use.
func TestHarnessWarnings(t *testing.T) {
	needsCue(t)
	agent := func(name, harness string) string {
		return fmt.Sprintf("apiVersion: api.kagent.dev/v1alpha3\nkind: Agent\nmetadata:\n  name: %s\nspec:\n  harnessRef:\n    name: %s\n", name, harness)
	}
	dir := module(t, map[string]string{
		"zz_harness.cue": acmeHarness + `
Harnesses: entries: claude: enabled: false
`,
		"projects/sample/zz-agents.yaml": strings.Join([]string{
			agent("fine", "kagent"), agent("off", "claude"), agent("gone", "old"), agent("other", "acme"), agent("own", "mine"),
			"apiVersion: api.kagent.dev/v1alpha3\nkind: Harness\nmetadata:\n  name: mine\nspec:\n  kagent: {}\n",
		}, "---\n"),
	})
	out, err := run(dir, "cue", "export", ".", "--out", "json", "-e", "Harnesses.warnings")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var got []string
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"Agent off names harness claude, which the platform has turned off",
		"Agent gone names harness old, which is not in the platform's list",
		"Agent other names harness acme, which the platform does not offer to sample",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d warnings, want %d:\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
	for i, w := range want {
		if !strings.Contains(got[i], w) || !strings.Contains(got[i], "projects/sample/zz-agents.yaml") {
			t.Errorf("warning %d is %q, want %q and the file", i, got[i], w)
		}
	}
	if out, err := run(dir, "cue", "vet", "."); err != nil {
		t.Errorf("a warning fails cue vet: %v\n%s", err, out)
	}
}

// harnessComparisons are the ways a source could tell one harness from
// another by its name or its type, given the names as an alternation: a
// comparison or a case with a quoted name on a line about harnesses, and a
// read of the field of one type of a Harness's spec.
func harnessComparisons(names string) []*regexp.Regexp {
	const about = `(?i:harness)`
	quoted := "\\\\?[\"'`](?:" + names + ")\\\\?[\"'`]"
	compared := `(?:(?:[=!]=|=~|\bin\b\s*[\[(]?|\bcase\b|\.(?:startsWith|endsWith|contains|matches|equals|includes)\(|(?:HasPrefix|HasSuffix|EqualFold|Contains)\([^)]*,)\s*(?:` + "\\\\?[\"'`][-a-z0-9]+\\\\?[\"'`]\\s*,\\s*)*" + quoted + `|` + quoted + `\s*(?:[=!]=|\bin\b))`
	return []*regexp.Regexp{
		regexp.MustCompile(about + `.*` + compared),
		regexp.MustCompile(compared + `.*` + about),
		regexp.MustCompile(`(?:has\([^)]*|harness\S*)\bspec\??\.\??(?:` + names + `)\b`),
	}
}

// TestNoHarnessByName fails when a rule, a policy or a page of ours tells one
// harness from another by its name or its type, so that a harness is plugged
// in by its entry alone (Harnesses, holos/harnesses.cue). What a rule needs to
// know of a harness is a field of the entry, and an annotation on the Harness.
//
// It reads each source file in git but the list itself, tests, documents, the
// render and vendored files, and each rendered policy that matches a kind of
// kagent's, where the list of names that harnessGuard generates is allowed.
func TestNoHarnessByName(t *testing.T) {
	needsCue(t)
	out, err := run("..", "cue", "export", ".", "--out", "json", "-e", "[for N, E in Harnesses.entries {[N, E.type]}]")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var pairs [][]string
	if err := json.Unmarshal([]byte(out), &pairs); err != nil {
		t.Fatal(err)
	}
	words := map[string]bool{"kagent": true, "claude": true, "codex": true, "byo": true}
	var names []string
	for _, p := range pairs {
		words[p[0]], words[p[1]] = true, true
		names = append(names, p[0])
	}
	slices.Sort(names)
	alternation := strings.Join(slices.Sorted(maps.Keys(words)), "|")
	comparisons := harnessComparisons(alternation)
	compares := func(line string) bool {
		return slices.ContainsFunc(comparisons, func(re *regexp.Regexp) bool { return re.MatchString(line) })
	}

	// A case is often on a line of its own, below the switch on the harness.
	harnessCase := regexp.MustCompile("^\\s*case\\b.*[\"'](?:" + alternation + ")[\"']")
	aboutHarness := regexp.MustCompile(`(?i)(?:switch|case)\b.*harness`)

	// What the test finds and what it leaves.
	for line, want := range map[string]bool{
		`expression: "object.spec.harnessRef.name == 'claude'"`:            true,
		`expression: "object.spec.harnessRef.name in ['kagent','claude']"`: true,
		`if harness.type != "byo" {`:                                       true,
		`expression: "!has(object.spec.codex)"`:                            true,
		`if (harness === "claude") {`:                                      true,
		`if "claude" == harness {`:                                         true,
		`image: Kagent.harnessImages.claude`:                               false,
		`if NAMESPACE == "kagent" {`:                                       false,
		`object.metadata.name in \(json.Marshal(Harnesses.names))`:         false,
	} {
		if compares(line) != want {
			t.Errorf("the search finds a comparison in %q: %v, want %v", line, !want, want)
		}
	}

	root := repoRoot(t)
	files, err := exec.Command("git", "-C", root, "ls-files", "-co", "--exclude-standard").Output()
	if err != nil {
		t.Fatal(err)
	}
	sources, skip := 0, regexp.MustCompile(`(^|/)(vendor|deploy|testdata|node_modules)/|_test\.go$|\.md$|^holos/harnesses\.cue$`)
	source := regexp.MustCompile(`\.(cue|go|js|mjs|ts|tsx|html|tmpl|gotmpl|sh|ya?ml|json|rego|py)$`)
	for _, f := range strings.Fields(string(files)) {
		if skip.MatchString(f) || !source.MatchString(f) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, f))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		sources++
		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			if compares(line) || (harnessCase.MatchString(line) && slices.ContainsFunc(lines[max(0, i-10):i], aboutHarness.MatchString)) {
				t.Errorf("%s:%d compares a harness by its name or type: %s\nRead a field of its entry (holos/harnesses.cue), or its annotation %s…, instead.", f, i+1, strings.TrimSpace(line), harnessDomain)
			}
		}
	}
	if sources < 100 {
		t.Errorf("read %d source files, too few to be the repository's", sources)
	}

	generated := mustJSON(t, names)
	quoted := regexp.MustCompile("['\"](?:" + alternation + ")['\"]")
	policies := 0
	for _, pattern := range []string{"*/components/*/validatingadmissionpolicy-*.yaml", "*/components/*/mutatingadmissionpolicy-*.yaml", "*/components/*/clusterpolicy-*.yaml"} {
		paths, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			spec := readYAMLMap(t, path)["spec"]
			if !strings.Contains(mustJSON(t, field(spec, "matchConstraints")), "api.kagent.dev") {
				continue
			}
			policies++
			// A Harness of a project's own is of the one type whose image is the
			// project's, whatever is in the list.
			own := strings.HasSuffix(path, "validatingadmissionpolicy-capability-agents-harnesses.api.kagent.dev.yaml")
			for _, list := range []string{"validations", "variables", "matchConditions", "mutations"} {
				rules, _ := field(spec, list).([]any)
				for _, r := range rules {
					expression, _ := field(r, "expression").(string)
					if own {
						expression = regexp.MustCompile(`["']byo["']`).ReplaceAllString(expression, "")
					}
					if word := quoted.FindString(strings.ReplaceAll(expression, generated, "")); word != "" {
						t.Errorf("%s compares with the harness %s: %s", path, word, expression)
					}
				}
			}
		}
	}
	if policies == 0 {
		t.Error("no rendered policy matches a kind of kagent's, and the harness guard does")
	}
}

// TestHarnessGuard loads marina's harness guard and kagent's own Harness
// definition into a real API server, and writes Harnesses as those who could:
// Argo CD for this component and for another Application, a project's owner,
// kagent's controller, which writes for its page, KRO, and the controllers that
// clean up.
func TestHarnessGuard(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)
	for _, o := range ofKind(committed(t, "kagent-crds"), "CustomResourceDefinition") {
		if meta(o)["name"] == "harnesses.api.kagent.dev" {
			s.create(o)
		}
	}
	waitFor(t, "Harness to be served", func() bool {
		code, _ := s.call("GET", "/apis/api.kagent.dev/v1alpha3/harnesses", nil, nil, false)
		return code == 200
	})
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "tax-assistant"}})
	kagent := committed(t, "kagent")
	for _, kind := range []string{"ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding"} {
		s.create(findKind(t, kagent, kind, harnessGuard))
	}

	const bindingPath = "/apis/admissionregistration.k8s.io/v1/validatingadmissionpolicybindings/" + harnessGuard
	const tracking = "argocd.argoproj.io/tracking-id"
	as := func(user string) identity { return identity{user: user, groups: []string{"system:authenticated"}} }
	argoCD, owner, page, kro, gc, namespaces := as(asArgoCD.user), as("oidc:dana.whitfield@bank.internal"),
		as("system:serviceaccount:kagent:kagent-controller"), as(asKRO.user), as(asGC.user),
		as("system:serviceaccount:kube-system:namespace-controller")
	tracked := func(o map[string]any, app string) map[string]any {
		o = copyObject(o)
		setAnnotation(o, tracking, fmt.Sprintf("%s:api.kagent.dev/Harness:tax-assistant/%v", app, meta(o)["name"]))
		return o
	}
	own := func(name string) map[string]any {
		o := copyObject(findKind(t, kagent, "Harness", "claude"))
		o["metadata"] = map[string]any{"name": name, "namespace": "tax-assistant"}
		return o
	}
	with := func(o map[string]any, key, value string) map[string]any {
		o = copyObject(o)
		setAnnotation(o, key, value)
		return o
	}
	platform := tracked(findKind(t, kagent, "Harness", "claude"), "kagent")

	waitFor(t, "the harness guard to hold", func() bool {
		code, _ := s.call("POST", objectPath(platform, false), platform, &owner, true)
		return code == 403
	})
	check := func(name string, id identity, method string, o map[string]any, dryRun bool, refuse string) {
		t.Helper()
		path, named := objectPath(o, method != "POST"), method != "POST"
		var body any = o
		if method == "DELETE" {
			body = nil
		} else if named {
			o = copyObject(o)
			meta(o)["resourceVersion"] = meta(s.get(o))["resourceVersion"]
			body = o
		}
		code, msg := s.call(method, path, body, &id, dryRun)
		switch {
		case refuse == "" && (code < 200 || code > 299):
			t.Errorf("%s: %d %s, want it admitted", name, code, msg)
		case refuse != "" && (code != 403 || !strings.Contains(msg, refuse)):
			t.Errorf("%s: %d %s, want it refused with %q", name, code, msg, refuse)
		}
	}
	const (
		platforms = "is the platform's, and"
		declares  = "only the platform may write"
		// The names of the list follow, which a test does not hold.
		taken = "is one of the platform's list of harnesses ("
	)

	// Every Harness of the render, as Argo CD writes it.
	for _, o := range ofKind(kagent, "Harness") {
		check(fmt.Sprintf("Argo CD makes the rendered %v", meta(o)["name"]), argoCD, "POST", tracked(o, "kagent"), false, "")
	}
	check("another Application makes a platform Harness", argoCD, "POST", tracked(with(own("mine"), harnessDomain+"approval", "true"), "sample"), true, declares)
	check("an Application whose name ends in kagent makes one", argoCD, "POST", tracked(with(own("mine"), harnessDomain+"approval", "true"), "team_kagent"), true, declares)

	// A project's Harness from before the entry, which the platform's sync
	// would leave the project's command in.
	before := copyObject(findKind(t, kagent, "Harness", "claude"))
	meta(before)["namespace"] = "earlier"
	delete(meta(before), "annotations")
	s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "earlier"}})
	if code, msg := s.call("DELETE", bindingPath, nil, nil, false); code != 200 {
		t.Fatalf("taking the guard's binding off: %d %s", code, msg)
	}
	waitFor(t, "the guard to let a project's Harness through", func() bool {
		code, _ := s.call("POST", objectPath(before, false), before, &owner, false)
		return code == 201
	})
	s.create(findKind(t, kagent, "ValidatingAdmissionPolicyBinding", harnessGuard))
	waitFor(t, "the harness guard to hold again", func() bool {
		code, _ := s.call("POST", objectPath(platform, false), own("codex"), &owner, true)
		return code == 403
	})
	over := tracked(findKind(t, kagent, "Harness", "claude"), "kagent")
	meta(over)["namespace"] = "earlier"
	check("Argo CD takes over a project's Harness", argoCD, "PUT", over, true, "Have the project delete it")
	check("the project changes it", owner, "PUT", with(before, "example.com/note", "x"), true, "")

	for who, id := range map[string]identity{"an owner": owner, "kagent's page": page, "KRO": kro} {
		check(who+" makes a Harness of the project's own", id, "POST", own("mine"), true, "")
		check(who+" declares approval on it", id, "POST", with(own("mine"), harnessDomain+"approval", "true"), true, declares)
		check(who+" takes a name of the list that is off", id, "POST", own("codex"), true, taken)
		changed := copyObject(platform)
		changed["spec"].(map[string]any)["workload"].(map[string]any)["image"] = "registry.example.com/mine" + harnessDigest
		check(who+" changes the image of the platform's", id, "PUT", changed, true, platforms)
		stripped := copyObject(platform)
		delete(meta(stripped), "annotations")
		check(who+" takes off its annotations", id, "PUT", stripped, true, platforms)
		check(who+" deletes it", id, "DELETE", platform, true, platforms)
	}
	check("another Application deletes and takes over the platform's", argoCD, "PUT", tracked(platform, "sample"), true, platforms)

	check("an owner makes their own Harness", owner, "POST", own("mine"), false, "")
	check("an owner declares approval on it later", owner, "PUT", with(own("mine"), harnessDomain+"approval", "true"), true, declares)
	check("an owner changes it", owner, "PUT", with(own("mine"), "example.com/note", "x"), true, "")
	check("an owner deletes it", owner, "DELETE", own("mine"), false, "")

	changed := copyObject(platform)
	setAnnotation(changed, harnessDomain+"approval", "false")
	check("Argo CD changes the platform's", argoCD, "PUT", changed, true, "")
	finalized := copyObject(platform)
	meta(finalized)["finalizers"] = []any{"example.com/x"}
	check("the garbage collector sets a finalizer", gc, "PUT", finalized, true, "")
	check("the garbage collector changes the spec", gc, "PUT", func() map[string]any {
		o := copyObject(platform)
		o["spec"].(map[string]any)["workload"].(map[string]any)["image"] = "registry.example.com/mine" + harnessDigest
		return o
	}(), true, platforms)
	check("the garbage collector deletes the platform's", gc, "DELETE", platform, true, "")
	check("the namespace controller deletes the platform's", namespaces, "DELETE", platform, true, "")
	check("Argo CD prunes the platform's", argoCD, "DELETE", platform, false, "")
}
