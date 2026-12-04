package rendertest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// The names an opted-in claim renders for machines-api (MachinesAPI,
// components/machines-api.cue, and components/project).
const (
	machinesAppAccount = "machines-api-app"
	machinesPrincipal  = "user:system:serviceaccount:machines-api:machines-api"
	machinesGroup      = "machines.holos.run"
	machinesSecret     = "machines-api-secrets"
)

// machinesSample is the sample claim that opts in (projects/hello-app.cue), and
// the cluster it lands on.
const (
	machinesSampleCluster = "marina"
	machinesSampleClaim   = "hello-app"
)

// renderedObject is the fields of a rendered object the test reads.
type renderedObject struct {
	APIVersion string            `yaml:"apiVersion"`
	Kind       string            `yaml:"kind"`
	Type       string            `yaml:"type"`
	Data       map[string]string `yaml:"data"`
	Metadata   struct {
		Name        string            `yaml:"name"`
		Namespace   string            `yaml:"namespace"`
		Labels      map[string]string `yaml:"labels"`
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
	RoleRef struct {
		Kind string `yaml:"kind"`
		Name string `yaml:"name"`
	} `yaml:"roleRef"`
	Subjects []struct {
		Kind      string `yaml:"kind"`
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"subjects"`
	Rules []struct {
		APIGroups     []string `yaml:"apiGroups"`
		Resources     []string `yaml:"resources"`
		ResourceNames []string `yaml:"resourceNames"`
		Verbs         []string `yaml:"verbs"`
	} `yaml:"rules"`
	Spec struct {
		Name    string `yaml:"name"`
		Project string `yaml:"project"`
		Source  struct {
			Path string `yaml:"path"`
		} `yaml:"source"`
		Editors                    []string `yaml:"editors"`
		OrganizationRef            string   `yaml:"organizationRef"`
		Visibility                 string   `yaml:"visibility"`
		NamespaceResourceBlacklist []struct {
			Group string `yaml:"group"`
			Kind  string `yaml:"kind"`
		} `yaml:"namespaceResourceBlacklist"`
		NamespaceResourceWhitelist []struct {
			Group string `yaml:"group"`
			Kind  string `yaml:"kind"`
		} `yaml:"namespaceResourceWhitelist"`
		ClusterResourceWhitelist []struct {
			Group string `yaml:"group"`
			Kind  string `yaml:"kind"`
		} `yaml:"clusterResourceWhitelist"`
		Template struct {
			Spec struct {
				Containers []struct {
					Image string `yaml:"image"`
					Env   []struct {
						Name  string `yaml:"name"`
						Value string `yaml:"value"`
					} `yaml:"env"`
					Ports []struct {
						Name          string `yaml:"name"`
						ContainerPort int    `yaml:"containerPort"`
					} `yaml:"ports"`
				} `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
		Ports []struct {
			Name       string `yaml:"name"`
			Port       int    `yaml:"port"`
			TargetPort string `yaml:"targetPort"`
		} `yaml:"ports"`
	} `yaml:"spec"`
}

// readRenderedObjects decodes every object in the YAML files of dir.
func readRenderedObjects(t *testing.T, dir string) []renderedObject {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var objects []renderedObject
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		for {
			var o renderedObject
			if err := dec.Decode(&o); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			objects = append(objects, o)
		}
	}
	return objects
}

// machinesPieces are what an opted-in claim renders for machines-api, found
// among a claim's objects: each is true where the claim has it, so a claim that
// has not opted in has none of them.
type machinesPieces struct {
	appAccount, appSecret, tokenRole, tokenBinding, serviceRole, serviceBinding, repository, policyEditor bool
}

