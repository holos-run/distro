package rendertest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestVetCoversEveryPackage checks that vet.sh, which runs a process for
// each package, vets each directory with a CUE file that git tracks, and nothing
// else, and that it fails when any package fails and still vets
// the others, and prints the same errors once.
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

	// A cue that fails on the first three packages, and logs what it is given.
	dir, bin := t.TempDir(), t.TempDir()
	log := filepath.Join(bin, "log")
	script, err := os.ReadFile(filepath.Join("..", "vet.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		filepath.Join(dir, "vet.sh"): string(script),
		filepath.Join(bin, "cue"):    "#!/bin/sh\necho \"$@\" >>" + log + "\ncase \"$*\" in *./p0[0-2]*) echo conflict >&2; exit 1;; esac\n",
	} {
		if err := os.WriteFile(name, []byte(data), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	vet := func() ([]string, string, error) {
		os.Remove(log)
		out, err := run(dir, "env", "PATH="+bin+":"+os.Getenv("PATH"), "bash", "vet.sh")
		data, _ := os.ReadFile(log)
		return strings.Split(strings.TrimSpace(string(data)), "\n"), out, err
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
	if vetted, out, err := vet(); err == nil || len(vetted) != 45 || strings.Count(out, "conflict") != 1 {
		t.Errorf("with three packages failing: %v after %d packages, want an error after 45, printed once:\n%s", err, len(vetted), out)
	}
	for _, p := range []string{"p00", "p01", "p02"} {
		if err := os.RemoveAll(filepath.Join(dir, p)); err != nil {
			t.Fatal(err)
		}
	}
	if vetted, out, err := vet(); err != nil || len(vetted) != 42 {
		t.Errorf("with every package passing: %v, vetted %v:\n%s", err, vetted, out)
	}
}
