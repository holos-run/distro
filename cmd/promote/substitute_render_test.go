package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// TestSubstitutionOnRenders runs the committed-render gate's substitution
// check on two renders of one cluster on disk, which a test in the
// repository cannot hold: the plain render, with the module's example
// values, and the render with a site directory. It runs only when all three
// are named, and never prints a value:
//
//	PROMOTE_SUBST_COMMITTED  the plain render's tree of the cluster, deploy/clusters/<cluster>
//	PROMOTE_SUBST_CANDIDATE  the site render's tree of the cluster, <out>/clusters/<cluster>
//	PROMOTE_SUBST_SITE       the site directory
//	PROMOTE_SUBST_CLUSTER    the cluster
//
// It checks every file byte for byte but at the example values, as the gate
// checks the components artifact, then that the check refuses the
// candidate with one substituted value replaced, everywhere it is, by an
// address the site does not hold, and with one place alone changed.
func TestSubstitutionOnRenders(t *testing.T) {
	committedDir, candidateDir, siteDir := os.Getenv("PROMOTE_SUBST_COMMITTED"), os.Getenv("PROMOTE_SUBST_CANDIDATE"), os.Getenv("PROMOTE_SUBST_SITE")
	cluster := os.Getenv("PROMOTE_SUBST_CLUSTER")
	if committedDir == "" || candidateDir == "" || siteDir == "" || cluster == "" {
		t.Skip("PROMOTE_SUBST_COMMITTED, PROMOTE_SUBST_CANDIDATE, PROMOTE_SUBST_SITE and PROMOTE_SUBST_CLUSTER are not set")
	}
	committed, candidate, site := readDir(t, committedDir), readDir(t, candidateDir), readDir(t, siteDir)
	values := readSiteValues(site, cluster)

	check := func(cand map[string][]byte) (*substitution, int, error) {
		sub := newSubstitution()
		differ := 0
		for _, f := range sortedKeys(committed) {
			got, ok := cand[f]
			if !ok {
				t.Fatalf("%s is committed but not in the candidate", f)
			}
			if !bytes.Equal(got, committed[f]) {
				differ++
			}
			if err := sub.matchFile(f, committed[f], got); err != nil {
				return sub, differ, err
			}
		}
		if len(cand) != len(committed) {
			t.Fatalf("the candidate holds %d files, the committed render %d", len(cand), len(committed))
		}
		return sub, differ, sub.check(values)
	}

	sub, differ, err := check(candidate)
	if err != nil {
		t.Fatalf("the site's render: %v", err)
	}
	t.Logf("%d files, %d differ; %d example values seen, %d replaced by the site's", len(committed), differ, len(sub.to), sub.replaced())
	if sub.replaced() == 0 {
		return
	}

	// One substituted value, everywhere, in place of an address the site
	// does not hold.
	var real string
	for ex, v := range sub.to {
		if ex != v {
			real = v
			break
		}
	}
	bogus := "172.31.255.254"
	if values.has(kindIPv4, "192.0.2.1", bogus) {
		t.Fatalf("the site holds the address the test puts in place of a value")
	}
	all := map[string][]byte{}
	changed := 0
	for f, data := range candidate {
		all[f] = bytes.ReplaceAll(data, []byte(real), []byte(bogus))
		if !bytes.Equal(all[f], data) {
			changed++
		}
	}
	if _, _, err := check(all); err == nil {
		t.Errorf("a value not in the site, in %d files, passed", changed)
	} else {
		t.Logf("a value not in the site, in %d files: refused: %v", changed, err)
	}

	// The same value changed in one place alone.
	one := map[string][]byte{}
	done := false
	for _, f := range sortedKeys(candidate) {
		one[f] = candidate[f]
		if !done && bytes.Contains(candidate[f], []byte(real)) {
			one[f] = bytes.Replace(candidate[f], []byte(real), []byte(bogus), 1)
			done = true
		}
	}
	if _, _, err := check(one); err == nil {
		t.Errorf("a value changed in one place alone passed")
	} else {
		t.Logf("a value changed in one place alone: refused: %v", err)
	}
}

func readDir(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		files[filepath.ToSlash(rel)] = data
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
