package rendertest

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The item agent's names, as components/product-item-agent has them for
// marina's binding, bindings/tax-assistant-item-agent.cue.
const (
	itemAgentClaim     = "tax-assistant"
	itemAgentComponent = "product-item-agent-" + itemAgentClaim
	itemAgentName      = itemAgentClaim + "-items"
	itemAgentReader    = "k8s-credential-provider-item-agent"
	itemAgentGitHub    = "item-agent-github"
	itemAgentModelKey  = "item-agent-anthropic"
	itemAgentPlatform  = "seabank-prj-platform"
	itemAgentToken     = "item-agent-github-" + itemAgentClaim
)

// envMap is a container's or a Harness's env, by name.
func envMap(v any) map[string]string {
	out := map[string]string{}
	for _, e := range v.([]any) {
		m := e.(map[string]any)
		out[m["name"].(string)] = m["value"].(string)
	}
	return out
}

// itemAgentPlaceholders are the Harness's env the egress gateway replaces
// once the GitHub App's token exists, and which GitHub refuses before.
var itemAgentPlaceholders = map[string]string{
	"GIT_CONFIG_COUNT":   "1",
	"GIT_CONFIG_KEY_0":   "http.https://github.com/.extraheader",
	"GIT_CONFIG_VALUE_0": "Authorization: Basic x",
	"GH_TOKEN":           "x",
}

// checkItemAgent checks what every render of the item agent's binding holds:
// the agent on the Harness claude with both EgressPolicies, the credential
// provider's Role on the product's two Secrets alone, the model key from
// item-agent-anthropic, and the prompt's clone, branch and pull request rules.
// With the GitHub App on (auth), each EgressPolicy puts its own prefix and key
// of item-agent-github on Authorization and the Harness sends the
// placeholders; with it off, neither policy authenticates, since kagent fails
// a policy whose Secret is missing, and the Harness sends no placeholder, since
// GitHub refuses a bad credential even for a public repository.
func checkItemAgent(t *testing.T, objs []map[string]any, auth bool) map[string]string {
	t.Helper()
	harness := findKind(t, objs, "Harness", "claude")
	env := envMap(field(harness, "spec", "env"))
	for name, want := range map[string]string{
		"REPO":        "holos-run/onyx-foss",
		"BASE_BRANCH": "holos",
		"DEVELOPER":   "priya-raman",
		"AGENT_NAME":  itemAgentClaim + "/" + itemAgentName,
	} {
		if env[name] != want {
			t.Errorf("the Harness's %s is %q; want %q", name, env[name], want)
		}
	}
	for name, want := range itemAgentPlaceholders {
		got, ok := env[name]
		switch {
		case auth && got != want:
			t.Errorf("the Harness's %s is %q; want %q", name, got, want)
		case !auth && ok:
			t.Errorf("the Harness sends %s=%q with the GitHub App off; want no placeholder", name, got)
		}
	}
	if n := len(field(harness, "spec", "env").([]any)); n > 20 {
		t.Errorf("the Harness sets %d env entries; want at most 20 of Substrate's 32", n)
	}
	if pool := field(harness, "spec", "substrate", "workerPoolRef", "name"); pool != "microvm" {
		t.Errorf("the Harness is on the pool %v; want microvm, the claim's class", pool)
	}

	agent := findKind(t, objs, "Agent", itemAgentName)
	if got := field(agent, "spec", "harnessRef", "name"); got != "claude" {
		t.Errorf("Agent %s runs on the Harness %v; want claude", itemAgentName, got)
	}
	var refs []string
	for _, r := range field(agent, "spec", "egressPolicyRefs").([]any) {
		refs = append(refs, r.(map[string]any)["name"].(string))
	}
	if want := []string{"github", "github-api"}; !slices.Equal(refs, want) {
		t.Errorf("Agent %s names the EgressPolicies %v; want %v", itemAgentName, refs, want)
	}

	for _, tc := range []struct{ name, origin, prefix, key string }{
		{"github", "https://github.com:443", "Basic ", "authorization"},
		{"github-api", "https://api.github.com:443", "Bearer ", "token"},
	} {
		dests := field(findKind(t, objs, "EgressPolicy", tc.name), "spec", "destinations").([]any)
		if len(dests) != 1 {
			t.Errorf("EgressPolicy %s has %d destinations; want 1", tc.name, len(dests))
			continue
		}
		d := dests[0].(map[string]any)
		want := map[string]any{"origin": tc.origin}
		if auth {
			want["authentication"] = map[string]any{
				"header":       "Authorization",
				"prefix":       tc.prefix,
				"secretKeyRef": map[string]any{"name": itemAgentGitHub, "key": tc.key},
			}
		}
		if !reflect.DeepEqual(d, want) {
			t.Errorf("EgressPolicy %s is %v; want %v", tc.name, d, want)
		}
	}

	role := findKind(t, objs, "Role", itemAgentReader)
	rules := role["rules"].([]any)
	if len(rules) != 1 {
		t.Fatalf("Role %s has %d rules; want 1", itemAgentReader, len(rules))
	}
	rule := rules[0].(map[string]any)
	if got, want := strs(rule["resourceNames"]), []string{itemAgentGitHub, itemAgentModelKey}; !slices.Equal(got, want) {
		t.Errorf("Role %s may read the Secrets %v; want %v and no others", itemAgentReader, got, want)
	}
	if got := strs(rule["verbs"]); !slices.Equal(got, []string{"get"}) {
		t.Errorf("Role %s may %v; want get alone", itemAgentReader, got)
	}

	if got := field(findKind(t, objs, "ModelConfig", itemAgentName), "spec", "apiKeySecret"); got != itemAgentModelKey {
		t.Errorf("ModelConfig %s reads its key from %v; want %s", itemAgentName, got, itemAgentModelKey)
	}

	prompt, _ := field(findKind(t, objs, "AgentTemplate", itemAgentName), "spec", "systemPrompt").(string)
	for _, want := range []string{
		`git clone --filter=blob:none --branch "$BASE_BRANCH"`,
		`switch -c "agent/<item-slug>"`,
		"Never name a branch holos-*",
		`gh pr create --repo "$REPO" --base "$BASE_BRANCH"`,
		"Developer: $DEVELOPER",
		"Opened by Claude in kagent, agent $AGENT_NAME, acting for $DEVELOPER",
		"If ITEM_RUN_MODE is stop, stop after one item",
		"there is no planboard command",
		"$PLANBOARD_ROOT/$PLANBOARD_PROJECT/items/<item-slug>.md",
		"started_by: $AGENT_NAME",
		"set status: blocked and append a ## Decision section",
		"set status: done, completed:",
		"Make each step its own commit",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt does not say %q", want)
		}
	}
	for _, refused := range []string{"planboard api", "planboard query"} {
		if strings.Contains(prompt, refused) {
			t.Errorf("the prompt runs %q; the board is plain markdown with no planboard command", refused)
		}
	}
	return env
}

