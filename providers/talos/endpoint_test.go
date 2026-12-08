package talos

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"strings"
	"testing"
)

// fakeResolver answers from a table keyed by nameserver, "" being the local
// resolver. A server with no entry gives an error.
func fakeResolver(answers map[string][]string) Resolver {
	return func(_ context.Context, server, name string) ([]netip.Addr, error) {
		a, ok := answers[server]
		if !ok {
			return nil, errors.New("no such host")
		}
		var out []netip.Addr
		for _, s := range a {
			out = append(out, netip.MustParseAddr(s))
		}
		return out, nil
	}
}

// Gen resolves the endpoint's name on the nodes' nameserver and on the local
// resolver, and stops before it writes or generates anything unless both
// answer the control plane's address (192.0.2.90 in the lab).
func TestGenChecksEndpointResolves(t *testing.T) {
	const name = "api.lab.example.internal"
	ns := labNameserver
	for _, tc := range []struct {
		name     string
		answers  map[string][]string
		nilName  bool
		wantErr  []string
		wantFail bool
		// noNS leaves the runner without a nodes' nameserver, as on a
		// site with no network.json: the local resolver alone is asked.
		noNS bool
	}{
		{name: "no nameserver, local right", noNS: true, answers: map[string][]string{"": {"192.0.2.90"}}},
		{name: "no nameserver, local wrong", noNS: true, answers: map[string][]string{"": {"192.0.2.38"}}, wantFail: true,
			wantErr: []string{"local resolver answers 192.0.2.38"}},
		{name: "both match", answers: map[string][]string{ns: {"192.0.2.90"}, "": {"192.0.2.90"}}},
		{name: "gateway answer", answers: map[string][]string{ns: {"192.0.2.38"}, "": {"192.0.2.38"}}, wantFail: true,
			wantErr: []string{name, "192.0.2.38", "192.0.2.90", "address=/" + name + "/192.0.2.90", "providers/proxmox/README.md"}},
		{name: "no answer", answers: map[string][]string{}, wantFail: true,
			wantErr: []string{name, "no answer", "192.0.2.90", "address=/" + name + "/192.0.2.90"}},
		{name: "empty answer", answers: map[string][]string{ns: {}, "": {}}, wantFail: true, wantErr: []string{"no answer"}},
		{name: "router wrong, local right", answers: map[string][]string{ns: {"192.0.2.38"}, "": {"192.0.2.90"}}, wantFail: true,
			wantErr: []string{"nodes' nameserver " + ns + " answers 192.0.2.38"}},
		{name: "router right, local wrong", answers: map[string][]string{ns: {"192.0.2.90"}, "": {"192.0.2.38"}}, wantFail: true,
			wantErr: []string{"local resolver answers 192.0.2.38"}},
		{name: "wanted address among others", answers: map[string][]string{ns: {"192.0.2.38", "192.0.2.90"}, "": {"192.0.2.90", "192.0.2.38"}}},
		{name: "mapped IPv4 from /etc/hosts", answers: map[string][]string{ns: {"192.0.2.90"}, "": {"::ffff:192.0.2.90"}}},
		{name: "nil endpoint skips", nilName: true, answers: map[string][]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newLab(t, labConfig(microvm))
			endpoint := name
			if tc.nilName {
				l.r.Config.Endpoint = nil
			} else {
				l.r.Config.Endpoint = &endpoint
			}
			l.r.Resolve = fakeResolver(tc.answers)
			if tc.noNS {
				l.r.Nameserver = ""
			}
			err := l.r.Gen(context.Background(), l.o)
			if !tc.wantFail {
				if err != nil {
					t.Fatalf("%v\n%s", err, l.out)
				}
				if len(l.talosctl()) == 0 {
					t.Error("nothing generated")
				}
				return
			}
			if err == nil {
				t.Fatal("no error, want a refusal")
			}
			for _, w := range tc.wantErr {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
			if got := l.talosctl(); len(got) != 0 {
				t.Errorf("talosctl ran after a refusal: %v", got)
			}
			for _, f := range []string{"nodes.json", "secrets.yaml", "talosconfig"} {
				if _, err := os.Stat(l.state(f)); err == nil {
					t.Errorf("%s written after a refusal", f)
				}
			}
		})
	}
}
