package rendertest

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// prPreviewsPin pins the PR previews controller on marina, as a person does
// once the image is published (docs/pr-previews.md, Deploying). The digest is
// made up: nothing pulls it.
const prPreviewsPin = `package pins

pins: marina: prPreviews: {
	version: "0.2.0"
	digest:  "sha256:0000000000000000000000000000000000000000000000000000000000000001"
}
`

// TestPRPreviewsRender checks the pr-previews component with its pin set on
// marina, in a copy of the module: one replica in poll mode, non-root with a
// read-only root and no privilege, no route and no webhook secret, its
// egress, its client's audience and username claim, its membership in the
// previews' project's editor group, and its GitHub token minted from the
// item agent's App Secret and copied in. With the pin set and an empty stack
// kind, the render fails with the component's sentence; the committed render, with
// no pin, has no pr-previews on any cluster.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestPRPreviewsRender(t *testing.T) {
	for _, cluster := range []string{"marina", "shipyard", "treasury", "cartography", "ate1", "tidepool"} {
		if fileExists(filepath.Join("..", "deploy", "clusters", cluster, "components", "pr-previews")) {
			pins, err := os.ReadFile(filepath.Join("..", "pins", cluster+".cue"))
			if err != nil || !strings.Contains(string(pins), "prPreviews") {
				t.Errorf("cluster %s renders pr-previews but does not pin it", cluster)
			}
		}
	}
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run the pinned render, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)

	pin := filepath.Join("pins", "pr-previews-test.cue")
	def := filepath.Join("components", "pr-previews.cue")
	src, err := os.ReadFile(filepath.Join("..", def))
	if err != nil {
		t.Fatal(err)
	}
	kind := regexp.MustCompile(`kind:\s+"onyx-app"`)
	if !kind.MatchString(string(src)) {
		t.Fatalf("%s does not set kind onyx-app", def)
	}
	empty := kind.ReplaceAllLiteralString(string(src), `kind: ""`)
	render := []string{"holos", "render", "component", "./components/pr-previews",
		"-t", "clusterName=marina", "-t", "holos_component_name=pr-previews", "--write-to", "rendered"}

	// The pin with an empty stack kind fails with the sentence.
	unset := module(t, map[string]string{pin: prPreviewsPin, def: empty})
	if got, err := run(unset, render...); err == nil || !strings.Contains(got, "PRPreviews.stacks.kind or PRPreviews.stacks.layers is empty") {
		t.Errorf("render with the pin and an empty stack kind = %v:\n%s\nwant the component's sentence", err, got)
	}

	dir := module(t, map[string]string{pin: prPreviewsPin})
	for _, args := range [][]string{{"cue", "vet", "./..."}, render} {
		if got, err := run(dir, args...); err != nil {
			t.Fatalf("%s: %v:\n%s", strings.Join(args[:3], " "), err, got)
		}
	}
	objs := decodeAll(t, filepath.Join(dir, "rendered", "clusters", "marina", "components", "pr-previews"))

	for _, kind := range []string{"HTTPRoute", "Service", "Ingress", "GRPCRoute"} {
		if o := ofKind(objs, kind); len(o) > 0 {
			t.Errorf("pr-previews renders a %s; in poll mode nothing calls it", kind)
		}
	}

	d := findObject(objs, "Deployment", "pr-previews")
	if d == nil {
		t.Fatal("no Deployment pr-previews")
	}
	if r := dig(d, "spec", "replicas"); r != 1 {
		t.Errorf("replicas = %v, want 1", r)
	}
	pod := dig(d, "spec", "template", "spec").(map[string]any)
	if dig(pod, "securityContext", "runAsNonRoot") != true || dig(pod, "automountServiceAccountToken") != false {
		t.Errorf("pod security = %v, token mounted %v", pod["securityContext"], pod["automountServiceAccountToken"])
	}
	containers := pod["containers"].([]any)
	if len(containers) != 1 {
		t.Fatalf("%d containers, want 1", len(containers))
	}
	c := containers[0].(map[string]any)
	if img := c["image"].(string); img != "ghcr.io/holos-run/pr-previews:0.2.0@sha256:0000000000000000000000000000000000000000000000000000000000000001" {
		t.Errorf("image = %s", img)
	}
	sc := c["securityContext"].(map[string]any)
	if sc["readOnlyRootFilesystem"] != true || sc["allowPrivilegeEscalation"] != false || sc["privileged"] != false {
		t.Errorf("container security = %v", sc)
	}
	args := strs(c["args"])
	for _, want := range []string{
		"-mode=poll",
		"-repository=holos-run/onyx-foss",
		"-base-branch=holos",
		"-authors=holos-lifecycle-demo[bot]",
		"-bot-login=holos-lifecycle-demo[bot]",
		"-label=preview",
		"-max-previews=3",
		"-images=api=ghcr.io/holos-run/onyx-app,web=ghcr.io/holos-run/onyx-web",
		"-stack-image=api",
		"-project=tax-assistant",
		"-kind=onyx-app",
		"-layers=data-r1,workers-r1",
		"-client-id=pr-previews",
		"-client-secret-file=/etc/pr-previews/oidc/client-secret",
		"-github-token-file=/etc/pr-previews/github/token",
	} {
		if !slices.Contains(args, want) {
			t.Errorf("args lack %s: %q", want, args)
		}
	}
	for _, a := range args {
		if strings.HasPrefix(a, "-webhook-secret-file") || strings.HasPrefix(a, "-private-key-file") || strings.HasPrefix(a, "-app-id") {
			t.Errorf("args carry %s", a)
		}
		if strings.HasPrefix(a, "-api-url=") && !strings.HasPrefix(a, "-api-url=https://holos-api.") {
			t.Errorf("%s is not holos-api's URL", a)
		}
		if strings.HasPrefix(a, "-token-url=") && !strings.HasSuffix(a, "/protocol/openid-connect/token") {
			t.Errorf("%s is not a Keycloak token endpoint", a)
		}
	}
	var certDir bool
	for _, e := range c["env"].([]any) {
		if e.(map[string]any)["name"] == "SSL_CERT_DIR" {
			certDir = true
		}
	}
	if !certDir {
		t.Error("the controller does not trust the private root: no SSL_CERT_DIR")
	}

	np := findObject(objs, "NetworkPolicy", "pr-previews")
	if np == nil {
		t.Fatal("no NetworkPolicy pr-previews")
	}
	spec := np["spec"].(map[string]any)
	if in, _ := spec["ingress"].([]any); len(in) != 0 || !slices.Contains(strs(spec["policyTypes"]), "Ingress") {
		t.Errorf("NetworkPolicy admits %v", spec["ingress"])
	}
	checkEgress(t, "pr-previews", spec, 53, 443)

	client := findObject(objs, "Client", "pr-previews")
	if client == nil {
		t.Fatal("no Client pr-previews")
	}
	cs := client["spec"].(map[string]any)
	if cs["type"] != "confidential" || cs["serviceAccounts"] != true || cs["standardFlow"] != false {
		t.Errorf("Client spec = %v", cs)
	}
	if !slices.Equal(strs(cs["audiences"]), []string{"holos-api"}) {
		t.Errorf("Client audiences = %v, want holos-api", cs["audiences"])
	}
	claims, _ := cs["userAttributeClaims"].([]any)
	if len(claims) != 1 || dig(claims[0], "claim") != "email" {
		t.Errorf("Client userAttributeClaims = %v, want the email claim holos-api reads", claims)
	}
	attr := findObject(objs, "GroupAttribute", "pr-previews-identity-username")
	if attr == nil || dig(attr, "spec", "key") != dig(claims[0], "attribute") || !strings.HasPrefix(dig(attr, "spec", "value").(string), "pr-previews@") {
		t.Errorf("GroupAttribute = %v", attr)
	}

	gm := findObject(objs, "GroupMembership", "tax-assistant-roles-editor-pr-previews")
	if gm == nil {
		t.Fatal("no membership of the project's editor group")
	}
	if meta(gm)["namespace"] != "tax-assistant" || dig(gm, "spec", "groupRef", "name") != "tax-assistant-roles-editor" {
		t.Errorf("GroupMembership = %v", gm)
	}
	members, _ := dig(gm, "spec", "serviceAccountMembers").([]any)
	if len(members) != 1 || dig(members[0], "clientRef", "name") != "pr-previews" || dig(members[0], "clientRef", "namespace") != "pr-previews" {
		t.Errorf("serviceAccountMembers = %v", members)
	}
	if rb := ofKind(objs, "RoleBinding"); len(rb) != 1 || meta(rb[0])["namespace"] != "seabank-prj-platform" {
		t.Errorf("RoleBindings = %v; want only the token store's reader", rb)
	}

	gat := findObject(objs, "GithubAccessToken", "pr-previews-github-token")
	if gat == nil {
		t.Fatal("no GithubAccessToken")
	}
	if meta(gat)["namespace"] != "seabank-prj-platform" || dig(gat, "spec", "appIDRef", "name") != "item-agent-github-app" {
		t.Errorf("GithubAccessToken = %v", gat)
	}
	if !slices.Equal(strs(dig(gat, "spec", "repositories")), []string{"onyx-foss"}) {
		t.Errorf("token repositories = %v", dig(gat, "spec", "repositories"))
	}
	if es := findObject(objs, "ExternalSecret", "pr-previews-github-token"); es == nil || dig(es, "spec", "refreshInterval") != "30m" {
		t.Errorf("the minting ExternalSecret = %v, want a 30m refresh", es)
	}
	if es := findObject(objs, "ExternalSecret", "pr-previews-github"); es == nil || meta(es)["namespace"] != "pr-previews" {
		t.Errorf("the token's copy = %v", es)
	}
}
