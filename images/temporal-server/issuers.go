package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/golang-jwt/jwt/v4"
	"go.temporal.io/server/common/authorization"
	"go.temporal.io/server/common/config"
	"go.temporal.io/server/common/log"
	"go.temporal.io/server/common/log/tag"
	"go.temporal.io/server/common/primitives"
)

// tokenIssuersEnv names the environment variable that lists the issuers whose
// tokens the server accepts, a JSON list of tokenIssuer. Unset or empty, the
// server checks tokens as upstream's does, by the configuration's
// jwtKeyProvider alone.
//
// Upstream's key provider puts the keys of every source in one set and does
// not look at a token's iss. With one issuer that is enough. With more it is
// not: the holder of any one issuer's key could sign a token that claims to
// be another's, and a source that does not answer stops the refresh of them
// all. issuerKeys keeps each issuer's keys apart instead.
const tokenIssuersEnv = "HOLOS_TOKEN_ISSUERS"

// The kinds of issuer, which say what a token of it may do (issuerClaimMapper).
const (
	// kindPermissions is an issuer whose tokens carry their roles in the
	// permissions claim, which upstream's mapper reads: Keycloak's realm.
	kindPermissions = "permissions"
	// kindKubernetes is the cluster's API server, whose tokens name a
	// ServiceAccount.
	kindKubernetes = "kubernetes"
	// kindActor is Agent Substrate, whose tokens name an actor.
	kindActor = "actor"
)

// workerServiceAccount is the ServiceAccount a project's Temporal workers run
// as. No other account of the namespace has a role.
const workerServiceAccount = "temporal-worker"

// tokenIssuer is one issuer.
type tokenIssuer struct {
	// Issuer is the iss of its tokens, matched exactly.
	Issuer string `json:"issuer"`
	Kind   string `json:"kind"`
	// JWKS is the https URL of its signing keys.
	JWKS string `json:"jwks"`
	// TokenFile, if set, holds a bearer token for that URL, and CAFile the
	// roots its certificate is checked with in place of the system's. Both
	// are read again for each fetch, since both are rotated.
	TokenFile string `json:"tokenFile,omitempty"`
	CAFile    string `json:"caFile,omitempty"`
}

// parseTokenIssuers reads tokenIssuersEnv's value, and refuses one that would
// accept more than it says.
func parseTokenIssuers(value string) ([]tokenIssuer, error) {
	dec := json.NewDecoder(strings.NewReader(value))
	dec.DisallowUnknownFields()
	var issuers []tokenIssuer
	if err := dec.Decode(&issuers); err != nil {
		return nil, fmt.Errorf("%s: %w", tokenIssuersEnv, err)
	}
	if len(issuers) == 0 {
		return nil, fmt.Errorf("%s names no issuer", tokenIssuersEnv)
	}
	seen := map[string]bool{}
	for _, i := range issuers {
		switch {
		case i.Issuer == "":
			return nil, fmt.Errorf("%s: an issuer has no name", tokenIssuersEnv)
		case seen[i.Issuer]:
			return nil, fmt.Errorf("%s names %s twice", tokenIssuersEnv, i.Issuer)
		case !strings.HasPrefix(i.JWKS, "https://"):
			return nil, fmt.Errorf("%s: the keys of %s are at %q, not an https URL", tokenIssuersEnv, i.Issuer, i.JWKS)
		case i.Kind != kindPermissions && i.Kind != kindKubernetes && i.Kind != kindActor:
			return nil, fmt.Errorf("%s: %s has the unknown kind %q", tokenIssuersEnv, i.Issuer, i.Kind)
		}
		seen[i.Issuer] = true
	}
	return issuers, nil
}

// newConfiguredClaimMapper is the claim mapper main uses: upstream's, or,
// where value names issuers, one that knows them.
func newConfiguredClaimMapper(value string, cfg *config.Authorization, logger log.Logger) (authorization.ClaimMapper, error) {
	if strings.TrimSpace(value) == "" {
		return authorization.GetClaimMapperFromConfig(cfg, logger)
	}
	issuers, err := parseTokenIssuers(value)
	if err != nil {
		return nil, err
	}
	// The API server and Substrate sign tokens for many audiences, so without
	// one to check, a token meant for another service would do.
	if strings.TrimSpace(cfg.Audience) == "" {
		return nil, fmt.Errorf("%s needs authorization.audience", tokenIssuersEnv)
	}
	if !strings.EqualFold(cfg.ClaimMapper, "default") {
		return nil, fmt.Errorf("%s needs the default claim mapper, not %q", tokenIssuersEnv, cfg.ClaimMapper)
	}
	keys := newIssuerKeys(issuers, cfg.JWTKeyProvider.RefreshInterval, logger)
	return newIssuerClaimMapper(authorization.NewDefaultJWTClaimMapper(keys, cfg, logger), issuers), nil
}

