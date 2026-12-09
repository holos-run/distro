package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"

	"golang.org/x/crypto/nacl/secretbox"
	"golang.org/x/crypto/scrypt"
)

// The PEM types of a cosign private key, which cosign generate-key-pair
// writes: v2.x and later write the first, older releases the second.
const (
	sigstorePrivateKeyType = "ENCRYPTED SIGSTORE PRIVATE KEY"
	cosignPrivateKeyType   = "ENCRYPTED COSIGN PRIVATE KEY"
)

// encryptedKey is the JSON in a cosign private key's PEM block, the format
// of github.com/secure-systems-lab/go-securesystemslib/encrypted: the
// PKCS #8 DER of the key, sealed with NaCl secretbox under a key derived from
// the password with scrypt.
type encryptedKey struct {
	KDF struct {
		Name   string `json:"name"`
		Params struct {
			N int `json:"N"`
			R int `json:"r"`
			P int `json:"p"`
		} `json:"params"`
		Salt []byte `json:"salt"`
	} `json:"kdf"`
	Cipher struct {
		Name  string `json:"name"`
		Nonce []byte `json:"nonce"`
	} `json:"cipher"`
	Ciphertext []byte `json:"ciphertext"`
}

// maxScryptN bounds the work a key file can ask for: cosign writes 2^15 or
// 2^16.
const maxScryptN = 1 << 20

// parsePrivateKey reads a cosign private key, as cosign generate-key-pair
// writes it, decrypted with password, which may be empty. Only an ECDSA P-256
// key is taken, which is what cosign generates.
func parsePrivateKey(data, password []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("no PEM block: not a cosign private key")
	}
	if block.Type != sigstorePrivateKeyType && block.Type != cosignPrivateKeyType {
		return nil, fmt.Errorf("a PEM block of type %q: not a cosign private key, %q", block.Type, sigstorePrivateKeyType)
	}
	var ek encryptedKey
	if err := json.Unmarshal(block.Bytes, &ek); err != nil {
		return nil, fmt.Errorf("reading the cosign private key: %w", err)
	}
	if ek.KDF.Name != "scrypt" || ek.Cipher.Name != "nacl/secretbox" {
		return nil, fmt.Errorf("the cosign private key uses %s and %s, not scrypt and nacl/secretbox", ek.KDF.Name, ek.Cipher.Name)
	}
	p := ek.KDF.Params
	if p.N <= 1 || p.N > maxScryptN || p.N&(p.N-1) != 0 || p.R <= 0 || p.P <= 0 || p.R*p.P >= 1<<30 {
		return nil, fmt.Errorf("the cosign private key's scrypt parameters N=%d r=%d p=%d are out of range", p.N, p.R, p.P)
	}
	if len(ek.Cipher.Nonce) != 24 {
		return nil, fmt.Errorf("the cosign private key's nonce is %d bytes, not 24", len(ek.Cipher.Nonce))
	}
	k, err := scrypt.Key(password, ek.KDF.Salt, p.N, p.R, p.P, 32)
	if err != nil {
		return nil, fmt.Errorf("deriving the key's encryption key: %w", err)
	}
	var key [32]byte
	var nonce [24]byte
	copy(key[:], k)
	copy(nonce[:], ek.Cipher.Nonce)
	der, ok := secretbox.Open(nil, ek.Ciphertext, &nonce, &key)
	if !ok {
		return nil, errors.New("the cosign private key does not decrypt: wrong password (COSIGN_PASSWORD)")
	}
	priv, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, fmt.Errorf("reading the decrypted private key: %w", err)
	}
	ec, ok := priv.(*ecdsa.PrivateKey)
	if !ok || ec.Curve != elliptic.P256() {
		return nil, fmt.Errorf("the private key is a %T, not an ECDSA P-256 key", priv)
	}
	return ec, nil
}

// parsePublicKey reads a PEM public key, as cosign.pub holds it: a PKIX
// SubjectPublicKeyInfo of an ECDSA P-256 key.
func parsePublicKey(data []byte) (*ecdsa.PublicKey, error) {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "PUBLIC KEY" {
		return nil, errors.New("not a PEM PUBLIC KEY")
	}
	if b, _ := pem.Decode(rest); b != nil {
		return nil, errors.New("more than one PEM block")
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	ec, ok := pub.(*ecdsa.PublicKey)
	if !ok || ec.Curve != elliptic.P256() {
		return nil, fmt.Errorf("a %T, not an ECDSA P-256 key", pub)
	}
	return ec, nil
}

// keyHint is the hint a sigstore bundle names a public key by, as cosign
// writes it: the base64 of the SHA-256 of the key's PKIX DER.
func keyHint(pub *ecdsa.PublicKey) (string, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(der)
	return base64.StdEncoding.EncodeToString(sum[:]), nil
}

// committedKey is a public key the distro commits for attestations, and the
// builder it names.
type committedKey struct {
	name    string // worker or breakglass
	builder string // the SLSA builder.id an attestation signed with it names
	path    string // its path in the checkout, from the repository's root
	pub     *ecdsa.PublicKey
	// retired is a key in attestation-keys/retired/: it verifies what it
	// signed before a rotation, so a rollback to that Freight stays
	// possible, but it signs nothing new.
	retired bool
}

// The committed keys, in holos/attestation-keys/, beside the commit signing
// keys in holos/signing-keys/. Each names its builder.
var attestationKeys = []struct{ name, file, builder string }{
	{"worker", "worker.pub", "https://holos.run/distro/promote/worker"},
	{"breakglass", "breakglass.pub", "https://holos.run/distro/promote/breakglass"},
}

// keyFor is the current committed key that is priv's public key, or nil: a
// retired key signs nothing.
func keyFor(keys []committedKey, priv *ecdsa.PrivateKey) *committedKey {
	for i := range keys {
		if !keys[i].retired && keys[i].pub.Equal(&priv.PublicKey) {
			return &keys[i]
		}
	}
	return nil
}
