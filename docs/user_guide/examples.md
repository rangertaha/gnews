# Examples and Tutorials

## 1. Building and crawling news sources concurrently

`BuildSources` builds several sites at once; each then downloads its articles
concurrently (`Config.MaxConcurrency` at a time):

```go
cfg := newspaper.DefaultConfig()
cfg.MaxConcurrency = 5 // per site; be polite

sites := []string{"https://www.slate.com", "https://techcrunch.com", "https://www.espn.com"}
sources, errs := newspaper.BuildSources(sites, cfg, 3)
for i, s := range sources {
	if errs[i] != nil {
		log.Printf("%s: %v", sites[i], errs[i])
		continue
	}
	s.DownloadArticles()
	s.ParseArticles()
	fmt.Printf("%s: %d articles\n", s.Brand, s.Size())
}
```

For a plain list of article URLs, `FetchArticles` downloads and parses them in
parallel and returns them in input order:

```go
arts := newspaper.FetchArticles(urls, nil, 8)
for _, a := range arts {
	if a.DownloadState != newspaper.Success {
		log.Printf("%s: %s", a.URL, a.DownloadError)
		continue
	}
	fmt.Println(a.Title)
}
```

From the shell:

```console
$ newspaper -uf urls.txt -t 8 -of jsonl > articles.jsonl
```

## 2. Getting articles inside your own crawler

If you already crawl with [Colly](https://github.com/gocolly/colly) (or anything
else), hand each page's HTML to the parser; no second download is needed:

```go
c := colly.NewCollector(colly.AllowedDomains("example.com"))
c.OnResponse(func(r *colly.Response) {
	a, err := newspaper.ParseArticle(r.Request.URL.String(), string(r.Body), nil)
	if err != nil || !a.IsValidBody() {
		return
	}
	_ = a.NLP()
	fmt.Println(a.Title, a.Keywords)
})
c.OnHTML("a[href]", func(e *colly.HTMLElement) { _ = e.Request.Visit(e.Attr("href")) })
_ = c.Visit("https://example.com/")
```

## 3. Scraping sites built with JavaScript

Some sites render their articles in the browser. Render the page with a
headless browser and parse the result. With
[chromedp](https://github.com/chromedp/chromedp):

```go
ctx, cancel := chromedp.NewContext(context.Background())
defer cancel()
var html string
err := chromedp.Run(ctx,
	chromedp.Navigate(url),
	chromedp.WaitVisible("article", chromedp.ByQuery),
	chromedp.OuterHTML("html", &html),
)
if err != nil {
	log.Fatal(err)
}
a, _ := newspaper.ParseArticle(url, html, nil)
```

Or plug the browser in as the `Downloader`, so that sources and batch
functions use it too:

```go
type browser struct{ ctx context.Context }

func (b browser) Download(u string) (string, string, error) {
	var html, final string
	err := chromedp.Run(b.ctx, chromedp.Navigate(u), chromedp.Location(&final), chromedp.OuterHTML("html", &html))
	return html, final, err
}

cfg := newspaper.DefaultConfig()
cfg.Downloader = browser{ctx}
```

## 4. Scraping websites that require login

Log in once in your browser, copy the session cookie, and pass it along:

```console
$ newspaper -u https://members.example.com/story --cookies "session=abc123; consent=yes"
```

```go
cfg := newspaper.DefaultConfig()
cfg.Cookies = newspaper.ParseCookies("session=abc123; consent=yes")
cfg.Headers["Authorization"] = "Bearer …" // or any other header
```

For flows that need a real login form, use the browser `Downloader` above.

## 5. Setting a custom User-Agent

The default User-Agent is `newspaper/<version>`. Bot-protection services often
challenge a browser-like User-Agent that arrives without the rest of a
browser's headers, so the honest default tends to work better. To change it:

### Simple custom User-Agent

```console
$ newspaper -u https://example.com/story -ua "my-research-bot/1.0 (+https://example.org/bot)"
```

```go
cfg := newspaper.DefaultConfig()
cfg.UserAgent = "my-research-bot/1.0 (+https://example.org/bot)"
```

### Rotating User-Agents

Wrap the default downloader:

```go
type rotating struct {
	agents []string
	n      atomic.Int64
}

func (r *rotating) Download(u string) (string, string, error) {
	cfg := newspaper.DefaultConfig()
	cfg.UserAgent = r.agents[int(r.n.Add(1))%len(r.agents)]
	a := newspaper.NewArticleWithConfig(u, cfg)
	if err := a.Download(); err != nil {
		return "", "", err
	}
	return a.HTML, a.URL, nil
}
```

## 6. Monitoring a topic into a database

Collect a topic every hour, keep everything in SQLite, and query it later:

```console
$ newspaper gnews -k "offshore wind" --period 1d --download --db wind.db -of text > /dev/null
$ newspaper db list --db wind.db --since 2026-12-01
$ newspaper db export --db wind.db -of csv -o wind.csv
```

See [Storage](storage.md).

## 7. Giving an AI agent access to the news

```console
$ claude mcp add newspaper -- newspaper mcp
```

The agent can now extract articles, crawl sites, search Google News, and search,
review and collect articles on your newspaper servers. See [MCP server](mcp.md).
