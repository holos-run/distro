package rendertest

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// pinFlag reports whether pins/<cluster>.cue sets field: true in the block of
// pin, such as holosAuthenticator's groupGrantsOnly.
func pinFlag(t *testing.T, cluster, pin, field string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "pins", cluster+".cue"))
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)\n\t` + pin + `: \{\n.*?\n\t\}\n`).FindString(string(data))
	return regexp.MustCompile(`\n\t\t` + field + `: +true\n`).MatchString(block)
}

// readDocs decodes every object in the YAML files of dir as a map.
func readDocs(t *testing.T, dir string) []map[string]any {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var docs []map[string]any
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		for {
			var d map[string]any
			if err := dec.Decode(&d); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			if d != nil {
				docs = append(docs, d)
			}
		}
	}
	return docs
}

// field is the value at path in d, or nil.
func field(d any, path ...string) any {
	for _, p := range path {
		m, ok := d.(map[string]any)
		if !ok {
			return nil
		}
		d = m[p]
	}
	return d
}

// find is the object of kind and name in docs, or nil.
func find(docs []map[string]any, kind, name string) map[string]any {
	for _, d := range docs {
		if d["kind"] == kind && field(d, "metadata", "name") == name {
			return d
		}
	}
	return nil
}

// TestSharedEntriesRemoved checks, on every cluster, the second release of
// each move to a claim's own objects
// (the-shared-entries-and-the-hook-job-removed), as its pins set it.
//
//   - The impersonator's shared ClusterRole names users and groups, each rule
//     at least one, since an empty resourceNames would allow every name, and
//     the Backend's anyOf is never empty. With
//     holosAuthenticator.groupGrantsOnly neither names a claim's owner or
//     editor group, and every claim renders its GroupGrant and impersonator
//     ClusterRole; without it, both name every claim's owner and editor
//     groups.
//   - With holosController.atespacesOnly no claim renders the atespace hook
//     Job, and each renders its Atespace.
//   - With machinesAPI.claimObjectsOnly the server has no MACHINES_API_APPS,
//     the shared robots Role is gone, the waypoint's shared
//     AuthorizationPolicy is still there, ALLOW, with no rules, and its
//     RequestAuthentication takes kubectl's audience alone.
func TestSharedEntriesRemoved(t *testing.T) {
	clusters, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, cdir := range clusters {
		cluster := filepath.Base(cdir)
		t.Run(cluster, func(t *testing.T) {
			grantsOnly := pinFlag(t, cluster, "holosAuthenticator", "groupGrantsOnly")
			atespacesOnly := pinFlag(t, cluster, "holosController", "atespacesOnly")
			claimsOnly := pinFlag(t, cluster, "machinesAPI", "claimObjectsOnly")

			claims, err := filepath.Glob(filepath.Join(cdir, "components", "project-*"))
			if err != nil {
				t.Fatal(err)
			}

			auth := readDocs(t, filepath.Join(cdir, "components", "seabank-authenticator"))
			role := find(auth, "ClusterRole", "seabank-authenticator-impersonator")
			if role == nil {
				t.Fatal("no ClusterRole seabank-authenticator-impersonator")
			}
			rules, _ := role["rules"].([]any)
			if len(rules) == 0 {
				t.Fatal("the impersonator's ClusterRole has no rules")
			}
			var groups []string
			for _, r := range rules {
				names := strs(field(r, "resourceNames"))
				if len(names) == 0 {
					t.Errorf("the impersonator's rule %v has no resourceNames, which would allow every name", r)
				}
				if slices.Contains(strs(field(r, "resources")), "groups") {
					groups = names
				}
			}
			backend := find(auth, "Backend", "kubernetes")
			anyOf := strs(field(backend, "spec", "groupMapping", "anyOf"))
			if len(anyOf) == 0 {
				t.Error("the Backend's anyOf is empty")
			}
			for _, c := range claims {
				claim := strings.TrimPrefix(filepath.Base(c), "project-")
				for _, role := range []string{"owner", "editor"} {
					g := "/projects/" + claim + "/roles/" + role
					if slices.Contains(groups, g) == grantsOnly || slices.Contains(anyOf, g) == grantsOnly {
						t.Errorf("%s: the impersonator names it %v and the Backend %v; groupGrantsOnly is %v",
							g, slices.Contains(groups, g), slices.Contains(anyOf, g), grantsOnly)
					}
				}
				docs := readDocs(t, c)
				if grantsOnly && (find(docs, "GroupGrant", "project-"+claim) == nil ||
					find(docs, "ClusterRole", "seabank-authenticator-impersonator-project-"+claim) == nil) {
					t.Errorf("%s: groupGrantsOnly is set, but the claim renders no GroupGrant or impersonator ClusterRole of its own", claim)
				}
				job := find(docs, "Job", "atespace-"+claim) != nil
				if atespacesOnly && (job || find(docs, "Atespace", claim) == nil) {
					t.Errorf("%s: atespacesOnly is set, but the claim renders the Job %v and no Atespace of its own", claim, job)
				}
			}

			mdir := filepath.Join(cdir, "components", "machines-api")
			if _, err := os.Stat(mdir); err != nil || !claimsOnly {
				return
			}
			docs := readDocs(t, mdir)
			if find(docs, "Role", "machines-api-robots") != nil || find(docs, "RoleBinding", "machines-api-robots") != nil {
				t.Error("claimObjectsOnly is set, but the shared robots Role or its binding is rendered")
			}
			for _, c := range field(find(docs, "Deployment", "machines-api"), "spec", "template", "spec", "containers").([]any) {
				for _, e := range field(c, "env").([]any) {
					if field(e, "name") == "MACHINES_API_APPS" {
						t.Error("claimObjectsOnly is set, but the server has MACHINES_API_APPS")
					}
				}
			}
			ap := find(docs, "AuthorizationPolicy", rolesWaypoint)
			if ap == nil {
				t.Fatalf("no AuthorizationPolicy %s: without an ALLOW policy the waypoint admits everything", rolesWaypoint)
			}
			if field(ap, "spec", "action") != "ALLOW" || field(ap, "spec", "rules") != nil {
				t.Errorf("the waypoint's shared AuthorizationPolicy is %v, want ALLOW with no rules", ap["spec"])
			}
			ra := find(docs, "RequestAuthentication", rolesWaypoint)
			jwt, _ := field(ra, "spec", "jwtRules").([]any)
			if len(jwt) != 1 || !slices.Equal(strs(field(jwt[0], "audiences")), []string{"kubectl"}) {
				t.Errorf("the waypoint's shared RequestAuthentication has %v, want one rule for kubectl's audience alone", jwt)
			}
		})
	}
}

// TestSharedEntriesPins checks that cue vet refuses each second-release pin
// on a release before the one with its per-claim objects.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestSharedEntriesPins(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	data, err := os.ReadFile(filepath.Join("..", "pins", "marina.cue"))
	if err != nil {
		t.Fatal(err)
	}
	marina := string(data)
	for _, tc := range []struct {
		pin, version, message string
	}{
		{"holosAuthenticator", "0.22.0", "holosAuthenticator.groupGrantsOnly is set, but holos-authenticator 0.22.0 is before 0.23.0"},
		{"holosController", "0.24.2", "holosController.atespacesOnly is set, but holos-controller 0.24.2 is before 0.25.0"},
		{"machinesAPI", "0.11.0", "machinesAPI.claimObjectsOnly is set, but machines-api 0.11.0 is before 0.12.0"},
	} {
		t.Run(tc.pin, func(t *testing.T) {
			block := regexp.MustCompile(`(?s)\n\t` + tc.pin + `: \{\n.*?\n\t\}\n`)
			cur := block.FindString(marina)
			if cur == "" {
				t.Fatalf("pins/marina.cue has no %s block", tc.pin)
			}
			next := regexp.MustCompile(`\n\t\tversion: +"[^"]*"`).ReplaceAllString(cur, "\n\t\tversion: \""+tc.version+"\"")
			dir := module(t, map[string]string{filepath.Join("pins", "marina.cue"): strings.Replace(marina, cur, next, 1)})
			got, err := run(dir, "cue", "vet", "-c", ".")
			switch {
			case err == nil:
				t.Errorf("cue vet passed, want it to fail with %q", tc.message)
			case !strings.Contains(got, tc.message):
				t.Errorf("cue vet failed without %q:\n%s", tc.message, got)
			}
		})
	}
}

// TestMachinesWatchOnlyNeedsClaimObjects checks that cue vet refuses a
// cluster that runs machines-api 0.13.0 or later, which finds its apps by the
// labelled Namespaces alone, without machinesAPI.claimObjectsOnly, the pin
// set once the labels and the watch's grant are verified there (clusters.cue).
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestMachinesWatchOnlyNeedsClaimObjects(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	data, err := os.ReadFile(filepath.Join("..", "pins", "marina.cue"))
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`\n\t\tclaimObjectsOnly: +true\n`)
	if !re.Match(data) {
		t.Fatal("pins/marina.cue does not set machinesAPI.claimObjectsOnly")
	}
	dir := module(t, map[string]string{filepath.Join("pins", "marina.cue"): re.ReplaceAllString(string(data), "\n")})
	const message = "but sets no pins.machinesAPI.claimObjectsOnly"
	got, err := run(dir, "cue", "vet", "-c", ".")
	switch {
	case err == nil:
		t.Errorf("cue vet passed, want it to fail with %q", message)
	case !strings.Contains(got, message):
		t.Errorf("cue vet failed without %q:\n%s", message, got)
	}
}
