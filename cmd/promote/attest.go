package main

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	digest "github.com/opencontainers/go-digest"
	specs "github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// The in-toto statement and the SLSA v1 provenance predicate
// (https://slsa.dev/spec/v1.0/provenance).
const (
	statementType     = "https://in-toto.io/Statement/v1"
	predicateType     = "https://slsa.dev/provenance/v1"
	payloadType       = "application/vnd.in-toto+json"
	buildType         = "https://holos.run/distro/render/v1"
	bundleMediaType   = "application/vnd.dev.sigstore.bundle.v0.3+json"
	bundleContentType = "dsse-envelope"
)

// The annotations cosign v3 writes on an attestation's referrer manifest,
// which cosign verify-attestation and cosign tree read.
const (
	bundleContentAnnotation   = "dev.sigstore.bundle.content"
	bundlePredicateAnnotation = "dev.sigstore.bundle.predicateType"
)

// statement is an in-toto v1 statement with a SLSA v1 provenance predicate.
type statement struct {
	Type          string     `json:"_type"`
	Subject       []subject  `json:"subject"`
	PredicateType string     `json:"predicateType"`
	Predicate     provenance `json:"predicate"`
}

type subject struct {
	Name   string            `json:"name"`
	Digest map[string]string `json:"digest"`
}

type provenance struct {
	BuildDefinition buildDefinition `json:"buildDefinition"`
	RunDetails      runDetails      `json:"runDetails"`
}

type buildDefinition struct {
	BuildType            string               `json:"buildType"`
	ExternalParameters   externalParameters   `json:"externalParameters"`
	InternalParameters   internalParameters   `json:"internalParameters"`
	ResolvedDependencies []resourceDescriptor `json:"resolvedDependencies"`
}

// externalParameters are what asked for the artifact: the cluster, which of
// its two artifacts, the tag, and the commit of the source.
type externalParameters struct {
	Cluster  string `json:"cluster"`
	Artifact string `json:"artifact"`
	Tag      string `json:"tag"`
	Source   string `json:"source"`
	Revision string `json:"revision"`
	// Site is the site directory's repository and commit, for a render
	// with one.
	Site *siteParameter `json:"site,omitempty"`
}

// siteParameter is the site directory a render read: its repository, as
// the worker names it, and the commit promote checked.
type siteParameter struct {
	Source   string `json:"source"`
	Revision string `json:"revision"`
}

// internalParameters are what the render reported and the promote step
// checked: the candidate it copied and the render's holos.manifest.json.
type internalParameters struct {
	Candidate string         `json:"candidate"`
	Manifest  manifestDigest `json:"manifest"`
}

type resourceDescriptor struct {
	Name   string            `json:"name"`
	URI    string            `json:"uri"`
	Digest map[string]string `json:"digest"`
}

type runDetails struct {
	Builder  builder  `json:"builder"`
	Metadata metadata `json:"metadata"`
}

type builder struct {
	ID string `json:"id"`
}

type metadata struct {
	InvocationID string `json:"invocationId,omitempty"`
	StartedOn    string `json:"startedOn"`
}

// The names of the resolved dependencies an attestation lists.
const (
	depSource     = "source"
	depPins       = "pins"
	depComponents = "components"
	depSite       = "site"
)

// sourceRevision is the commit the statement names as its source.
func (s *statement) sourceRevision() (string, error) {
	for _, d := range s.Predicate.BuildDefinition.ResolvedDependencies {
		if d.Name == depSource {
			if rev := d.Digest["gitCommit"]; rev != "" {
				return rev, nil
			}
		}
	}
	return "", errors.New("the attestation names no source commit")
}

// siteRevision is the site commit the statement names, or empty for a
// render with no site directory.
func (s *statement) siteRevision() string {
	for _, d := range s.Predicate.BuildDefinition.ResolvedDependencies {
		if d.Name == depSite {
			return d.Digest["gitCommit"]
		}
	}
	return ""
}

// bundle is a sigstore bundle v0.3 holding a DSSE envelope and a public key
// hint, as cosign attest --key writes it with no transparency log.
type bundle struct {
	MediaType            string               `json:"mediaType"`
	VerificationMaterial verificationMaterial `json:"verificationMaterial"`
	DSSEEnvelope         dsseEnvelope         `json:"dsseEnvelope"`
}

type verificationMaterial struct {
	PublicKey struct {
		Hint string `json:"hint"`
	} `json:"publicKey"`
}

type dsseEnvelope struct {
	Payload     []byte          `json:"payload"`
	PayloadType string          `json:"payloadType"`
	Signatures  []dsseSignature `json:"signatures"`
}

type dsseSignature struct {
	Sig []byte `json:"sig"`
}

// pae is DSSE's pre-authentication encoding of a payload, what is signed.
func pae(typ string, body []byte) []byte {
	return fmt.Appendf(nil, "DSSEv1 %d %s %d %s", len(typ), typ, len(body), body)
}

