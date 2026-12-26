package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"go.holos.run/distro/providers/internal/dockerfake"
	"go.holos.run/distro/providers/plainregistry"
)

// fakeEnv is an env against the fake daemon, with tidepool's network, whose
// registry answers, and whose cluster names tidepool's registry.
func fakeEnv(t *testing.T, f *dockerfake.Fake) *env {
	t.Helper()
	group := map[string]string{"run.holos.distro.managed": "true", "run.holos.distro.group": "tidepool"}
	f.Networks = append(f.Networks, &dockerfake.Network{ID: "tidepoolnet", Name: "tidepool", Labels: group, Subnet: "10.213.17.0/24", Gateway: "10.213.17.1"})
	base, hc := f.Serve(t)
	return &env{
		registry: func(string) *plainregistry.Registry {
			r := plainregistry.NewHTTP(base, hc)
			r.Probe = func(context.Context, string) error { return nil }
			return r
		},
		spec: func(_ context.Context, cluster string) (string, string, error) {
			if cluster != "tidepool" {
				return "", "", errors.New("cluster " + cluster + "'s registry is not plain")
			}
			return "localhost:5001", "10.213.17.5", nil
		},
	}
}

func noenv(string) string { return "" }

// up, status and down, with the registry the cluster names.
func TestRun(t *testing.T) {
	f := dockerfake.New()
	e := fakeEnv(t, f)
	ctx := context.Background()
	var out, errOut bytes.Buffer
	if err := run(ctx, []string{"status", "-cluster", "tidepool"}, &out, &errOut, noenv, e); err == nil || err.Error() != "no registry tidepool-registry: run plain-registry up -cluster tidepool" {
		t.Errorf("status before up: %v", err)
	}
	if err := run(ctx, []string{"up", "-cluster", "tidepool"}, &out, &errOut, noenv, e); err != nil {
		t.Fatalf("up: %v\n%s", err, errOut.String())
	}
	if c := f.Container("tidepool-registry"); c == nil || c.IP != "10.213.17.5" || c.State != "running" || c.Ports[0].HostPort != 5001 {
		t.Errorf("container %+v", c)
	}
	out.Reset()
	if err := run(ctx, []string{"status", "-cluster", "tidepool"}, &out, &errOut, noenv, e); err != nil || !strings.Contains(out.String(), "push to localhost:5001/<repository>") {
		t.Errorf("status after up: %v\n%s", err, out.String())
	}
	if err := run(ctx, []string{"down", "-cluster", "tidepool", "-volume"}, &out, &errOut, noenv, e); err != nil {
		t.Fatal(err)
	}
	if len(f.Containers) != 0 || len(f.Volumes) != 0 {
		t.Errorf("down -volume left %d containers, volumes %+v", len(f.Containers), f.Volumes)
	}
}

// The command line is refused where it cannot mean anything.
func TestRunRefuses(t *testing.T) {
	for _, tc := range []struct {
		args []string
		env  func(string) string
		want string
	}{
		{nil, noenv, "no command"},
		{[]string{"create"}, noenv, `unknown command "create"`},
		{[]string{"up"}, noenv, "name the cluster with -cluster"},
		{[]string{"up", "-cluster", "tidepool", "-host", "localhost:5002"}, noenv, "-host and -address go together"},
		{[]string{"up", "-cluster", "tidepool", "-host", "registry.tidepool.localhost:5000", "-address", "10.213.17.6"}, noenv, "want localhost:<port>"},
		{[]string{"up", "-cluster", "shipyard"}, noenv, "cluster shipyard's registry is not plain"},
		{[]string{"up", "-cluster", "tidepool", "extra"}, noenv, `unexpected arguments ["extra"]`},
		{[]string{"up", "-cluster", "tidepool", "-volume"}, noenv, "flag provided but not defined: -volume"},
		{[]string{"up", "-cluster", "tidepool"}, func(k string) string {
			if k == "DOCKER_HOST" {
				return "tcp://10.0.0.1:2375"
			}
			return ""
		}, "want unix:///path/to/docker.sock"},
	} {
		f := dockerfake.New()
		var out, errOut bytes.Buffer
		if err := run(context.Background(), tc.args, &out, &errOut, tc.env, fakeEnv(t, f)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("run %q: %v, want %q", tc.args, err, tc.want)
		}
		if len(f.Calls) != 0 {
			t.Errorf("run %q changed something: %q", tc.args, f.Calls)
		}
	}
}

