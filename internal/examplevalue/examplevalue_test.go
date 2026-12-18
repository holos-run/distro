package examplevalue

import (
	"reflect"
	"testing"
)

func TestFind(t *testing.T) {
	line := "server: https://192.0.2.70:6443, cidr: 198.51.100.0/24, host: api.alpha.example.com, ip6: 2001:db8::1, not 10.192.0.2.5"
	want := []string{"192.0.2.70", "198.51.100.0", "2001:db8::1", "api.alpha.example.com"}
	if got := Values(line); !reflect.DeepEqual(got, want) {
		t.Errorf("Values = %q, want %q", got, want)
	}
	var ordered []string
	for _, m := range Ordered(line) {
		ordered = append(ordered, line[m.Start:m.End])
	}
	want = []string{"192.0.2.70", "198.51.100.0", "api.alpha.example.com", "2001:db8::1"}
	if !reflect.DeepEqual(ordered, want) {
		t.Errorf("Ordered = %q, want %q", ordered, want)
	}
	if got := Ordered("a.example.com b.example.com"); len(got) != 2 || got[0].Kind != Name {
		t.Errorf("two names: %+v", got)
	}
}

func TestFindUUID(t *testing.T) {
	line := `fsid: 00000000-0000-0000-0000-000000000000, clusterID: "00000000-0000-4000-8000-00000000000A", real: c0ffee00-1b9d-4796-aff3-1e6a0e994ff1, longer: 00000000-0000-0000-0000-0000000000001, part: a00000000-0000-0000-0000-000000000000`
	want := []string{"00000000-0000-0000-0000-000000000000", "00000000-0000-4000-8000-00000000000A"}
	if got := Values(line); !reflect.DeepEqual(got, want) {
		t.Errorf("Values = %q, want %q", got, want)
	}
	for _, m := range Find(line) {
		if m.Kind != UUID {
			t.Errorf("%q: kind %v, want UUID", line[m.Start:m.End], m.Kind)
		}
	}
}
