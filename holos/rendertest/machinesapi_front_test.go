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
	return marinaPinsWith(t, machinesPin{version: version, pools: true, secrets: true, front: front}, controller)
}

// pinsRegistryFront reports whether pins/<cluster>.cue sets
// machinesAPI.registryFront.
func pinsRegistryFront(t *testing.T, cluster string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "pins", cluster+".cue"))
	if err != nil {
		t.Fatal(err)
	}
	block := reMachinesBlock.FindString(string(data))
	return regexp.MustCompile(`\n\t\tregistryFront: +true\n`).MatchString(block)
}

// pinsClaimObjectsOnly reports whether cluster's pins set
// machinesAPI.claimObjectsOnly, so the shared robots Role leaves the render
// and each opted-in claim's own Role alone grants its robot Secret.
func pinsClaimObjectsOnly(t *testing.T, cluster string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "pins", cluster+".cue"))
	if err != nil {
		t.Fatal(err)
	}
	block := reMachinesBlock.FindString(string(data))
	return regexp.MustCompile(`\n\t\tclaimObjectsOnly: +true\n`).MatchString(block)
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

// TestMachinesAPIRegistryFrontWiring checks that each cluster renders the
// registry front exactly when its pins set machinesAPI.registryFront: the
// server's robot env and its robots Role in machines-api, and a robot
// ReferenceGrant in each opted-in claim's component. Where the pins also set
// machinesAPI.claimObjectsOnly the shared robots Role is not rendered, and
// each claim's own Role, machines-api-robots-<claim>, is in its stead. A
// cluster with no opted-in claim, a Namespace labelled machines.holos.run/app,
// as shipyard before its first, renders no grant and no claim's Role. Then it renders
// machines-api and the sample claim for marina at 0.10.0 in a copy of the
// module, with the pin and without it. With it: the server's robot env; the
// Role that lets it get each opted-in claim's robot Secret by name, and no
// other Secret; the claim's Organization declaring the robot, write, with
// its Secret in machines-api's namespace; and the ReferenceGrant there that
// lets that Organization alone write that Secret alone. Without it: none of
// these.
//
// The scratch renders run only with RENDERTEST_TOOLS=1.
func TestMachinesAPIRegistryFrontWiring(t *testing.T) {
	clusters, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, cdir := range clusters {
		cluster := filepath.Base(cdir)
		pinned, only := false, false
		if _, err := os.Stat(filepath.Join("..", "pins", cluster+".cue")); err == nil {
			pinned = pinsRegistryFront(t, cluster)
			only = pinsClaimObjectsOnly(t, cluster)
		}
		var env, role, claimRole, grant, optedIn bool
		dirs, err := filepath.Glob(filepath.Join(cdir, "components", "*"))
		if err != nil {
			t.Fatal(err)
		}
		for _, dir := range dirs {
			objects := readRenderedObjects(t, dir)
			if filepath.Base(dir) == "machines-api" {
				env = len(frontEnv(objects)) > 0
			}
			for _, o := range objects {
				switch {
				case o.Kind == "Role" && o.Metadata.Name == "machines-api-robots":
					role = true
				case o.Kind == "Role" && strings.HasPrefix(o.Metadata.Name, "machines-api-robots-"):
					claimRole = true
				case o.Kind == "ReferenceGrant" && strings.HasPrefix(o.Metadata.Name, "robot-"):
					grant = true
				}
				if _, ok := o.Metadata.Labels["machines.holos.run/app"]; ok && o.Kind == "Namespace" {
					optedIn = true
				}
			}
		}
		if env != pinned || role != (pinned && !only) || grant != (pinned && optedIn) {
			t.Errorf("%s: renders the robot env %v, the robots Role %v and a robot grant %v; its pins set registryFront %v and claimObjectsOnly %v, and an opted-in claim %v",
				cluster, env, role, grant, pinned, only, optedIn)
		}
		if cluster == machinesSampleCluster && !optedIn {
			t.Errorf("%s: renders no Namespace labelled machines.holos.run/app, so the robot grant and the claim's Role go unchecked", cluster)
		}
		if pinned && only && optedIn && !claimRole {
			t.Errorf("%s: its pins set registryFront and claimObjectsOnly, but no claim renders a Role machines-api-robots-<claim>", cluster)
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
