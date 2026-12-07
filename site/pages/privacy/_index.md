---
title: "Privacy"
description: >
  What holos.run records about a visit, and the third parties a page or a
  link reaches.
---

This site sets no cookies of its own and asks for nothing about you. Search
runs in your browser, against an index built with the site. Below is what is
recorded about a visit, and by whom.

## Analytics

The site counts visits with
[Cloudflare Web Analytics](https://www.cloudflare.com/web-analytics/), and
nothing else: there is no Google Analytics and no advertising script.
Cloudflare says Web Analytics "does not use any client-side state, such as
cookies or localStorage", and does not "fingerprint" visitors by IP address,
user agent or other data. What it reports is counts and page timings, broken
down by country, host, path, referrer, device type, browser and operating
system
([Cloudflare's list of dimensions](https://developers.cloudflare.com/web-analytics/data-metrics/dimensions/),
[how the data is collected](https://developers.cloudflare.com/web-analytics/data-metrics/data-origin-and-collection/)).

## The host

The site is served by Cloudflare Pages, so every request, for a page or
anything on it, reaches Cloudflare with your IP address and your browser's
user agent, as any web host receives them.

## Third parties a page loads

Every page loads three scripts from other hosts:

- jQuery, from `code.jquery.com`;
- Lunr, the search library, from `unpkg.com`;
- the Web Analytics beacon above, from `static.cloudflareinsights.com`.

Each request reaches its provider with your IP address and user agent. The
site's own scripts, its styles and its fonts are served from holos.run.

The Developers page, some Holos CLI pages and the tutorial embed YouTube videos from `youtube-nocookie.com`,
YouTube's privacy-enhanced mode. The player loads from Google with the page,
so Google receives your IP address and user agent even if you never play the
video. The mode sets no cookie before you play, but the player may store
data in your browser by other means, such as localStorage. YouTube's own [privacy policy](https://policies.google.com/privacy)
applies to the player.

## Booking a briefing

The Book a briefing button leads to [Cal.com](https://cal.com/jeffmccune), a
third party that keeps what you enter when you book, under its own
[privacy policy](https://cal.com/privacy). Discord and GitHub, linked from
the footer, are third parties in the same way.
