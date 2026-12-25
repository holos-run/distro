package rendertest

import (
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestRefusedCallsCommands checks the commands in the instructions of the
// capability refused-calls against what the proxies write: each is a URL that
// kubectl takes, of the reader's own path, and it reads fields that the request
// log has (RequestLog, components/istio.cue), or a line of ztunnel by its app.
func TestRefusedCallsCommands(t *testing.T) {
	t.Parallel()
	text, err := os.ReadFile("../refused-calls/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(text) > 8192 {
		t.Errorf("the instructions have %d bytes, and a Capability holds 8192", len(text))
	}
	logged, err := os.ReadFile("../components/istio.cue")
	if err != nil {
		t.Fatal(err)
	}
	commands := regexp.MustCompile(`(?m)^kubectl get --raw "([^"]*)"$`).FindAllStringSubmatch(string(text), -1)
	if len(commands) != 3 {
		t.Fatalf("%d commands, want 3", len(commands))
	}
	unpacked := regexp.MustCompile(`unpack_json fields \(([^)]*)\)`)
	for _, c := range commands {
		u, err := url.Parse(c[1])
		if err != nil {
			t.Errorf("%s: %v", c[1], err)
			continue
		}
		if want := "/apis/telemetry.holos.run/v1alpha1/namespaces/my-project/logs/default/query/select/logsql/query"; u.Path != want {
			t.Errorf("the path is %s, want %s", u.Path, want)
		}
		values, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			t.Errorf("%s: %v", u.RawQuery, err)
			continue
		}
		query := values.Get("query")
		fields := unpacked.FindStringSubmatch(query)
		if fields == nil {
			if !strings.HasPrefix(query, `"resource.attribute.service.name":=ztunnel | `) {
				t.Errorf("the query reads neither the request log nor ztunnel's: %s", query)
			}
			continue
		}
		for _, f := range strings.Split(fields[1], ", ") {
			if !regexp.MustCompile(`(?m)^\t\t` + f + `: +"%`).Match(logged) {
				t.Errorf("the request log has no field %s", f)
			}
			if !strings.Contains(query[strings.LastIndex(query, "| fields "):], f) {
				t.Errorf("the query does not show the field %s: %s", f, query)
			}
		}
	}
}