// TestItemAgent checks marina's committed binding of the item agent, whose
// GitHub App is on: checkItemAgent's objects with authentication, the run mode
// stop, the demo's planning root, and the App's token (checkItemAgentToken).
// Nothing is outside the claim's namespace but the pool in ate-workers and the
// token's generator, ExternalSecret and store Role in the management
// namespace.
func TestItemAgent(t *testing.T) {
	objs := committed(t, itemAgentComponent)
	env := checkItemAgent(t, objs, true)
	if env["ITEM_RUN_MODE"] != "stop" {
		t.Errorf("ITEM_RUN_MODE is %q; want stop", env["ITEM_RUN_MODE"])
	}
	checkItemAgentBoard(t, env)
	checkItemAgentToken(t, objs)
	for _, o := range objs {
		ns := field(o, "metadata", "namespace")
		switch {
		case ns == itemAgentClaim:
		case o["kind"] == "WorkerPool" && ns == "ate-workers":
		case ns == itemAgentPlatform && slices.Contains([]string{"GithubAccessToken", "ExternalSecret", "Role", "RoleBinding"}, o["kind"].(string)):
		default:
			t.Errorf("%s %v is in the namespace %v; want the claim's, the pool in ate-workers, or the token in %s", o["kind"], field(o, "metadata", "name"), ns, itemAgentPlatform)
		}
	}
}

