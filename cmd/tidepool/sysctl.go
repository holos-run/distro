package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.holos.run/distro/providers/talos"
)

// sysctlsFile, in the state directory, holds the host's kernel parameters
// that a Talos container changes, as they were before the cluster's first
// container started, so down can print the commands that put them back.
const sysctlsFile = "host-sysctls.json"

// hostSysctls are the kernel parameters of the host that the Talos
// containers change, being privileged and sharing its kernel
// (providers/docker/README.md, What a container is): the patches every
// cluster takes, providers/talos/patches/all.yaml, and Talos's own
// defaults for a node, each with the value Talos v1.14.7 gives it. These are every parameter outside net that differed
// on a Debian 13 host before and after tidepool's Talos v1.14.7 came up, but
// kernel.ns_last_pid; user.max_inotify_instances and _watches follow the
// fs.inotify pair.
var hostSysctls = map[string]string{
	"fs.aio-max-nr":                 "1048576",
	"fs.inotify.max_user_instances": "65536",
	"fs.inotify.max_user_watches":   "1048576",
	"kernel.panic":                  "10",
	"kernel.panic_on_oops":          "1",
	"user.max_user_namespaces":      "11255",
	"vm.overcommit_memory":          "1",
}

// talosSysctls are the parameters that hold the value Talos gives them, in
// name order: what is left changed, with no record of the values before.
func talosSysctls(read func(string) (string, error)) []string {
	var out []string
	for n, v := range hostSysctls {
		if now, err := read(n); err == nil && now == v {
			out = append(out, n+"="+v)
		}
	}
	slices.Sort(out)
	return out
}

// readSysctl reads one kernel parameter of the host, by its dotted name.
func (u *up) readSysctl(name string) (string, error) {
	data, err := os.ReadFile(filepath.Join(u.procSys, strings.ReplaceAll(name, ".", "/")))
	if err != nil {
		return "", err
	}
	return strings.Join(strings.Fields(string(data)), " "), nil
}

// recordSysctls writes the host's parameters to the state directory, once:
// a record that is there was made before the cluster's first container, and
// a parameter read now may be the cluster's.
func (u *up) recordSysctls() error {
	path := filepath.Join(u.stateDir, sysctlsFile)
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	values := map[string]string{}
	atTalos := 0
	for n, tv := range hostSysctls {
		if v, err := u.readSysctl(n); err == nil {
			values[n] = v
			if v == tv {
				atTalos++
			}
		}
	}
	msg := "recorded this host's kernel parameters that Talos changes, for tidepool.sh down, in %s"
	if len(values) > 0 && atTalos == len(values) {
		// Every one holds Talos's value: an earlier cluster set them,
		// with no reboot since, and the host's own are not known.
		values = map[string]string{}
		msg = "this host's kernel parameters that Talos changes hold its values already, from an earlier cluster with no reboot since; their own values are not known, and a reboot puts them back (%s records none)"
	}
	data, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(u.stateDir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return err
	}
	u.logf(msg, path)
	return nil
}

// readSysctls reads the record, or nil when there is none.
func readSysctls(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]string
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return m, nil
}

// sysctlRestore is a line that writes back each recorded parameter whose
// value now differs from the record, in name order. It writes /proc/sys with
// tee rather than run sysctl, which Debian's cloud images lack.
func sysctlRestore(record map[string]string, read func(string) (string, error)) []string {
	var names []string
	for n := range record {
		// The record is a file in the state directory: only the
		// parameters Talos changes are written back from it.
		if _, ok := hostSysctls[n]; ok {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	var out []string
	for _, n := range names {
		now, err := read(n)
		if err != nil || now == record[n] {
			continue
		}
		out = append(out, fmt.Sprintf("echo %s | sudo tee /proc/sys/%s >/dev/null   # %s, now %s", talos.ShellQuote(record[n]), strings.ReplaceAll(n, ".", "/"), n, talos.Printable(now)))
	}
	return out
}
