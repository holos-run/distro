package substratesrc

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testCommit = "daccfce39ca75573b9433a405de6f81204ac1f3f"

// archive is a gzipped tar stream in GitHub's shape, with the commit in its
// global header and every header in hs under substrate-<commit>/.
func archive(t *testing.T, hs ...*tar.Header) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	top := "substrate-" + testCommit + "/"
	hs = append([]*tar.Header{
		{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": testCommit}},
		{Typeflag: tar.TypeDir, Name: top, Mode: 0o755},
	}, hs...)
	for i, h := range hs {
		body := h.Linkname
		if i > 1 {
			h.Name = top + h.Name
		}
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(body))
			h.Linkname = ""
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestExtract extracts a small tree, as Cache does, with its directories,
// an executable and a link, and refuses a directory that exists.
func TestExtract(t *testing.T) {
	// A regular file's body is in Linkname, which archive moves into the
	// entry.
	data := archive(t,
		&tar.Header{Typeflag: tar.TypeDir, Name: "cmd/", Mode: 0o755},
		&tar.Header{Typeflag: tar.TypeReg, Name: "cmd/ate-setup/main.go", Mode: 0o644, Linkname: "package main\n"},
		&tar.Header{Typeflag: tar.TypeReg, Name: "hack/build.sh", Mode: 0o755, Linkname: "#!/bin/sh\n"},
		&tar.Header{Typeflag: tar.TypeSymlink, Name: "hack/link.sh", Linkname: "build.sh"},
	)
	dir := filepath.Join(t.TempDir(), "tree")
	if err := Extract(bytes.NewReader(data), testCommit, dir); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "cmd", "ate-setup", "main.go")); err != nil || string(got) != "package main\n" {
		t.Fatalf("main.go = %q, %v", got, err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "hack", "build.sh")); err != nil || fi.Mode().Perm()&0o100 == 0 {
		t.Fatalf("build.sh is not executable: %v, %v", fi, err)
	}
	if got, err := os.Readlink(filepath.Join(dir, "hack", "link.sh")); err != nil || got != "build.sh" {
		t.Fatalf("link.sh links to %q, %v", got, err)
	}
	if err := Extract(bytes.NewReader(data), testCommit, dir); err == nil {
		t.Fatal("Extract wrote into a directory that exists")
	}
}

func TestWalkRefuses(t *testing.T) {
	for _, tc := range []struct {
		name    string
		h       *tar.Header
		message string
	}{
		{"an absolute link", &tar.Header{Typeflag: tar.TypeSymlink, Name: "a", Linkname: "/etc/passwd"}, "outside the tree"},
		{"a link up and out", &tar.Header{Typeflag: tar.TypeSymlink, Name: "a/b", Linkname: "../../x"}, "outside the tree"},
		{"a device", &tar.Header{Typeflag: tar.TypeChar, Name: "dev"}, "of type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Walk(bytes.NewReader(archive(t, tc.h)), testCommit, func(Entry, io.Reader) error { return nil })
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("Walk: %v, want an error with %q", err, tc.message)
			}
		})
	}
	if err := Walk(bytes.NewReader(archive(t)), "e54c359a11c9ed30e0fff6bfbaa2ee2665d809b8", func(Entry, io.Reader) error { return nil }); err == nil || !strings.Contains(err.Error(), "is of commit") {
		t.Fatalf("Walk of another commit's archive: %v", err)
	}
}

// TestExtractStaysInside extracts an archive whose links chain out of the
// tree: d/l is .., so d/l/esc lands at the tree's root and points at its
// parent, and a file under d/l/esc would land beside the tree. Each link
// alone passes Walk's check; os.Root refuses the write.
func TestExtractStaysInside(t *testing.T) {
	data := archive(t,
		&tar.Header{Typeflag: tar.TypeDir, Name: "d/", Mode: 0o755},
		&tar.Header{Typeflag: tar.TypeSymlink, Name: "d/l", Linkname: ".."},
		&tar.Header{Typeflag: tar.TypeSymlink, Name: "d/l/esc", Linkname: ".."},
		&tar.Header{Typeflag: tar.TypeReg, Name: "d/l/esc/escaped", Mode: 0o644, Linkname: "outside\n"},
	)
	parent := t.TempDir()
	if err := Extract(bytes.NewReader(data), testCommit, filepath.Join(parent, "tree")); err == nil {
		t.Error("Extract followed links out of the tree")
	} else {
		t.Log(err)
	}
	if _, err := os.Lstat(filepath.Join(parent, "escaped")); !os.IsNotExist(err) {
		t.Fatalf("Extract wrote outside the tree: %v", err)
	}
}

// roundTrip serves every request with an archive, and counts the requests.
type roundTrip struct {
	data []byte
	n    int
}

func (rt *roundTrip) RoundTrip(*http.Request) (*http.Response, error) {
	rt.n++
	return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(bytes.NewReader(rt.data))}, nil
}

// TestCache fetches once, reuses a complete tree, and fetches again over a
// tree a failed run left without its marker.
func TestCache(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	rt := &roundTrip{data: archive(t, &tar.Header{Typeflag: tar.TypeReg, Name: "go.mod", Mode: 0o644, Linkname: "module go.ate.dev/substrate\n"})}
	client := &http.Client{Transport: rt}
	if _, err := Cache(context.Background(), client, "main"); err == nil {
		t.Fatal("Cache took a branch name")
	}
	dir, err := Cache(context.Background(), client, testCommit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		t.Fatal(err)
	}
	if _, err := Cache(context.Background(), client, testCommit); err != nil || rt.n != 1 {
		t.Fatalf("second Cache: %v, %d downloads, want 1", err, rt.n)
	}
	// A partial tree: no marker.
	if err := os.Remove(filepath.Join(dir, completeFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "partial"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Cache(context.Background(), client, testCommit); err != nil || rt.n != 2 {
		t.Fatalf("Cache over a partial tree: %v, %d downloads, want 2", err, rt.n)
	}
	if _, err := os.Stat(filepath.Join(dir, "partial")); !os.IsNotExist(err) {
		t.Errorf("the partial tree's file is left: %v", err)
	}
}
