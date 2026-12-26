package main

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

// fakeKube keeps Secrets in memory and counts writes, so a test can assert
// that a converged run writes nothing.
type fakeKube struct {
	secrets map[string]*secret
	writes  int
}

func newFakeKube() *fakeKube { return &fakeKube{secrets: map[string]*secret{}} }

func (f *fakeKube) getSecret(_ context.Context, ns, name string) (*secret, error) {
	s, ok := f.secrets[ns+"/"+name]
	if !ok {
		return nil, nil
	}
	c := *s
	return &c, nil
}

func (f *fakeKube) createSecret(_ context.Context, s *secret) error {
	f.writes++
	c := *s
	f.secrets[s.namespace+"/"+s.name] = &c
	return nil
}

func (f *fakeKube) patchSecret(_ context.Context, ns, name string, patch []byte) error {
	f.writes++
	var p struct {
		Data     map[string][]byte `json:"data"`
		Metadata struct {
			Labels      map[string]string `json:"labels"`
			Annotations map[string]string `json:"annotations"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(patch, &p); err != nil {
		return err
	}
	s := f.secrets[ns+"/"+name]
	data := map[string][]byte{}
	for k, v := range s.data {
		data[k] = v
	}
	for k, v := range p.Data {
		data[k] = v
	}
	s.data = data
	merge := func(dst map[string]string, src map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range dst {
			out[k] = v
		}
		for k, v := range src {
			out[k] = v
		}
		return out
	}
	s.labels = merge(s.labels, p.Metadata.Labels)
	s.annotations = merge(s.annotations, p.Metadata.Annotations)
	return nil
}

func (f *fakeKube) configMapValue(context.Context, string, string, string) (string, error) {
	return "", nil
}

func TestApplySecret(t *testing.T) {
	ctx := context.Background()
	k := newFakeKube()
	want := platformSecret("seabank-prj-platform", "s", "Opaque", map[string][]byte{"token": []byte("a")})

	if changed, err := applySecret(ctx, k, want); err != nil || !changed || k.writes != 1 {
		t.Fatalf("create: changed %v, err %v, writes %d", changed, err, k.writes)
	}
	if changed, err := applySecret(ctx, k, want); err != nil || changed || k.writes != 1 {
		t.Fatalf("converged: changed %v, err %v, writes %d", changed, err, k.writes)
	}

	// A person shared it further: the grant is theirs to keep. A key someone
	// added stays too.
	s := k.secrets["seabank-prj-platform/s"]
	s.annotations = map[string]string{shareRoles: `[{"principal":"jeff","role":"viewer"}]`}
	s.data = map[string][]byte{"token": []byte("a"), "extra": []byte("x")}
	if changed, err := applySecret(ctx, k, want); err != nil || changed {
		t.Fatalf("grant changed: changed %v, err %v", changed, err)
	}

	want.data["token"] = []byte("b")
	if changed, err := applySecret(ctx, k, want); err != nil || !changed {
		t.Fatalf("update: changed %v, err %v", changed, err)
	}
	s = k.secrets["seabank-prj-platform/s"]
	if string(s.data["token"]) != "b" || string(s.data["extra"]) != "x" || s.annotations[shareRoles] == ownersGrant {
		t.Errorf("after update: %+v", s)
	}

	// The label goes back if someone removed it.
	s.labels = nil
	if changed, err := applySecret(ctx, k, want); err != nil || !changed || k.secrets["seabank-prj-platform/s"].labels[managedByLabel] != managedBy {
		t.Errorf("label not restored: changed %v, err %v", changed, err)
	}
}

func TestSecretPatchType(t *testing.T) {
	have := platformSecret("ns", "s", "Opaque", nil)
	want := platformSecret("ns", "s", "kubernetes.io/dockerconfigjson", map[string][]byte{".dockerconfigjson": []byte("{}")})
	if _, err := secretPatch(have, want); err == nil {
		t.Error("a type change was patched; a Secret's type is immutable")
	}
}

func TestEncodeDecodeSecret(t *testing.T) {
	s := platformSecret("ns", "n", "Opaque", map[string][]byte{"k": []byte("v\x00")})
	b, err := encodeSecret(s)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeSecret(b)
	if err != nil {
		t.Fatal(err)
	}
	if got.name != "n" || got.namespace != "ns" || string(got.data["k"]) != "v\x00" || got.labels[managedByLabel] != managedBy || got.annotations[shareRoles] != ownersGrant {
		t.Errorf("round trip: %+v", got)
	}
}

// TestOrgEmail checks that the organization's email is in -email-domain, the
// site's emailDomain, whatever Quay's host is: a hostname carries the cluster
// and the site's zone, an email neither. That flag and -quay-url have no default, so a
// run without one is refused before it reaches the cluster.
func TestOrgEmail(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"token", "-quay-url", "https://quay.payments.example.internal", "-email-domain", "example.internal"}, "svc-quay-controller+platform-automation@example.internal"},
		{[]string{"token", "-quay-url", "https://quay.lab.localhost", "--email-domain", "example.com"}, "svc-quay-controller+platform-automation@example.com"},
		{[]string{"token", "-quay-url", "https://quay.lab.example.net", "-email-domain", "example.org"}, "svc-quay-controller+platform-automation@example.org"},
	} {
		o, err := parseOptions(tc.args, io.Discard)
		if err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		if got := orgEmail(o.emailDomain, o.username, o.automationOrg); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.args, got, tc.want)
		}
	}
	for _, args := range [][]string{
		{"token", "-quay-url", "https://quay.payments.example.internal"},
		{"token", "-quay-url", "https://quay.payments.example.internal", "-email-domain", ""},
	} {
		if _, err := parseOptions(args, io.Discard); err == nil || !strings.Contains(err.Error(), "-email-domain is required") {
			t.Errorf("%v: got %v, want -email-domain is required", args, err)
		}
	}
	if _, err := parseOptions([]string{"token", "-email-domain", "example.org"}, io.Discard); err == nil || !strings.Contains(err.Error(), "-quay-url is required") {
		t.Errorf("no -quay-url: got %v, want -quay-url is required", err)
	}
}