// findMachinesPieces checks each piece's content as it finds it, so a piece
// that is present but wrong fails, and reports which pieces it found.
func findMachinesPieces(t *testing.T, claim string, objects []renderedObject) machinesPieces {
	t.Helper()
	var p machinesPieces
	owner := "/projects/" + claim + "/roles/owner"
	for _, o := range objects {
		switch {
		case o.Kind == "ServiceAccount" && o.Metadata.Name == machinesAppAccount:
			p.appAccount = o.Metadata.Namespace == claim
		case o.Kind == "Secret" && o.Metadata.Name == machinesSecret:
			p.appSecret = o.Metadata.Namespace == claim && o.Type == "Opaque" && len(o.Data) == 0 &&
				o.Metadata.Annotations["argocd.argoproj.io/sync-options"] == "Prune=false,Delete=false"
			if !p.appSecret {
				t.Errorf("%s: Secret %s is type %q with %d keys and annotations %v, want Opaque, no data and Prune=false,Delete=false", claim, machinesSecret, o.Type, len(o.Data), o.Metadata.Annotations)
			}
		case o.Kind == "Role" && o.Metadata.Name == "machines-api-token":
			p.tokenRole = len(o.Rules) == 1 &&
				slices.Equal(o.Rules[0].APIGroups, []string{""}) &&
				slices.Equal(o.Rules[0].Resources, []string{"serviceaccounts/token"}) &&
				slices.Equal(o.Rules[0].ResourceNames, []string{machinesAppAccount}) &&
				slices.Equal(o.Rules[0].Verbs, []string{"create"})
			if !p.tokenRole {
				t.Errorf("%s: Role machines-api-token grants %+v, want create on serviceaccounts/token %s alone", claim, o.Rules, machinesAppAccount)
			}
		case o.Kind == "RoleBinding" && o.Metadata.Name == "machines-api-token":
			p.tokenBinding = o.RoleRef.Name == "machines-api-token" && len(o.Subjects) == 1 &&
				o.Subjects[0].Kind == "Group" && o.Subjects[0].Name == owner
			if !p.tokenBinding {
				t.Errorf("%s: RoleBinding machines-api-token binds %+v, want the owner group %s alone", claim, o.Subjects, owner)
			}
		case o.Kind == "Role" && o.Metadata.Name == "machines-api":
			p.serviceRole = checkServiceRole(t, claim, o)
		case o.Kind == "RoleBinding" && o.Metadata.Name == "machines-api":
			p.serviceBinding = o.RoleRef.Kind == "Role" && o.RoleRef.Name == "machines-api" && len(o.Subjects) == 1 &&
				o.Subjects[0].Kind == "ServiceAccount" && o.Subjects[0].Name == "machines-api" && o.Subjects[0].Namespace == "machines-api"
			if !p.serviceBinding {
				t.Errorf("%s: RoleBinding machines-api binds %+v, want machines-api/machines-api alone", claim, o.Subjects)
			}
		case o.Kind == "Repository" && o.Metadata.Name == claim:
			p.repository = o.Spec.Name == claim && o.Spec.OrganizationRef == claim && o.Spec.Visibility == "public"
			if !p.repository {
				t.Errorf("%s: Repository %s is %+v, want a public %s/%s", claim, claim, o.Spec, claim, claim)
			}
		case o.Kind == "Atespace" && o.Metadata.Name == claim:
			// Where the claim's Atespace alone makes the atespace
			// (PlatformController.atespaces.only), the editor is its spec's.
			if slices.Contains(o.Spec.Editors, machinesPrincipal) {
				p.policyEditor = true
			}
		case o.Kind == "Job" && o.Metadata.Name == "atespace-"+claim:
			for _, c := range o.Spec.Template.Spec.Containers {
				for _, e := range c.Env {
					if e.Name == "CREATE_POLICY" && strings.Contains(e.Value, `{"role":"editor","members":["`+machinesPrincipal+`"]}`) {
						p.policyEditor = true
					}
				}
			}
		}
	}
	return p
}

// checkServiceRole checks machines-api's Role in a claim's namespace: the
// Release and Machine kinds and their status, get, update and patch of the
// app's one Secret by name, get of the app's ServiceAccount by name, whose
// UID the server checks a token's against, and, from the releases that copy
// images and reach data services, get and create of Quay Repositories and reads
// of Services and EndpointSlices, and nothing else. No create of Secrets above all:
// a create cannot be confined to a name or a type, so it would let the server
// make the app's Secret a ServiceAccount token Secret and read back a token.
func checkServiceRole(t *testing.T, claim string, o renderedObject) bool {
	t.Helper()
	ok := true
	var secretNamed, accountNamed, kinds bool
	for _, r := range o.Rules {
		switch {
		case slices.Equal(r.APIGroups, []string{machinesGroup}):
			for _, res := range r.Resources {
				if !slices.Contains([]string{"releases", "machines", "releases/status", "machines/status"}, res) {
					t.Errorf("%s: Role machines-api grants %s.%s", claim, res, machinesGroup)
					ok = false
				}
			}
			kinds = kinds || (slices.Contains(r.Resources, "releases") && slices.Contains(r.Resources, "machines"))
		case slices.Equal(r.APIGroups, []string{""}) && slices.Equal(r.Resources, []string{"secrets"}) &&
			slices.Equal(r.ResourceNames, []string{machinesSecret}) && slices.Equal(r.Verbs, []string{"get", "update", "patch"}):
			secretNamed = true
		case slices.Equal(r.APIGroups, []string{""}) && slices.Equal(r.Resources, []string{"serviceaccounts"}) &&
			slices.Equal(r.ResourceNames, []string{machinesAppAccount}) && slices.Equal(r.Verbs, []string{"get"}):
			accountNamed = true
		case slices.Equal(r.APIGroups, []string{"quay.holos.run"}) && slices.Equal(r.Resources, []string{"repositories"}) &&
			len(r.ResourceNames) == 0 && slices.Equal(r.Verbs, []string{"get", "create"}):
			// From machines-api 0.27.0, which copies a compose image into the
			// app's organization: a create cannot be confined to a name, so
			// the admission policy machines-api-copied-repositories holds it
			// to a public, labelled copy repository
			// (TestMachinesAPIImageCopy*).
		case slices.Equal(r.APIGroups, []string{""}) && slices.Equal(r.Resources, []string{"services"}) &&
			len(r.ResourceNames) == 0 && slices.Equal(r.Verbs, []string{"get", "list"}):
			// From machines-api 0.28.0, which writes a TLS passthrough rule for
			// each data Service of the app (TestMachinesAPIDataServices*).
		case slices.Equal(r.APIGroups, []string{"discovery.k8s.io"}) && slices.Equal(r.Resources, []string{"endpointslices"}) &&
			len(r.ResourceNames) == 0 && slices.Equal(r.Verbs, []string{"list"}):
			// From the same release: a data Service's EndpointSlices must all be
			// the controller's (TestMachinesAPIDataServices*).
		default:
			t.Errorf("%s: Role machines-api grants %v on %v %v in %v", claim, r.Verbs, r.Resources, r.ResourceNames, r.APIGroups)
			ok = false
		}
	}
	if !kinds || !secretNamed || !accountNamed {
		t.Errorf("%s: Role machines-api is %+v, want Release and Machine, get, update and patch of %s, and get of %s", claim, o.Rules, machinesSecret, machinesAppAccount)
		ok = false
	}
	return ok
}

