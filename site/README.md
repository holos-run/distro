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
- cue at the version `holos/tools.sh` pins, for the capability data:
  `holos/tools.sh cue` installs it in the directory `holos/tools.sh bin`
  prints.

From the repository root:

```sh
hack/site.sh serve   # live-reloading dev server at http://localhost:1313/
hack/site.sh build   # production build into site/public/
```

Set `HUGO` to use a hugo that is not on `PATH`, and `CUE` a cue. Hugo flags after the command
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

## Capabilities

The capabilities are CUE in `holos/capabilities/` (`docs/capabilities/README.md`).
Before Hugo runs, `hack/site.sh` exports them with
`cue export ./capabilities -e site` in `holos/` to `data/capabilities.json`,
which git ignores, so each capability's status, "In the lab" or "Planned", is
worked out from the cluster registry at every build. The export imports the
root package, which embeds files from the Substrate submodules, so the script
checks out any that are missing, at depth 1.

- `pages/capabilities/_content.gotmpl` makes a page per capability at
  `/capabilities/<slug>/`, which `layouts/capabilities/page.html` renders.
- `layouts/_partials/capabilities/list.html` groups them by verb, then the
  platform group; the `capabilities` shortcode puts it on the landing page and
  `/capabilities/`.
- `layouts/_partials/capabilities/status.html` is the badge, which links
  "In the lab" to `/lab/`, the page that defines the lab.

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

## Accessibility check

`tests/a11y/check.mjs` serves `public/` on a localhost port and runs
[axe](https://github.com/dequelabs/axe-core) in Chromium against the home
page, `/docs/`, `/docs/getting-started/`, `/docs/agents/`, `/docs/glossary/`,
`/post-quantum/`, `/capabilities/`, `/capabilities/signed-and-governed-delivery/`
and `/lab/`, on screen and in print, and fails on any WCAG 2.0 or
2.1 A or AA violation. It has its own `package.json`, so the site's PostCSS
dependencies stay as they are. After `hack/site.sh build`:

```sh
cd site/tests/a11y
npm ci
npx playwright install chromium   # once; or set CHROMIUM_PATH to a Chromium
node check.mjs
```

## CI and deploys

`.github/workflows/site.yaml` runs on pull requests and pushes to `main` that
touch the site, `docs/`, `README.md`, `AGENTS.md`, `tools/site-content/`,
`hack/site.sh`, `holos/capabilities/`, `holos/tools.sh`, `go.mod`, `go.sum`
or the workflow itself, and on demand.
It never uses `pull_request_target` and never commits or pushes.

- **Build** tests `tools/site-content`, runs `hack/site.sh build` with Hugo
  extended at `HUGO_VERSION` (checked against the release's checksums), Go
  from `go.mod`, Node 22 and cue from `holos/tools.sh`, and uploads `public/`
  as the `site-public` artifact.
- **Accessibility** runs the check above on that artifact.
- **Preview**, for a pull request from a branch of holos-run/distro, deploys
  the artifact to the Pages project under the pull request's branch name and
  keeps one comment on the pull request with the URL. A fork's pull request
  gets no secrets, so its preview is skipped and the run summary says so.
- **Production**, for a push to `main` or a manual run on `main`, deploys the
  artifact to the project's `main` branch, its production branch, once the
  accessibility check passes.

Both deploys are off until turned on, and the run summary says which
variable turns each on. Once on, a deploy whose secret or variables are
missing is skipped, not failed, with a line in the run summary naming what is
missing. Everything below is made in holos-run/distro's settings, with
exactly these names:

| Kind | Name | Where | Value |
| --- | --- | --- | --- |
| Variable | `CLOUDFLARE_ACCOUNT_ID` | Repository | The Cloudflare account that holds the Pages project. |
| Variable | `CLOUDFLARE_PAGES_PROJECT` | Repository | The Pages project's name; a direct-upload project with `main` as its production branch. |
| Variable | `CLOUDFLARE_ANALYTICS_TOKEN` | Repository | The Web Analytics beacon token. It is public, in every page, so a variable, not a secret; only `main` builds set it. |
| Secret | `CLOUDFLARE_PREVIEW_API_TOKEN` | Repository | A token with Cloudflare Pages edit rights, for previews. |
| Environment | `holos-run-site` | Environments | Deployment branches limited to `main` alone (selected branches, `main`). |
| Secret | `CLOUDFLARE_API_TOKEN` | Environment `holos-run-site` | A token with Cloudflare Pages edit rights, for production. |
| Variable | `SITE_PREVIEW_ENABLED` | Repository | `true` turns previews on. |
| Variable | `SITE_PRODUCTION_ENABLED` | Repository | `true` turns production deploys on. |

A Pages token reaches every project in the account, go.holos.run's among
them, unless Cloudflare lets it be scoped to one project; if it does, scope
both tokens to the site's Pages project. The production token lives only in
the protected environment, which only a run on `main` can open. A run that
names an environment that does not exist creates it without protection, so
the production job does not name `holos-run-site` until
`SITE_PRODUCTION_ENABLED` is set. Turn deploys on in this order:

1. Make the Pages project, and set `CLOUDFLARE_ACCOUNT_ID`,
   `CLOUDFLARE_PAGES_PROJECT` and `CLOUDFLARE_ANALYTICS_TOKEN`.
2. Add `CLOUDFLARE_PREVIEW_API_TOKEN`, then set `SITE_PREVIEW_ENABLED` to
   `true`.
3. Make the `holos-run-site` environment and its deployment branch rule
   (`main` alone), add `CLOUDFLARE_API_TOKEN` to it, and only then set
   `SITE_PRODUCTION_ENABLED` to `true`.

The preview build runs a pull request's code, `tools/site-content` and Hugo,
but holds no secret; the preview job runs none of it and only uploads the
files the build made. Previews are built with the production `baseURL`, so
pages link to each other by path and work on the preview host, while the
`og:url` tags and `llms.txt` name `https://holos.run/`.
