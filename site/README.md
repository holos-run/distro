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
- Go at the version `go.mod` here asks for, or older with
  `GOTOOLCHAIN=auto`, which fetches it. Hugo uses Go to fetch Docsy and the
  Holos CLI docs, and Go runs `tools/site-content`.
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

## The Holos CLI docs

The documentation of the `holos` command line tool is written in
holos-run/holos, `doc/hugo/`, beside the tests that run each tutorial and
write the output it shows. Its `README.md` is the contract this site follows.
`hugo.yaml` imports `github.com/holos-run/holos` as a Hugo module, pinned in
`go.mod` at the version of a commit on holos `main` (a tag or a pseudo-version), and mounts
`doc/hugo/v1beta1`, `doc/hugo/v1alpha6` and `doc/hugo/v1alpha5` at
`content/docs/cli/<version>`,
leaving out the Go tests and the testscripts' `examples/`.

- **URLs.** The mounts sit under the Holos CLI section,
  `pages/docs/cli/_index.md` at `/docs/cli/`, which groups the versions in
  the Docs sidebar after the distribution's pages. `permalinks` in
  `hugo.yaml` serve them at `/docs/<version>/...`, the URLs the Docusaurus
  site gave them. `common/` in each version has no `_index.md` in holos, so
  `pages/docs/cli/<version>/common/_index.md` makes it a section, neither
  rendered nor listed, to keep its two pages at their old paths.
- **Shortcodes.** The pages use Docsy's `tabpane`, `tab` and `alert`, Hugo's
  `relref` and `youtube`, and `readfile`, which
  `layouts/_shortcodes/readfile.html` overrides as the contract says, so
  `highlight="linenos=inline"` gives line numbers. The files readfile shows
  are page resources, kept out of `public/` by a `publishResources: false`
  cascade on `/docs/cli/**`. `layouts/_shortcodes/tabpane.html` is Docsy's
  with `aria-labelledby` spelled right, for the accessibility check. YouTube
  embeds come from youtube-nocookie.com (`privacy` in `hugo.yaml`).
- **Versions.** `params.cli_versions` lists them, current first.
  `layouts/_partials/cli-version-menu.html`, through Docsy's
  `version-banner.html` hook, shows a version menu above a CLI page, linking
  to the same page in each version, and on an older version a note linking
  to the current one. The distribution's pages have no version menu.
- **Search** indexes v1beta1 alone: a cascade sets `exclude_search` on
  `/docs/cli/v1alpha6/**` and `/docs/cli/v1alpha5/**`, which Docsy's index honours.
- **The module.** holos is a Go module, not a Hugo one, so Hugo downloads
  every module its `go.mod` requires, about 200 and 800 MB unpacked, before
  the build. `module.proxy` fetches them from the Go module proxy, in about
  30 seconds; cloning each repository took about two minutes. holos asks for
  a newer Go than the root module, so `go.mod` here does too, and the site
  workflow sets up Go from it.
- **Moving the pin.** Dependabot cannot move that version to a newer
  commit. `.github/workflows/site-holos-docs.yaml` runs weekly and on demand:
  `hugo mod get` for the head of holos `main`, then `hugo mod tidy`, and when
  `go.mod` or `go.sum` changes it pushes the `bot/holos-docs` branch and opens
  or updates a pull request. It never pushes to `main`. A pull request
  opened with `GITHUB_TOKEN` starts no workflow, so close and reopen it to
  run the DCO check and the site build, then merge it in GitHub's interface
  with "Create a merge commit" or "Squash and merge", which GitHub signs.
  Never "Rebase and merge": GitHub does not sign the rebased commit, and
  Argo CD refuses an unsigned head on `main`.
  GitHub Actions must be allowed to create pull requests (Settings, Actions,
  General). To move the pin by hand, in `site/`:

  ```sh
  hugo mod get github.com/holos-run/holos@<commit>
  hugo mod tidy
  ```

## The tutorial

