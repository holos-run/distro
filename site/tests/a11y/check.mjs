// check.mjs runs axe against a fixed set of pages of the built site and
// fails on any WCAG 2.0 or 2.1 A or AA violation, on screen and in print,
// since the print stylesheet has colours of its own.
//
//   node check.mjs [dir]    dir defaults to ../../public (site/public)
//
// It serves the directory itself on a free localhost port, so it checks
// exactly the files a deploy uploads. Set CHROMIUM_PATH to launch a Chromium
// other than the one `npx playwright install chromium` put in place.
import { createServer } from "node:http";
import { readFile, stat } from "node:fs/promises";
import { extname, join, normalize, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
import { AxeBuilder } from "@axe-core/playwright";

const PAGES = [
  "/",
  "/docs/",
  "/docs/getting-started/",
  "/docs/agents/",
  "/docs/glossary/",
  "/post-quantum/",
  "/capabilities/",
  "/capabilities/signed-and-governed-delivery/",
  "/clusters/",
  "/privacy/",
  // The page Pages serves, with status 404, for a missing path.
  "/404.html",
  "/developers/",
  // The executive path: its landing page and the one-page briefing, whose
  // print form is the hand-out.
  "/executives/",
  "/executives/briefing/",
  // The Holos CLI docs, mounted from holos-run/holos: tabs, alerts, the
  // version menu, code with line numbers (kustomize), Mermaid (overview), the
  // older-version note (v1alpha6 and v1alpha5) and the generated API reference.
  "/docs/cli/",
  "/docs/v1beta1/",
  "/docs/v1beta1/upgrade/",
  "/docs/v1beta1/api/core/",
  "/docs/v1alpha6/tutorial/hello-holos/",
  "/docs/v1alpha6/tutorial/kustomize/",
  "/docs/v1alpha6/tutorial/overview/",
  "/docs/v1alpha6/api/core/",
  "/docs/v1alpha5/tutorial/hello-holos/",
  // The blog: the post list with its summaries, a post with a Mermaid
  // diagram and tags, and a tag page.
  "/blog/",
  "/blog/announcing-holos/",
  "/blog/tags/holos/",
  // What a bank's risk and procurement staff look for, linked from the
  // footer. "/executives/", with its For risk and procurement section, is
  // added with the executive path.
  "/about/",
  "/security/",
  "/license/",
];
const TAGS = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"];
const MEDIA = ["screen", "print"];

const here = fileURLToPath(new URL(".", import.meta.url));
const root = resolve(process.argv[2] ?? join(here, "..", "..", "public"));

const TYPES = {
  ".html": "text/html; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".mjs": "text/javascript; charset=utf-8",
  ".json": "application/json",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".jpg": "image/jpeg",
  ".ico": "image/x-icon",
  ".woff": "font/woff",
  ".woff2": "font/woff2",
  ".ttf": "font/ttf",
  ".txt": "text/plain; charset=utf-8",
  ".xml": "application/xml",
};

async function file(urlPath) {
  const rel = normalize(decodeURIComponent(urlPath.split("?")[0]));
  let path = join(root, rel);
  if (path !== root && !path.startsWith(root + sep)) return null;
  try {
    if ((await stat(path)).isDirectory()) path = join(path, "index.html");
    return { path, body: await readFile(path) };
  } catch {
    return null;
  }
}

const server = createServer(async (req, res) => {
  const found = await file(req.url);
  if (!found) {
    res.writeHead(404, { "content-type": "text/plain" });
    res.end("not found");
    return;
  }
  const type = TYPES[extname(found.path)] ?? "application/octet-stream";
  res.writeHead(200, { "content-type": type });
  res.end(found.body);
});
await new Promise((ok) => server.listen(0, "127.0.0.1", ok));
const base = `http://127.0.0.1:${server.address().port}`;

const browser = await chromium.launch(
  process.env.CHROMIUM_PATH ? { executablePath: process.env.CHROMIUM_PATH } : {},
);
let failed = 0;
try {
  const context = await browser.newContext({ viewport: { width: 1366, height: 900 } });
  for (const path of PAGES) {
    const page = await context.newPage();
    const res = await page.goto(base + path, { waitUntil: "networkidle" });
    if (!res || !res.ok()) {
      console.log(`FAIL ${path}: HTTP ${res ? res.status() : "no response"}`);
      failed++;
      await page.close();
      continue;
    }
    for (const media of MEDIA) {
      await page.emulateMedia({ media });
      // An embedded YouTube player is YouTube's page, not ours, so it is
      // left out of the check.
      const { violations } = await new AxeBuilder({ page })
        .withTags(TAGS)
        .exclude('iframe[src*="youtube"]')
        .analyze();
      if (violations.length === 0) {
        console.log(`ok   ${path} (${media})`);
        continue;
      }
      failed++;
      console.log(`FAIL ${path} (${media}): ${violations.length} violation(s)`);
      for (const v of violations) {
        console.log(`  ${v.id} [${v.impact}] ${v.help}`);
        console.log(`    ${v.helpUrl}`);
        for (const node of v.nodes.slice(0, 5)) {
          console.log(`    ${node.target.join(" ")}`);
          if (node.failureSummary) {
            console.log(`      ${node.failureSummary.replace(/\n/g, "\n      ")}`);
          }
        }
        if (v.nodes.length > 5) console.log(`    ... and ${v.nodes.length - 5} more`);
      }
    }
    await page.close();
  }
} finally {
  await browser.close();
  server.close();
}

if (failed > 0) {
  console.log(`\n${failed} page check(s) failed WCAG 2 A/AA (${TAGS.join(", ")}).`);
  process.exit(1);
}
console.log(`\nAll ${PAGES.length} pages pass WCAG 2 A/AA on screen and in print.`);
