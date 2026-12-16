# Advanced

## Multi-threading article downloads

Everything that touches more than one article runs in parallel: sources
download their articles `Config.MaxConcurrency` at a time (default 10), and the
batch functions take a thread count:

```go
arts := newspaper.FetchArticles(urls, cfg, 10)                  // articles, in input order
sources, errs := newspaper.BuildSources(siteURLs, cfg, 4)       // sites
```

On the command line, `--threads`/`-t` (default 4) sets the number of parallel
downloads for `article`, `build --download` and `search --download`.

Downloads are rate-limited per host by `MaxConcurrency`, which also caps how
many requests one site receives at once.

## Google News

`GoogleNewsSource` reads Google News RSS: top stories, keyword searches, topics,
locations and single publishers, for any country and language edition. The
`news.google.com` links Google returns are decoded to the publishers' URLs.

```go
g := newspaper.NewGoogleNewsSource(nil)
g.Country, g.Language = "GB", "en"
g.Period = "7d"                         // or StartDate / EndDate
g.MaxResults = 50
g.ExcludeWebsites = []string{"example.com"}

if err := g.Build(newspaper.GoogleNewsQuery{Keyword: "heat pumps"}); err != nil {
	log.Fatal(err)
}
for _, r := range g.Results {
	fmt.Println(r.Published.Format("2006-01-02"), r.Publisher, r.Title, r.URL)
}

g.DownloadArticles() // fills g.Articles, downloaded and parsed
```

`GoogleNewsQuery` takes one of `Keyword`, `Topic` (one of
`newspaper.GoogleNewsTopics`), `Location` or `Site`; an empty query gives the
top stories. `Site` may be combined with `Keyword`.

`DecodeGoogleNewsURL(client, link)` decodes one link on its own (`nil` uses a default HTTP client). Set
`g.DecodeURLs = false` to keep the Google links, which is faster.

