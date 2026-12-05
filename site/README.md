# The holos.run website

The website of Holos, built with [Hugo](https://gohugo.io/) and the
[Docsy](https://www.docsy.dev/) theme, laid out after Agent Substrate's
`site/`. Docsy is a Hugo module, pinned in `go.mod` here. This directory is a
Go module of its own, so `go list ./...`, `go build ./...` and
`go test ./...` at the repository root never reach it.

## Build locally

You need:

- [Hugo extended](https://gohugo.io/installation/), at least
  `module.hugoVersion.min` in `hugo.yaml`.
- Go, which Hugo uses to fetch Docsy, and which runs `tools/site-content`.
- Node.js 22 or later and npm, for PostCSS in production builds. Hugo runs
  PostCSS under Node's permission model, which older Node refuses.

From the repository root:

```sh
hack/site.sh serve   # live-reloading dev server at http://localhost:1313/
hack/site.sh build   # production build into site/public/
```

Set `HUGO` to use a hugo that is not on `PATH`. Hugo flags after the command
are passed on, such as `hack/site.sh build --baseURL https://example.pages.dev/`.

## How docs get onto the site

Nothing under `site/content/` is checked in. Before Hugo runs,
`hack/site.sh` runs `go run ./tools/site-content --out site/content`, which
writes a Hugo page for each of:

- the root `README.md`, as the Docs landing page, `/docs/`;
- the root `AGENTS.md`, the onboarding ladder, as `/docs/agents/`;
- every `.md` file under `docs/`, at the same path under `/docs/`, with a
  `README.md` as its directory's section page.

The files carry no front matter, so the tool takes the title from the leading
`# Heading` (and removes it, since Docsy prints the title) and a summary,
for search and `llms.txt`, from the first paragraph. Relative links are
rewritten: a link to a file the site includes goes to its page, and a link
to anything else in the repository goes to the file on GitHub. The sidebar
order is the `weights` table in `tools/site-content/main.go`; a page not in it
sorts after those, by title.

To keep a file under `docs/` off the site, give it front matter:

```yaml
---
docsite: false
---
```

`docs/forks.md` and `docs/temporal.md`, maintainer pages, do. Front matter a
file does carry, such as `title`, `linkTitle`, `weight` or `description`,
overrides what the tool would infer.

Pages that exist only for the site, such as the landing page and the
Post-quantum, For executives, Developers and Blog pages, live in `pages/`,
which `hugo.yaml` mounts beside the generated content. Their copy is
placeholder until the drafting items replace it.

## Machine-readable docs

Hugo writes, beside the HTML:

- `/llms.txt` (`layouts/index.llms.txt`), an index linking to the Markdown form
  of each page;
- `/llms-full.txt` (`layouts/index.llmsfull.txt`), every docs page in one file;
- `index.md` beside each page's `index.html` (`layouts/all.md`), the page's
  Markdown with site links made absolute.

All three use `layouts/_partials/raw-markdown.html`.

## Theme

Solarized Dark only, with no light mode toggle.
`assets/scss/_variables_project.scss` sets the palette and lists the contrast
of each text colour: body text is base1, links a lightened blue, and base01,
red and orange are never text, so the site meets WCAG AA.
`assets/scss/_chroma.scss` is the code highlighter's Solarized Dark with its
accents lightened the same way. `assets/scss/_styles_project.scss` holds the
rest, and a print stylesheet in Solarized Light colours with the navigation
hidden, so a page saves as a readable PDF.

Headings and code are in Source Code Pro, self-hosted from
`static/fonts/source-code-pro/` under the SIL Open Font License (`LICENSE.md`
there); body text uses the system sans-serif.

`layouts/_partials/navbar.html` replaces Docsy's to keep the Book a briefing
button beside the brand on a narrow screen, where the menu becomes a
scrolling row. Discord is in the footer, from `params.links` in `hugo.yaml`.

## Search and analytics

Search is Docsy's offline Lunr search: an index built with the site, and no
third party. Analytics is Cloudflare Web Analytics, which sets no cookie
(`layouts/_partials/analytics/cloudflare.html`). Its snippet is left out
unless `params.cloudflare_analytics_token` is set, for instance with
`HUGOxPARAMSxCLOUDFLARE_ANALYTICS_TOKEN` in the deploy (`x` as the
delimiter, since the key holds underscores), and only production builds
include it. There is no Google script.
