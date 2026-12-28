#!/usr/bin/env bash
# vet.sh is `cue vet ./...` of this module, with a process for each package,
# up to 8 at once: render.sh and cmd/render run it before they render.
#
#	holos/vet.sh                vet every package
#	holos/vet.sh ./<package>... vet these alone, by their paths from holos/
#	holos/vet.sh list           print the packages, one on a line
#
# cue keeps every package that it has loaded, so the memory of one process
# grows with the module: on 2026-12-25, with 74 packages, `cue vet ./...` used
# 6 GiB, and the render Jobs were killed at their limit. A process for one
# package uses about 0.2 GiB, and packages share nothing in one process that
# would make it faster, so 8 at once use under 1 GiB together and take a
# quarter of the time. It runs as many as the machine has CPUs, and no more
# than 8, so that its memory has a limit on a machine with more.
#
# The packages are found each time, as `./...` finds them, so a new one is
# vetted with no change here: every directory with a CUE file, but cue.mod and
# a directory whose name starts with . or _ or is testdata. deploy/ is what the
# render writes, and holds no CUE. TestVetCoversEveryPackage (rendertest) holds
# the list to the files in git.
#
# Every package is vetted even after one fails, so one run reports the errors
# of all of them, and the exit status is then 1. The errors are printed at the
# end, in the order of the packages, so those of two never mix, and packages
# with the same errors, as when they are in a file that all of them load, print
# them once. cue is the one on PATH, and nothing here writes a file but in a
# temporary directory, which it removes.
set -euo pipefail

# Where the packages that a fork adds are (docs/packages.md), unless CUE_REGISTRY
# names another registry, such as a mirror. The distro itself uses none.
export CUE_REGISTRY=${CUE_REGISTRY:-packages.holos.run=quay.io/holos-run}

cd "$(dirname "${BASH_SOURCE[0]}")"

list() {
  find . \( -name cue.mod -o -path ./deploy -o -name '_*' -o -name testdata -o -name '.?*' \) -prune \
    -o -name '*.cue' -print | sed 's|/[^/]*$||' | sort -u
}

packages=()
case "$*" in
"") while IFS= read -r p; do packages+=("$p"); done < <(list) ;;
list) list; exit ;;
.*) packages=("$@") ;;
*) echo "usage: vet.sh [list | ./<package>...]" >&2; exit 2 ;;
esac
[[ ${#packages[@]} -gt 0 ]] || { echo "vet.sh: no CUE package in $PWD" >&2; exit 1; }

jobs=$(getconf _NPROCESSORS_ONLN 2>/dev/null) || jobs=4
[[ $jobs -le 8 ]] || jobs=8

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# Each package's output goes to a file named for its place in the list. xargs
# runs in the background, since bash runs a trap only once a command in the
# foreground is done: an interrupt then starts no more packages.
for i in "${!packages[@]}"; do printf '%05d %s\n' "$i" "${packages[i]}"; done |
  xargs -n 2 -P "$jobs" bash -c 'cue vet "$3" >"$1/$2" 2>&1' vet "$tmp" &
trap 'kill "$!" 2>/dev/null || true; exit 130' INT TERM
status=0
wait "$!" || status=1

seen=' '
for f in "$tmp"/*; do
  [[ -s $f ]] || continue
  sum=$(cksum <"$f")
  [[ $seen != *" $sum "* ]] || continue
  seen+="$sum "
  cat "$f" >&2
done
exit "$status"
