package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/content/memory"
)

// memoryRegistry is a pushTarget of one memory store per repository.
type memoryRegistry map[string]*memory.Store

func (m memoryRegistry) target(repo string) (target, error) {
	if m[repo] == nil {
		m[repo] = memory.New()
	}
	return m[repo], nil
}

func TestParseCluster(t *testing.T) {
	none := func(string) string { return "" }
	for _, tc := range []struct {
		args []string
		want options
		err  string
	}{
		{args: []string{"--cluster", "marina"}, want: options{holos: "holos", cluster: "marina"}},
		{args: []string{"--cluster", "marina", "--site-dir", "s", "--registry", "r:5000", "--registry-config", "c.json"},
			want: options{holos: "holos", cluster: "marina", siteDir: "s", registry: "r:5000", registryConfig: "c.json"}},
		{args: []string{"--cluster", "marina", "--out", "o"}, err: "--out is not taken with --cluster"},
		{args: []string{"--registry", "r"}, err: "need --cluster"},
		{args: []string{"--registry-config", "c"}, err: "need --cluster"},
	} {
		got, err := parse(tc.args, &bytes.Buffer{}, none)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("parse(%q): err = %v, want %q", tc.args, err, tc.err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("parse(%q) = %+v, %v, want %+v", tc.args, got, err, tc.want)
		}
	}
}

// TestArtifactRender renders marina into its two artifacts twice, into memory
// stores in place of its Quay, and checks:
//
//   - both renders give the same two digests and the same output;
//   - the components artifact holds no Application or AppProject, and the
//     apps artifact holds them, with no root Application, each syncing a
//     directory of the components artifact in marina's trusted organization
//     by its digest;
//   - git status is as it was: nothing is written into holos/.
//
// It runs only with RENDERTEST_TOOLS=1, as TestSiteRender does.
func TestArtifactRender(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with the tools holos/tools.sh installs", toolsVar)
	}
	before := gitStatus(t)
	ctx := context.Background()
	render := func() (result, memoryRegistry) {
		t.Helper()
		var log, out bytes.Buffer
		r, err := newRenderer(filepath.Join("..", "..", "holos"), &log)
		if err != nil {
			t.Fatal(err)
		}
		// The test runs in a checkout being changed as often as not.
		r.allowDirty = true
		reg := memoryRegistry{}
		if err := r.renderArtifacts(ctx, artifactOptions{cluster: "marina", registry: "registry.test"}, reg.target, &out); err != nil {
			t.Fatalf("%v:\n%s", err, log.String())
		}
		var res result
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatalf("%v:\n%s", err, out.String())
		}
		return res, reg
	}
	one, reg := render()
	two, _ := render()
	if one != two {
		t.Errorf("two renders of one commit:\n%+v\n%+v", one, two)
	}
	if one.Components.Repository != "registry.test/candidates/components" || one.Apps.Repository != "registry.test/candidates/apps" {
		t.Errorf("repositories %s and %s", one.Components.Repository, one.Apps.Repository)
	}

	files := func(repo, ref string) map[string]string {
		t.Helper()
		s := reg[repo]
		desc, m := fetchManifest(t, s, ref)
		if desc.Digest.String() != map[string]string{one.Components.Repository: one.Components.Digest, one.Apps.Repository: one.Apps.Digest}[repo] {
			t.Errorf("%s:%s is %s", repo, ref, desc.Digest)
		}
		l, err := content.FetchAll(ctx, s, m.Layers[0])
		if err != nil {
			t.Fatal(err)
		}
		_, entries := readLayer(t, l)
		out := map[string]string{}
		for _, e := range entries {
			out[e.hdr.Name] = string(e.data)
		}
		if repo == one.Apps.Repository && m.Annotations[componentsAnnotation] != one.Components.Digest {
			t.Errorf("the apps artifact names components %s, want %s", m.Annotations[componentsAnnotation], one.Components.Digest)
		}
		return out
	}
	comps := files(one.Components.Repository, one.Tag)
	apps := files(one.Apps.Repository, one.Tag)

	for name, data := range comps {
		if strings.Contains(data, "\nkind: Application\n") || strings.Contains(data, "\nkind: AppProject\n") {
			t.Errorf("the components artifact holds %s", name)
		}
	}
	if _, ok := comps["components/cert-manager/"]; !ok {
		t.Error("the components artifact has no components/cert-manager/")
	}
	if _, ok := apps["components/argocd-apps/application-argocd-apps.yaml"]; ok {
		t.Error("the apps artifact holds the root Application")
	}
	hello := apps["components/argocd-apps/application-hello.yaml"]
	for _, want := range []string{
		"/trusted/components\n",
		"repoURL: oci://",
		"targetRevision: " + one.Components.Digest + "\n",
		"path: components/hello\n",
	} {
		if !strings.Contains(hello, want) {
			t.Errorf("application-hello.yaml has no %q:\n%s", want, hello)
		}
	}
	if !strings.Contains(apps["components/project-hello-two/application-hello-two.yaml"], "path: projects/hello-two\n") {
		t.Error("the claim hello-two's Application does not sync projects/hello-two")
	}
	if after := gitStatus(t); after != before {
		t.Errorf("git status changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}
