package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"go.holos.run/distro/providers/infra"
	"go.holos.run/distro/providers/talos"
)

// row is one row of list output, whose columns and JSON keys are the
// program's interface to scripts. The machine's ID is its VMID on Proxmox, as
// the vmid key, and the ID of its container on Docker, as the id key. Region
// and Zone are the Proxmox cluster and node, or docker and the Docker host's
// name, which gen turns into the node's topology.kubernetes.io/region and
// zone labels. Cores and MemoryMiB are what
// the VM runs with; PendingCores and PendingMemoryMiB, when set, are a new
// size resize gave it that takes effect when it is next started. A VM whose
// pending size could not be read has neither, and shows ? in the table.
type row struct {
	Name      string `json:"name"`
	VMID      int    `json:"vmid,omitempty"`
	ID        string `json:"id,omitempty"`
	Region    string `json:"region"`
	Zone      string `json:"zone"`
	Role      string `json:"role"`
	Pool      string `json:"pool,omitempty"`
	Address   string `json:"address"`
	Status    string `json:"status"`
	Cores     int    `json:"cores"`
	MemoryMiB int    `json:"memoryMiB"`

	PendingCores     int `json:"pendingCores,omitempty"`
	PendingMemoryMiB int `json:"pendingMemoryMiB,omitempty"`
	pendingUnknown   bool
}

// sizingOf is how list reads a VM's pending size: from compute's resize
// capability, or nil when compute has none, and then no VM has one.
func sizingOf(ctx context.Context, compute infra.Compute, cluster string) func(infra.Machine) (infra.Sizing, error) {
	resizer, ok := compute.(infra.PowerCycleResizer)
	if !ok {
		return nil
	}
	return func(m infra.Machine) (infra.Sizing, error) { return resizer.Sizing(ctx, cluster, m) }
}

// list prints the cluster's VMs as a table, or as JSON for scripts. The
// address is blank when the provider could not read it, which it cannot
// without the snippets mount. sizing reads a VM's pending size, and is nil
// for a provider that cannot resize. One VM's pending size that cannot be
// read does not keep the rest of the list, which scripts depend on, away: it
// is a warning on stderr.
//
// idColumn heads the table's ID column, for the kind of ID the provider
// gives: VMID on Proxmox, CONTAINER on Docker.
func list(vms []infra.Machine, sizing func(infra.Machine) (infra.Sizing, error), idColumn string, asJSON bool, stdout, stderr io.Writer) error {
	rows := []row{}
	for _, v := range vms {
		r := row{
			Name: v.Name, Region: v.Region, Zone: v.Zone,
			Role: v.Label(talos.LabelRole), Pool: v.Label(talos.LabelPool), Status: v.Status,
			Cores: v.Size.Cores, MemoryMiB: v.Size.MemoryMiB,
		}
		if v.ID.Kind == "vmid" {
			r.VMID, _ = strconv.Atoi(v.ID.Value)
		} else {
			r.ID = v.ID.Value
		}
		if v.Address.IsValid() {
			r.Address = v.Address.String()
		}
		if sizing != nil {
			switch g, err := sizing(v); {
			case err != nil:
				r.pendingUnknown = true
				fmt.Fprintf(stderr, "talosvm: warning: reading the pending size of %s: %v\n", v.Name, err)
			default:
				if g.Next.Cores != g.Now.Cores {
					r.PendingCores = g.Next.Cores
				}
				if g.Next.MemoryMiB != g.Now.MemoryMiB {
					r.PendingMemoryMiB = g.Next.MemoryMiB
				}
			}
		}
		rows = append(rows, r)
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rows)
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintf(tw, "NAME\t%s\tREGION\tNODE\tROLE\tPOOL\tADDRESS\tSTATUS\tCORES\tMEMORY\tPENDING\n", idColumn)
	for _, v := range rows {
		pool := v.Pool
		if pool == "" {
			pool = "-"
		}
		var pending []string
		if v.PendingCores != 0 {
			pending = append(pending, fmt.Sprintf("%d cores", v.PendingCores))
		}
		if v.PendingMemoryMiB != 0 {
			pending = append(pending, fmt.Sprintf("%dMiB", v.PendingMemoryMiB))
		}
		switch {
		case v.pendingUnknown:
			pending = []string{"?"}
		case len(pending) == 0:
			pending = []string{"-"}
		}
		id := v.ID
		if id == "" {
			id = strconv.Itoa(v.VMID)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%d\t%dMiB\t%s\n",
			v.Name, id, v.Region, v.Zone, v.Role, pool, v.Address, v.Status, v.Cores, v.MemoryMiB, strings.Join(pending, ", "))
	}
	return tw.Flush()
}
