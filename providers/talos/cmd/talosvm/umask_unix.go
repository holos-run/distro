//go:build unix

package main

import "syscall"

// restrictUmask keeps every file and directory the program and the talosctl
// it runs create to its owner, as the cluster's secrets must be. It returns
// what puts the umask back.
func restrictUmask() (restore func()) {
	old := syscall.Umask(0o077)
	return func() { syscall.Umask(old) }
}
