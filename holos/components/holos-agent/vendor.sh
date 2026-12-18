#!/usr/bin/env bash
# vendor.sh downloads the ResourceGraphDefinition of the HolosAgent kind that
# one release of holos-run/agent attaches, holos-agent-rgd.yaml, unmodified,
# into vendor/<version>/ beside this script, and prints its sha256 as a line
# of _holosAgentChecksums (components/holos-agent/holos-agent.cue), which the
# render and rendertest's TestHolosAgentVendorChecksums compare with the file:
#
#	./vendor.sh <version>
#
# <version> has no v, as pins.holosAgent.version. Only a release from v0.2.0
# on attaches holos-agent-rgd.yaml; the script takes nothing but the
# release's own asset, and none of its other assets, holos-agent.yaml and
# holos-agent-stacks-rbac.yaml, which a person applies by hand.
#
# Read the file, add the line to _holosAgentChecksums, set
# pins.holosAgent.version in each cluster's pin, pins/<cluster>.cue, and
# render. Remove the vendor/ directory of the release it replaces, and its
# line, once no cluster pins it.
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

url="https://github.com/holos-run/agent/releases/download/v$version/holos-agent-rgd.yaml"
if ! curl -fsSLo "$tmp/holos-agent-rgd.yaml" "$url"; then
  echo "v$version attaches no holos-agent-rgd.yaml: $url" >&2
  exit 1
fi
echo "downloaded holos-agent-rgd.yaml of v$version" >&2

mkdir -p "$dest"
cp "$tmp/holos-agent-rgd.yaml" "$dest/holos-agent-rgd.yaml"
printf '\t"%s": "sha256:%s"\n' "$version" "$(sha256sum "$dest/holos-agent-rgd.yaml" | cut -d' ' -f1)"