From the shell: `news search` (see the [CLI reference](cli_reference.md#search-words)).

## Search providers

Google News is one of several news search providers behind one interface.
`SearchNews` runs a query on any of them; `Publishers` groups the results by
news site:

```go
res, err := newspaper.SearchNews(ctx, "gdelt", nil, newspaper.SearchQuery{
	Keyword: "heat pumps", Period: "7d", MaxResults: 50,
})
if err != nil {
	log.Fatal(err)
}
for _, p := range newspaper.Publishers(res) {
	fmt.Println(p.Stories, p.Domain, p.Name)
}
arts := newspaper.SearchArticles(res, nil) // not downloaded yet
```

`SearchProviders()` lists them and `CheckSearchQuery` checks a query against
one without the network: a provider rejects the fields it does not support.
A provider is a plugin: implement `SearchProvider` and register it, usually
from an `init` function, as `database/sql` drivers do:

```go
func init() {
	newspaper.RegisterSearchProvider(newspaper.SearchProviderInfo{
		Name:   "my-news",
		Title:  "My News API",
		Fields: []string{newspaper.FieldKeyword, newspaper.FieldPeriod},
		New:    func(cfg *newspaper.Config) newspaper.SearchProvider { return &myNews{cfg} },
	})
}
```

A program that imports the package gets the provider in `SearchNews`, and,
built into the `newspaper` command, in `news search --provider my-news`,
the reader and the MCP tools. Providers run in the clients: the server only
receives the articles and publishers they find.

## Popular and trending

```go
newspaper.PopularURLs() // ~200 well-known news sites
newspaper.Hot(nil)      // today's trending Google searches (US)
```

## Caching

`Source` memoizes the article URLs it has returned (see
[Quickstart](quickstart.md#article-caching)). The cache is one text file per
domain in `Config.CacheDir`, by default `<user cache dir>/newspaper` (for
example `~/.cache/newspaper` on Linux); each file keeps at most
`Config.MaxFileMemo` URLs (default 20000).

```go
s.CleanMemoCache()           // forget one source's URLs
newspaper.ClearCache(cfg)    // forget everything
```

```console
$ news cache clean                       # everything
$ news cache clean https://www.bbc.com   # one site
```

Downloaded pages themselves are not cached. To keep what you extracted, use
the [database](storage.md).

### HTTP cache

Pages fetched are also kept on disk, under `~/.cache/newspaper/http`. A
cached page is served again without a request while it is fresh: for its
`Cache-Control: max-age`, capped at `HTTPCacheMaxTTL` (default an hour),
and at least `HTTPCacheMinTTL` (default 0). Once stale it is revalidated
with `If-None-Match` and `If-Modified-Since`, so an unchanged page costs a
304 instead of its body. A missing page (404 or 410) is remembered for
six hours, whatever the cap, so a site without a `/feed` is not asked for
it on every crawl. Responses marked `no-store`, other errors and pages over
`MaxBytes` are not kept, and entries unused for a week are deleted.

```go
cfg := newspaper.DefaultConfig()
cfg.HTTPCacheMinTTL = 10 * time.Minute // reuse pages for at least 10 minutes
cfg.HTTPCache = new(false)             // or turn the cache off
```

The service sets the same with `http_cache:` in `service.yaml`.

## Proxy Usage

```go
cfg := newspaper.DefaultConfig()
cfg.Proxy = "http://user:pass@proxy.example:3128" // or socks5://host:1080
```

```console
$ news -u https://example.com/story --proxy socks5://127.0.0.1:9050
```

The standard `HTTP_PROXY`/`HTTPS_PROXY` environment variables are honoured when
`Proxy` is empty.

## Cookies, headers and TLS

```go
cfg.Cookies = newspaper.ParseCookies("session=abc; consent=1")
cfg.Headers["Accept-Language"] = "de-DE"
cfg.InsecureSkipVerify = true // self-signed certificates; never for the open web
```

CLI: `--cookies`, `-H "Name: value"`, `--skip-ssl-verify`.

## Errors and bot protection

`Download` returns:

| Error | When |
|---|---|
| `*newspaper.HTTPError` | the server answered 4xx/5xx. `StatusCode` is set, and `Protection` names the bot wall when one is recognised (`Cloudflare`, `CloudFront`, `PerimeterX`) |
| `ErrBinaryContent` (wrapped) | the response is a PDF, image or other non-HTML file |
| a robots.txt error | robots.txt forbids the URL during a crawl (the message mentions robots.txt) |
| `ErrNoContent` | (CLI and MCP) the page parsed but held no title or text, typical of an empty JavaScript shell or a bot challenge served with status 200 |

Set `cfg.HTTPSuccessOnly = false` to parse error pages anyway (some sites send
real articles with a 404 status).

Bot walls can't be bypassed with headers. If you are permitted to read the
site, use a browser-based `Downloader` (see
[Examples](examples.md#3-scraping-sites-built-with-javascript)).

## robots.txt and politeness

By default a crawl (`Build`, the `build` command, `DownloadArticles`) reads
a site's robots.txt only for the sitemaps it lists, and does not obey its
rules (`cfg.IgnoreRobotsTxt` is true). The sitemaps, with `/news-sitemap.xml`
and `/sitemap.xml`, add the articles they date in the last 48 hours (or
`MaxAge`). Set `cfg.IgnoreRobotsTxt = false` (`--obey-robots`,
`obey_robots: true` in the service) to obey the rules; robots.txt is then
read under the same User-Agent the pages are sent. Disallowed paths are
never used as places to crawl. A 403 or 429 is always respected.

In the EU, robots.txt is a machine-readable opt-out from text and data
mining (Directive 2019/790, article 4): where that applies, you are
responsible for honouring it, for example with `--obey-robots`.

The default User-Agent is a current desktop browser's, picked at random for
each site and kept for it (`newspaper.BrowserUserAgents`). Set
`cfg.UserAgent = newspaper.UserAgentLegacy` to pick from the 9,371 older
browser strings of [uagent](https://github.com/rangertaha/uagent) instead, or
`newspaper.UserAgentNamed` to send the library's own name.
Keep `MaxConcurrency` low for sites you don't own.

## Body extractors

`cfg.Extractor` selects how the article body is found:

- `newspaper.ExtractorLearned` (default): the density heuristic below, plus
  the blocks it left out that a trained body model is sure are article
  text. The model is a logistic regression over each block's tag, its
  parents' class and id words, its length, stopword and link share, its
  position and its neighbours; it is trained by `tools/trainbody` from
  labelled pages and shipped in the binary. In cross-validation over 232
  labelled pages it raised text F1 from 0.857 to 0.903.
- `newspaper.ExtractorDensity`: newspaper's stopword-density
  heuristic, extended to merge bodies split across sibling blocks. See
  [Content extraction](../internals/extraction.md).
- `newspaper.ExtractorHMM`: a hidden Markov model over the page's blocks,
  decoded with Viterbi. Better on pages where the body is interrupted by many
  short blocks. See [The HMM extractor](../internals/hmm.md).

Or plug in your own `ContentExtractor` (see [Extending](../internals/extending.md)).

## Limits

| Field | Default | Meaning |
|---|---|---|
| `RequestTimeout` | 20s | per request |
| `MaxBytes` | 15 MiB | largest response read |
| `MaxTitle`, `MaxText`, `MaxSummary` | 200, 100000, 5000 | characters kept |
| `MaxAuthors` | 10 | authors kept |
| `MinBodyWords`, `MinBodySentences` | 300, 7 | `IsValidBody` thresholds |
| `FetchImages` | true | scan body images for the top image |
| `CleanArticleHTML` | true | strip attributes and non-content tags from `ArticleHTML` |
