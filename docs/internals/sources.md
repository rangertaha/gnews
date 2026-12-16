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
- common feed paths (`/feed`, `/feeds`, `/rss`, `/rss.xml`, `/feed.xml`,
  `/atom.xml`, `/index.xml`), kept only when they parse as RSS or Atom,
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

## Politeness

A build reads the site's `robots.txt` for the sitemaps it lists and reads
those (and `/news-sitemap.xml`, `/sitemap.xml`; index children named for
news or changed recently first, at most 12 files), keeping the article links
they date within the build's `MaxAge` (48 hours if unset). Its rules are
not obeyed unless `Config.IgnoreRobotsTxt` is false, when Colly checks them
before every request. `Config.MaxConcurrency` caps the requests in flight
per host. The User-Agent is a current browser's, one per host.

## Memoization and validity

With `Config.MemoizeArticles`, URLs a source has returned are written to
`<CacheDir>/memoized/<domain>.txt` and skipped next time (at most
`MaxFileMemo` per domain), so repeated builds return only new articles.

`ParseArticles` keeps an article only if `IsValidBody()` holds (enough words and
sentences, or `og:type` = `article`) and drops later articles with the same
`Fingerprint()` (title and text hash): syndicated stories often appear under
several URLs.

## Where an HMM/CRF would (and wouldn't) fit

Classifying a discovered URL as article-vs-not is a *per-item* decision with no
sequential structure, so a sequence model like an HMM is the wrong tool here;
feature-based URL scoring is correct. The place sequence models help is **body
extraction** (contiguous content blocks), not crawling. See the discussion in
[extraction.md](./extraction.md).
