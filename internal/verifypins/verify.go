package verifypins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// commander runs a program in dir and returns its standard output. An error
// carries the program's standard error.
type commander interface {
	output(ctx context.Context, dir, name string, args ...string) ([]byte, error)
}

type execCommander struct{}

func (execCommander) output(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.Join(strings.Fields(stderr.String()), " ")
		if msg == "" {
			return out, fmt.Errorf("%s: %w", name, err)
		}
		return out, fmt.Errorf("%s: %w: %s", name, err, msg)
	}
	return out, nil
}

// tagResolver is the digest a tag of an image points at in its registry.
type tagResolver interface {
	resolve(ctx context.Context, image, tag string) (string, error)
}

type checker struct {
	cmd      commander
	tags     tagResolver
	att      attestationSource
	holosDir string
	deploy   string // the rendered tree, a directory per cluster; holosDir/deploy/clusters when empty

	// verified collects the subjects that passed, for Verify.
	verified []Image

	// limited counts the checks that failed on GitHub's rate limit and on
	// nothing else, and limitedUntil is the latest time one of them may pass.
	limited      int
	limitedUntil time.Time
}

var (
	// cueExportArgs reads every cluster's pins, concrete, as the render
	// sees them where nothing else sets them.
	cueExportArgs = []string{"export", "./pins", "-e", "pins", "--out", "json"}
	// cueDefArgs prints the same, keeping any disjunction.
	cueDefArgs = []string{"def", "./pins", "-e", "pins"}
)

func (c *checker) deployDir() string {
	if c.deploy != "" {
		return c.deploy
	}
	return filepath.Join(c.holosDir, "deploy", "clusters")
}

func (c *checker) load(ctx context.Context) (clusterPins, error) {
	out, err := c.cmd.output(ctx, c.holosDir, "cue", cueExportArgs...)
	if err != nil {
		return nil, fmt.Errorf("evaluating %s/pins: %w", c.holosDir, err)
	}
	return parsePins(out)
}

// verifyAll checks every pin and, with scan, every reference in the rendered
// tree, and prints a line for each distinct image, one for each problem that
// is not about an image's provenance, and a summary. It returns the number
// that failed.
func (c *checker) verifyAll(ctx context.Context, stdout io.Writer, scan bool) (int, error) {
	pins, err := c.load(ctx)
	if err != nil {
		return 0, err
	}
	def, err := c.cmd.output(ctx, c.holosDir, "cue", cueDefArgs...)
	if err != nil {
		return 0, fmt.Errorf("evaluating %s/pins: %w", c.holosDir, err)
	}
	var problems []string
	for _, d := range disjunctions(def) {
		problems = append(problems, fmt.Sprintf("pins.%s is a disjunction in cue def ./pins -e pins; pin one version and one digest", d))
	}

	ss := subjects{}
	for _, cluster := range pins.names() {
		for _, comp := range components {
			img := pins[cluster][comp.pin]
			ss.add(comp, img.Version, img.Digest, cluster, false)
		}
	}

	nrefs := 0
	if scan {
		refs, scanProblems, err := scanDeploy(c.deployDir())
		if err != nil {
			return 0, err
		}
		nrefs = len(refs)
		problems = append(problems, scanProblems...)
		for _, r := range refs {
			ss.add(r.component, r.version, r.digest, r.cluster, true)
			pin, ok := pins[r.cluster][r.pin]
			switch {
			case !ok:
				problems = append(problems, fmt.Sprintf("%s: %s is rendered for %s, which has no pins", r.where, r.image, r.cluster))
			case pin.Version != r.version || pin.Digest != r.digest:
				problems = append(problems, fmt.Sprintf("%s: renders %s:v%s@%s, but %s's %s pin is %s %s; render from the pin (holos/README.md, Render), and override it nowhere",
					r.where, r.image, r.version, r.digest, r.cluster, r.pin, pin.Version, pin.Digest))
			}
		}
	}

	failed := len(problems)
	for _, p := range problems {
		fmt.Fprintln(stdout, "FAIL:", p)
	}
	all := ss.sorted()
	for _, s := range all {
		if problems, limit := c.check(ctx, s); len(problems) > 0 {
			failed++
			if limit != nil {
				c.limited++
				if limit.until.After(c.limitedUntil) {
					c.limitedUntil = limit.until
				}
			}
			fmt.Fprintln(stdout, s.failLine(problems))
			continue
		}
		fmt.Fprintf(stdout, "%s: ok: %s:%s, attested by %s@%s\n", s, s.image, tagOf(s.version), s.signerWorkflow(), releaseRef)
		c.verified = append(c.verified, Image{
			Pin:      s.pin,
			Image:    s.image,
			Version:  s.version,
			Digest:   s.digest,
			Pinned:   s.pinned,
			Rendered: s.rendered,
		})
	}
	if scan {
		fmt.Fprintf(stdout, "%d images checked, from %d clusters' pins and %d rendered references; %d failed\n", len(all), len(pins), nrefs, failed)
	} else {
		fmt.Fprintf(stdout, "%d images checked, from %d clusters' pins; %d failed; the rendered tree was not scanned\n", len(all), len(pins), failed)
	}
	return failed, nil
}

