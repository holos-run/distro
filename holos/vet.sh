#!/usr/bin/env bash
# vet.sh is `cue vet ./...` of this module in several processes, one after
# another: render.sh and cmd/render run it before they render.
#
#	holos/vet.sh        vet every package
#	holos/vet.sh list   print the packages, one on a line
#
# cue keeps every package that it has loaded, so the memory of one process
# grows with the module: on 2026-12-25, with 74 packages, `cue vet ./...` used
# 6 GiB, and the render Jobs were killed at their limit. A process that vets 20
# packages uses under 2 GiB, and all of them together take no longer than the one.
#
# The packages are found each time, as `./...` finds them, so a new one is
# vetted with no change here: every directory with a CUE file, but cue.mod and
# a directory whose name starts with . or _ or is testdata. deploy/ is what the
# render writes, and holds no CUE. TestVetCoversEveryPackage (rendertest) holds
# the list to the files in git.
#
# Every group is vetted even after one fails, so one run reports the errors of
# all of them, and the exit status is then 1. cue is the one on PATH, and
# nothing here writes a file.
set -euo pipefail

group=20

cd "$(dirname "${BASH_SOURCE[0]}")"

list() {
  find . \( -name cue.mod -o -path ./deploy -o -name '_*' -o -name testdata -o -name '.?*' \) -prune \
    -o -name '*.cue' -print | sed 's|/[^/]*$||' | sort -u
}

case "$*" in
"") ;;
list) list; exit ;;
*) echo "usage: vet.sh [list]" >&2; exit 2 ;;
esac

packages=()
while IFS= read -r p; do packages+=("$p"); done < <(list)
[[ ${#packages[@]} -gt 0 ]] || { echo "vet.sh: no CUE package in $PWD" >&2; exit 1; }

status=0
for ((i = 0; i < ${#packages[@]}; i += group)); do
  cue vet "${packages[@]:i:group}" || status=1
done
exit "$status"