// -host and -address stand in for the cluster's, and down needs neither.
func TestRunFlagsStandIn(t *testing.T) {
	f := dockerfake.New()
	e := fakeEnv(t, f)
	e.spec = func(context.Context, string) (string, string, error) { return "", "", errors.New("read the CUE") }
	var out, errOut bytes.Buffer
	if err := run(context.Background(), []string{"up", "-cluster", "tidepool", "-host", "localhost:5002", "-address", "10.213.17.6"}, &out, &errOut, noenv, e); err != nil {
		t.Fatal(err)
	}
	if c := f.Container("tidepool-registry"); c == nil || c.IP != "10.213.17.6" || c.Ports[0].HostPort != 5002 {
		t.Errorf("container %+v", c)
	}
	if err := run(context.Background(), []string{"down", "-cluster", "tidepool"}, &out, &errOut, noenv, e); err != nil || f.Container("tidepool-registry") != nil {
		t.Errorf("down: %v", err)
	}
}

// The mirror's name is the host and its endpoint the address.
func TestParseMirror(t *testing.T) {
	host, addr, err := parseMirror([]byte("apiVersion: v1alpha1\nkind: KubeletConfig\n---\napiVersion: v1alpha1\nkind: RegistryMirrorConfig\nname: localhost:5001\nendpoints:\n  - url: http://10.213.17.5:5001\nskipFallback: true\n"))
	if err != nil || host != "localhost:5001" || addr != "10.213.17.5" {
		t.Errorf("mirror: %q %q %v", host, addr, err)
	}
	for _, tc := range []struct{ doc, want string }{
		{"kind: KubeletConfig\n", "0 RegistryMirrorConfig documents"},
		{"kind: RegistryMirrorConfig\nname: a.localhost:5000\nendpoints: [{url: http://10.0.0.1:5000}]\n---\nkind: RegistryMirrorConfig\nname: b.localhost:5000\nendpoints: [{url: http://10.0.0.2:5000}]\n", "2 RegistryMirrorConfig documents"},
		{"kind: RegistryMirrorConfig\nname: registry.localhost\nendpoints: [{url: http://10.0.0.1:5000}]\n", "want <name>:<port>"},
		{"kind: RegistryMirrorConfig\nname: registry.localhost:5000\nendpoints: [{url: https://10.0.0.1:5000}]\n", "want http://<address>:5000"},
		{"kind: RegistryMirrorConfig\nname: registry.localhost:5000\nendpoints: [{url: http://10.0.0.1:5001}]\n", "want http://<address>:5000"},
		{"kind: RegistryMirrorConfig\nname: registry.localhost:5000\nendpoints: []\n", "0 endpoints"},
	} {
		if _, _, err := parseMirror([]byte(tc.doc)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("parseMirror(%q): %v, want %q", tc.doc, err, tc.want)
		}
	}
}

// tidepool's committed mirror names its registry.
func TestMirrorSpec(t *testing.T) {
	host, addr, err := mirrorSpec(context.Background(), "tidepool")
	if err != nil || host != "localhost:5001" || addr != "10.213.17.5" {
		t.Errorf("tidepool: %q %q %v", host, addr, err)
	}
	if _, _, err := mirrorSpec(context.Background(), "shipyard"); err == nil || !strings.Contains(err.Error(), "cluster shipyard's registry mirror") {
		t.Errorf("shipyard: %v", err)
	}
	for _, c := range []string{"../../talos", "tidepool/..", "Tidepool", ""} {
		if _, _, err := mirrorSpec(context.Background(), c); err == nil || !strings.Contains(err.Error(), "want a lowercase DNS label") {
			t.Errorf("cluster %q: %v", c, err)
		}
	}
}
