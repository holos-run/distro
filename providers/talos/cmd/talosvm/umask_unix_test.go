//go:build unix

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// While the umask is restricted, a file or directory made for all to read,
// as talosctl makes the ones it writes, is its owner's alone; afterwards the
// umask is what it was.
func TestRestrictUmask(t *testing.T) {
	before := syscall.Umask(0o022)
	defer syscall.Umask(before)
	dir := t.TempDir()
	mode := func(name string) os.FileMode {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0o666); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path+".d", 0o777); err != nil {
			t.Fatal(err)
		}
		f, _ := os.Stat(path)
		d, _ := os.Stat(path + ".d")
		return f.Mode().Perm()<<12 | d.Mode().Perm()
	}
	restore := restrictUmask()
	if got := mode("restricted"); got != 0o600<<12|0o700 {
		t.Errorf("restricted: file and directory modes %o, want 600 and 700", got)
	}
	restore()
	if got := mode("restored"); got != 0o644<<12|0o755 {
		t.Errorf("restored: file and directory modes %o, want 644 and 755", got)
	}
}
