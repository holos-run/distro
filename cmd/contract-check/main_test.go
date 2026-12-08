package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunArgs(t *testing.T) {
	compliant := filepath.Join("..", "..", "internal", "contract", "testdata", "compliant")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "no path"},
		{[]string{compliant, "x"}, `unexpected argument "x"`},
	} {
		var stdout, stderr bytes.Buffer
		err := run(tc.args, &stdout, &stderr)
		if err == nil || err.Error() != tc.want {
			t.Errorf("run(%q) = %v, want %s", tc.args, err, tc.want)
		}
	}
	var stdout, stderr bytes.Buffer
	if err := run([]string{compliant}, &stdout, &stderr); err != nil {
		t.Errorf("run(%s): %v", compliant, err)
	}
	if !strings.Contains(stdout.String(), "cluster treasury: ") {
		t.Errorf("run(%s) wrote no summary:\n%s", compliant, stdout.String())
	}
}
