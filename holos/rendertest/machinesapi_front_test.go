package rendertest

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// marinaFrontPins is pins/marina.cue at version with workerPools and secrets
// set, as from 0.9.0, machinesAPI.registryFront set or not, and
// holos-controller at controller, or as marina pins it when empty.
func marinaFrontPins(t *testing.T, version string, front bool, controller string) string {
	t.Helper()
	pins := marinaSecretsPins(t, version, true)
	pins = regexp.MustCompile(`\t\tregistryFront: +(true|false)\n`).ReplaceAllString(pins, "")
	if front {
		pins = strings.Replace(pins, "\t\tsecrets:     true\n", "\t\tsecrets:     true\n\t\tregistryFront: true\n", 1)
	}
	if controller != "" {
		block := regexp.MustCompile(`(?s)\n\tholosController: \{\n.*?\n\t\}\n`)
		old := block.FindString(pins)
		if old == "" {
			t.Fatalf("pins/marina.cue has no holosController block")
		}
		b := regexp.MustCompile(`\t\tversion: +"[^"]*"\n`).ReplaceAllString(old, "\t\tversion: \""+controller+"\"\n")
		pins = strings.Replace(pins, old, b, 1)
	}
	return pins
}

// TestMachinesAPIRegistryFrontPin checks that machinesAPI.registryFront
// moves with the version and the controller: cue vet refuses it on a
// release before 0.10.0, which would not read the robots, and with a
// holos-controller before 0.24.1, which rejects spec.robot or never makes
// the robot on Quay 3.17.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestMachinesAPIRegistryFrontPin(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	for _, tc := range []struct {
		version    string
		front      bool
		controller string
		message    string
	}{
		{"0.9.0", true, "", "machinesAPI.registryFront is set, but machines-api 0.9.0 is before 0.10.0"},
		{"0.10.0", true, "0.24.0", "machinesAPI.registryFront needs holosController 0.24.1 or later"},
		{"0.10.0", true, "", ""},
		{"0.10.0", false, "", ""},
		{"0.9.0", false, "", ""},
	} {
		t.Run(fmt.Sprintf("%s front %v controller %q", tc.version, tc.front, tc.controller), func(t *testing.T) {
			dir := module(t, map[string]string{filepath.Join("pins", "marina.cue"): marinaFrontPins(t, tc.version, tc.front, tc.controller)})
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

// frontEnv is the server's registry front env in objects.
func frontEnv(objects []renderedObject) map[string]string {
	env := map[string]string{}
	for _, o := range objects {
		if o.Kind != "Deployment" || o.Metadata.Name != "machines-api" {
			continue
		}
		for _, c := range o.Spec.Template.Spec.Containers {
			for _, e := range c.Env {
				if strings.HasPrefix(e.Name, "MACHINES_API_ROBOT_") {
					env[e.Name] = e.Value
				}
			}
		}
	}
	return env
}

// TestMachinesAPIRegistryFrontWiring checks that no cluster renders the
// registry front while no pin sets it, and renders machines-api and the
// sample claim for marina at 0.10.0 in a copy of the module, with the pin
// and without it. With it: the server's robot env; the Role that lets it get
// each opted-in claim's robot Secret by name, and no other Secret; the
// claim's Organization declaring the robot, write, with its Secret in
// machines-api's namespace; and the ReferenceGrant there that lets that
// Organization alone write that Secret alone. Without it: none of these.
//
// The scratch renders run only with RENDERTEST_TOOLS=1.
func TestMachinesAPIRegistryFrontWiring(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		for _, o := range readRenderedObjects(t, dir) {
			if strings.Contains(o.Metadata.Name, "robot") && o.Kind != "Secret" {
				t.Errorf("%s: %s %s renders the registry front, which no cluster pins yet", dir, o.Kind, o.Metadata.Name)
			}
		}
		if env := frontEnv(readRenderedObjects(t, dir)); len(env) > 0 {
			t.Errorf("%s: machines-api has the registry front's env %v, which no cluster pins yet", dir, env)
		}
	}
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to render with the pin and without it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprintf("front %v", on), func(t *testing.T) {
			checkFrontRender(t, on)
		})
	}
}