// TestClaimMachinesAPIRender checks the committed tree's project components,
// every claim on every cluster. A claim that opts in to the Machines API
// (#Project.machinesAPI) renders every piece: the app's ServiceAccount, the
// Role and RoleBinding that let its owner group, and no one else, mint that
// account's token, machines-api's Role and RoleBinding in the namespace, a
// public Quay Repository named for the app in the claim's organization, the
// server's ServiceAccount as editor in the atespace's policy. A claim that has
// not opted in renders none of them. Every claim's AppProject refuses the
// Gateway API, Istio's networking group and the Release and Machine kinds,
// opted in or not, since none is on its list (TestClaimAppProjectKinds). The
// sample claim, hello-app on marina, opts in, and choria, on the same cluster,
// does not.
//
// The token's one grant is bound to the owner group alone, which the pieces'
// check above holds to. Viewers of any claim may not mint it: no binding a
// claim renders names the viewer group, so it holds nothing in Kubernetes.
// Editors may, through edit, which creates any ServiceAccount's token in the
// namespace and runs pods as any of them: the one binding of the editor group
// a claim renders is <claim>-editors, to edit, or view on a claim whose
// ownerAccess is view, which no claim that opts in may have
// (TestClaimRoleBindings).
func TestClaimMachinesAPIRender(t *testing.T) {
	root := filepath.Join("..", "deploy", "clusters")
	dirs, err := filepath.Glob(filepath.Join(root, "*", "components", "project-*"))
	if err != nil {
		t.Fatal(err)
	}
	opted := map[string]bool{}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		claim := strings.TrimPrefix(filepath.Base(dir), "project-")
		key := cluster + "/" + claim
		objects := readRenderedObjects(t, dir)
		p := findMachinesPieces(t, claim, objects)

		for _, o := range objects {
			if o.Kind != "RoleBinding" && o.Kind != "ClusterRoleBinding" {
				continue
			}
			for _, s := range o.Subjects {
				if s.Kind == "Group" && strings.HasSuffix(s.Name, "/roles/viewer") {
					t.Errorf("%s: %s %s binds %s, which holds nothing in Kubernetes", key, o.Kind, o.Metadata.Name, s.Name)
				}
				if s.Kind == "Group" && strings.HasSuffix(s.Name, "/roles/editor") &&
					(o.Kind != "RoleBinding" || o.Metadata.Name != claim+"-editors" || o.RoleRef.Kind != "ClusterRole" || (o.RoleRef.Name != "edit" && o.RoleRef.Name != "view")) {
					t.Errorf("%s: %s %s binds %s to %s %s; the editor group is bound by RoleBinding %s-editors to ClusterRole edit or view alone",
						key, o.Kind, o.Metadata.Name, s.Name, o.RoleRef.Kind, o.RoleRef.Name, claim)
				}
			}
		}

		all := p.appAccount && p.appSecret && p.tokenRole && p.tokenBinding && p.serviceRole && p.serviceBinding &&
			p.repository && p.policyEditor
		none := !p.appAccount && !p.appSecret && !p.tokenRole && !p.tokenBinding && !p.serviceRole && !p.serviceBinding &&
			!p.repository && !p.policyEditor
		switch {
		case all:
			opted[key] = true
		case none:
		default:
			t.Errorf("%s: renders part of the Machines API opt-in, want all of it or none: %+v", key, p)
		}
	}
	sample := machinesSampleCluster + "/" + machinesSampleClaim
	if !opted[sample] {
		t.Errorf("%s does not render the Machines API opt-in", sample)
	}
	if opted[machinesSampleCluster+"/choria"] {
		t.Errorf("%s/choria renders the Machines API opt-in, which it does not ask for", machinesSampleCluster)
	}

	// The claim's Application ignores the data machines-api writes to the
	// app's Secret, and only an opted-in claim's does.
	apps, err := filepath.Glob(filepath.Join(root, "*", "components", "argocd-apps", "application-project-*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range apps {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path))))
		claim := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "application-project-"), ".yaml")
		key := cluster + "/" + claim
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var app struct {
			Spec struct {
				IgnoreDifferences []struct {
					Group        string   `yaml:"group"`
					Kind         string   `yaml:"kind"`
					Name         string   `yaml:"name"`
					Namespace    string   `yaml:"namespace"`
					JSONPointers []string `yaml:"jsonPointers"`
				} `yaml:"ignoreDifferences"`
				SyncPolicy struct {
					SyncOptions []string `yaml:"syncOptions"`
				} `yaml:"syncPolicy"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal(data, &app); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		ignores := false
		for _, d := range app.Spec.IgnoreDifferences {
			if d.Group == "" && d.Kind == "Secret" && d.Name == machinesSecret && d.Namespace == claim && slices.Contains(d.JSONPointers, "/data") {
				ignores = true
			}
		}
		respects := slices.Contains(app.Spec.SyncPolicy.SyncOptions, "RespectIgnoreDifferences=true")
		switch {
		case opted[key] && (!ignores || !respects):
			t.Errorf("%s: Application project-%s ignores the app Secret's /data: %v, RespectIgnoreDifferences: %v; want both", key, claim, ignores, respects)
		case !opted[key] && ignores:
			t.Errorf("%s: Application project-%s ignores Secret %s, which it does not render", key, claim, machinesSecret)
		}
	}

	// The claim's ConfigMap project tells kubectl machines where the service
	// is, its organization, and the audience and account of the token, and
	// only an opted-in claim's does.
	maps, err := filepath.Glob(filepath.Join(root, "*", "projects", "*", "configmap-project.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{"machinesAPIURL", "machinesAPIOrganization", "machinesAPIAudience", "machinesAPIServiceAccount"}
	var sawSample bool
	for _, path := range maps {
		dir := filepath.Dir(path)
		claim := filepath.Base(dir)
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		key := cluster + "/" + claim
		var data map[string]string
		found := false
		for _, o := range readRenderedObjects(t, dir) {
			if o.Kind == "ConfigMap" && o.Metadata.Name == "project" {
				data, found = o.Data, true
			}
		}
		if !found {
			t.Errorf("%s: %s holds no ConfigMap project", key, path)
			continue
		}
		if !opted[key] {
			for _, k := range keys {
				if _, ok := data[k]; ok {
					t.Errorf("%s: ConfigMap project has %s, but the claim does not opt in to the Machines API", key, k)
				}
			}
			continue
		}
		if key == machinesSampleCluster+"/"+machinesSampleClaim {
			sawSample = true
		}
		if u := data["machinesAPIURL"]; !strings.HasPrefix(u, "https://machines-api.") || strings.Count(u, "/") != 2 {
			t.Errorf("%s: ConfigMap project has machinesAPIURL %q, want https://machines-api.<ingress domain>", key, u)
		}
		for k, want := range map[string]string{
			"machinesAPIOrganization":   cluster,
			"machinesAPIAudience":       "machines-api",
			"machinesAPIServiceAccount": machinesAppAccount,
		} {
			if data[k] != want {
				t.Errorf("%s: ConfigMap project has %s %q, want %q", key, k, data[k], want)
			}
		}
	}
	if !sawSample {
		t.Errorf("%s/%s has no ConfigMap project with the Machines API's settings", machinesSampleCluster, machinesSampleClaim)
	}
}

// machinesClaim is a claim on cluster that opts in to the Machines API, or
// does not, with extra CUE fields, which the test adds to a copy of the
// collection, never to the tree.
func machinesClaim(cluster string, optIn bool, extra string) string {
	field := ""
	if optIn {
		field = "machinesAPI: true"
	}
	return `package projects

projects: "machines-api-test": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "` + cluster + `"
	owners: "machines-owner@bank.internal": _
	` + field + `
	` + extra + `
}
`
}

// TestClaimMachinesAPI checks that a claim may opt in to the Machines API only
// where it has what the opt-in needs (claimMachinesAPI, collections.cue):
// cue vet at the root and holos's render of the claim's component fail, with
// the claim and what is wrong in the message, on treasury, which runs
// Substrate and Quay but not machines-api, on tidepool, which runs neither
// machines-api nor Quay, and on marina for a claim whose ownerAccess is edit.
// On marina a claim with the default ownerAccess renders, as a claim on
// treasury that does not opt in does.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does, for the
// same reasons.
func TestClaimMachinesAPI(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	const prefix = `claim machines-api-test opts in to the Machines API, which needs ownerAccess admin and Substrate, the shim, machines-api and Quay on each of its clusters: `
	for _, tc := range []struct {
		name    string
		cluster string
		optIn   bool
		extra   string
		message string
	}{
		{name: "opted in on treasury", cluster: "treasury", optIn: true,
			message: prefix + `cluster treasury does not take machines-api (clusters.cue, projects/)`},
		{name: "opted in on tidepool", cluster: "tidepool", optIn: true,
			message: prefix + `cluster tidepool does not take machines-api; cluster tidepool runs no Quay, its registry is plain (clusters.cue, projects/)`},
		{name: "opted in with ownerAccess edit", cluster: "marina", optIn: true, extra: `ownerAccess: "edit"`,
			message: prefix + `its ownerAccess is edit, not admin (clusters.cue, projects/)`},
		{name: "opted in on marina", cluster: "marina", optIn: true},
		{name: "not opted in on treasury", cluster: "treasury"},
		{name: "not opted in with ownerAccess edit", cluster: "marina", extra: `ownerAccess: "edit"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := module(t, map[string]string{
				filepath.Join("projects", "machines-api-test.cue"): machinesClaim(tc.cluster, tc.optIn, tc.extra),
				testPeopleFile: testPerson("machines-owner@bank.internal"),
			})
			out := t.TempDir()
			fails := tc.message != ""
			for _, args := range [][]string{
				{"cue", "vet", "."},
				{"holos", "render", "component", "./components/project",
					"-t", "project=machines-api-test", "-t", "clusterName=" + tc.cluster,
					"--write-to", out},
			} {
				got, err := run(dir, args...)
				command := strings.Join(args[:min(len(args), 4)], " ")
				switch {
				case fails && err == nil:
					t.Errorf("%s: passed, want it to fail with %q", command, tc.message)
				case fails && !strings.Contains(got, tc.message):
					t.Errorf("%s: failed without %q:\n%s", command, tc.message, got)
				case !fails && err != nil:
					t.Errorf("%s: %v:\n%s", command, err, got)
				}
			}
		})
	}
}