// sign signs st with key, as a DSSE envelope in a sigstore bundle.
func sign(st statement, key *ecdsa.PrivateKey) ([]byte, error) {
	payload, err := json.Marshal(st)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(pae(payloadType, payload))
	sig, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
	if err != nil {
		return nil, err
	}
	hint, err := keyHint(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	b := bundle{
		MediaType: bundleMediaType,
		DSSEEnvelope: dsseEnvelope{
			Payload:     payload,
			PayloadType: payloadType,
			Signatures:  []dsseSignature{{Sig: sig}},
		},
	}
	b.VerificationMaterial.PublicKey.Hint = hint
	return json.Marshal(b)
}

// verified is an attestation that verified: the committed key that signed
// it and its statement.
type verified struct {
	key       *committedKey
	statement statement
}

// verifyBundle checks that data is a sigstore bundle whose DSSE envelope is
// signed by one of keys, and whose statement is SLSA v1 provenance with
// subject the artifact at want. It returns the key and the statement.
func verifyBundle(data []byte, keys []committedKey, want digest.Digest) (verified, error) {
	var b bundle
	if err := json.Unmarshal(data, &b); err != nil {
		return verified{}, fmt.Errorf("not a sigstore bundle: %w", err)
	}
	if b.MediaType != bundleMediaType {
		return verified{}, fmt.Errorf("a bundle of media type %q, not %q", b.MediaType, bundleMediaType)
	}
	env := b.DSSEEnvelope
	if env.PayloadType != payloadType {
		return verified{}, fmt.Errorf("a DSSE payload of type %q, not %q", env.PayloadType, payloadType)
	}
	sum := sha256.Sum256(pae(env.PayloadType, env.Payload))
	var signer *committedKey
	for _, s := range env.Signatures {
		for i := range keys {
			if ecdsa.VerifyASN1(keys[i].pub, sum[:], s.Sig) {
				signer = &keys[i]
				break
			}
		}
		if signer != nil {
			break
		}
	}
	if signer == nil {
		names := make([]string, len(keys))
		for i, k := range keys {
			names[i] = k.path
		}
		return verified{}, fmt.Errorf("no signature of the attestation verifies with a committed key (%s)", strings.Join(names, ", "))
	}
	var st statement
	if err := json.Unmarshal(env.Payload, &st); err != nil {
		return verified{}, fmt.Errorf("the attestation's statement: %w", err)
	}
	if st.Type != statementType || st.PredicateType != predicateType {
		return verified{}, fmt.Errorf("a statement %q with predicate %q, not %q with %q", st.Type, st.PredicateType, statementType, predicateType)
	}
	if want.Algorithm() != digest.SHA256 {
		return verified{}, fmt.Errorf("the artifact's digest %s is not sha256", want)
	}
	found := false
	for _, s := range st.Subject {
		if s.Digest["sha256"] == want.Encoded() {
			found = true
		}
	}
	if !found {
		return verified{}, fmt.Errorf("the attestation's subject is not %s", want)
	}
	if got := st.Predicate.RunDetails.Builder.ID; got != signer.builder {
		return verified{}, fmt.Errorf("the attestation names the builder %q, but is signed with the %s key, whose builder is %q", got, signer.name, signer.builder)
	}
	return verified{key: signer, statement: st}, nil
}

// attestation is an attestation's referrer manifest and its blobs, ready to
// push beside the artifact it is about.
type attestation struct {
	manifest   []byte
	desc       ocispec.Descriptor
	bundle     []byte
	bundleDesc ocispec.Descriptor
	configDesc ocispec.Descriptor
}

// referrer packages a bundle as cosign v3 does: an image manifest of
// artifact type the bundle's media type, the empty config, the bundle as its
// one layer, and the artifact as its subject, which the referrers API lists.
func referrer(bundleJSON []byte, subj ocispec.Descriptor, now time.Time) (*attestation, error) {
	a := &attestation{bundle: bundleJSON}
	a.configDesc = ocispec.Descriptor{
		MediaType: ocispec.MediaTypeEmptyJSON,
		Digest:    digest.FromBytes(emptyConfig),
		Size:      int64(len(emptyConfig)),
	}
	bd := digest.FromBytes(bundleJSON)
	a.bundleDesc = ocispec.Descriptor{
		MediaType: bundleMediaType,
		Digest:    bd,
		Size:      int64(len(bundleJSON)),
		Annotations: map[string]string{
			ocispec.AnnotationTitle: bd.Algorithm().String() + "-" + bd.Encoded() + ".sigstore.json",
		},
	}
	annotations := map[string]string{
		bundleContentAnnotation:   bundleContentType,
		bundlePredicateAnnotation: predicateType,
		ocispec.AnnotationCreated: now.UTC().Format(time.RFC3339),
	}
	m := ocispec.Manifest{
		Versioned:    specs.Versioned{SchemaVersion: 2},
		MediaType:    ocispec.MediaTypeImageManifest,
		ArtifactType: bundleMediaType,
		Config:       a.configDesc,
		Layers:       []ocispec.Descriptor{a.bundleDesc},
		Subject:      &ocispec.Descriptor{MediaType: subj.MediaType, Digest: subj.Digest, Size: subj.Size},
		Annotations:  annotations,
	}
	var err error
	if a.manifest, err = json.Marshal(m); err != nil {
		return nil, err
	}
	a.desc = ocispec.Descriptor{
		MediaType:    ocispec.MediaTypeImageManifest,
		ArtifactType: bundleMediaType,
		Digest:       digest.FromBytes(a.manifest),
		Size:         int64(len(a.manifest)),
		Annotations:  annotations,
	}
	return a, nil
}

// emptyConfig is the OCI empty descriptor's content.
var emptyConfig = []byte("{}")
