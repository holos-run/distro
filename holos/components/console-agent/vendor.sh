#!/usr/bin/env bash
# vendor.sh downloads the ResourceGraphDefinition of the ConsoleAgent kind
# that one release of holos-run/console-agent attaches,
# console-agent-rgd.yaml, unmodified, into vendor/<version>/ beside this
# script, and prints its sha256 for the component's comment
# (components/console-agent/console-agent.cue), which
# rendertest's TestConsoleAgentVendorChecksums compares with the file:
#
#	./vendor.sh <version>
#
# <version> has no v, as pins.consoleAgent.version. Only a release from
# v0.4.0 on attaches console-agent-rgd.yaml; the script takes nothing but
# the release's own asset.
#
# Then remove the vendor/ directory of the release it replaces, set
# pins.consoleAgent.version in the cluster's pin, pins/<cluster>.cue, and
# render.
set -euo pipefail

if [[ $# -ne 1 ]]; then
  echo "usage: $0 <version>" >&2
  exit 2
fi
version=$1
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
dest="$here/vendor/$version"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

url="https://github.com/holos-run/console-agent/releases/download/v$version/console-agent-rgd.yaml"
if ! curl -fsSLo "$tmp/console-agent-rgd.yaml" "$url"; then
  echo "v$version attaches no console-agent-rgd.yaml: $url" >&2
  exit 1
fi
echo "downloaded console-agent-rgd.yaml of v$version" >&2

mkdir -p "$dest"
cp "$tmp/console-agent-rgd.yaml" "$dest/console-agent-rgd.yaml"
printf '//\t%s/console-agent-rgd.yaml sha256:%s\n' "$version" "$(sha256sum "$dest/console-agent-rgd.yaml" | cut -d' ' -f1)"