// ghVerifyArgs is the gh attestation verify of one image: an attestation of
// the image at the digest, from the image's own repository, signed by its
// release workflow as dispatched from main, on a GitHub-hosted runner. The
// attestations are read from bundle, which verifyAttestation fetched, so gh
// makes no call to GitHub's API and needs no token.
func ghVerifyArgs(s subject, bundle string) []string {
	return []string{
		"attestation", "verify", "oci://" + s.image + "@" + s.digest,
		"--bundle", bundle,
		"--repo", s.repo,
		"--signer-workflow", s.signerWorkflow(),
		"--source-ref", releaseRef,
		"--deny-self-hosted-runners",
		"--format", "json",
	}
}

// check returns what is wrong with one image, nothing if it passes, and the
// rate limit if that is all that is wrong.
func (c *checker) check(ctx context.Context, s subject) ([]string, *rateLimitError) {
	var problems []string

	tag := tagOf(s.version)
	got, err := c.tags.resolve(ctx, s.image, tag)
	switch {
	case err != nil:
		problems = append(problems, fmt.Sprintf("could not resolve %s:%s: %v", s.image, tag, err))
	case got != s.digest:
		problems = append(problems, fmt.Sprintf("%s:%s is %s, not this digest; pin the version's digest", s.image, tag, got))
	}

	var limit *rateLimitError
	if err := c.verifyAttestation(ctx, s); err != nil {
		if len(problems) == 0 {
			errors.As(err, &limit)
		}
		problems = append(problems, fmt.Sprintf("no attestation of %s@%s by %s@%s on a GitHub-hosted runner: %v",
			s.image, s.digest, s.signerWorkflow(), releaseRef, err))
	}
	return problems, limit
}

// verifyAttestation fetches the attestations the image's repository holds
// for the digest, and has gh verify them offline with every flag.
func (c *checker) verifyAttestation(ctx context.Context, s subject) error {
	b, err := c.att.bundles(ctx, s.repo, s.digest)
	if err != nil {
		return err
	}
	path, cleanup, err := writeBundles(b)
	if err != nil {
		return err
	}
	defer cleanup()
	out, err := c.cmd.output(ctx, ".", "gh", ghVerifyArgs(s, path)...)
	if err != nil {
		return err
	}
	return checkVerified(out, s.digest)
}

// checkVerified reads gh attestation verify --format json, which gh prints
// only when an attestation passed every flag, and checks that it is about
// the digest. The flags are what verify; this guards against reading a
// success out of output that verified nothing.
func checkVerified(out []byte, digest string) error {
	var results []struct {
		VerificationResult struct {
			Statement struct {
				Subject []struct {
					Digest map[string]string `json:"digest"`
				} `json:"subject"`
			} `json:"statement"`
		} `json:"verificationResult"`
	}
	if err := json.Unmarshal(out, &results); err != nil {
		return fmt.Errorf("reading gh's output: %w", err)
	}
	want := strings.TrimPrefix(digest, "sha256:")
	for _, r := range results {
		for _, sub := range r.VerificationResult.Statement.Subject {
			if sub.Digest["sha256"] == want {
				return nil
			}
		}
	}
	return errors.New("gh verified no attestation whose subject is the digest")
}
