# Source crawling

An `Article` handles one URL. A `Source` points at a whole news *site* and
discovers what to read. This mirrors newspaper3k's `Source` / `newspaper.build`.

## What a Source does

```
newspaper.NewSource("https://example.com").Build()
        │
        ├─▶ categories   (sections: /world, /sports, /business …)
        ├─▶ feeds        (RSS/Atom URLs)
        └─▶ articles     (candidate article URLs to download)
```

### 1. Category detection

Categories are the site's top-level sections. We find them by:

- scanning the homepage navigation for same-domain links whose paths look like
  sections (short, single-segment paths: `/world`, `/tech`), and
- de-duplicating by normalised path.

### 2. Feed discovery

RSS/Atom feeds are the most reliable source of fresh article URLs because they
are *designed* to be machine-read. We find them by:

- `<link rel="alternate" type="application/rss+xml">` tags in the HTML head,
- common feed paths (`/feed`, `/rss`, `/feed.xml`, `/atom.xml`) on each category,
- then parsing each feed for its item links.

### 3. Article URL discovery

From category pages and feeds we collect candidate links and classify each as
article-or-not using URL shape (see `internal/urls`):

- has a date in the path (`/2026/06/29/...`) → likely article,
- long, hyphenated slug → likely article,
- `/tag/`, `/category/`, `/author/`, pagination, query-only → likely **not**.

## Concurrency

Crawling fans out across many pages. `Config.MaxConcurrency` bounds the number
of simultaneous downloads (a worker pool), so a large site does not open
thousands of sockets at once.

## A note on politeness

This library does not (yet) parse `robots.txt` or rate-limit per host. If you
crawl sites you do not own, add delays and respect `robots.txt` — that belongs
in the calling application's policy, and is a natural extension point.

## Where an HMM/CRF would (and wouldn't) fit

Classifying a discovered URL as article-vs-not is a *per-item* decision with no
sequential structure, so a sequence model like an HMM is the wrong tool here —
feature-based URL scoring is correct. The place sequence models help is **body
extraction** (contiguous content blocks), not crawling. See the discussion in
[extraction.md](./extraction.md).
