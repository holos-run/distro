#!/usr/bin/env bash
# hack/site.sh serves or builds the holos.run website in site/
# (site/README.md):
#
#   hack/site.sh serve     live-reloading dev server at http://localhost:1313/
#   hack/site.sh build     production build into site/public, as CI runs it
#   hack/site.sh content   write site/content from README.md, AGENTS.md and
#                          docs/ (serve and build run this first)
#
# Hugo flags after the command are passed on, such as
# `hack/site.sh build --baseURL https://example.pages.dev/`.
#
# It needs Hugo extended, at least module.hugoVersion.min in site/hugo.yaml,
# and Go; build also needs npm, for PostCSS. Set HUGO to use a hugo that is
# not on PATH.
set -euo pipefail

ROOT="$(git rev-parse --show-toplevel)"
cd "${ROOT}"

HUGO="${HUGO:-hugo}"

generate_content() {
  go run ./tools/site-content --out site/content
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
