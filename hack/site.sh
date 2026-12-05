#!/usr/bin/env bash
# hack/site.sh serves or builds the holos.run website in site/
# (site/README.md):
#
#   hack/site.sh serve     live-reloading dev server at http://localhost:1313/
#   hack/site.sh build     production build into site/public, as CI runs it
#   hack/site.sh content   write site/content from README.md, AGENTS.md and
#                          docs/, and site/data/capabilities.json from
#                          holos/capabilities (serve and build run this first)
#
# Hugo flags after the command are passed on, such as
# `hack/site.sh build --baseURL https://example.pages.dev/`.
#
# It needs Hugo extended, at least module.hugoVersion.min in site/hugo.yaml,
# Go, and cue, at the version holos/tools.sh pins (`holos/tools.sh cue`
# installs it in the directory `holos/tools.sh bin` prints); build also needs
# npm, for PostCSS. Set HUGO to use a hugo that is not on PATH, and CUE a cue.
set -euo pipefail

ROOT="$(git rev-parse --show-toplevel)"
cd "${ROOT}"

HUGO="${HUGO:-hugo}"
CUE="${CUE:-cue}"

# generate_capabilities exports the capability data, with each capability's
# status worked out from the cluster registry, for Hugo to render
# (holos/capabilities, site/README.md, Capabilities). The root package it
# imports embeds files from the Substrate submodules, so any that is not
# checked out is fetched at its commit alone, as holos/tools.sh does.
generate_capabilities() {
  local missing
  missing="$(git submodule status | sed -n 's/^-[0-9a-f]* \([^ ]*\).*/\1/p')"
  if [[ -n "${missing}" ]]; then
    # shellcheck disable=SC2086
    git submodule update --init --depth 1 -- ${missing}
  fi
  mkdir -p site/data
  (cd holos && "${CUE}" export ./capabilities -e site --out json) > site/data/capabilities.json.tmp
  mv site/data/capabilities.json.tmp site/data/capabilities.json
}

generate_content() {
  go run ./tools/site-content --out site/content
  generate_capabilities
}

case "${1:-}" in
  content)
    generate_content
    ;;
  serve)
    shift
    generate_content
    cd site
    exec "${HUGO}" server "$@"
    ;;
  build)
    shift
    generate_content
    cd site
    npm ci --no-audit --no-fund
    exec "${HUGO}" build --environment production --minify --cleanDestinationDir "$@"
    ;;
  *)
    echo "usage: $0 serve|build|content [hugo flags...]" >&2
    exit 2
    ;;
esac