The v1beta1 tutorial is written here, not in holos-run/holos. Its pages are
copied from holos `doc/hugo/v1alpha6/tutorial/` and changed for the v1beta1
API. They are site pages, so they take Hugo shortcodes, and no item of the
series changes holos-run/holos.

| What | Where |
| --- | --- |
| The pages | `site/pages/docs/tutorial/`, served at `/docs/tutorial/<page>/` |
| The testscripts of a tutorial | `site/pages/docs/tutorial/_<tutorial>/examples/` |
| The files a test writes, which the page shows with `readfile` | `site/pages/docs/tutorial/_<tutorial>/script-<name>/` |
| The Go test that runs the testscripts | `tools/tutorial-test/`, in the root Go module |

`hugo.yaml` keeps `**/examples/**` out of the `pages` mount, and a cascade on
`/docs/tutorial/**` keeps the files `readfile` shows out of `public/`, as for
`/docs/cli/**`. The Markdown and llms-full forms of a tutorial page turn its
shortcodes into Markdown with `layouts/_partials/cli-markdown.html`. The
`/docs/tutorial/` section is the one the old `/docs/tutorial` redirects used to
answer.

The test is `tools/tutorial-test/`. It runs the pinned `holos` (the one
`holos/tools.sh bin` prints, which it puts first on `PATH`, and fails with "run
holos/tools.sh" when that is not the version `holos/tools.sh` pins) on each
tutorial's scripts, and needs `helm`, `tree` and network access:

```bash
holos/tools.sh
go test ./tools/tutorial-test/...
```

`HOLOS_UPDATE_SCRIPTS=1 go test ./tools/tutorial-test/...` rewrites the files
under `_<tutorial>/script-<name>/` and the outputs in `examples/` from what the
scripts print, as `make update-docs` does in holos. Commit what it writes. The
scripts leave out the durations holos prints, so a second run changes nothing.

## The blog

The blog is Docsy's blog section, `pages/blog/`, one page bundle a post:
`pages/blog/<slug>/index.md`, with its images beside it. A post sets
`title`, `slug`, `date`, `author`, `tags` and `description` in its front
matter, and ends its summary with `<!--more-->`. `hugo.yaml` serves a post at
`/blog/<slug>/` and its tags at `/blog/tags/<tag>/`, the URLs the Docusaurus
blog of holos-run/holos gave them; an image named `featured-*` is the post's
social card and its picture in the list. The blog's RSS is `/blog/index.xml`,
and `static/_redirects` sends the old feeds there. `/blog/` links it, and
`layouts/_partials/hooks/head-end.html` names it in the head of each post and
tag page, for a feed reader given one of those. `testdata/urls-blog.txt`
lists the old blog URLs, which the URL check proves served or redirected. `llms.txt` lists the
posts under the blog, and `llms-full.txt` leaves them out.

## Capabilities

The capabilities are CUE in `holos/capabilities/` (`docs/capabilities/README.md`).
Before Hugo runs, `hack/site.sh` exports them with
`cue export ./capabilities -e site` in `holos/` to `data/capabilities.json`,
which git ignores, so the data is exported again at every build. The export
imports the root package, which embeds files from `holos/vendor/substrate`,
committed in the repository.

- `pages/capabilities/_content.gotmpl` makes a page per capability at
  `/capabilities/<slug>/`, which `layouts/capabilities/page.html` renders.
  Its prose is `docs/capabilities/<slug>.md`, which `hugo.yaml` mounts as
  `assets/capabilities/`: three sections, What it does, How Holos delivers
  it and Evidence, which the layout places between the parts it renders from
  the data. A missing file or section fails the build.
- `layouts/_partials/capabilities/list.html` groups them by verb, then the
  platform group; the `capabilities` shortcode puts it on the landing page and
  `/capabilities/`.
- `{{< capabilities compact="true" >}}` is the short form,
  `layouts/_partials/capabilities/compact.html`: a row a verb, each
  capability by name, for the one-page briefing.

## Machine-readable docs

Hugo writes, beside the HTML:

- `/llms.txt` (`layouts/index.llms.txt`), an index linking to the Markdown form
  of each page;
- `/llms-full.txt` (`layouts/index.llmsfull.txt`), every docs page in one file,
  but the Holos CLI pages, which `llms.txt` lists, v1beta1 page by page;
- `index.md` beside each page's `index.html` (`layouts/all.md`), the page's
  Markdown with site links made absolute.

All three use `layouts/_partials/raw-markdown.html`, which turns the site's
own `capabilities` shortcode into Markdown
(`layouts/_partials/site-shortcodes-markdown.html`). A Holos CLI page's source
is mostly shortcodes, so `layouts/_partials/cli-markdown.html` rewrites each
into Markdown first: a readfile becomes the file in a code fence, a tab its
header in bold, an alert a block quote, a relref the page's URL. A shortcode
it does not know fails the build.

## Theme

Solarized Dark only, with no light mode toggle.
`assets/scss/_variables_project.scss` sets the palette and lists the contrast
of each text colour: body text is base1, links a lightened blue, and base01,
red and orange are never text, so the site meets WCAG AA.
`assets/scss/_chroma.scss` is the code highlighter's Solarized Dark with its
accents lightened the same way. `assets/scss/_styles_project.scss` holds the
rest: Docsy's alerts as base02 boxes with base1 text and the accent in the
border alone, and a print stylesheet in Solarized Light colours with the
navigation hidden, so a page saves as a readable PDF.

The one-page briefing, `pages/executives/briefing.md`, sets
`page_class: hr-briefing`, which `layouts/page.html` adds to the page, and
the print rules for `.hr-briefing` shrink its type so it prints on one US
Letter or A4 page. Check that after changing its words or the capability
data: print it to PDF from Chromium in both sizes and count the pages.

The type follows the Docusaurus site that holos.run replaces: body text and
headings in the same system sans-serif stack, body text at a line height of
1.65, and headings bold at Docusaurus's sizes, smaller on a small screen,
below 576px. Code is in Source Code Pro, self-hosted from
`static/fonts/source-code-pro/` under the SIL Open Font License (`LICENSE.md`
there).

`layouts/_partials/navbar.html` replaces Docsy's to keep the Book a briefing
button beside the brand on a narrow screen, where the menu becomes a
scrolling row. Discord is in the footer, from `params.links` in `hugo.yaml`.
`layouts/_partials/footer/center.html` replaces Docsy's to add links to the
About, Security and License pages under the copyright, since the top nav is
fixed.

## Social cards and the 404 page

Docsy's head includes Hugo's own Open Graph and Twitter card templates, so
every page carries `og:` and `twitter:` tags with absolute URLs. A page's
image is its own `images` front matter or `featured-*` resource, such as a
blog post's `featured-card.png`, and otherwise `params.images` in `hugo.yaml`,
`static/images/social-card.png`: 1200 by 630, Solarized Dark, "Holos" in
Source Code Pro and `params.description` on the left, and the Holos mark on
the right. Its source is `assets/images/social-card.svg`, which loads the font
from `static/fonts/` and inlines the mark from `static/images/logo.svg`;
copy the mark in again if `tools/logo` changes it.
After editing the SVG, render the PNG again from `tests/a11y`, once `npm ci`
has run there:

```sh
npx playwright screenshot --viewport-size=1200,630 \
  "file://$PWD/../../assets/images/social-card.svg" ../../static/images/social-card.png
```

`layouts/_partials/head.html` is Docsy's with a title on each RSS link, so a
tag page's own feed and the blog's, which `hooks/head-end.html` adds, read
apart in a feed reader.
`layouts/_partials/favicons.html` replaces Docsy's, which links the icon
files Docsy ships with its own logo, with the three `tools/logo` writes to
`static/favicons/`: the SVG, a 32 px PNG and the 180 px apple-touch-icon.
Docsy's files are still served, but no page links them. `tools/logo` also
writes `static/favicon.ico`, the 32 px PNG in an ICO, for a browser that asks
for `/favicon.ico` without reading the page, such as for a feed.

`layouts/404.html` is the page Cloudflare Pages serves, with status 404, for a
path the site does not have: the search box and links to Capabilities, Docs,
the Blog and the home page.

## Search and analytics

Search is Docsy's offline Lunr search: an index built with the site, and no
third party. It leaves out the older Holos CLI version. Analytics is
Cloudflare Web Analytics, which sets no cookie
(`layouts/_partials/analytics/cloudflare.html`). Its snippet is left out
unless `params.cloudflare_analytics_token` is set, for instance with
`HUGOxPARAMSxCLOUDFLARE_ANALYTICS_TOKEN` in the deploy (`x` as the
delimiter, since the key holds underscores), and only production builds
include it. There is no Google script.

`/privacy/` (`pages/privacy/_index.md`) says so for visitors: the analytics,
Cloudflare Pages as the host, the scripts pages load from `code.jquery.com`,
`unpkg.com` and `static.cloudflareinsights.com`, the youtube-nocookie.com
embeds and Cal.com, with links to Cloudflare's and
Cal.com's own pages. Keep it true when a third party is added or goes. The
footer link to it lands with the footer changes in draft pull request #284.

## URL check

Every holos.run URL known to be linked or once served must keep working:
`testdata/urls.txt` lists them, as path and fragment, and
`tools/url-check` proves each one after the build. Its test serves
`public/` as Cloudflare Pages does, with `static/_redirects` applied, and
passes a URL that answers 200, or redirects in at most three hops to a page
that does, or redirects off the site. A fragment must name an `id` (or an
`<a name>`) in the final page, so a link to `#BuildPlan` fails if the API
reference drops that anchor. The test also fails on a `_redirects` Pages
would refuse, a static rule below a dynamic one, a static rule an earlier
rule hides, and a rule, static or dynamic, that matches a page the site
serves, since Pages follows a redirect before it looks for a file. A splat
`*` must match at least one character, since Cloudflare does not say it
matches none, so `/a/` needs a static rule beside `/a/*`. The package comment lists the subset of Pages' rules it implements.
After `hack/site.sh build`, from the repository root:

```sh
URL_CHECK_REQUIRE_SITE=1 go test ./tools/url-check/
```

When a page moves or goes, add a rule to `static/_redirects` for its old
URL; the check names each URL that broke. Keep static rules above the
dynamic ones (`*`, `:name`).

`testdata/urls.txt` is generated, and committed so CI needs no clones.
`tools/url-list` scans local clones of the repositories that link to
holos.run (their tracked text files, without `vendor/`, `node_modules/` or
this site's own sources), the old Docusaurus site's `sitemap.xml` and
`_redirects`, and `testdata/urls-blog.txt`. Its header names the sources,
how many URLs each gave, and the command that wrote it. Regenerate it when a
repository gains holos.run links, with the clones side by side and a build
of the old site (`npm run build` in holos-run/holos `doc/website`, at a
commit that still has it), from the repository root:

```sh
go run ./tools/url-list -out site/testdata/urls.txt \
  -sitemap ../holos/doc/website/build/sitemap.xml \
  -list site/testdata/urls-blog.txt \
  -list ../holos/doc/website/static/_redirects \
  ../holos ../distro ../controller ../authenticator ../secrets-manager \
  ../stacks ../machines-api ../flyctl ../onyx-foss ../substrate
```

`testdata/dead-urls.txt` lists URLs that stay dead, each followed by
` # ` and the decision; the check skips them. Add one only when nothing can
serve it, such as an anchor with no counterpart on any page, and prefer a
redirect whenever a page is a fair answer. A URL on that list that starts to
resolve fails the check until it is taken off, so the list only shrinks.

## Accessibility check

`tests/a11y/check.mjs` serves `public/` on a localhost port and runs
[axe](https://github.com/dequelabs/axe-core) in Chromium against the home
page, `/docs/`, `/docs/getting-started/`, `/docs/agents/`, `/docs/glossary/`,
`/post-quantum/`, `/capabilities/`, `/capabilities/signed-and-governed-delivery/`,
`/clusters/`, `/executives/`, `/executives/briefing/`, `/privacy/`, `/404.html`  and
six Holos CLI pages, with tabs, alerts, line numbers, Mermaid, the version menu
and the API reference, on screen and in print, and fails on any WCAG 2.0 or 2.1
A or AA violation. An embedded YouTube player is YouTube's page, so it is left
out. It has its own `package.json`, so the site's PostCSS dependencies stay as
they are. After `hack/site.sh build`:

```sh
cd site/tests/a11y
npm ci
npx playwright install chromium   # once; or set CHROMIUM_PATH to a Chromium
node check.mjs
```

## The executive deck

`static/briefing/` is the executive deck, served as-is at `/briefing/`:
`index.html`, one self-contained file with its images inlined, and
`holos-executive-briefing.pdf`, the same deck one page per slide, for phones
and forwarding. The site's build runs Hugo only, so the deck is rendered in
the library repository, the hub that holds the decks, and its output is
committed here. Do not edit these files by hand.

The source is `decks/holos-for-regulated-executives/presentation.md` in the
library, with the theme in `decks/themes/default`, written with
[presentmd](https://github.com/choria-io/presentmd). To update it, set `LIB`
to the library root and `DISTRO` to this repository, then:

```sh
cd "$LIB" && make deck DECK=holos-for-regulated-executives
cp "$LIB/decks/holos-for-regulated-executives/index.html" "$DISTRO/site/static/briefing/index.html"

# The PDF prints reveal's print view with the accessibility check's Playwright.
cd "$DISTRO/site/tests/a11y" && npm ci
LIB="$LIB" OUT="$DISTRO/site/static/briefing/holos-executive-briefing.pdf" node --input-type=module -e '
import { chromium } from "playwright";
const b = await chromium.launch();
const p = await b.newPage({ viewport: { width: 1280, height: 720 }, colorScheme: "light" });
await p.goto(`file://${process.env.LIB}/decks/holos-for-regulated-executives/index.html?print-pdf`);
await p.waitForSelector(".pdf-page");
await p.waitForTimeout(1000);
await p.pdf({ path: process.env.OUT, width: "1280px", height: "720px", printBackground: true });
await b.close();'
pdfinfo "$DISTRO/site/static/briefing/holos-executive-briefing.pdf" | grep Pages   # one per slide
```

Chromium's own `--print-to-pdf` is not used: it often prints a single blank
page before the deck has laid out its print view.

The accessibility check leaves `/briefing/` out. Axe reports two failures
that come from the deck tool, not the site: reveal.js marks the slides not on
screen `aria-hidden` while their links stay focusable (`aria-hidden-focus`),
and the deck theme's small grey and blue type, the subtitle, captions and
footer, measures 3.7 to 4.45:1 in light mode, below the 4.5:1 AA needs
(`color-contrast`). Fixing either is a change to the deck tool or its theme
in the library.

## CI and deploys

`.github/workflows/site.yaml` runs on pull requests and pushes to `main` that
touch the site, `docs/`, `README.md`, `AGENTS.md`, `tools/site-content/`,
`tools/url-check/`, `tools/url-list/`, `hack/site.sh`, `holos/capabilities/`, `holos/tools.sh`, `go.mod`, `go.sum`
or the workflow itself, and on demand.
It never uses `pull_request_target` and never commits or pushes.

- **Build** tests `tools/site-content` and `tools/url-list`, runs
  `hack/site.sh build` with Hugo
  extended at `HUGO_VERSION` (checked against the release's checksums), Go
  from `site/go.mod` (Hugo's cache, which holds the fetched modules, is kept
  with `actions/cache`, keyed on `site/go.sum` and the Hugo version), Node 22 and cue from `holos/tools.sh`, runs the URL check above, and
  uploads `public/` as the `site-public` artifact.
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
