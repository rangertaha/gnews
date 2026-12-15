# Metadata extraction

Besides the body text, an article has structured metadata: title, authors,
publish date, description, language, canonical URL, and a lead image. Unlike the
body (which needs a heuristic), most metadata is *declared* on the page; we just
have to know the many places publishers put it, and try them in priority order.

## The "best signal first" strategy

For each field we try sources from most-reliable to least, and take the first
hit. This mirrors newspaper3k, with one addition: the page's JSON-LD
(`<script type="application/ld+json">`, schema.org `NewsArticle`, `Article`,
`BlogPosting` and friends, including inside `@graph` and `mainEntity`) is read
as a structured source for the title, authors, date, image and description.

### Title

1. OpenGraph: `<meta property="og:title">`
2. Twitter card: `<meta name="twitter:title">`
3. `<title>` tag, split on separators (`|`, `-`, `—`, `:` , `»`) and drop
   the site-name half (`"Big Story | The Daily News"` → `"Big Story"`).
4. The first `<h1>` as a fallback.

### Authors

1. JSON-LD `author` (people only; `Organization` authors are skipped).
2. `<meta name="author">`, `<meta property="article:author">` (URLs are ignored).
3. Only when neither exists: `rel="author"` links and elements with author-ish
   class/id (`byline`, `author`). A leading "By " and trailing dates, job titles
   ("Staff Writer") and the like are stripped, the text is split on "and",
   commas, `|` and `·`, and a part is kept only if it looks like a name (one to
   four capitalised words).

Taking metadata first, and being strict with the DOM, keeps out what newspaper4k
often returns as authors: the site's domain, URL slugs, photo credits, and the
bylines of "related stories" boxes.

### Publish date

1. `<meta property="article:published_time">` and similar meta tags (usually
   ISO-8601, the most reliable)
2. JSON-LD `datePublished`
3. `<time datetime="…">`
4. A date embedded in the URL (`/2026/06/29/`)
5. Loose date strings in likely elements, parsed permissively.

Parsing uses a permissive date parser so the dozens of human formats all resolve
to a single `time.Time`.

### Description, keywords, language, canonical, favicon

- Description: `og:description` → `<meta name="description">`.
- Meta keywords: `<meta name="keywords">` (comma-split). Note these are the
  *publisher's declared* keywords; our NLP keywords are computed independently.
- Language: `<html lang>` → `og:locale` → `<meta http-equiv content-language>`.
- Canonical URL: `<link rel="canonical">` or `og:url`; empty when the page
  declares neither (as in newspaper4k).
- Favicon: `<link rel="icon">` resolved against the base URL.

## Top image

The lead image gets its own priority ladder:

1. `<meta property="og:image">` (publishers set this for social sharing; it is almost
   always the correct hero image).
2. `<meta name="twitter:image">`.
3. JSON-LD `image`.
4. Heuristic fallback: the largest `<img>` inside the extracted article body,
   then the largest image on the page with declared dimensions of at least
   300×200, skipping logos, icons, avatars, sprites and tracking pixels.

All image URLs are resolved to absolute form against the article's final URL.

## Why metadata is easy and body text is hard

Metadata is usually *machine-declared* for SEO and social sharing, so it sits in
predictable tags. The body is rendered for humans, scattered through
presentational markup with no reliable marker, which is exactly why it needs the
density algorithm in [extraction.md](./extraction.md).
