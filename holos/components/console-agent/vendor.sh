#!/usr/bin/env bash
# vendor.sh copies the ResourceGraphDefinition of the ConsoleAgent kind of one
# release of holos-run/console-agent, console-agent-rgd.yaml, unmodified,
# into vendor/<version>/ beside this script, and prints its sha256 for the
# component's comment (components/console-agent/console-agent.cue).
#
#	./vendor.sh <version>
#	./vendor.sh <version> <console-agent clone>
#
# <version> has no v, as pins.consoleAgent.version. A release from v0.4.0 on
# attaches console-agent-rgd.yaml, and the script downloads it. An earlier
# release attaches console-agent.yaml alone: give a clone of
# holos-run/console-agent whose checkout has scripts/render-rgd, and the
# script renders the definition from the release's console-agent.yaml with
# it, and checks it with scripts/check-rgd, as a later release does.
#
# Then set pins.consoleAgent.version in the cluster's pin,
# pins/<cluster>.cue, and render.
set -euo pipefail

if [[ $# -lt 1 || $# -gt 2 ]]; then
  echo "usage: $0 <version> [<console-agent clone>]" >&2
  exit 2
fi
version=$1
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
dest="$here/vendor/$version"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

repo=holos-run/console-agent
base="https://github.com/$repo/releases/download/v$version"
if curl -fsSLo "$tmp/console-agent-rgd.yaml" "$base/console-agent-rgd.yaml"; then
  echo "downloaded console-agent-rgd.yaml of v$version" >&2
elif [[ $# -eq 2 ]]; then
  clone=$(cd "$2" && pwd)
  curl -fsSLo "$tmp/console-agent.yaml" "$base/console-agent.yaml"
  (cd "$clone" && go run ./scripts/render-rgd "$tmp/console-agent.yaml") >"$tmp/console-agent-rgd.yaml"
  (cd "$clone" && go run ./scripts/check-rgd "$tmp/console-agent.yaml" "$tmp/console-agent-rgd.yaml") >&2
  echo "rendered console-agent-rgd.yaml from console-agent.yaml of v$version with $clone at $(git -C "$clone" rev-parse --short HEAD)" >&2
else
  echo "v$version attaches no console-agent-rgd.yaml: give a console-agent clone to render it" >&2
  exit 1
fi

mkdir -p "$dest"
cp "$tmp/console-agent-rgd.yaml" "$dest/console-agent-rgd.yaml"
printf '//\t%s/console-agent-rgd.yaml sha256:%s\n' "$version" "$(sha256sum "$dest/console-agent-rgd.yaml" | cut -d' ' -f1)"