// TestMachinesAPIWorkerLogsGrant checks the grant machines-api holds to read
// the worker pods' logs for fly logs (MachinesAPI.workerLogs) on every
// cluster whose machines-api renders it (checkWorkerLogsGrant). Marina, the
// sample's cluster, has the grant. TestMachinesAPIWorkerPoolsGrant checks the
// narrower grant of machinesAPI.workerPools in a scratch render until a
// cluster pins it.
func TestMachinesAPIWorkerLogsGrant(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "machines-api"))
	if err != nil {
		t.Fatal(err)
	}
	granted := map[string]bool{}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		granted[cluster], _ = checkWorkerLogsGrant(t, cluster, readRenderedObjects(t, dir))
	}
	if !granted[machinesSampleCluster] {
		t.Errorf("%s: machines-api has no grant to read the worker logs", machinesSampleCluster)
	}
}

// marinaMachinesPins is pins/marina.cue with machinesAPI's version set to
// version, workerPools set or not and secrets not set, for a copy of the
// module, whatever marina pins now.
func marinaMachinesPins(t *testing.T, version string, pools bool) string {
	t.Helper()
	return marinaPinsWith(t, machinesPin{version: version, pools: pools}, "")
}

// machinesPin is the machinesAPI block a copy of the module pins on marina:
// its version, and which of the switches after workerLogs it sets.
type machinesPin struct {
	version               string
	pools, secrets, front bool
	// roles sets appRoles, and noPath leaves requestPath out.
	roles, noPath bool
}

