# Quickstart

All examples import the library as:

```go
import "github.com/rangertaha/newspaper"
```

A `*newspaper.Config` can be passed wherever a function takes one; `nil` means
`newspaper.DefaultConfig()`.

## Building a news source

A `Source` is a news site rather than a single article. Building it reads the
homepage, visits the section pages, reads the RSS/Atom feeds, and collects the
links that look like articles:

```go
cnn, err := newspaper.Build("https://edition.cnn.com", nil, newspaper.BuildOptions{})
if err != nil {
	log.Fatal(err)
}
for _, u := range cnn.ArticleURLs() {
	fmt.Println(u)
}
// https://edition.cnn.com/2026/12/14/politics/...
// https://edition.cnn.com/2026/12/14/world/...
fmt.Println(cnn.Size()) // number of articles found
```

`BuildOptions` narrows the crawl:

| Field          | Effect                                                         |
|----------------|----------------------------------------------------------------|
| `OnlyHomepage` | take links from the homepage only, without visiting sections   |
| `OnlyInPath`   | keep only articles under the URL's path (scrape one section)   |
| `InputHTML`    | use this homepage HTML instead of downloading it               |
| `Limit`        | keep at most this many articles (default 5000)                 |

## Extracting articles from a news source

`Source.Articles` holds one `*Article` per URL, not yet downloaded. Download
them all (concurrently, `Config.MaxConcurrency` at a time), then parse them:

```go
cnn.DownloadArticles()
cnn.ParseArticles() // parses, then drops pages that are not articles and duplicates

for _, a := range cnn.Articles {
	fmt.Println(a.Title, a.PublishDate)
}
```

`ParseArticles` keeps an article only when `Article.IsValidBody()` is true:
enough words (`Config.MinBodyWords`, default 300) and sentences
(`Config.MinBodySentences`, default 7), or an `og:type` of `article`. Articles
with the same title and text under different URLs are kept once.

## Article caching

With `Config.MemoizeArticles` (on by default in the library) a source remembers
the article URLs it has returned, so building the same site again returns only
new articles:

```go
cnn, _ := newspaper.Build("https://edition.cnn.com", nil, newspaper.BuildOptions{})
fmt.Println(cnn.Size()) // 120
// later…
cnn, _ = newspaper.Build("https://edition.cnn.com", nil, newspaper.BuildOptions{})
fmt.Println(cnn.Size()) // 6: only what was published since
```

Turn it off with `cfg.MemoizeArticles = false`. See
[Caching](advanced.md#caching) for where the cache lives and how to clear it.
The CLI's `build` command leaves memoization off unless you pass `--memoize`.

## Extracting Source categories

```go
for _, c := range cnn.Categories {
	fmt.Println(c)
}
// https://edition.cnn.com/business
// https://edition.cnn.com/politics
// …
```

## Extracting Source feeds

Feeds are found in `<link rel="alternate">` tags on the homepage and section
pages, and at the usual paths (`/feed`, `/rss`, `/rss.xml`, `/atom.xml`, …).
Only addresses that actually parse as RSS or Atom are kept:

```go
fmt.Println(cnn.Feeds)
// [http://rss.cnn.com/rss/edition.rss …]
```

## Extracting Source brand & description

```go
fmt.Println(cnn.Brand)       // cnn
fmt.Println(cnn.Domain)      // edition.cnn.com
fmt.Println(cnn.Description) // the homepage's meta description
fmt.Println(cnn.Favicon, cnn.LogoURL)
```

## Extracting individual News Articles

```go
a := newspaper.NewArticle("https://edition.cnn.com/2026/12/14/world/some-story")
```

or, for a different language or other settings:

```go
cfg := newspaper.DefaultConfig()
cfg.Language = "de"
a := newspaper.NewArticleWithConfig(url, cfg)
```

## Ignoring particular content-types for Source objects and Article objects

Downloads that are not web pages (PDFs, images, archives, …) fail with an error
wrapping `newspaper.ErrBinaryContent`, and sources skip them. Allow them with
`cfg.AllowBinaryContent = true`.

```go
_, err := newspaper.FetchArticle("https://example.com/report.pdf", nil)
if errors.Is(err, newspaper.ErrBinaryContent) {
	// not an article
}
```

## Most important Article methods

### Downloading an Article

```go
a := newspaper.NewArticle(url)
if err := a.Download(); err != nil {
	log.Fatal(err) // *newspaper.HTTPError for status >= 400, with the bot wall named
}
fmt.Println(len(a.HTML))
```

`a.DownloadState` is `NotStarted`, `Success` or `Failed`, and
`a.DownloadError` holds the last failure's message. `a.History` lists any
redirects.

### Parsing an Article

```go
if err := a.Parse(); err != nil {
	log.Fatal(err)
}
a.Authors     // [Leigh Ann Caldwell John Bresnahan]
a.PublishDate // 2026-12-14 07:45:00 +0000 UTC (zero when unknown)
a.Text        // the body, paragraphs separated by blank lines
a.TopImage    // lead image URL
a.Movies      // embedded videos
a.ArticleHTML // the body as cleaned HTML
```

### Performing NLP on an Article

```go
if err := a.NLP(); err != nil {
	log.Fatal(err)
}
a.Keywords      // [council transit plan …]
a.KeywordScores // map[council:0.031 …]
a.Summary       // the five most representative sentences
a.Entities      // [{Mayor Patricia Gonzalez PERSON 2} …]
```

`FetchArticle(url, cfg)` downloads and parses in one call, and
`ParseArticle(url, html, cfg)` parses HTML you already have. `a.Build()` runs
all three steps.

### Additional methods

| Method              | Returns                                                               |
|---------------------|-----------------------------------------------------------------------|
| `a.IsValidURL()`    | the URL has an article's shape (date path, long slug, story id)       |
| `a.IsValidBody()`   | the parsed page is a full article (see above)                         |
| `a.IsMediaNews()`   | the URL is a video, gallery or slideshow page                         |
| `a.HasContent()`    | parsing found a title or some text                                    |
| `a.Fingerprint()`   | a hash of title and text, for spotting duplicates                     |
| `a.Field(name)`     | one field of the newspaper4k JSON record                              |
| `json.Marshal(a)`   | the newspaper4k `to_json` object (see [API](api_reference.md#article)) |
