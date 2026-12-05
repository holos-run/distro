---
# holos-run/holos doc/hugo/<version>/common has no _index.md, so without this
# its two pages would belong to the version section, and the permalinks in
# hugo.yaml would serve them at /docs/<version>/<page>/, not at the
# /docs/<version>/common/<page>/ they had. This makes common a section of
# its own, which is neither rendered nor listed.
title: common
toc_hide: true
build:
  render: never
  list: never
---
