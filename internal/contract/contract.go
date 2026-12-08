// Package contract checks a rendered tree against the control plane to pod
// network Service contract of ADR 0003
// (docs/adr/0003-control-plane-service-contract.md). cmd/contract-check runs
// it over holos/deploy, as CI's Render job does, and cmd/render over each
// render it packages. cmd/contract-check's documentation says what is
// checked and how a finding reads.
package contract

import (
	"fmt"
	"io"
)

// ViolationsError is Check's error when the tree was read and checked and a
// cluster has a violation; the findings are already written.
type ViolationsError int

func (n ViolationsError) Error() string {
	if n == 1 {
		return "1 violation"
	}
	return fmt.Sprintf("%d violations", int(n))
}

// Check checks every clusters/<cluster> tree under root, each on its own, and
// writes each finding and a summary per cluster to w. Its error is a
// ViolationsError when a cluster has a violation, and another error when the
// tree cannot be read.
func Check(root string, w io.Writer) error {
	clusters, err := findClusters(root)
	if err != nil {
		return err
	}
	violations := 0
	for _, c := range clusters {
		t, err := load(c.name, c.dir)
		if err != nil {
			return err
		}
		r := t.check()
		for _, line := range r.lines {
			fmt.Fprintln(w, line)
		}
		fmt.Fprintln(w, r.summary())
		violations += r.violations
	}
	if violations > 0 {
		return ViolationsError(violations)
	}
	return nil
}