func checkFrontRender(t *testing.T, on bool) {
	t.Helper()
	dir := module(t, map[string]string{filepath.Join("pins", "marina.cue"): marinaFrontPins(t, "0.10.0", on, "")})
	vendorAs(t, dir, "0.10.0")
	claim := machinesSampleClaim
	for _, args := range [][]string{
		{"holos", "render", "component", "./components/machines-api", "-t", "clusterName=marina", "-t", "holos_component_name=machines-api", "--write-to", "rendered"},
		{"holos", "render", "component", "./components/project", "-t", "project=" + claim, "-t", "clusterName=marina", "-t", "holos_component_name=project-" + claim, "--write-to", "rendered"},
	} {
		if got, err := run(dir, args...); err != nil {
			t.Fatalf("%s: %v:\n%s", strings.Join(args[:4], " "), err, got)
		}
	}
	rendered := filepath.Join(dir, "rendered", "clusters", "marina", "components")
	objects := readRenderedObjects(t, filepath.Join(rendered, "machines-api"))
	want := map[string]string{}
	if on {
		want = map[string]string{"MACHINES_API_ROBOT_NAMESPACE": "machines-api", "MACHINES_API_ROBOT_SECRET": "robot-{app}"}
	}
	if env := frontEnv(objects); !maps.Equal(env, want) {
		t.Errorf("the robot env is %v, want %v", env, want)
	}
	var role, binding bool
	for _, o := range objects {
		switch {
		case o.Kind == "Role" && o.Metadata.Name == "machines-api-robots":
			role = true
			if len(o.Rules) != 1 || !slices.Equal(o.Rules[0].Resources, []string{"secrets"}) || !slices.Equal(o.Rules[0].Verbs, []string{"get"}) ||
				len(o.Rules[0].ResourceNames) == 0 || !slices.Contains(o.Rules[0].ResourceNames, "robot-"+claim) {
				t.Errorf("the robots Role's rules are %+v, want get on the robot Secrets by name", o.Rules)
			}
			for _, n := range o.Rules[0].ResourceNames {
				if !strings.HasPrefix(n, "robot-") {
					t.Errorf("the robots Role names Secret %s", n)
				}
			}
		case o.Kind == "RoleBinding" && o.Metadata.Name == "machines-api-robots":
			binding = len(o.Subjects) == 1 && o.Subjects[0].Name == "machines-api" && o.Subjects[0].Namespace == "machines-api"
		}
	}
	if role != on || binding != on {
		t.Errorf("the robots Role %v and binding %v, want %v", role, binding, on)
	}

	org := readYAMLMap(t, filepath.Join(rendered, "project-"+claim, "organization-"+claim+".yaml"))
	robot := org["spec"].(map[string]any)["robot"]
	var wantRobot any
	if on {
		wantRobot = map[string]any{"name": "machines_api", "role": "write",
			"secretRef": map[string]any{"namespace": "machines-api", "name": "robot-" + claim}}
	}
	if !reflect.DeepEqual(robot, wantRobot) {
		t.Errorf("the Organization's robot is %v, want %v", robot, wantRobot)
	}
	grantPath := filepath.Join(rendered, "project-"+claim, "referencegrant-robot-"+claim+".yaml")
	if _, err := os.Stat(grantPath); (err == nil) != on {
		t.Fatalf("the robot's ReferenceGrant rendered %v, want %v", err == nil, on)
	}
	if on {
		grant := readYAMLMap(t, grantPath)
		if ns := grant["metadata"].(map[string]any)["namespace"]; ns != "machines-api" {
			t.Errorf("the robot's ReferenceGrant is in %v", ns)
		}
		wantSpec := map[string]any{
			"from": []any{map[string]any{"group": "quay.holos.run", "kind": "Organization", "namespace": claim}},
			"to":   []any{map[string]any{"group": "", "kind": "Secret", "name": "robot-" + claim}},
		}
		if !reflect.DeepEqual(grant["spec"], wantSpec) {
			t.Errorf("the robot's ReferenceGrant = %v, want %v", grant["spec"], wantSpec)
		}
	}
}
