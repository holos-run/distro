//go:build !unix

package main

// restrictUmask does nothing where there is no umask; the cluster steps set
// the mode of each file they write themselves.
func restrictUmask() (restore func()) { return func() {} }