// issuerClaimMapper wraps upstream's JWT mapper, which has checked the token's
// signature with its issuer's key (issuerKeys), its expiry and its audience.
// It then says what the token may do by the kind of its issuer. A role never
// comes from the permissions claim of a Kubernetes or an actor token.
type issuerClaimMapper struct {
	next  authorization.ClaimMapper
	kinds map[string]string
}

var _ authorization.ClaimMapper = (*issuerClaimMapper)(nil)

func newIssuerClaimMapper(next authorization.ClaimMapper, issuers []tokenIssuer) *issuerClaimMapper {
	kinds := map[string]string{}
	for _, i := range issuers {
		kinds[i.Issuer] = i.Kind
	}
	return &issuerClaimMapper{next: next, kinds: kinds}
}

func (m *issuerClaimMapper) GetClaims(authInfo *authorization.AuthInfo) (*authorization.Claims, error) {
	claims, err := m.next.GetClaims(authInfo)
	if err != nil || claims == nil || authInfo == nil || authInfo.AuthToken == "" {
		return claims, err
	}
	switch kind := m.kinds[tokenIssuerOf(authInfo.AuthToken)]; kind {
	case kindPermissions:
		return claims, nil
	case kindKubernetes:
		// system:serviceaccount:<namespace>:<name>
		out := &authorization.Claims{AuthType: "worker", Subject: claims.Subject}
		f := strings.Split(claims.Subject, ":")
		if len(f) == 4 && f[0] == "system" && f[1] == "serviceaccount" && f[3] == workerServiceAccount {
			out.Namespaces = projectRole(f[2], authorization.RoleWorker|authorization.RoleWriter)
		}
		return out, nil
	case kindActor:
		// actor/<atespace>/<name>
		out := &authorization.Claims{AuthType: "app", Subject: claims.Subject}
		f := strings.Split(claims.Subject, "/")
		if len(f) == 3 && f[0] == "actor" {
			out.Namespaces = projectRole(f[1], authorization.RoleWriter)
		}
		return out, nil
	}
	// issuerKeys refuses a token of an issuer it does not know, so this is
	// never reached; it holds no role if it is.
	return &authorization.Claims{AuthType: "unknown", Subject: claims.Subject}, nil
}

// projectRole is role on the Temporal namespace named for a project, and none
// on Temporal's own.
func projectRole(project string, role authorization.Role) map[string]authorization.Role {
	if project == "" || project == primitives.SystemLocalNamespace {
		return nil
	}
	return map[string]authorization.Role{project: role}
}

// tokenIssuerOf is the iss of a bearer JWT that was checked already, or empty.
func tokenIssuerOf(header string) string {
	_, token, _ := strings.Cut(header, " ")
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	// MapClaims, as issuerKeys reads it: a struct would match the field's name
	// in any case, so Iss after iss would win here and not there.
	payload := jwt.MapClaims{}
	if json.Unmarshal(b, &payload) != nil {
		return ""
	}
	iss, _ := payload["iss"].(string)
	return iss
}

// issuerKeys gives upstream's JWT mapper the key a token is checked with: one
// of the token's own issuer, by its iss and its kid, and never another's.
// Each issuer's keys are fetched on their own, so one that does not answer
// keeps its last keys and does not hold up the others.
type issuerKeys struct {
	issuers map[string]*issuerKeySet
	logger  log.Logger
	stop    context.CancelFunc
}

type issuerKeySet struct {
	tokenIssuer
	mu   sync.RWMutex
	keys map[string]any // *rsa.PublicKey or *ecdsa.PublicKey, by kid
}

var _ authorization.TokenKeyProvider = (*issuerKeys)(nil)
var _ authorization.RawTokenKeyProvider = (*issuerKeys)(nil)

const (
	// keysRetry is how soon a fetch that failed is tried again while an
	// issuer has no keys at all, as when it starts after this server.
	keysRetry = 5 * time.Second
	// keysTimeout bounds one fetch, and so how long the start waits.
	keysTimeout = 10 * time.Second
	keysMaxSize = 1 << 20
)

