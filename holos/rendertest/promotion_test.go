package rendertest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// promotionDigest stands in for the components artifact's digest, as
// cmd/render injects it in its second pass.
const promotionDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// promotionDocs reads every YAML document under dir, by its path from dir.
func promotionDocs(t *testing.T, dir string) map[string][]map[string]any {
	t.Helper()
	docs := map[string][]map[string]any{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".yaml") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		dec := yaml.NewDecoder(bytes.NewReader(data))
		for {
			var m map[string]any
			if err := dec.Decode(&m); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return err
			}
			if m != nil {
				docs[filepath.ToSlash(rel)] = append(docs[filepath.ToSlash(rel)], m)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return docs
}

// pfield reads a path of map keys from m, nil where one is missing.
func pfield(m any, keys ...string) any {
	for _, k := range keys {
		mm, ok := m.(map[string]any)
		if !ok {
			return nil
		}
		m = mm[k]
	}
	return m
}

// TestPromotionRender checks what the example cluster's artifacts hold for its Kargo
// (Promotion.kargo, components/promotion.cue), rendered as cmd/render's second
// pass renders them, with componentsDigest set:
//
//   - the kargo component holds the Project, its namespace labelled as a
//     Project's, the ProjectConfig that auto-promotes into the Stage, a
//     Warehouse on trusted/apps that selects cmd/render's tags lexically and
//     no sha256-<digest> tag, and a Stage whose argocd-update moves the root,
//     argocd-apps, with updateTargetRevision beside desiredRevision;
//   - the kargo Application ignores the ProjectConfig's autoPromotionEnabled,
//     so a freeze survives self-heal;
//   - no root Application, every Application syncs trusted/components at the
//     digest, and no AppProject allows anything but trusted.
//
// The committed render, git's, holds the same Kargo objects there, and
// none on any other cluster.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClusterSource does.
func TestPromotionRender(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue, holos, helm and kubectl on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()

	dir := module(t, nil)
	out := t.TempDir()
	args := []string{"holos", "render", "platform", "--write-to", out, "--selector", "cluster=" + exampleCluster, "--inject", "componentsDigest=" + promotionDigest}
	if o, err := run(dir, args...); err != nil {
		t.Fatalf("%s: %v:\n%s", strings.Join(args, " "), err, o)
	}
	docs := promotionDocs(t, filepath.Join(out, "clusters", exampleCluster, "components"))

	const (
		project   = "seabank-promotion"
		stage     = exampleCluster
		image     = "quay." + exampleDomain + "/trusted/apps"
		root      = "argocd-apps"
		trusted   = "oci://quay." + exampleDomain + "/trusted/"
		component = "oci://quay." + exampleDomain + "/trusted/components"
	)
	one := func(file string) map[string]any {
		t.Helper()
		d := docs[file]
		if len(d) != 1 {
			t.Fatalf("%s: %d documents, want 1", file, len(d))
		}
		return d[0]
	}

	ns := one("kargo/namespace-" + project + ".yaml")
	if pfield(ns, "metadata", "labels", "kargo.akuity.io/project") != "true" ||
		pfield(ns, "metadata", "labels", "pod-security.kubernetes.io/enforce") != "restricted" {
		t.Errorf("the Project's namespace is not labelled a restricted Project's: %v", pfield(ns, "metadata", "labels"))
	}
	if p := one("kargo/project-" + project + ".yaml"); pfield(p, "kind") != "Project" {
		t.Errorf("project-%s.yaml holds a %v", project, pfield(p, "kind"))
	}

	pc := one("kargo/projectconfig-" + project + ".yaml")
	policies, _ := pfield(pc, "spec", "promotionPolicies").([]any)
	if len(policies) != 1 || pfield(policies[0], "stageSelector", "name") != stage || pfield(policies[0], "autoPromotionEnabled") != true {
		t.Errorf("the ProjectConfig does not auto-promote into %s alone: %v", stage, policies)
	}

	wh := one("kargo/warehouse-apps.yaml")
	subs, _ := pfield(wh, "spec", "subscriptions").([]any)
	if len(subs) != 1 || pfield(subs[0], "image", "repoURL") != image || pfield(subs[0], "image", "imageSelectionStrategy") != "Lexical" {
		t.Fatalf("the Warehouse does not select %s lexically: %v", image, subs)
	}
	allow, _ := pfield(subs[0], "image", "allowTagsRegexes").([]any)
	if len(allow) != 1 {
		t.Fatalf("the Warehouse allows %v, want one expression", allow)
	}
	re := regexp.MustCompile(allow[0].(string))
	for tag, want := range map[string]bool{
		"00000856-20261208T155353Z-6ec250266204":                                  true,
		"sha256-09b54ebf06b1cb99204e6af74a57c76f381b83e1d1b9e501446eb6f67707385c": false,
		"00000845.00000012-20261208T150424Z-1fbee595b7d5-0123456789ab":            true,
		"99999999-x": false,
		"00000856-20261208T155353Z-6ec250266204-extra": false,
		"00000856-20261208T155353Z-6EC250266204":       false,
	} {
		if re.MatchString(tag) != want {
			t.Errorf("the Warehouse's %q matches %s: %v, want %v", re, tag, !want, want)
		}
	}

	st := one("kargo/stage-" + stage + ".yaml")
	steps, _ := pfield(st, "spec", "promotionTemplate", "spec", "steps").([]any)
	if len(steps) != 1 || pfield(steps[0], "uses") != "argocd-update" {
		t.Fatalf("the Stage's steps are %v, want one argocd-update", steps)
	}
	if pfield(steps[0], "retry", "timeout") != "20m" {
		t.Errorf("argocd-update's timeout is %v, want 20m: the root's sync outlasts the default five minutes", pfield(steps[0], "retry", "timeout"))
	}
	apps, _ := pfield(steps[0], "config", "apps").([]any)
	if len(apps) != 1 || pfield(apps[0], "name") != root || pfield(apps[0], "namespace") != "argocd" {
		t.Fatalf("the Stage updates %v, want the root %s", apps, root)
	}
	srcs, _ := pfield(apps[0], "sources").([]any)
	if len(srcs) != 1 ||
		pfield(srcs[0], "repoURL") != "oci://"+image ||
		pfield(srcs[0], "updateTargetRevision") != true ||
		pfield(srcs[0], "desiredRevision") != `${{ imageFrom("`+image+`").Digest }}` {
		t.Errorf("the Stage does not move the root to the Freight's digest: %v", srcs)
	}

	kargoApp := one("argocd-apps/application-kargo.yaml")
	ign, _ := pfield(kargoApp, "spec", "ignoreDifferences").([]any)
	found := false
	for _, i := range ign {
		jq, _ := pfield(i, "jqPathExpressions").([]any)
		if pfield(i, "kind") == "ProjectConfig" && len(jq) == 1 && jq[0] == ".spec.promotionPolicies[].autoPromotionEnabled" {
			found = true
		}
	}
	opts, _ := pfield(kargoApp, "spec", "syncPolicy", "syncOptions").([]any)
	respect := false
	for _, o := range opts {
		respect = respect || o == "RespectIgnoreDifferences=true"
	}
	if !found || !respect {
		t.Errorf("the kargo Application does not leave autoPromotionEnabled to a freeze: %v %v", ign, opts)
	}

	// The check before the sync (Promotion.policy): the shape policy and its
	// binding before the chart, and the attestation policy after it, called
	// only when an Application's spec changes, with both keys, never
	// mutating, and evaluated at admission alone.
	vap := one("kyverno/validatingadmissionpolicy-trusted-application-sources.yaml")
	if w, _ := pfield(vap, "metadata", "annotations", "argocd.argoproj.io/sync-wave").(string); w != "-1" {
		t.Errorf("the shape policy is at wave %q, want -1, before the chart", w)
	}
	if v, _ := json.Marshal(pfield(vap, "spec", "validations")); !strings.Contains(string(v), `^oci://quay\\.`+strings.ReplaceAll(exampleDomain, ".", `\\.`)+`/trusted/(apps|components)$`) {
		t.Errorf("the shape policy does not hold sources to the two trusted repositories: %s", v)
	}
	vapb := one("kyverno/validatingadmissionpolicybinding-trusted-application-sources.yaml")
	if pfield(vapb, "spec", "policyName") != "trusted-application-sources" {
		t.Errorf("the binding names %v", pfield(vapb, "spec", "policyName"))
	}
	ivpol := one("kyverno/imagevalidatingpolicy-trusted-artifacts-attested.yaml")
	if w, _ := pfield(ivpol, "metadata", "annotations", "argocd.argoproj.io/sync-wave").(string); w != "1" {
		t.Errorf("the attestation policy is at wave %q, want 1, after the chart", w)
	}
	checkAttestationConditions(t, ivpol, false)
	for _, p := range []any{vap, ivpol} {
		if ns := pfield(p, "spec", "matchConstraints", "namespaceSelector"); ns != nil {
			t.Errorf("a policy matches only the namespaces %v, want every Application", ns)
		}
	}
	if v, _ := json.Marshal(pfield(vap, "spec", "validations")); !strings.Contains(string(v), `oldObject.spec.project == 'platform'`) {
		t.Errorf("the shape policy's identity rule does not hold every platform Application: %s", v)
	}

	// The guard of the check: Kyverno at one replica or more, its
	// configuration and the policies changed only by Argo CD's sync of the
	// root, and Kyverno unable to delete its webhook configurations on the
	// way down.
	guard := one("kyverno/validatingadmissionpolicy-kyverno-guard.yaml")
	guardb := one("kyverno/validatingadmissionpolicybinding-kyverno-guard.yaml")
	if w, _ := pfield(guard, "metadata", "annotations", "argocd.argoproj.io/sync-wave").(string); w != "-1" ||
		pfield(guardb, "spec", "policyName") != "kyverno-guard" || fmt.Sprint(pfield(guardb, "spec", "validationActions")) != "[Deny]" {
		t.Errorf("the guard is at wave %q, binding %v", w, pfield(guardb, "spec"))
	}
	if v, _ := json.Marshal(guard); !strings.Contains(string(v), `dyn(object).spec.replicas \u003e= 1`) ||
		!strings.Contains(string(v), `deployments/scale`) || strings.Contains(string(v), `deployments/status`) {
		t.Errorf("the guard does not keep Kyverno's replicas: %s", v)
	}
	core := one("kyverno/clusterrole-kyverno:admission-controller:core.yaml")
	rules, _ := pfield(core, "rules").([]any)
	for _, r := range rules {
		if v, _ := json.Marshal(r); strings.Contains(string(v), "webhookconfigurations") && strings.Contains(string(v), "deletecollection") {
			t.Errorf("Kyverno may still delete its webhook configurations on the way down: %s", v)
		}
	}
	server := one("argocd/clusterrole-argocd-server.yaml")
	srules, _ := pfield(server, "rules").([]any)
	for _, r := range srules {
		g, _ := pfield(r, "apiGroups").([]any)
		v, _ := json.Marshal(pfield(r, "verbs"))
		for _, x := range g {
			if (x == "*" || x == "admissionregistration.k8s.io" || x == "policies.kyverno.io") &&
				(strings.Contains(string(v), "delete") || strings.Contains(string(v), "patch")) {
				t.Errorf("Argo CD's server may change %v: %s", x, v)
			}
		}
	}
	if pfield(ivpol, "spec", "validationConfigurations", "mutateDigest") != false ||
		pfield(ivpol, "spec", "evaluation", "background", "enabled") != false {
		t.Errorf("the attestation policy mutates or scans in the background: %v", pfield(ivpol, "spec"))
	}
	if pfield(ivpol, "spec", "failurePolicy") != "Fail" || fmt.Sprint(pfield(ivpol, "spec", "validationActions")) != "[Deny]" ||
		fmt.Sprint(pfield(vapb, "spec", "validationActions")) != "[Deny]" {
		t.Errorf("the check does not refuse: attestation policy %v %v, shape binding %v",
			pfield(ivpol, "spec", "failurePolicy"), pfield(ivpol, "spec", "validationActions"), pfield(vapb, "spec", "validationActions"))
	}
	if a, _ := pfield(ivpol, "spec", "attestors").([]any); len(a) != attestationKeyCount(t) {
		t.Errorf("the attestation policy has %d attestors, want one for each of the %d keys in attestation-keys", len(a), attestationKeyCount(t))
	}

	// The waves: every claim's AppProject and Application after every
	// platform Application, so the root reaches a claim only once the
	// platform is synced. A claim's objects carry holos.run/project.
	wave := func(d any) int {
		w, _ := pfield(d, "metadata", "annotations", "argocd.argoproj.io/sync-wave").(string)
		n, err := strconv.Atoi(w)
		if err != nil {
			return 0
		}
		return n
	}
	lastPlatform, firstClaim, claims := -1, 1<<30, 0
	for _, ds := range docs {
		for _, d := range ds {
			kind := pfield(d, "kind")
			if kind != "Application" && kind != "AppProject" {
				continue
			}
			if pfield(d, "metadata", "labels", "holos.run/project") != nil {
				claims++
				firstClaim = min(firstClaim, wave(d))
			} else if kind == "Application" {
				lastPlatform = max(lastPlatform, wave(d))
			}
		}
	}
	if claims == 0 || firstClaim <= lastPlatform {
		t.Errorf("%d claim objects from wave %d, not after the platform's last, %d", claims, firstClaim, lastPlatform)
	}

	// The default AppProject deploys nothing.
	def := one("argocd/appproject-default.yaml")
	if ds, _ := pfield(def, "spec", "destinations").([]any); len(ds) != 0 {
		t.Errorf("the default AppProject allows destinations %v", ds)
	}
	if cs, _ := pfield(def, "spec", "clusterResourceWhitelist").([]any); len(cs) != 0 {
		t.Errorf("the default AppProject allows cluster-scoped kinds %v", cs)
	}

	applications := 0
	for file, ds := range docs {
		for _, d := range ds {
			switch pfield(d, "kind") {
			case "Application":
				applications++
				name := pfield(d, "metadata", "name")
				if name == root {
					t.Errorf("%s: the root Application is rendered", file)
				}
				if pfield(d, "spec", "source", "repoURL") != component || pfield(d, "spec", "source", "targetRevision") != promotionDigest {
					t.Errorf("%s: Application %v syncs %v at %v", file, name, pfield(d, "spec", "source", "repoURL"), pfield(d, "spec", "source", "targetRevision"))
				}
			case "AppProject":
				repos, _ := pfield(d, "spec", "sourceRepos").([]any)
				for _, r := range repos {
					if s, _ := r.(string); !strings.HasPrefix(s, trusted) {
						t.Errorf("%s: AppProject %v allows %v", file, pfield(d, "metadata", "name"), r)
					}
				}
				if pfield(d, "spec", "signatureKeys") != nil {
					t.Errorf("%s: AppProject %v requires signature keys on an OCI source", file, pfield(d, "metadata", "name"))
				}
			}
		}
	}
	if applications == 0 {
		t.Error("the render holds no Application")
	}

	// The committed render: the Kargo objects on the example cluster, and
	// on no other.
	committed, err := filepath.Abs(filepath.Join("..", "deploy", "clusters"))
	if err != nil {
		t.Fatal(err)
	}
	clusters, err := os.ReadDir(committed)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range clusters {
		_, err := os.Stat(filepath.Join(committed, c.Name(), "components", "kargo", "stage-"+stage+".yaml"))
		if has := err == nil; has != (c.Name() == stage) {
			t.Errorf("the committed render of %s holds the Stage %s: %v", c.Name(), stage, has)
		}
	}
}

// checkAttestationConditions checks what the attestation policy is called for: a
// change of an Application's spec, not in a dry run, and, where fromGit, on a
// cluster that lets some Applications sync from git, one with an OCI source. An
// Application from git has nothing to attest: the shape policy says which may be
// one.
func checkAttestationConditions(t *testing.T, policy any, fromGit bool) {
	t.Helper()
	conds, _ := pfield(policy, "spec", "matchConditions").([]any)
	want := []string{"request.operation == 'CREATE' || object.spec != oldObject.spec", "!(has(request.dryRun) && request.dryRun)"}
	if fromGit {
		want = append(want, "exists(s, s.repoURL.startsWith('oci://'))")
	}
	var got []string
	for i, c := range conds {
		e := fmt.Sprint(pfield(c, "expression"))
		// The third lists the sources first, of which the end says enough.
		if i == 2 && fromGit && strings.HasSuffix(e, want[2]) {
			e = want[2]
		}
		got = append(got, e)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the attestation policy's matchConditions are %q, want %q", got, want)
	}
}

// attestationKeyCount is the number of committed attestation keys, current
// and retired, each of which the attestation policy names as an attestor.
func attestationKeyCount(t *testing.T) int {
	t.Helper()
	n := 0
	for _, dir := range []string{filepath.Join("..", "attestation-keys"), filepath.Join("..", "attestation-keys", "retired")} {
		files, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		for _, f := range files {
			if !f.IsDir() && strings.HasSuffix(f.Name(), ".pub") {
				n++
			}
		}
	}
	return n
}

// warnOnly names the clusters whose second check only warns on purpose
// (#Cluster.promotion.enforce false, holos/clusters.cue), as during a
// cutover. The change that sets a cluster's floor removes it here. ate1's
// warns for good, so its owner keeps changing its Applications by hand (the
// Private_Site_Overlay planning project,
// cut-ate1-over-to-its-trusted-artifact).
var warnOnly = map[string]bool{"ate1": true}

// byHand names the clusters whose Stage promotes only when someone asks
// (#Cluster.promotion.autoPromote false, holos/clusters.cue): ate1, which
// Evan works on live, and whose Applications sync only when asked too.
var byHand = map[string]bool{"ate1": true}

// TestPromotionEnforcedOnEveryCluster checks the committed render of every
// cluster that promotes, one with a Kargo Stage of its own name
// (Promotion.enabled, components/promotion.cue): the second check refuses,
// with the shape and guard bindings at Deny and the attestation policy at
// Deny with its webhook failing closed, one attestor for each committed key,
// a Warehouse that ignores the tags below the cluster's floor, and a
// ProjectConfig that promotes on its own unless the cluster promotes by
// hand. A cluster with the policy but no Stage is an error too, since the
// Stage is how this test finds a cluster that promotes.
func TestPromotionEnforcedOnEveryCluster(t *testing.T) {
	committed, err := filepath.Abs(filepath.Join("..", "deploy", "clusters"))
	if err != nil {
		t.Fatal(err)
	}
	clusters, err := os.ReadDir(committed)
	if err != nil {
		t.Fatal(err)
	}
	keys := attestationKeyCount(t)
	promoting := 0
	for _, c := range clusters {
		name := c.Name()
		comps := filepath.Join(committed, name, "components")
		_, stageErr := os.Stat(filepath.Join(comps, "kargo", "stage-"+name+".yaml"))
		_, policyErr := os.Stat(filepath.Join(comps, "kyverno", "imagevalidatingpolicy-trusted-artifacts-attested.yaml"))
		if stageErr != nil {
			if policyErr == nil {
				t.Errorf("%s: the attestation policy without a Stage of its own", name)
			}
			continue
		}
		promoting++
		t.Run(name, func(t *testing.T) {
			docs := promotionDocs(t, filepath.Join(comps, "kyverno"))
			one := func(file string) map[string]any {
				t.Helper()
				if len(docs[file]) != 1 {
					t.Fatalf("%s: %d documents, want 1", file, len(docs[file]))
				}
				return docs[file][0]
			}
			ivpol := one("imagevalidatingpolicy-trusted-artifacts-attested.yaml")
			vapb := one("validatingadmissionpolicybinding-trusted-application-sources.yaml")
			guardb := one("validatingadmissionpolicybinding-kyverno-guard.yaml")
			// marina's projects sync their own repositories.
			checkAttestationConditions(t, ivpol, name == "marina")
			if a, _ := pfield(ivpol, "spec", "attestors").([]any); len(a) != keys {
				t.Errorf("the attestation policy has %d attestors, want %d", len(a), keys)
			}
			deny := pfield(ivpol, "spec", "failurePolicy") == "Fail" &&
				fmt.Sprint(pfield(ivpol, "spec", "validationActions")) == "[Deny]" &&
				fmt.Sprint(pfield(vapb, "spec", "validationActions")) == "[Deny]" &&
				fmt.Sprint(pfield(guardb, "spec", "validationActions")) == "[Deny]"
			// A cluster that refuses has a floor its Warehouse keeps
			// (#Cluster.promotion.floor): no Freight rendered before the
			// check refused.
			kargo := promotionDocs(t, filepath.Join(comps, "kargo"))
			wh := kargo["warehouse-apps.yaml"]
			// Its Stage promotes on its own unless the cluster promotes
			// by hand (#Cluster.promotion.autoPromote).
			for _, pc := range kargo["projectconfig-seabank-promotion.yaml"] {
				policies, _ := pfield(pc, "spec", "promotionPolicies").([]any)
				if len(policies) != 1 || pfield(policies[0], "autoPromotionEnabled") != !byHand[name] {
					t.Errorf("the ProjectConfig's autoPromotionEnabled is not %v: %v", !byHand[name], policies)
				}
			}
			if len(kargo["projectconfig-seabank-promotion.yaml"]) != 1 {
				t.Errorf("projectconfig-seabank-promotion.yaml: %d documents, want 1", len(kargo["projectconfig-seabank-promotion.yaml"]))
			}
			if ig, _ := pfield(wh[0], "spec", "subscriptions").([]any); !warnOnly[name] && (len(ig) != 1 || pfield(ig[0], "image", "ignoreTagsRegexes") == nil) {
				t.Errorf("the Warehouse ignores no tag below the cluster's floor: %v", pfield(wh[0], "spec", "subscriptions"))
			}
			if deny == warnOnly[name] {
				t.Errorf("the check refuses: %v, want %v: attestation policy %v %v, shape binding %v, guard binding %v", deny, !warnOnly[name],
					pfield(ivpol, "spec", "failurePolicy"), pfield(ivpol, "spec", "validationActions"),
					pfield(vapb, "spec", "validationActions"), pfield(guardb, "spec", "validationActions"))
			}
		})
	}
	if promoting == 0 {
		t.Error("no cluster promotes")
	}
}