// reMachinesBlock is the machinesAPI block of a cluster's pins, however cue
// fmt aligns it.
var reMachinesBlock = regexp.MustCompile(`(?s)\n\tmachinesAPI: \{\n.*?\n\t\}\n`)

// marinaPinsWith is pins/marina.cue with its machinesAPI block replaced by
// one that sets every field the tests depend on: p's version, marina's
// digest and initDigest, requestPath unless p.noPath, workerLogs, and
// workerPools, secrets, registryFront and appRoles as p says, and kro as
// marina pins it; and holos-controller at controller,
// or as marina pins it when empty. It reads nothing else of marina's
// block, so neither the values marina pins now nor cue fmt's alignment
// changes what the copy pins.
func marinaPinsWith(t *testing.T, p machinesPin, controller string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "pins", "marina.cue"))
	if err != nil {
		t.Fatal(err)
	}
	pins := string(data)
	old := reMachinesBlock.FindString(pins)
	digest := regexp.MustCompile(`\n\t\tdigest: +"(sha256:[0-9a-f]{64})"`).FindStringSubmatch(old)
	initDigest := regexp.MustCompile(`\n\t\tinitDigest: +"(sha256:[0-9a-f]{64})"`).FindStringSubmatch(old)
	if digest == nil || initDigest == nil {
		t.Fatalf("pins/marina.cue has no machinesAPI block with a digest and an initDigest")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n\tmachinesAPI: {\n\t\tversion: %q\n\t\tdigest: %q\n\t\tinitDigest: %q\n", p.version, digest[1], initDigest[1])
	if !p.noPath {
		b.WriteString("\t\trequestPath: true\n")
	}
	b.WriteString("\t\tworkerLogs: true\n")
	for _, f := range []struct {
		name string
		on   bool
	}{{"workerPools", p.pools}, {"secrets", p.secrets}, {"registryFront", p.front}, {"appRoles", p.roles}} {
		if f.on {
			fmt.Fprintf(&b, "\t\t%s: true\n", f.name)
		}
	}
	// KRO's pin, as marina pins it, since marina names the kro component
	// and cue vet refuses it without the pin.
	if kro := regexp.MustCompile(`(?s)\n\t\t(?://[^\n]*\n\t\t)*kro: \{\n.*?\n\t\t\}\n`).FindString(old); kro != "" {
		b.WriteString(strings.TrimPrefix(kro, "\n"))
	}
	b.WriteString("\t}\n")
	pins = strings.Replace(pins, old, b.String(), 1)
	if controller != "" {
		block := regexp.MustCompile(`(?s)\n\tholosController: \{\n.*?\n\t\}\n`)
		cur := block.FindString(pins)
		if cur == "" {
			t.Fatalf("pins/marina.cue has no holosController block")
		}
		next := regexp.MustCompile(`\n\t\tversion: +"[^"]*"`).ReplaceAllString(cur, "\n\t\tversion: \""+controller+"\"")
		pins = strings.Replace(pins, cur, next, 1)
	}
	return pins
}

// vendorAs gives the copy of the module at dir the CRDs of the release
// pins/marina.cue pins, under vendor/<version>/ of the machines-api
// component, so that it renders at version, which no release vendors yet.
// The copy's components directory, a link into the tree, becomes a
// directory of links, so nothing is written to the tree.
func vendorAs(t *testing.T, dir, version string) {
	t.Helper()
	linkEach := func(src, dst string, skip string) {
		t.Helper()
		entries, err := os.ReadDir(src)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Name() == skip {
				continue
			}
			if err := os.Symlink(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				t.Fatal(err)
			}
		}
	}
	src, err := filepath.Abs(filepath.Join("..", "components"))
	if err != nil {
		t.Fatal(err)
	}
	components := filepath.Join(dir, "components")
	if err := os.Remove(components); err != nil {
		t.Fatal(err)
	}
	ma := filepath.Join(components, "machines-api")
	vendor := filepath.Join(ma, "vendor")
	if err := os.MkdirAll(vendor, 0o755); err != nil {
		t.Fatal(err)
	}
	linkEach(src, components, "machines-api")
	linkEach(filepath.Join(src, "machines-api"), ma, "vendor")
	linkEach(filepath.Join(src, "machines-api", "vendor"), vendor, "")
	pinned, err := filepath.Glob(filepath.Join(src, "machines-api", "vendor", "*"))
	if err != nil || len(pinned) == 0 {
		t.Fatalf("components/machines-api/vendor holds no release: %v", err)
	}
	from := filepath.Join(vendor, version)
	if _, err := os.Lstat(from); err == nil {
		return
	}
	if err := os.Mkdir(from, 0o755); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(pinned[len(pinned)-1], "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		name := strings.ReplaceAll(filepath.Base(f), "v"+filepath.Base(pinned[len(pinned)-1]), "v"+version)
		if err := os.Symlink(f, filepath.Join(from, name)); err != nil {
			t.Fatal(err)
		}
	}
}

