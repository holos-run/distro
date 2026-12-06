//go:build tools

// Package tools pins the versions of the tools the Makefile installs. The
// build tag keeps it out of every build; go.mod records the versions.
package tools

// Refer to "How can I track tool dependencies for a module?"
// https://go.dev/wiki/Modules

import (
	_ "github.com/gohugoio/hugo"
)
