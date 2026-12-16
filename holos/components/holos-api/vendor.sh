#!/usr/bin/env bash
# vendor.sh copies the config/ of one holos-run/holos-api commit, unmodified,
# into vendor/<commit>/ beside this script, and prints the sha256 of each file
# for the component's comment (components/holos-api/holos-api.cue).
#
# holos-run/holos-api is private, so the script reads a clone of it rather
# than fetching: the files come from the commit's tree with git show, never
# from the clone's working tree.
#
#	./vendor.sh <holos-api clone> <commit>
#
# Then set config in the cluster's pin, pins/<cluster>.cue, holosAPI.config,
# to the commit, and render.
set -euo pipefail

if [[ $# -ne 2 ]]; then
  echo "usage: $0 <holos-api clone> <commit>" >&2
  exit 2
fi

clone=$1
commit=$(git -C "$clone" rev-parse --verify "$2^{commit}")
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
dest="$here/vendor/$commit"

files=$(git -C "$clone" ls-tree -r --name-only "$commit" -- config/crd/bases config/admission config/rbac)
if [[ -z "$files" ]]; then
  echo "$commit has no config/ to vendor" >&2
  exit 1
fi

rm -rf "$dest"
for f in $files; do
  case "$f" in
    config/crd/bases/*) out="$dest/crd/${f#config/crd/bases/}" ;;
    *) out="$dest/${f#config/}" ;;
  esac
  mkdir -p "$(dirname "$out")"
  git -C "$clone" show "$commit:$f" >"$out"
done

cd "$dest"
find . -type f -name '*.yaml' | sort | while read -r f; do
  printf '//\t%-50s sha256:%s\n' "${f#./}" "$(sha256sum "$f" | cut -d' ' -f1)"
done