// TestMachinesAPIWorkerPoolsPin checks that machinesAPI.workerPools moves
// with the version, since either mismatch fails quietly: cue vet refuses
// workerPools on a release before 0.8.0, whose server would then follow
// every pod in ate-workers without the get on pods it reads, and refuses a
// release from 0.8.0 that reads the worker logs without workerPools, whose
// server would have no grant to list the WorkerPools. Both together pass,
// and so does a release before 0.8.0 without the pin.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestMachinesAPIWorkerPoolsPin(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	for _, tc := range []struct {
		version string
		pools   bool
		message string
	}{
		{"0.7.0", true, "machinesAPI.workerPools is set, but machines-api 0.7.0 is before 0.8.0"},
		{"0.8.0", false, "machines-api 0.8.0 follows the worker pools the worker selector matches and needs machinesAPI.workerPools"},
		{"1.0.0", false, "machines-api 1.0.0 follows the worker pools"},
		{"0.8.0", true, ""},
		{"0.7.0", false, ""},
	} {
		t.Run(fmt.Sprintf("%s pools %v", tc.version, tc.pools), func(t *testing.T) {
			dir := module(t, map[string]string{filepath.Join("pins", "marina.cue"): marinaMachinesPins(t, tc.version, tc.pools)})
			got, err := run(dir, "cue", "vet", "-c", ".")
			switch {
			case tc.message == "" && err != nil:
				t.Errorf("cue vet: %v:\n%s", err, got)
			case tc.message != "" && err == nil:
				t.Errorf("cue vet passed, want it to fail with %q", tc.message)
			case tc.message != "" && !strings.Contains(got, tc.message):
				t.Errorf("cue vet failed without %q:\n%s", tc.message, got)
			}
		})
	}
}

// TestMachinesAPIWorkerPoolsGrant renders machines-api for marina at 0.8.0
// with machinesAPI.workerPools set, in a copy of the module, and checks that
// the grant is the narrower one, list on pods, get on pods/log and list on
// workerpools.ate.dev, and that the server is pointed at the logs without
// the hand-set pod selector, with a worker selector (checkWorkerLogsGrant).
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestMachinesAPIWorkerPoolsGrant(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	dir := module(t, map[string]string{filepath.Join("pins", "marina.cue"): marinaMachinesPins(t, "0.8.0", true)})
	vendorAs(t, dir, "0.8.0")
	// holos joins --write-to to the directory it runs in, even when it is
	// absolute, so the render goes to a directory of the copy.
	if got, err := run(dir, "holos", "render", "component", "./components/machines-api",
		"-t", "clusterName=marina", "-t", "holos_component_name=machines-api", "--write-to", "rendered"); err != nil {
		t.Fatalf("holos render component machines-api: %v:\n%s", err, got)
	}
	rendered, err := filepath.Glob(filepath.Join(dir, "rendered", "clusters", "marina", "components", "machines-api"))
	if err != nil || len(rendered) != 1 {
		t.Fatalf("the render wrote no machines-api component under %s: %v", dir, err)
	}
	granted, byPool := checkWorkerLogsGrant(t, "marina with workerPools", readRenderedObjects(t, rendered[0]))
	if !granted || !byPool {
		t.Errorf("marina with workerPools: granted %v, by pool %v, want the narrower grant", granted, byPool)
	}
}