// newIssuerKeys fetches every issuer's keys once, and then every refresh.
func newIssuerKeys(issuers []tokenIssuer, refresh time.Duration, logger log.Logger) *issuerKeys {
	if refresh <= 0 {
		refresh = time.Minute
	}
	ctx, stop := context.WithCancel(context.Background())
	k := &issuerKeys{issuers: map[string]*issuerKeySet{}, logger: logger, stop: stop}
	var first sync.WaitGroup
	for _, i := range issuers {
		s := &issuerKeySet{tokenIssuer: i}
		k.issuers[i.Issuer] = s
		first.Add(1)
		go func() {
			k.update(ctx, s)
			first.Done()
			for {
				wait := refresh
				if s.empty() {
					wait = min(refresh, keysRetry)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
					k.update(ctx, s)
				}
			}
		}()
	}
	first.Wait()
	return k
}

func (s *issuerKeySet) empty() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.keys) == 0
}

func (k *issuerKeys) update(ctx context.Context, s *issuerKeySet) {
	keys, err := fetchKeys(ctx, s.tokenIssuer)
	if err != nil {
		if ctx.Err() == nil {
			k.logger.Error("cannot refresh the signing keys of a token issuer, so its last keys stay", tag.String("issuer", s.Issuer), tag.Error(err))
		}
		return
	}
	s.mu.Lock()
	s.keys = keys
	s.mu.Unlock()
}

// fetchKeys gets an issuer's signing keys. An answer with none is an error, so
// an error page does not take the keys away.
func fetchKeys(ctx context.Context, i tokenIssuer) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, keysTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, i.JWKS, nil)
	if err != nil {
		return nil, err
	}
	if i.TokenFile != "" {
		token, err := os.ReadFile(i.TokenFile)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+string(bytes.TrimSpace(token)))
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableKeepAlives = true
	if i.CAFile != "" {
		pem, err := os.ReadFile(i.CAFile)
		if err != nil {
			return nil, err
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("%s holds no certificate", i.CAFile)
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	// No redirect: it would leave the host the configuration names.
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", i.JWKS, resp.Status)
	}
	var set jose.JSONWebKeySet
	if err := json.NewDecoder(io.LimitReader(resp.Body, keysMaxSize)).Decode(&set); err != nil {
		return nil, fmt.Errorf("%s: %w", i.JWKS, err)
	}
	keys := map[string]any{}
	for _, key := range set.Keys {
		if key.Use != "" && key.Use != "sig" {
			continue
		}
		switch key.Key.(type) {
		case *rsa.PublicKey, *ecdsa.PublicKey:
			keys[key.KeyID] = key.Key
		}
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("%s has no RSA or ECDSA signing key", i.JWKS)
	}
	return keys, nil
}

// GetKey is the key of the token's own issuer. parseJWTWithAudience prefers it
// to the methods by algorithm.
func (k *issuerKeys) GetKey(_ context.Context, token *jwt.Token) (any, error) {
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return nil, errors.New("malformed token: no claims")
	}
	iss, _ := claims["iss"].(string)
	s := k.issuers[iss]
	if s == nil {
		return nil, fmt.Errorf("token issuer %q is not accepted", iss)
	}
	kid, _ := token.Header["kid"].(string)
	s.mu.RLock()
	key := s.keys[kid]
	s.mu.RUnlock()
	// The key's type has to be the method's: the parser hands a mismatch to
	// the method, which refuses it too.
	switch key := key.(type) {
	case *rsa.PublicKey:
		if token.Method == jwt.SigningMethodRS256 {
			return key, nil
		}
	case *ecdsa.PublicKey:
		if token.Method == jwt.SigningMethodES256 {
			return key, nil
		}
	}
	return nil, fmt.Errorf("issuer %s has no %s key %q", iss, token.Method.Alg(), kid)
}

func (k *issuerKeys) SupportedMethods() []string {
	return []string{jwt.SigningMethodRS256.Name, jwt.SigningMethodES256.Name}
}

func (k *issuerKeys) Close() { k.stop() }

// The methods of TokenKeyProvider that find a key by its ID alone, which
// GetKey stands in for: an ID does not say whose key it is.
var errKeyByID = errors.New("a key is found by its issuer, not by its ID alone")

func (k *issuerKeys) EcdsaKey(string, string) (*ecdsa.PublicKey, error) { return nil, errKeyByID }
func (k *issuerKeys) HmacKey(string, string) ([]byte, error)            { return nil, errKeyByID }
func (k *issuerKeys) RsaKey(string, string) (*rsa.PublicKey, error)     { return nil, errKeyByID }
