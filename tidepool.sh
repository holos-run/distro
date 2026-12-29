#!/usr/bin/env bash
# tidepool.sh brings tidepool, the laptop cluster, up on this machine, back
# after a reboot or a restart of Docker, and down:
#
#   ./tidepool.sh up [-cluster tidepool-large] [-revision branch] [-timeout 2h]
#   ./tidepool.sh down [-cluster tidepool-large]
#
# It checks the Go toolchain, then builds and runs cmd/tidepool, which does
# the rest and says what it does (cmd/tidepool/main.go, and holos/README.md,
# tidepool). Go has to be at the version this module's go.mod asks for and the
# Substrate fork's, at the pinned commit, from which it builds ate-setup and
# kubectl-ate: holos/vendor/substrate/<commit>/go.mod is the fork's, one per
# commit a cluster pins, and this asks for the newest of them. Debian 13's
# golang-go is behind both. This script prints the command that
# fixes that and installs nothing itself.
#
# Exit status 2 means up stopped for a commit and a push, which it prints:
# Argo CD syncs the fork on GitHub, not this working tree. Run it again after
# the push and it carries on. Any other failure is 1, and running it again
# resumes, since every step checks whether it is done first.
set -euo pipefail

die() { echo "tidepool.sh: $*" >&2; exit 1; }

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)

# goline <go.mod> is its go directive's version.
goline() { sed -n 's/^go \([0-9][0-9.]*\)$/\1/p' "$1" | head -n 1; }

# older <a> <b> is true when version a sorts before b.
older() { [[ $1 != "$2" && $(printf '%s\n%s\n' "$1" "$2" | sort -V | head -n 1) == "$1" ]]; }

need=$(goline "$here/go.mod")
forks=("$here"/holos/vendor/substrate/*/go.mod)
[[ -f ${forks[0]} ]] ||
  die "holos/vendor/substrate/<commit>/go.mod is missing: run go generate ./... from the repository's root"
for f in "${forks[@]}"; do
  v=$(goline "$f")
  if [[ -n $v ]] && older "$need" "$v"; then need=$v; fi
done

if ! command -v go >/dev/null; then
  die "Go $need or later is not installed; install it from https://go.dev/dl/ (Debian 13's golang-go is older, but will do with: go env -w GOTOOLCHAIN=go$need+auto)"
fi
have=$(GOTOOLCHAIN=local go env GOVERSION 2>/dev/null | sed 's/^go//')
if older "$have" "$need"; then
  # Under GOTOOLCHAIN auto or <name>+auto, go fetches the toolchain a
  # module asks for itself, checked against Go's checksum database, and so it
  # does under a named toolchain new enough. path and <name>+path look for it
  # on PATH alone, as local looks for nothing.
  toolchain=$(go env GOTOOLCHAIN)
  case $toolchain in
    auto | *+auto) echo "tidepool.sh: go $have will fetch go $need itself (GOTOOLCHAIN=$toolchain)" >&2 ;;
    path | *+path) die "go is $have and GOTOOLCHAIN is $toolchain, so go$need must be on PATH; or: go env -w GOTOOLCHAIN=go$need+auto, which has go fetch it" ;;
    go[0-9]*)
      if older "${toolchain#go}" "$need"; then
        die "go is $have and GOTOOLCHAIN is $toolchain; this needs Go $need: go env -w GOTOOLCHAIN=go$need+auto"
      fi
      echo "tidepool.sh: go $have will fetch $toolchain itself (GOTOOLCHAIN=$toolchain)" >&2
      ;;
    *) die "go is $have, and this needs Go $need: go env -w GOTOOLCHAIN=go$need+auto, which has go fetch it, or install it from https://go.dev/dl/" ;;
  esac
fi

# Built rather than run with go run, which would turn the program's exit
# status 2 into 1.
cd "$here"
go build -o .tools/bin/tidepool ./cmd/tidepool
exec .tools/bin/tidepool "$@"