// checkWorkerLogsGrant checks the grant to read the worker pods' logs in a
// cluster's machines-api component: a Role in ate-workers bound to
// machines-api's own ServiceAccount alone, and no other Role or ClusterRole
// that names pods/log. The Role is one of two, with no resourceNames, since
// Kubernetes can narrow neither to the gVisor pool's pods: get and list on
// pods and get on pods/log, for a release that follows a hand-set pod
// selector; or, with machinesAPI.workerPools, list on pods, get on pods/log
// and list on workerpools.ate.dev, for one that follows the pools the
// Machines' worker selector matches. The server is pointed at the logs only
// with the grant, at ate-workers and the worker container, with the gVisor
// pool's pod selector under the first Role and with none under the second.
// It returns whether the grant is there, and whether it is the second.
func checkWorkerLogsGrant(t *testing.T, cluster string, objects []renderedObject) (granted, byPool bool) {
	t.Helper()
	const role = "machines-api-worker-logs"
	type rule struct{ group, resource, verbs string }
	rulesOf := func(o renderedObject) ([]rule, bool) {
		var out []rule
		for _, r := range o.Rules {
			if len(r.APIGroups) != 1 || len(r.Resources) != 1 || len(r.ResourceNames) != 0 {
				return nil, false
			}
			out = append(out, rule{r.APIGroups[0], r.Resources[0], strings.Join(r.Verbs, ",")})
		}
		return out, true
	}
	legacy := []rule{{"", "pods", "get,list"}, {"", "pods/log", "get"}}
	narrow := []rule{{"", "pods", "list"}, {"", "pods/log", "get"}, {"ate.dev", "workerpools", "list"}}
	var hasRole, hasBinding, pointed bool
	env := map[string]string{}
	workerSelector := ""
	for _, o := range objects {
		switch {
		case o.Kind == "Role" && o.Metadata.Name == role:
			rules, ok := rulesOf(o)
			switch {
			case o.Metadata.Namespace == "ate-workers" && ok && slices.Equal(rules, legacy):
				hasRole = true
			case o.Metadata.Namespace == "ate-workers" && ok && slices.Equal(rules, narrow):
				hasRole, byPool = true, true
			default:
				t.Errorf("%s: Role %s/%s grants %+v, want get and list on pods and get on pods/log, or list on pods, get on pods/log and list on workerpools.ate.dev, in ate-workers alone", cluster, o.Metadata.Namespace, role, o.Rules)
			}
		case o.Kind == "RoleBinding" && o.Metadata.Name == role:
			hasBinding = o.Metadata.Namespace == "ate-workers" && o.RoleRef.Kind == "Role" && o.RoleRef.Name == role &&
				len(o.Subjects) == 1 && o.Subjects[0].Kind == "ServiceAccount" &&
				o.Subjects[0].Name == "machines-api" && o.Subjects[0].Namespace == "machines-api"
			if !hasBinding {
				t.Errorf("%s: RoleBinding %s binds %+v to %s, want machines-api/machines-api alone in ate-workers", cluster, role, o.Subjects, o.RoleRef.Name)
			}
		case o.Kind == "Role" || o.Kind == "ClusterRole":
			for _, r := range o.Rules {
				if slices.Contains(r.Resources, "pods/log") || slices.Contains(r.Resources, "*") {
					t.Errorf("%s: %s %s also grants %v", cluster, o.Kind, o.Metadata.Name, r.Resources)
				}
			}
		case o.Kind == "Deployment" && o.Metadata.Name == "machines-api":
			for _, c := range o.Spec.Template.Spec.Containers {
				for _, e := range c.Env {
					if strings.HasPrefix(e.Name, "MACHINES_API_WORKER_LOG_") {
						env[e.Name] = e.Value
					}
					if e.Name == "MACHINES_API_WORKER_SELECTOR" {
						workerSelector = e.Value
					}
				}
			}
		}
	}
	// The pointer at the logs, when the pin sets it: all of its settings
	// or none.
	if len(env) > 0 {
		pointed = true
		want := map[string]string{
			"MACHINES_API_WORKER_LOG_NAMESPACE": "ate-workers",
			"MACHINES_API_WORKER_LOG_CONTAINER": "worker",
		}
		if !byPool {
			want["MACHINES_API_WORKER_LOG_SELECTOR"] = "ate.dev/worker-pool=gvisor"
		}
		if !maps.Equal(env, want) {
			t.Errorf("%s: machines-api's worker log settings = %v, want %v", cluster, env, want)
		}
		// The server follows the pools the worker selector matches, every
		// pool in the namespace when it is empty.
		if byPool && workerSelector == "" {
			t.Errorf("%s: machines-api follows the worker pools with no MACHINES_API_WORKER_SELECTOR, so every pool in ate-workers", cluster)
		}
	}
	if hasRole != hasBinding {
		t.Errorf("%s: the worker logs Role is %v and its RoleBinding %v", cluster, hasRole, hasBinding)
	}
	if pointed && !hasRole {
		t.Errorf("%s: machines-api reads the worker logs without the grant", cluster)
	}
	return hasRole && hasBinding, byPool
}

// marinaSecretsPins is pins/marina.cue at version with workerPools set, as
// from 0.8.0, and machinesAPI.secrets set or not.
func marinaSecretsPins(t *testing.T, version string, secrets bool) string {
	t.Helper()
	return marinaPinsWith(t, machinesPin{version: version, pools: true, secrets: secrets}, "")
}

// TestMachinesAPISecretsPin checks that machinesAPI.secrets moves with the
// version: cue vet refuses it on a release before 0.9.0, whose helper would
// refuse the secrets URL every new template starts it with.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestMachinesAPISecretsPin(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	for _, tc := range []struct {
		version string
		secrets bool
		message string
	}{
		{"0.8.0", true, "machinesAPI.secrets is set, but machines-api 0.8.0 is before 0.9.0"},
		{"0.9.0", true, ""},
		{"0.9.0", false, ""},
		{"0.8.0", false, ""},
	} {
		t.Run(fmt.Sprintf("%s secrets %v", tc.version, tc.secrets), func(t *testing.T) {
			dir := module(t, map[string]string{filepath.Join("pins", "marina.cue"): marinaSecretsPins(t, tc.version, tc.secrets)})
			got, err := run(dir, "cue", "vet", "-c", ".")
			switch {
			case tc.message == "" && err != nil:
				t.Errorf("cue vet: %v:\n%s", err, got)
			case tc.message != "" && err == nil:
				t.Errorf("cue vet passed, want it to fail with %q", tc.message)
			case tc.message != "" && !strings.Contains(got, tc.message):
				t.Errorf("cue vet failed without %q:\n%s", tc.message, got)
			}
		})
	}
}

// secretsWiring is what machines-api's component renders for secrets: the
// server's secrets env, and the secrets port on its container and Service.
func secretsWiring(objects []renderedObject) (env map[string]string, containerPort, servicePort bool) {
	env = map[string]string{}
	for _, o := range objects {
		switch {
		case o.Kind == "Deployment" && o.Metadata.Name == "machines-api":
			for _, c := range o.Spec.Template.Spec.Containers {
				for _, e := range c.Env {
					if strings.HasPrefix(e.Name, "MACHINES_API_SECRETS_") || strings.HasPrefix(e.Name, "MACHINES_API_ACTOR_") {
						env[e.Name] = e.Value
					}
				}
				for _, p := range c.Ports {
					containerPort = containerPort || (p.Name == "secrets" && p.ContainerPort == 8081)
				}
			}
		case o.Kind == "Service" && o.Metadata.Name == "machines-api":
			for _, p := range o.Spec.Ports {
				servicePort = servicePort || (p.Name == "secrets" && p.Port == 8081 && p.TargetPort == "secrets")
			}
		}
	}
	return env, containerPort, servicePort
}

