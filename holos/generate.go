// Package holos holds no Go code. It is the platform's CUE, rendered by the
// holos CLI, and this file carries the go generate directive that writes
// vendor/substrate/<commit>/: the files of holos-run/substrate, the fork of
// Agent Substrate, that the platform reads, once for each commit a cluster
// pins (pins.substrate.commit in pins/<cluster>.cue), with a record of each in
// vendor/substrate/<commit>/VENDOR.json. To move a cluster's pin, change it in
// its pins/<cluster>.cue, then run, from the repository's root,
//
//	go generate ./...
//
// and render. go generate ./... cannot run a directive inside
// vendor/substrate/ itself: a pattern with ... never matches a directory
// named vendor, and each tree has its own go.mod, the fork's. So the
// directive is here, in the nearest directory the pattern reaches.
package holos

//go:generate go run ../cmd/vendor-substrate
//go:generate go run ../cmd/foundation-pages
//go:generate go run ../cmd/dashboards
