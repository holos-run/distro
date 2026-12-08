package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"testing"

	"go.holos.run/distro/providers/infra"
)

// list prints what compute reports in the columns and keys talosvm always
// has: the VMID as a number, the role and pool labels, the address without
// its prefix length, the pending size, and ? with a warning for a VM whose
// pending size could not be read, without failing the rest.
func TestList(t *testing.T) {
	size := infra.Size{Cores: 4, MemoryMiB: 8192}
	vm := func(name, id, zone, addr string, labels ...infra.Label) infra.Machine {
		v := infra.Machine{
			Name: name, ID: infra.ID{Kind: "vmid", Value: id}, Labels: labels, Region: "garage", Zone: zone, Status: "running",
			Size: size,
		}
		if addr != "" {
			v.Address = netip.MustParseAddr(addr)
		}
		return v
	}
	worker := []infra.Label{{Key: "role", Value: "worker"}, {Key: "pool", Value: "general"}}
	vms := []infra.Machine{
		vm("treasury-cp-1", "104", "pve-a", "192.0.2.50", infra.Label{Key: "role", Value: "controlplane"}),
		vm("treasury-general-1", "105", "pve-b", "192.0.2.51", worker...),
		vm("treasury-general-2", "106", "pve-c", "", worker...),
	}
	// sizing is what compute's resize capability reads for each VM.
	sizing := func(m infra.Machine) (infra.Sizing, error) {
		switch m.Name {
		case "treasury-general-1":
			return infra.Sizing{Now: size, Next: infra.Size{Cores: 8, MemoryMiB: 16384}}, nil
		case "treasury-general-2":
			return infra.Sizing{}, errors.New("VM treasury-general-2 vmid 106: its config has no memory")
		}
		return infra.Sizing{Now: size, Next: size}, nil
	}

	var out, warn bytes.Buffer
	if err := list(vms, sizing, "VMID", false, &out, &warn); err != nil {
		t.Fatal(err)
	}
	want := `NAME                VMID  REGION  NODE   ROLE          POOL     ADDRESS     STATUS   CORES  MEMORY   PENDING
treasury-cp-1       104   garage  pve-a  controlplane  -        192.0.2.50  running  4      8192MiB  -
treasury-general-1  105   garage  pve-b  worker        general  192.0.2.51  running  4      8192MiB  8 cores, 16384MiB
treasury-general-2  106   garage  pve-c  worker        general              running  4      8192MiB  ?
`
	if out.String() != want {
		t.Errorf("table =\n%s\nwant\n%s", out.String(), want)
	}
	if want := "talosvm: warning: reading the pending size of treasury-general-2: VM treasury-general-2 vmid 106: its config has no memory\n"; warn.String() != want {
		t.Errorf("warning = %q", warn.String())
	}

	out.Reset()
	if err := list(vms, sizing, "VMID", true, &out, &warn); err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if rows[0]["vmid"] != 104.0 || rows[0]["address"] != "192.0.2.50" || rows[0]["role"] != "controlplane" || rows[0]["pool"] != nil ||
		rows[1]["pendingCores"] != 8.0 || rows[1]["pendingMemoryMiB"] != 16384.0 || rows[2]["address"] != "" || rows[2]["pendingMemoryMiB"] != nil {
		t.Errorf("json = %s", out.String())
	}
	out.Reset()
	if err := list(nil, sizing, "VMID", true, &out, &warn); err != nil || strings.TrimSpace(out.String()) != "[]" {
		t.Errorf("empty json = %q, %v", out.String(), err)
	}

	// A compute that cannot resize has no pending sizes to show, and none
	// is unknown.
	out.Reset()
	warn.Reset()
	if err := list(vms, nil, "VMID", false, &out, &warn); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "treasury-general-1  105   garage  pve-b  worker        general  192.0.2.51  running  4      8192MiB  -\n") ||
		strings.Contains(out.String(), "?") || warn.Len() != 0 {
		t.Errorf("table without sizing =\n%s%s", out.String(), warn.String())
	}
}