// pinsSecrets reports whether pins/<cluster>.cue sets machinesAPI.secrets.
func pinsSecrets(t *testing.T, cluster string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "pins", cluster+".cue"))
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)\n\tmachinesAPI: \{\n.*?\n\t\}\n`).FindString(string(data))
	return regexp.MustCompile(`\n\t\tsecrets: +true\n`).MatchString(block)
}

// TestMachinesAPISecretsWiring checks that each cluster renders the secrets
// listener exactly when its pins set machinesAPI.secrets, and renders
// machines-api and substrate for marina at 0.9.0 in a copy of the module,
// with the pin and without it. With it: the server's secrets env (the
// Service's full in-cluster name and port as the URL, Substrate's issuer,
// the servicedns bundle of the volume api, the audience), the port on the
// container and the Service, the AuthorizationPolicy that leaves port 8081
// to the egress gateway's mesh identity alone, and the gateway's pods,
// alone of Substrate's, in ambient. Without it: none of these.
//
// The scratch renders run only with RENDERTEST_TOOLS=1, as
// TestClaimSandboxClass does.
func TestMachinesAPISecretsWiring(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "machines-api"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		env, cp, sp := secretsWiring(readRenderedObjects(t, dir))
		if on := len(env) > 0 || cp || sp; on != pinsSecrets(t, cluster) {
			t.Errorf("%s: machines-api renders the secrets listener %v, its pins set secrets %v", cluster, on, !on)
		}
	}
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to render with the pin and without it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprintf("secrets %v", on), func(t *testing.T) {
			checkSecretsRender(t, on)
		})
	}
}

// checkSecretsRender renders machines-api and substrate for marina at 0.9.0
// with machinesAPI.secrets set to on, in a copy of the module, and checks
// the wiring is there exactly when on.
func checkSecretsRender(t *testing.T, on bool) {
	t.Helper()
	dir := module(t, map[string]string{filepath.Join("pins", "marina.cue"): marinaSecretsPins(t, "0.9.0", on)})
	vendorAs(t, dir, "0.9.0")
	for _, component := range []string{"machines-api", "substrate"} {
		if got, err := run(dir, "holos", "render", "component", "./components/"+component,
			"-t", "clusterName=marina", "-t", "holos_component_name="+component, "--write-to", "rendered"); err != nil {
			t.Fatalf("holos render component %s: %v:\n%s", component, err, got)
		}
	}
	rendered := filepath.Join(dir, "rendered", "clusters", "marina", "components")
	env, cp, sp := secretsWiring(readRenderedObjects(t, filepath.Join(rendered, "machines-api")))
	want := map[string]string{}
	if on {
		want = map[string]string{
			"MACHINES_API_SECRETS_URL":          "http://machines-api.machines-api.svc.cluster.local:8081",
			"MACHINES_API_SECRETS_LISTEN":       ":8081",
			"MACHINES_API_ACTOR_ISSUER":         "https://idp.ate-system.svc",
			"MACHINES_API_ACTOR_ISSUER_CA_FILE": "/var/run/ate/api/ca.pem",
			"MACHINES_API_ACTOR_AUDIENCE":       "machines-api-secrets",
		}
	}
	if !maps.Equal(env, want) || cp != on || sp != on {
		t.Errorf("env %v, container port %v, Service port %v; want env %v and ports %v", env, cp, sp, want, on)
	}

	policyPath := filepath.Join(rendered, "machines-api", "authorizationpolicy-machines-api-secrets.yaml")
	if _, err := os.Stat(policyPath); (err == nil) != on {
		t.Fatalf("the secrets AuthorizationPolicy rendered %v, want %v", err == nil, on)
	}
	if on {
		policy := readYAMLMap(t, policyPath)
		wantPolicy := map[string]any{
			"action": "DENY",
			"rules": []any{map[string]any{
				"from": []any{map[string]any{"source": map[string]any{"notPrincipals": []any{"cluster.local/ns/ate-system/sa/atenet-egress"}}}},
				"to":   []any{map[string]any{"operation": map[string]any{"ports": []any{"8081"}}}},
			}},
			"selector": map[string]any{"matchLabels": map[string]any{"app.kubernetes.io/name": "machines-api"}},
		}
		if !reflect.DeepEqual(policy["spec"], wantPolicy) {
			t.Errorf("the secrets AuthorizationPolicy = %v, want %v", policy["spec"], wantPolicy)
		}
	}

	files, err := filepath.Glob(filepath.Join(rendered, "substrate", "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("the render wrote no substrate component: %v", err)
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		enrolled := strings.Contains(string(data), "istio.io/dataplane-mode: ambient")
		if want := on && filepath.Base(f) == "deployment-atenet-egress.yaml"; enrolled != want {
			t.Errorf("%s: enrolled in ambient %v, want %v", filepath.Base(f), enrolled, want)
		}
	}
}

// readYAMLMap decodes the one object in the YAML file at path.
func readYAMLMap(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := yaml.Unmarshal(data, &out); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return out
}
