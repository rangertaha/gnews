# API reference

The full, always-current reference is on
[pkg.go.dev](https://pkg.go.dev/github.com/rangertaha/newspaper) (`go doc
github.com/rangertaha/newspaper` locally). This page maps it to newspaper4k's
Python API.

## Newspaper API

| newspaper4k (Python) | newspaper (Go) |
|---|---|
| `newspaper.article(url, **kw)` | `FetchArticle(url, cfg)` |
| `newspaper.article(url, input_html=html)` | `ParseArticle(url, html, cfg)` |
| `newspaper.build(url, **kw)` | `Build(url, cfg, BuildOptions{…})` |
| `newspaper.fulltext(html, language)` | `Fulltext(html, lang)` |
| `newspaper.languages()` | `Languages()` |
| `newspaper.popular_urls()` | `PopularURLs()` |
| `newspaper.hot()` | `Hot(cfg)` |
| `newspaper.mthreading.fetch_news(urls, threads)` | `FetchArticles(urls, cfg, threads)` / `BuildSources(urls, cfg, threads)` |
| `newspaper.Config()` | `DefaultConfig()` |
| `newspaper.google_news.GoogleNewsSource` | `NewGoogleNewsSource(cfg)` |

## Configuration

`type Config` (create with `DefaultConfig()`; copy with `Clone()`).

| Python `Config` | Go `Config` | Default |
|---|---|---|
| `browser_user_agent` | `UserAgent` | `random`: a current browser's, one per site (`named`: `newspaper-go/<version>`) |
| `headers` | `Headers` | `{}` |
| `request_timeout` | `RequestTimeout` | 20s |
| `proxies` | `Proxy` | environment |
| `requests_params["cookies"]` | `Cookies` | |
| `requests_params["verify"]` | `InsecureSkipVerify` | false |
| `follow_meta_refresh` | `FollowMetaRefresh` | false |
| `http_success_only` | `HTTPSuccessOnly` | true |
| `allow_binary_content` | `AllowBinaryContent` | false |
| `language` | `Language` | detect, else `en` |
| `min_word_count` / `min_sent_count` | `MinWordCount` / `MinSentenceLength` | |
| `max_title` / `max_text` / `max_authors` / `max_summary` | `MaxTitle` / `MaxText` / `MaxAuthors` / `MaxSummary` | 200 / 100000 / 10 / 5000 |
| `max_keywords` | `MaxKeywords` | 10 |
| `max_summary_sent` | `SummarySentences` | 5 |
| `number_threads` | `MaxConcurrency` | 10 |
| `fetch_images` | `FetchImages` | true |
| `memorize_articles` | `MemoizeArticles` | true |
| `MAX_FILE_MEMO` | `MaxFileMemo` | 20000 |
| `clean_article_html` | `CleanArticleHTML` | true |
| `disable_category_cache` | (no category cache) | |
| | `MaxBytes` | 15 MiB |
| | `MinBodyWords`, `MinBodySentences` | 300, 7 |
| | `IgnoreRobotsTxt` | true (robots.txt read only for its sitemaps) |
| | `CacheDir` | user cache dir |
| | `Extractor` | `ExtractorDensity` |
| | `Downloader`, `ContentExtractor`, `MetadataExtractor`, `MediaExtractor`, `Keyworder`, `Summarizer`, `EntityRecognizer`, `TopicModeler`, `URLClassifier` | built-in |

Methods: `Clone()`, `LanguageOrDefault()`, `Topics(docs, lang, k)`.

## Article

Create with `NewArticle(url)` or `NewArticleWithConfig(url, cfg)`.

| Method | Python | Does |
|---|---|---|
| `Download() error` | `download()` | fetch the page (and the read-more link) |
| `SetHTML(html)` | `download(input_html=…)` | use HTML you already have |
| `Parse() error` | `parse()` | extract metadata, body, images |
| `NLP() error` | `nlp()` | keywords, summary, entities |
| `Build() error` | `build()` | all three |
| `IsParsed() bool` | `is_parsed` | |
| `IsValidURL() bool` | `is_valid_url()` | |
| `IsValidBody() bool` | `is_valid_body()` | |
| `IsMediaNews() bool` | `is_media_news()` | |
| `HasContent() bool` | | a title or text was found |
| `Fingerprint() string` | | hash of title and text |
| `Field(name) any` | `getattr` | one newspaper4k JSON field |
| `MarshalJSON()` | `to_json()` | |
| `Config() *Config` | `config` | |

Fields:

| Field | Python | |
|---|---|---|
| `URL`, `OriginalURL`, `SourceURL` | `url`, `original_url`, `source_url` | `URL` is the final URL after redirects |
| `ReadMoreLink` | `read_more_link` | XPath of a link to the full article |
| `Title` | `title` | |
| `Authors` | `authors` | |
| `PublishDate` | `publish_date` | `time.Time`, zero when unknown |
| `Text` | `text` | |
| `ArticleHTML` | `article_html` | |
| `HTML` | `html` | the downloaded page |
| `TopImage`, `MetaImg`, `Images`, `Movies` | `top_image`, `meta_img`, `images`, `movies` | |
| `Description` | `meta_description` | |
| `MetaKeywords`, `Tags` | `meta_keywords`, `tags` | |
| `Language`, `MetaLang` | `config.language`, `meta_lang` | |
| `CanonicalURL` | `canonical_link` | empty when the page declares none |
| `Favicon`, `SiteName` | `meta_favicon`, `meta_site_name` | |
| `MetaData` | `meta_data` | all `<meta>` tags |
| `Keywords`, `KeywordScores` | `keywords`, `keyword_scores` | |
| `Summary` | `summary` | |
| `Entities` | | `[]Entity{Text, Type, Count}` |
| `DownloadState`, `DownloadError` | `download_state`, `download_exception_msg` | `NotStarted`, `Success`, `Failed` |
| `History` | `history` | redirect chain |

`JSONFields` lists the 20 keys of the JSON record, in newspaper4k's order.

## Source

Create with `NewSource(url)`/`NewSourceWithConfig`, or `Build(url, cfg, opts)`.

| Method | Python |
|---|---|
| `Build() error`, `BuildWith(BuildOptions) error` | `build()` |
| `DownloadArticles() []*Article` | `download_articles()` |
| `ParseArticles()` | `parse_articles()` |
| `Size() int` | `size()` |
| `ArticleURLs() []string` | `article_urls()` |
| `ArticleList(limit) []string` | |
| `CleanMemoCache() error` | `clean_memo_cache()` |
| `MarshalJSON()` | |

Fields: `URL`, `Domain`, `Scheme`, `Brand`, `Description`, `Favicon`,
`LogoURL`, `Categories`, `Feeds`, `Articles`, `HTML`.

`BuildOptions`: `OnlyHomepage`, `OnlyInPath`, `InputHTML`, `Limit`.

## Google News

`NewGoogleNewsSource(cfg)` returns a `*GoogleNewsSource` with fields
`Country`, `Language`, `Period`, `StartDate`, `EndDate`, `MaxResults`,
`ExcludeWebsites`, `DecodeURLs`, and after `Build(GoogleNewsQuery)`, `Results`
(`[]GoogleNewsResult{Title, URL, GoogleURL, Published, Publisher, PublisherURL}`)
and, after `DownloadArticles()`, `Articles`. `FeedURL(q)` returns the RSS URL a
query reads. `GoogleNewsTopics` lists the topics.

## Errors

`ErrBinaryContent`, `ErrNoContent`, `*HTTPError{URL, StatusCode, Protection}`.
See [Advanced](advanced.md#errors-and-bot-protection).

## Extension interfaces

`Downloader`, `ContentExtractor`, `MetadataExtractor`, `MediaExtractor`,
`Keyworder` (and the optional `KeywordScorer`), `Summarizer`,
`EntityRecognizer`, `TopicModeler`, `URLClassifier`. See
[Extending](../internals/extending.md).

## store package

`github.com/rangertaha/newspaper/store`: `Open(path)`, `(*Store).SaveArticle`,
`SaveArticles`, `SaveSource`, `GetArticle`, `ListArticles(Query)`,
`CountArticles`, `DeleteArticle`, `ListSources`, `Stats`, `DB`, `Close`. See
[Storage](storage.md#from-go).
