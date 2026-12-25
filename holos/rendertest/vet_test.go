package rendertest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestVetCoversEveryPackage checks that vet.sh, which vets the packages in
// groups, vets each directory with a CUE file that git tracks, and nothing
// else, and that it fails when any group fails and still vets the others.
func TestVetCoversEveryPackage(t *testing.T) {
	out, err := run("..", "bash", "vet.sh", "list")
	if err != nil {
		t.Fatalf("vet.sh list: %v:\n%s", err, out)
	}
	got := strings.Fields(out)
	var want []string
	for _, d := range vetEverything(t)[2:] {
		want = append(want, strings.TrimSuffix(d, "/."))
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("vet.sh vets %v, want the directories with a CUE file, %v", got, want)
	}

	// A cue that fails on the first package alone, and logs what it is given.
	dir, bin := t.TempDir(), t.TempDir()
	log := filepath.Join(bin, "log")
	script, err := os.ReadFile(filepath.Join("..", "vet.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		filepath.Join(dir, "vet.sh"): string(script),
		filepath.Join(bin, "cue"):    "#!/bin/sh\necho \"$@\" >>" + log + "\ncase \"$*\" in *./p00*) exit 1;; esac\n",
	} {
		if err := os.WriteFile(name, []byte(data), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	vet := func() ([]string, error) {
		os.Remove(log)
		_, err := run(dir, "env", "PATH="+bin+":"+os.Getenv("PATH"), "bash", "vet.sh")
		data, _ := os.ReadFile(log)
		return strings.Split(strings.TrimSpace(string(data)), "\n"), err
	}
	for i := range 45 {
		p := filepath.Join(dir, "p"+string(rune('0'+i/10))+string(rune('0'+i%10)))
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "p.cue"), []byte("package p\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if groups, err := vet(); err == nil || len(groups) != 3 {
		t.Errorf("with a failing first group: %v after %d groups, want an error after 3", err, len(groups))
	}
	if err := os.RemoveAll(filepath.Join(dir, "p00")); err != nil {
		t.Fatal(err)
	}
	if groups, err := vet(); err != nil || len(strings.Fields(strings.Join(groups, " "))) != 3+44 {
		t.Errorf("with every group passing: %v, vetted %v", err, groups)
	}
}