// checkItemAgentToken checks the GitHub App's token, which the render holds
// with githubApp.enabled: minted in the platform's management namespace,
// beside the App's Secret, for the fork and the board alone and the four
// permissions alone, every 30 minutes, into the two keys the EgressPolicies
// read; and copied into the claim's namespace through a store whose Role, in
// the management namespace, may get that one Secret.
func checkItemAgentToken(t *testing.T, objs []map[string]any) {
	t.Helper()
	gen := findKind(t, objs, "GithubAccessToken", itemAgentToken)
	if ns := field(gen, "metadata", "namespace"); ns != itemAgentPlatform {
		t.Errorf("the generator is in %v; want %s, beside the App's Secret", ns, itemAgentPlatform)
	}
	for _, path := range [][]string{
		{"spec", "appIDRef", "name"},
		{"spec", "installIDRef", "name"},
		{"spec", "auth", "privateKey", "secretRef", "name"},
	} {
		if got := field(gen, path...); got != "item-agent-github-app" {
			t.Errorf("the generator's %s is %v; want item-agent-github-app", strings.Join(path, "."), got)
		}
	}
	if got, want := strs(field(gen, "spec", "repositories")), []string{"onyx-foss", "onyx-demo-board"}; !slices.Equal(got, want) {
		t.Errorf("the token's repositories are %v; want %v", got, want)
	}
	wantPerms := map[string]any{"contents": "write", "pull_requests": "write", "issues": "write", "metadata": "read"}
	if got := field(gen, "spec", "permissions"); !reflect.DeepEqual(got, wantPerms) {
		t.Errorf("the token's permissions are %v; want %v", got, wantPerms)
	}

	mint := findKind(t, objs, "ExternalSecret", itemAgentToken)
	if ns := field(mint, "metadata", "namespace"); ns != itemAgentPlatform {
		t.Errorf("the token's ExternalSecret is in %v; want %s", ns, itemAgentPlatform)
	}
	if got := field(mint, "spec", "refreshInterval"); got != "30m" {
		t.Errorf("the token is minted every %v; want 30m", got)
	}
	data, _ := field(mint, "spec", "target", "template", "data").(map[string]any)
	if !strings.Contains(data["authorization"].(string), `"x-access-token:%s" .token | b64enc`) || data["token"] != "{{ .token }}" {
		t.Errorf("the token's template is %v; want authorization as git's Basic credential and token as itself", data)
	}

	cp := findKind(t, objs, "ExternalSecret", itemAgentGitHub)
	if ns := field(cp, "metadata", "namespace"); ns != itemAgentClaim {
		t.Errorf("the token's copy is in %v; want %s", ns, itemAgentClaim)
	}
	if got := field(cp, "spec", "secretStoreRef", "name"); got != itemAgentGitHub {
		t.Errorf("the copy reads the store %v; want %s", got, itemAgentGitHub)
	}
	store := findKind(t, objs, "SecretStore", itemAgentGitHub)
	if got := field(store, "spec", "provider", "kubernetes", "remoteNamespace"); got != itemAgentPlatform {
		t.Errorf("the store reads %v; want %s", got, itemAgentPlatform)
	}
	reader := findKind(t, objs, "Role", itemAgentClaim+"-item-agent-github-reader")
	if ns := field(reader, "metadata", "namespace"); ns != itemAgentPlatform {
		t.Errorf("the store's Role is in %v; want %s", ns, itemAgentPlatform)
	}
	if got := strs(reader["rules"].([]any)[0].(map[string]any)["resourceNames"]); !slices.Equal(got, []string{itemAgentToken}) {
		t.Errorf("the store may read %v; want %s alone, never the App's Secret", got, itemAgentToken)
	}
}

// checkItemAgentBoard checks the planning root the Harness names, which both
// marina's binding and the test's set: Onyx_Demo_Changes at the top of
// holos-run/onyx-demo-board, on main, with no planboard user, since the agent
// runs no planboard command.
func checkItemAgentBoard(t *testing.T, env map[string]string) {
	t.Helper()
	for name, want := range map[string]string{
		"PLANBOARD_REPO_URL": "https://github.com/holos-run/onyx-demo-board",
		"PLANBOARD_REF":      "main",
		"PLANBOARD_ROOT":     "/data/workspace/board",
		"PLANBOARD_PROJECT":  "Onyx_Demo_Changes",
	} {
		if env[name] != want {
			t.Errorf("the Harness's %s is %q; want %q", name, env[name], want)
		}
	}
	if got, ok := env["PLANBOARD_USER"]; ok {
		t.Errorf("the Harness sets PLANBOARD_USER=%q; want none, with no planboard command", got)
	}
}

