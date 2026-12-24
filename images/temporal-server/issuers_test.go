package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/golang-jwt/jwt/v4"
	"go.temporal.io/server/common/authorization"
	"go.temporal.io/server/common/config"
	"go.temporal.io/server/common/log"
)

// fakeIssuer signs tokens and serves its keys over TLS, to a caller with
// bearer where that is set.
type fakeIssuer struct {
	name, kind, kid string
	method          jwt.SigningMethod
	key             any
	public          any
	bearer          string
	status          atomic.Int32 // the answer's status, 200 when 0
	server          *httptest.Server
	ca              string
}

func newFakeIssuer(t *testing.T, name, kind string, method jwt.SigningMethod) *fakeIssuer {
	t.Helper()
	// Every issuer has the same kid, so only its iss tells its key apart.
	f := &fakeIssuer{name: name, kind: kind, kid: "key", method: method}
	switch method {
	case jwt.SigningMethodES256:
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		f.key, f.public = k, &k.PublicKey
	default:
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		f.key, f.public = k, &k.PublicKey
	}
	f.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.bearer != "" && r.Header.Get("Authorization") != "Bearer "+f.bearer {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if s := f.status.Load(); s != 0 {
			w.WriteHeader(int(s))
			// As the API server's Status, which decodes to no keys.
			_, _ = w.Write([]byte(`{"kind":"Status"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: f.public, KeyID: f.kid, Use: "sig"}}})
	}))
	t.Cleanup(f.server.Close)
	f.ca = filepath.Join(t.TempDir(), "ca.crt")
	block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.server.Certificate().Raw})
	if err := os.WriteFile(f.ca, block, 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

// keysFile is the URL of a file with f's keys, which upstream's provider reads.
func (f *fakeIssuer) keysFile(t *testing.T) string {
	t.Helper()
	jwks, err := json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: f.public, KeyID: f.kid}}})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "jwks.json")
	if err := os.WriteFile(file, jwks, 0o600); err != nil {
		t.Fatal(err)
	}
	return "file://" + file
}

func (f *fakeIssuer) config() tokenIssuer {
	return tokenIssuer{Issuer: f.name, Kind: f.kind, JWKS: f.server.URL, CAFile: f.ca}
}

// sign makes a token that claims, signed with f's key, whatever its iss says.
func (f *fakeIssuer) sign(t *testing.T, claims jwt.MapClaims) string {
	t.Helper()
	token := jwt.NewWithClaims(f.method, claims)
	token.Header["kid"] = f.kid
	s, err := token.SignedString(f.key)
	if err != nil {
		t.Fatal(err)
	}
	return "Bearer " + s
}

func claimsOf(iss, sub, aud string, permissions ...string) jwt.MapClaims {
	c := jwt.MapClaims{"iss": iss, "sub": sub, "aud": []string{aud}, "exp": time.Now().Add(time.Minute).Unix()}
	if len(permissions) > 0 {
		c["permissions"] = permissions
	}
	return c
}

type testIssuers struct{ keycloak, kube, actor *fakeIssuer }

func newTestIssuers(t *testing.T) testIssuers {
	return testIssuers{
		keycloak: newFakeIssuer(t, "https://keycloak.test/realms/default", kindPermissions, jwt.SigningMethodRS256),
		kube:     newFakeIssuer(t, "https://api.test", kindKubernetes, jwt.SigningMethodRS256),
		actor:    newFakeIssuer(t, "https://idp.test", kindActor, jwt.SigningMethodES256),
	}
}

func (i testIssuers) env(t *testing.T) string {
	t.Helper()
	b, err := json.Marshal([]tokenIssuer{i.keycloak.config(), i.kube.config(), i.actor.config()})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// instanceMapper is the claim mapper of the instance whose audience is aud, as
// main builds it.
func instanceMapper(t *testing.T, env, aud string) authorization.ClaimMapper {
	t.Helper()
	m, err := newConfiguredClaimMapper(env, &config.Authorization{
		ClaimMapper: "default", Authorizer: "default", Audience: aud, PermissionsClaimName: "permissions",
		JWTKeyProvider: config.JWTKeyProvider{RefreshInterval: time.Minute},
	}, log.NewNoopLogger())
	if err != nil {
		t.Fatal(err)
	}
	return newClientClaimMapper(m)
}

// TestInstancesRefuseEachOther checks each pair of the three instances a
// cluster can have: a token of each issuer, for one instance's audience, holds
// its role there and is refused by the other two.
func TestInstancesRefuseEachOther(t *testing.T) {
	issuers := newTestIssuers(t)
	env := issuers.env(t)
	instances := []string{"temporal-system", "temporal-test", "temporal-production"}
	mappers := map[string]authorization.ClaimMapper{}
	for _, i := range instances {
		mappers[i] = instanceMapper(t, env, i)
	}
	// The system instance has no list: it takes the realm's keys alone.
	system, err := newConfiguredClaimMapper("", &config.Authorization{
		ClaimMapper: "default", Audience: "temporal-system", PermissionsClaimName: "permissions",
		JWTKeyProvider: config.JWTKeyProvider{KeySourceURIs: []string{issuers.keycloak.keysFile(t)}},
	}, log.NewNoopLogger())
	if err != nil {
		t.Fatal(err)
	}
	mappers["temporal-system"] = newClientClaimMapper(system)
	for _, for_ := range instances {
		tokens := map[string]string{
			"a person's": issuers.keycloak.sign(t, claimsOf(issuers.keycloak.name, "uuid", for_, "payments:write")),
			"a worker's": issuers.kube.sign(t, claimsOf(issuers.kube.name, "system:serviceaccount:payments:temporal-worker", for_)),
			"an app's":   issuers.actor.sign(t, claimsOf(issuers.actor.name, "actor/payments/web", for_)),
		}
		for who, token := range tokens {
			for _, at := range instances {
				c, err := mappers[at].GetClaims(&authorization.AuthInfo{AuthToken: token, Audience: at})
				if at != for_ || (at == "temporal-system" && who != "a person's") {
					if err == nil {
						t.Errorf("%s token for %s is accepted by %s: %+v", who, for_, at, c)
					}
					continue
				}
				if err != nil {
					t.Errorf("%s token for %s is refused by it: %v", who, for_, err)
				} else if c.Namespaces["payments"]&authorization.RoleWriter == 0 || len(c.Namespaces) != 1 || c.System != 0 {
					t.Errorf("%s token for %s has the roles %+v, want write on payments alone", who, for_, c)
				}
			}
		}
	}
}

func TestIssuerRoles(t *testing.T) {
	const aud = "temporal-test"
	issuers := newTestIssuers(t)
	m := instanceMapper(t, issuers.env(t), aud)
	worker := authorization.RoleWorker | authorization.RoleWriter
	for _, tc := range []struct {
		name   string
		signer *fakeIssuer
		claims jwt.MapClaims
		ns     map[string]authorization.Role
		system authorization.Role
	}{
		{"an owner of the platform", issuers.keycloak, claimsOf(issuers.keycloak.name, "u", aud, "temporal-system:read"), nil, authorization.RoleReader},
		{"a worker", issuers.kube, claimsOf(issuers.kube.name, "system:serviceaccount:payments:temporal-worker", aud), map[string]authorization.Role{"payments": worker}, 0},
		{"another account of the project", issuers.kube, claimsOf(issuers.kube.name, "system:serviceaccount:payments:default", aud), nil, 0},
		{"a worker in Temporal's own namespace", issuers.kube, claimsOf(issuers.kube.name, "system:serviceaccount:temporal-system:temporal-worker", aud), nil, 0},
		{"a node", issuers.kube, claimsOf(issuers.kube.name, "system:node:n", aud), nil, 0},
		// The claim is ours to read in a token of the realm alone.
		{"an account with permissions", issuers.kube, claimsOf(issuers.kube.name, "system:serviceaccount:payments:default", aud, "temporal-system:admin"), nil, 0},
		{"an app", issuers.actor, claimsOf(issuers.actor.name, "actor/payments/web", aud), map[string]authorization.Role{"payments": authorization.RoleWriter}, 0},
		{"an app with permissions", issuers.actor, claimsOf(issuers.actor.name, "actor/payments/web", aud, "temporal-system:admin"), map[string]authorization.Role{"payments": authorization.RoleWriter}, 0},
		{"another subject of Substrate", issuers.actor, claimsOf(issuers.actor.name, "worker/payments/web", aud), nil, 0},
		{"a person who claims a worker's subject", issuers.keycloak, claimsOf(issuers.keycloak.name, "system:serviceaccount:payments:temporal-worker", aud), nil, 0},
	} {
		c, err := m.GetClaims(&authorization.AuthInfo{AuthToken: tc.signer.sign(t, tc.claims), Audience: aud})
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if len(c.Namespaces) != len(tc.ns) || c.System != tc.system {
			t.Errorf("%s: %+v, want %v and system %v", tc.name, c, tc.ns, tc.system)
		}
		for ns, role := range tc.ns {
			if c.Namespaces[ns] != role {
				t.Errorf("%s: role %v on %s, want %v", tc.name, c.Namespaces[ns], ns, role)
			}
		}
	}
	// No token is no claim, as upstream's mapper has it, so the health check
	// still answers.
	if c, err := m.GetClaims(&authorization.AuthInfo{Audience: aud}); err != nil || c.System != 0 || len(c.Namespaces) != 0 {
		t.Errorf("no token: %+v, %v", c, err)
	}
}

func TestIssuerRefuses(t *testing.T) {
	const aud = "temporal-test"
	issuers := newTestIssuers(t)
	stranger := newFakeIssuer(t, "https://elsewhere.test", kindPermissions, jwt.SigningMethodRS256)
	m := instanceMapper(t, issuers.env(t), aud)
	expired := claimsOf(issuers.keycloak.name, "u", aud, "payments:write")
	expired["exp"] = time.Now().Add(-time.Minute).Unix()
	noIssuer := claimsOf("", "u", aud, "payments:write")
	delete(noIssuer, "iss")
	listed := claimsOf("", "u", aud, "payments:write")
	listed["iss"] = []string{issuers.keycloak.name}
	for name, token := range map[string]string{
		"the API server signs as the realm": issuers.kube.sign(t, claimsOf(issuers.keycloak.name, "u", aud, "temporal-system:admin")),
		"Substrate signs as the realm":      issuers.actor.sign(t, claimsOf(issuers.keycloak.name, "u", aud, "temporal-system:admin")),
		"the realm signs as the API server": issuers.keycloak.sign(t, claimsOf(issuers.kube.name, "system:serviceaccount:payments:temporal-worker", aud)),
		"an unknown issuer":                 stranger.sign(t, claimsOf(stranger.name, "u", aud, "payments:write")),
		"an unknown issuer's key":           stranger.sign(t, claimsOf(issuers.keycloak.name, "u", aud, "payments:write")),
		"expired":                           issuers.keycloak.sign(t, expired),
		"no issuer":                         issuers.keycloak.sign(t, noIssuer),
		"a list of issuers":                 issuers.keycloak.sign(t, listed),
		"the issuer with a slash":           issuers.keycloak.sign(t, claimsOf(issuers.keycloak.name+"/", "u", aud, "payments:write")),
	} {
		if c, err := m.GetClaims(&authorization.AuthInfo{AuthToken: token, Audience: aud}); err == nil {
			t.Errorf("%s: accepted with %+v", name, c)
		}
	}
	// alg none, with no signature.
	none := jwt.NewWithClaims(jwt.SigningMethodNone, claimsOf(issuers.keycloak.name, "u", aud, "temporal-system:admin"))
	none.Header["kid"] = "key"
	s, err := none.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.GetClaims(&authorization.AuthInfo{AuthToken: "Bearer " + s, Audience: aud}); err == nil {
		t.Error("alg none is accepted")
	}
}

// TestIssuerKeysApart checks that an issuer that stops answering keeps its last
// keys, that one that never answered does not stop the others, and that the
// API server's keys are fetched with the token in the file as it is now.
func TestIssuerKeysApart(t *testing.T) {
	const aud = "temporal-test"
	issuers := newTestIssuers(t)
	issuers.kube.bearer = "second"
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("first\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	kube := issuers.kube.config()
	kube.TokenFile = tokenFile
	keys := newIssuerKeys([]tokenIssuer{issuers.keycloak.config(), kube}, time.Hour, log.NewNoopLogger())
	defer keys.Close()
	m := newIssuerClaimMapper(authorization.NewDefaultJWTClaimMapper(keys, &config.Authorization{}, log.NewNoopLogger()), []tokenIssuer{issuers.keycloak.config(), kube})
	person := &authorization.AuthInfo{Audience: aud, AuthToken: issuers.keycloak.sign(t, claimsOf(issuers.keycloak.name, "u", aud, "payments:read"))}
	worker := &authorization.AuthInfo{Audience: aud, AuthToken: issuers.kube.sign(t, claimsOf(issuers.kube.name, "system:serviceaccount:payments:temporal-worker", aud))}
	if _, err := m.GetClaims(person); err != nil {
		t.Errorf("the realm's token is refused while the API server gives no keys: %v", err)
	}
	if _, err := m.GetClaims(worker); err == nil {
		t.Error("a worker's token is accepted with no key to check it")
	}
	if err := os.WriteFile(tokenFile, []byte("second\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	keys.update(context.Background(), keys.issuers[kube.Issuer])
	if _, err := m.GetClaims(worker); err != nil {
		t.Errorf("a worker's token is refused after the file's token changed: %v", err)
	}
	for _, status := range []int32{http.StatusInternalServerError, http.StatusAccepted, http.StatusFound} {
		issuers.keycloak.status.Store(status)
		keys.update(context.Background(), keys.issuers[issuers.keycloak.name])
		if _, err := m.GetClaims(person); err != nil {
			t.Errorf("after an answer %d the realm's last keys are gone: %v", status, err)
		}
	}
}

// TestNoIssuersIsUpstream checks that a server with no list is as before: the
// configuration's key sources, and no look at iss.
func TestNoIssuersIsUpstream(t *testing.T) {
	const aud = "temporal"
	issuer := newFakeIssuer(t, "https://keycloak.test", kindPermissions, jwt.SigningMethodRS256)
	file := issuer.keysFile(t)
	for _, env := range []string{"", "  "} {
		m, err := newConfiguredClaimMapper(env, &config.Authorization{
			ClaimMapper: "default", Audience: aud, JWTKeyProvider: config.JWTKeyProvider{KeySourceURIs: []string{file}},
		}, log.NewNoopLogger())
		if err != nil {
			t.Fatal(err)
		}
		c, err := m.GetClaims(&authorization.AuthInfo{Audience: aud, AuthToken: issuer.sign(t, claimsOf("any", "u", aud, "payments:read"))})
		if err != nil || c.Namespaces["payments"] != authorization.RoleReader {
			t.Errorf("env %q: %+v, %v", env, c, err)
		}
	}
}

func TestParseTokenIssuers(t *testing.T) {
	const ok = `{"issuer":"https://a","kind":"permissions","jwks":"https://a/keys"}`
	for value, want := range map[string]string{
		`[]`:                      "names no issuer",
		`{}`:                      "cannot unmarshal",
		`[` + ok + `,` + ok + `]`: "twice",
		`[{"kind":"permissions","jwks":"https://a"}]`:                             "no name",
		`[{"issuer":"a","kind":"permissions","jwks":"http://a"}]`:                 "not an https URL",
		`[{"issuer":"a","kind":"admin","jwks":"https://a"}]`:                      "unknown kind",
		`[{"issuer":"a","kind":"permissions","jwks":"https://a","audience":"x"}]`: "unknown field",
	} {
		if _, err := parseTokenIssuers(value); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", value, err, want)
		}
	}
	list := "[" + ok + "]"
	if _, err := newConfiguredClaimMapper(list, &config.Authorization{ClaimMapper: "default"}, log.NewNoopLogger()); err == nil || !strings.Contains(err.Error(), "audience") {
		t.Errorf("no audience: %v", err)
	}
	if _, err := newConfiguredClaimMapper(list, &config.Authorization{Audience: "a"}, log.NewNoopLogger()); err == nil || !strings.Contains(err.Error(), "claim mapper") {
		t.Errorf("no claim mapper: %v", err)
	}
}

// TestOnlyMembersListNamespaces checks that the member authorizer's allowance
// is for the realm's tokens: a worker and an app, which hold write on their own
// namespace, may not list every project's.
func TestOnlyMembersListNamespaces(t *testing.T) {
	const aud = "temporal-test"
	issuers := newTestIssuers(t)
	m := instanceMapper(t, issuers.env(t), aud)
	a := newMemberAuthorizer(authorization.NewDefaultAuthorizer())
	for who, tc := range map[string]struct {
		token string
		want  authorization.Decision
	}{
		"a person": {issuers.keycloak.sign(t, claimsOf(issuers.keycloak.name, "u", aud, "payments:read")), authorization.DecisionAllow},
		"a worker": {issuers.kube.sign(t, claimsOf(issuers.kube.name, "system:serviceaccount:payments:temporal-worker", aud)), authorization.DecisionDeny},
		"an app":   {issuers.actor.sign(t, claimsOf(issuers.actor.name, "actor/payments/web", aud)), authorization.DecisionDeny},
	} {
		claims, err := m.GetClaims(&authorization.AuthInfo{AuthToken: tc.token, Audience: aud})
		if err != nil {
			t.Fatal(err)
		}
		for api := range memberClusterReads {
			got, err := a.Authorize(context.Background(), claims, &authorization.CallTarget{APIName: api})
			if err != nil || got.Decision != tc.want {
				t.Errorf("%s calls %s: %v, %v, want %v", who, api, got.Decision, err, tc.want)
			}
		}
	}
}
