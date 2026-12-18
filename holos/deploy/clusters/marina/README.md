# This cluster renders with a site directory

This cluster's own values, such as its addresses, are set in a private site
directory. The files here are its render from the public CUE alone, so
where the public CUE holds only an example default for one of them, they
hold the example value in place of the site's: an address in RFC 5737's
documentation networks or a name RFC 2606 reserves for examples. While a
cluster moves to its site, the public CUE may still hold the same values
as the site, and the files here then hold those values.

The cluster does not sync these files. It deploys from an artifact the render
worker renders with its site directory, and the promote step refuses that
artifact unless it differs from these files only where they hold an example
value, and only by a value of a signed commit of the site.

The render with the site directory carries this same note, byte for byte,
since promote compares it with the committed one. In that render, and in the
artifact the cluster runs, the values are the site's own, not examples: the
note describes the committed render in git.

- How a site directory works, and what a fork commits: `docs/sites.md`.
- How the render worker renders, gates and promotes: `docs/render-worker.md`.
- Which clusters render with a site: `RenderWorker.sites` in
  `holos/components/render-worker.cue`.

`holos/render.sh` renders this file from
`holos/components/argocd-apps/cluster-readme.md`; edit it there.
