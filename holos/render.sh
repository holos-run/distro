#!/usr/bin/env bash
# render.sh renders the platform into deploy/, from any directory:
#
#   render.sh
#
# It is `cue vet ./...` and `holos render platform`, in that order, with two
# checks in front so a render that cannot work stops before anything is
# written:
#
#  1. `tools.sh check`: holos, cue, helm and kubectl are the versions deploy/
#     is rendered with. Where one is not, it says so and names tools.sh,
#     which installs them.
#  2. vet.sh, which is `cue vet ./...` with a process for each package,
#     because the render does not report every error in clusters.cue or projects/
#     (README.md, Adding a project).
#
# The platform is a v1beta1 platform, so `holos render platform` removes a
# file a component no longer renders itself: it writes
# deploy/holos.manifest.json, the list of every file it wrote, and the next
# render prunes each file that list holds and that render does not write.
# Nothing removes deploy/clusters first: that would hide holos's warning
# about a file edited by hand, take every other component's files from a
# render with --selector, and, with the manifest, its record of what to prune.
#
# holos prunes only what a manifest lists, so a file added to deploy/ by hand
# would stay. After the render, render.sh fails if deploy/ holds a file, in
# git or not ignored by it, that the manifest does not list, and names it:
# delete it, or let a component render it. CI's Render job runs the same
# check.
#
# The tools tools.sh installed, in .tools/bin at the repository's root, come
# first on PATH, for holos too, which runs helm and kubectl itself.
#
# An unchanged clone renders to exactly what is committed, so `git status` is
# clean afterwards, and after an edit `git status` and `git diff` show what
# the edit changed. holos writes each file whole, by a rename, and prunes and
# writes the manifest only after every component rendered. A render that
# fails, on an error in a component that `cue vet` does not see, may have
# written some components' files, but prunes nothing and leaves the previous
# manifest, so the next render still prunes what it lists: fix the error and
# render again, or put back what is committed with
# `git restore deploy && git clean -fdq deploy`.
set -euo pipefail

die() { echo "render.sh: $*" >&2; exit 1; }
log() { echo "render.sh: $*" >&2; }

[[ $# -eq 0 ]] || die "usage: render.sh"

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

"$here/tools.sh" check || die "nothing was rendered"
PATH=$("$here/tools.sh" bin):$PATH

# Where the packages that a fork adds are (docs/packages.md), as vet.sh has it.
export CUE_REGISTRY=${CUE_REGISTRY:-packages.holos.run=quay.io/holos-run}

cd "$here"
log "cue vet of each package (vet.sh)"
"$here/vet.sh" || die "cue vet failed; nothing was rendered"
# What the platform warns of and still renders (Warnings, warnings.cue).
warnings=$(cue export . --out text -e 'strings.Join(Warnings, "\n")') || die "cue export failed; nothing was rendered"
[[ -z $warnings ]] || while IFS= read -r warning; do log "warning: $warning"; done <<<"$warnings"
log "holos render platform"
holos render platform ||
  die "the render failed and pruned nothing; fix the error and run render.sh again"

# Every file in deploy/ but the manifest and its checksum is in the manifest.
# cue reads it, as tools.sh installs cue and not jq.
# git ls-files -c still lists a committed file the render just pruned, so the
# files -d names, which are gone from deploy/, are left out.
unmanaged=$(cd deploy && comm -23 \
  <(comm -23 <(git ls-files -co --exclude-standard . | sort -u) <(git ls-files -d . | sort -u) | grep -v '^holos.manifest.json' | sort) \
  <(cue export --out text -e 'strings.Join([for e in entries {e.path}], "\n")' holos.manifest.json | sort))
[[ -z $unmanaged ]] ||
  die "no component renders these files in deploy/, so no render prunes them; delete them, or make a component render them:
$unmanaged"
log "rendered; git status shows what changed"
