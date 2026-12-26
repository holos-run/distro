package rendertest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// imageRE splits an image reference pinned by digest.
var imageRE = regexp.MustCompile(`^([^/]+)/([^:@]+)(:[^@]+)?@(sha256:[0-9a-f]{64})$`)

// What imageBinary reads may be at most this large.
const (
	maxManifest = 4 << 20
	maxLayer    = 200 << 20
	maxBinary   = 500 << 20
)

// fileSHA256 is the hex SHA-256 of a file.
func fileSHA256(name string) (string, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

var imageBinaryMu sync.Mutex

// imageBinaryRetry is imageBinary, tried a second time after a failure, as a
// registry or its storage can fail one request.
//
// One test at a time reads it, so that tests in parallel neither read the
// image twice nor find a binary another is still writing.
func imageBinaryRetry(t *testing.T, image, name, file string) (string, error) {
	t.Helper()
	imageBinaryMu.Lock()
	defer imageBinaryMu.Unlock()
	bin, err := imageBinary(t, image, name, file)
	if err != nil {
		t.Logf("reading /%s from %s: %v; trying once more", file, image, err)
		time.Sleep(3 * time.Second)
		bin, err = imageBinary(t, image, name, file)
	}
	return bin, err
}

// imageBinary is the path of a copy of file, a program in image, pinned by its
// index digest: read from the registry, each manifest and layer checked against
// its digest, and cached by the digest in the directory name of the user's
// cache.
func imageBinary(t *testing.T, image, name, file string) (string, error) {
	t.Helper()
	m := imageRE.FindStringSubmatch(image)
	if m == nil {
		return "", fmt.Errorf("%s is not pinned by a sha256 digest", image)
	}
	registry, repo, digest := m[1], m[2], m[4]
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}
	dir := filepath.Join(cache, "holos-rendertest", name, strings.TrimPrefix(digest, "sha256:"), runtime.GOARCH)
	bin := filepath.Join(dir, path.Base(file))
	sumFile := bin + ".sha256"
	// A cached binary is used only if it still hashes to the sum recorded
	// when it was extracted from the verified layer; otherwise it is read
	// again.
	if want, err := os.ReadFile(sumFile); err == nil {
		if got, err := fileSHA256(bin); err == nil && got == strings.TrimSpace(string(want)) {
			return bin, nil
		}
		_ = os.Remove(bin)
		_ = os.Remove(sumFile)
	}
	if runtime.GOOS != "linux" {
		return "", fmt.Errorf("%s runs on linux, not %s", image, runtime.GOOS)
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	token, err := pullToken(client, registry, repo)
	if err != nil {
		return "", err
	}
	// limit bounds what a response may be: an index or a manifest is a few
	// KiB, a layer of these images up to a hundred MiB.
	fetch := func(kind, ref, want string, limit int64, accept ...string) ([]byte, error) {
		req, err := http.NewRequest("GET", fmt.Sprintf("https://%s/v2/%s/%s/%s", registry, repo, kind, ref), nil)
		if err != nil {
			return nil, err
		}
		for _, a := range accept {
			req.Header.Add("Accept", a)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("GET %s %s: %s", kind, ref, resp.Status)
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(b)) > limit {
			return nil, fmt.Errorf("%s %s is larger than %d bytes", kind, ref, limit)
		}
		sum := sha256.Sum256(b)
		if got := "sha256:" + hex.EncodeToString(sum[:]); got != want {
			return nil, fmt.Errorf("%s %s has digest %s", kind, want, got)
		}
		return b, nil
	}
	idx, err := fetch("manifests", digest, digest, maxManifest, "application/vnd.oci.image.index.v1+json", "application/vnd.docker.distribution.manifest.list.v2+json")
	if err != nil {
		return "", err
	}
	var index struct {
		Manifests []struct {
			Digest   string `json:"digest"`
			Platform struct {
				OS           string `json:"os"`
				Architecture string `json:"architecture"`
			} `json:"platform"`
		} `json:"manifests"`
	}
	if err := json.Unmarshal(idx, &index); err != nil {
		return "", err
	}
	manifestDigest := ""
	for _, x := range index.Manifests {
		if x.Platform.OS == "linux" && x.Platform.Architecture == runtime.GOARCH {
			manifestDigest = x.Digest
		}
	}
	if manifestDigest == "" {
		return "", fmt.Errorf("%s has no linux/%s image", image, runtime.GOARCH)
	}
	mb, err := fetch("manifests", manifestDigest, manifestDigest, maxManifest, "application/vnd.oci.image.manifest.v1+json", "application/vnd.docker.distribution.manifest.v2+json")
	if err != nil {
		return "", err
	}
	var manifest struct {
		Layers []struct {
			Digest string `json:"digest"`
		} `json:"layers"`
	}
	if err := json.Unmarshal(mb, &manifest); err != nil {
		return "", err
	}
	// The program is in one of the last layers; look from the last.
	for i := len(manifest.Layers) - 1; i >= 0; i-- {
		layer, err := fetch("blobs", manifest.Layers[i].Digest, manifest.Layers[i].Digest, maxLayer)
		if err != nil {
			return "", err
		}
		zr, err := gzip.NewReader(bytes.NewReader(layer))
		if err != nil {
			return "", err
		}
		tr := tar.NewReader(zr)
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			} else if err != nil {
				return "", err
			}
			if strings.TrimPrefix(h.Name, "/") != file || h.Typeflag != tar.TypeReg {
				continue
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return "", err
			}
			tmp, err := os.CreateTemp(dir, path.Base(file)+"-*")
			if err != nil {
				return "", err
			}
			h256 := sha256.New()
			n, err := io.Copy(io.MultiWriter(tmp, h256), io.LimitReader(tr, maxBinary+1))
			tmp.Close()
			if err != nil {
				return "", err
			}
			if n > maxBinary {
				return "", fmt.Errorf("%s: /%s is larger than %d bytes", image, file, maxBinary)
			}
			if err := os.Chmod(tmp.Name(), 0o755); err != nil {
				return "", err
			}
			if err := os.Rename(tmp.Name(), bin); err != nil {
				return "", err
			}
			return bin, os.WriteFile(sumFile, []byte(hex.EncodeToString(h256.Sum(nil))+"\n"), 0o644)
		}
	}
	return "", fmt.Errorf("%s has no /%s", image, file)
}

// pullToken is an anonymous token to read repo with, from GitHub's registry,
// which wants one for a public image too, and is empty for any other.
func pullToken(client *http.Client, registry, repo string) (string, error) {
	if registry != "ghcr.io" {
		return "", nil
	}
	resp, err := client.Get("https://ghcr.io/token?service=ghcr.io&scope=repository:" + repo + ":pull")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("a token for %s: %s", repo, resp.Status)
	}
	var out struct {
		Token string `json:"token"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, maxManifest)).Decode(&out)
	return out.Token, err
}