// itemAgentBinding is marina's binding in the run mode continue, with
// developer as the developer and the GitHub App on or off.
func itemAgentBinding(developer string, app bool) string {
	return `package bindings

bindings: "tax-assistant-item-agent": {
	project: "tax-assistant"
	productRefs: [{name: "item-agent"}]
	values: "item-agent": {
		developer: "` + developer + `"
		mode:      "continue"
		githubApp: enabled: ` + strconv.FormatBool(app) + `
		planboard: {repo: "holos-run/onyx-demo-board", root: ".", project: "Onyx_Demo_Changes"}
	}
}
`
}

// TestItemAgentGitHubApp renders the item agent's binding in a copy of the
// module, as the committed binding does not: with the GitHub App off, neither
// EgressPolicy authenticates, the Harness sends no placeholder and nothing of
// the App's token renders; in the run mode continue, the Harness carries it
// beside the token (checkItemAgentToken). A developer who is none of the
// claim's owners or editors fails the render with a sentence, and so does a
// binding of Planboard to the same claim, which runs a Claude agent under the
// same names (claimClaudeAgents, collections.cue).
//
// It runs only with RENDERTEST_TOOLS=1, which CI's Render job sets.
func TestItemAgentGitHubApp(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	render := func(developer string, app bool, extra map[string]string) (string, string, error) {
		files := map[string]string{
			filepath.Join("bindings", "tax-assistant-item-agent.cue"): itemAgentBinding(developer, app),
		}
		for name, data := range extra {
			files[name] = data
		}
		dir := module(t, files)
		out, err := run(dir, "holos", "render", "component", "./components/product-item-agent",
			"-t", "project="+itemAgentClaim, "-t", "product=item-agent", "-t", "clusterName=marina",
			"-t", "holos_component_name="+itemAgentComponent, "--write-to", "rendered")
		return dir, out, err
	}

	objects := func(t *testing.T, app bool) []map[string]any {
		t.Helper()
		dir, out, err := render("priya-raman", app, nil)
		if err != nil {
			t.Fatalf("render: %v:\n%s", err, out)
		}
		return decodeAll(t, filepath.Join(dir, "rendered", "clusters", "marina", "components", itemAgentComponent))
	}

	t.Run("app off", func(t *testing.T) {
		objs := objects(t, false)
		checkItemAgentBoard(t, checkItemAgent(t, objs, false))
		for _, kind := range []string{"ExternalSecret", "GithubAccessToken", "SecretStore", "ServiceAccount"} {
			if got := ofKind(objs, kind); len(got) > 0 {
				t.Errorf("the render has %d %s with githubApp.enabled false; want none", len(got), kind)
			}
		}
	})

	t.Run("continue", func(t *testing.T) {
		objs := objects(t, true)
		env := checkItemAgent(t, objs, true)
		if env["ITEM_RUN_MODE"] != "continue" {
			t.Errorf("ITEM_RUN_MODE is %q; want continue", env["ITEM_RUN_MODE"])
		}
		checkItemAgentBoard(t, env)
		checkItemAgentToken(t, objs)
	})

	t.Run("a developer of no role", func(t *testing.T) {
		const message = "developer owen-brandt of the binding of item-agent to tax-assistant is none of the claim's owners or editors"
		_, out, err := render("owen-brandt", true, nil)
		if err == nil {
			t.Fatalf("render passed; want it to fail with %q", message)
		}
		if !strings.Contains(out, message) {
			t.Errorf("render failed without %q:\n%s", message, out)
		}
	})

	t.Run("beside planboard", func(t *testing.T) {
		const message = "claim tax-assistant binds item-agent and planboard, which each run a Claude agent on kagent under the same names in the claim's namespace"
		_, out, err := render("priya-raman", true, map[string]string{
			filepath.Join("bindings", "tax-assistant-planboard.cue"): `package bindings

bindings: "tax-assistant-planboard": {
	project: "tax-assistant"
	productRefs: [{name: "planboard"}]
}
`,
		})
		if err == nil {
			t.Fatalf("render passed; want it to fail with %q", message)
		}
		if !strings.Contains(out, message) {
			t.Errorf("render failed without %q:\n%s", message, out)
		}
	})
}
