# Changelog

## [1.0.0] - Unreleased

### Added

- Reports on what a server holds and how well it is extracted: new RPCs `GetCounts`, `RelatedEntities`, `GetQualityReport` and `GetSiteProfile` with client calls, and MCP tools `db_stats`, `news_sites`, `related_entities`, `quality_report`, `review_queue` and `site_profile`, named and shaped as in the Rust tool; the built-in list of 14,000+ news sites is in the library as `NewsSites` and `LookupNewsSite`
- Editing saved data over the API and MCP: new `GetEntity`, `UpdateEntity`, `DeleteEntity`, `MergeEntities`, `UpdateStory` and `DeleteStory` RPCs, the client's `Entity`, `UpdateEntity`, `DeleteEntity`, `MergeEntities`, `UpdateStory` and `DeleteStory`, and MCP tools `get_entity`, `update_entity`, `delete_entity`, `merge_entities`, `update_story`, `delete_story`, `update_article`, `delete_article`, `list_sites`, `list_runs` and `list_failures`, in `gnews mcp` and the service's own MCP; entities from MCP carry their `id`, and `ListRuns` without a job lists every job's runs
- Agents can help clean entities and stories, as an option: each entity returned has `review` reasons (`two_types`, `misc`, `short_person`, `one_article`), `ListEntities` and `find_entities` take `review` for the entities most worth checking (also the MCP tool `entities_to_review`), `find_entities` and `get_story` return `next_steps`, the MCP server's instructions invite corrections, and new prompts `review_entities` and `review_stories` go through a batch; an entity edited by hand is marked `checked` (a changed type kept in `type_was`) and not listed again
- Entity metrics in `/metrics`: entities found by type, saved articles
  with entities, authors and a named publisher, short-name merges, and,
  read from the database once a minute, entities stored by type, linked
  to Wikidata, and the duplicates left (names under two types, lone
  surnames beside a full name).

- The database commits with `synchronous=NORMAL` (safe with its WAL
  journal): a commit took 31.7 ms waiting for the disk on a busy machine
  and now takes 0.02 ms. All writes share one connection, so this capped
  a crawl at about 30 saves, probe and crawl records a second.

- `pprof: true` serves Go's profiles at `/debug/pprof/` on the public
  listener (off by default), with sampled lock (`mutex`) and blocking
  (`block`) profiles.

- The frontier picks the next download from a heap of sites free now and
  a heap of sites waiting out their delay, instead of looking at every
  site with downloads queued. A pick took 6.5 ms at 14,000 sites, which
  held a crawl of the 14,344 GNS sites to 4–9 downloads in flight against
  a limit of 200–480; it now costs about the same at any size. Gauges:
  `newspaper_frontier_{queued,active,ready_sites,delayed_sites,sites}`.

- Every fetch shares one pair of HTTP transports (one for
  `insecure_skip_verify`), with a TLS session cache, at most two idle
  connections a site and 1,024 in all, closed after 30 s idle. A pair
  per page reused no connection and left each open until the server
  closed it.

- The shipped models are trained by crawling as well as from labelled
  pages. The body model is the one the service retrained over an hour's
  crawl of the 14,344 GNS sites (F1 0.955 against 0.953 on the 30 pages
  of the competition's frozen learning set, 0.906 either way on 300 other
  Dragnet pages). The service also learns a general link model from
  features naming no site, which is saved beside the per-site one and
  ships in `internal/learn/links.model` once trained; a new service
  starts both link models from it. `tools/evalbody` scores body models
  on labelled pages with the competition's token F1.

- Probes: the server looks once at the homepage of each site it never
  crawled before crawling it. One request, where a crawl takes about
  twenty, tells the live from the dead, so an imported list of thousands
  of sites is sorted out in minutes; a live site is scored from the link
  model's chances for its homepage's article links (crawls go to the best
  first) and its declared feeds are saved; a dead one waits a quarter of
  `sources.max_interval`. The `sites` table has a `probed` column, the
  library a `ProbeSite` function, and `newspaper_probes_total{result}`
  counts them. Probes keep half the allowed downloads in flight, so
  crawls keep the other half while thousands of sites are probed, and
  refill each slot as one ends, so a site that never answers holds up only
  its own slot; a homepage is read by streaming its tokens (4.7 ms a page
  on 289 real homepages, against 6.1 ms building the document, same
  links and feeds). A probe asks the resolver again after 2 s when it
  failed (SERVFAIL, timeout) rather than the name, and tries plain http
  when https fails its TLS handshake or is not served: in the live run
  40 of 43 sites Go called dead on DNS resolved fine minutes later.
- Fetches share one resolver that caches answers (and names that do not
  exist) for 5 minutes and keeps a number of lookups in flight sized like
  a TCP window: halved when the resolver times out or fails, grown by one
  per window of answers, between 4 and 256; lookups that fail together
  cut it once, as TCP cuts once per round. With 512 downloads at once
  a home router's resolver timed out on 2,140 lookups in 7 minutes and
  live sites were called dead. `newspaper_dns_window` and
  `newspaper_dns_{answers,no_name,resolver_failures,cached}_total` show
  it at work, named as newspaper-rs names its own.

- The load governor is proportional: each reading moves its share a fifth
  of the way to what the room on the machine allows (memory over twice
  the floor, CPU target over the tasks running now), instead of halving
  over a limit and creeping back by tenths. It reads the instant run
  queue, smoothed over ~10 s, not the 1-minute load average, so it yields
  to other work on the machine within seconds and settles at the CPU
  target rather than at a fixed cap. It counts the CPU it uses itself
  (/proc/self/stat) apart from other programs': when they keep the machine
  busy it gives up the CPU it uses, keeping at least half a core, instead
  of stopping a crawl that mostly waits on the network.

- Sites imported or added as active are crawled at once: the sources job
  starts then instead of waiting for its next scheduled run.
- The load governor counts a cgroup memory limit (a container, a systemd
  scope with MemoryMax) as the memory it has, not the machine's (less the
  page cache the kernel can drop); its
  default floor there is a tenth of the limit. `load.max_scale` defaults
  to 16, so the machine's room, not a fixed cap, sets how far it grows.

- The load governor scales every concurrency limit, not only downloads and
  sites: feed checks at once and requests per site at once follow it too
  (per site only downwards, never past `per_host`).
  `newspaper_concurrency_limit{kind}` shows the limits in force.
- `gnews sources reject DOMAIN... [--reason TEXT] [--purge]` (the
  `RejectSource` RPC) marks sites not valid: kept with the reason, no longer
  crawled, their feeds and queued links dropped, and never added again by
  imports, articles sent, feeds found or `sources add` until approved.
  `--purge` deletes their saved articles. `sources list` hides rejected
  sites unless `--all`.
- `gnews sources import --approve FILE` (`approve` in the `ImportSources` API
  call) adds the sites active, crawled on the sites schedule, and approves
  known candidates.
- A crawl spends little on a site that is not news: once three of its section
  pages list no new article, the rest are skipped, and feed paths are guessed
  only on a site that showed articles or whose homepage is too bare to
  (a page built by script).
- Named entities: summits, games, cups, wars, elections, festivals and
  holidays are `EVENT`s; places and institutions (`Middle East`, `Red Sea`,
  `Supreme Court`, `White House`, `Los Angeles`) are no longer people.
- Articles record their publisher (JSON-LD `publisher.name`, else
  `og:site_name`, else the domain), and their authors and publisher become
  entities with a role (`author`, `publisher`); a byline naming an
  organisation, such as a wire agency, is an organisation.
- Names resolve to unique entities: short forms, titles and accents join the
  full name, candidates are scored on name, type and context (embeddings,
  topics, co-mentions) and linked only with a clear lead. Short-name
  entities are later merged into the full name their embeddings match.
  Entities have vectors (the mean of their articles') and IPTC topics.
- Names recognisers write several ways share one entity, as in newspaper-rs:
  US, U.S. and USA are United States, UK and Britain United Kingdom (places);
  the White House, Congress, Senate, Pentagon and Kremlin are organisations;
  AI, CEO, GDP and COVID are not names.
- `feeds.urls` in the server config: feeds to check from the start, besides those found while crawling
- Each site's request pace adapts (`politeness.adaptive`, default on): 429 and 503 double its delay (honouring `Retry-After`, up to 5 minutes), timeouts and other 5xx grow it by half, slow sites get one request per average response time over `per_host`, and healthy answers bring it back to `politeness.delay`. Library: `HostThrottle.Adaptive`, `Observe`, `ParseRetryAfter`
- The server backs off when the machine runs short: under `load.min_free_memory_mb` of available memory (default the larger of 1.5 GB and a tenth of RAM) or over `load.max_load_per_core` (default 1.5), it halves the downloads, source crawls and overdue jobs at once; under half the memory floor it pauses new work until memory recovers. With room to spare and work waiting it grows past the configured numbers, up to `load.max_scale` times (default 4). Settings apply live; `newspaper_load_share`, `newspaper_load_pauses_total` and `newspaper_memory_available_bytes` show it at work
- Site jobs back off while idle: after a run that found no new links a job skips its next scheduled run, then 3, then 7, up to `idle_backoff` times its interval (default 8); a run that finds something resets it
- A link's download stops at the end of the page's `<head>` when its `og:type` says it is not an article (service `articles.check_head`, on by default; library `Config.SkipNonArticles`, `ErrNotArticleHead`; `Config.MaxArticleAge` does the same by publish date). On a 22-site snapshot it stopped a third of the non-article pages, saving 0.6 GB of 2.6 GB, and dropped 0.2% of the news articles
- Payload sizes in the metrics: `newspaper_fetch_bytes` (fetched pages, by kind) and `newspaper_api_request_bytes`/`newspaper_api_response_bytes` (API messages on the wire, by procedure, codec and compression); `FetchEvent.Bytes` in the library
- The public HTTP/JSON address gzips answers over 1 KiB for clients that accept it, and `gnews` clients gzip what they send; a 50-article list shrinks by about 70%
- Settings change on a running server: `gnews config set PATH=VALUE`, `gnews config reset PATH`, `gnews config` to show them, the `GetConfig`/`UpdateConfig` API calls, and the MCP tools `get_config` and `update_config`. The configuration file keeps the defaults, and changes are stored in the server's database and applied on top of it, at once and at every start. A change is checked whole before it applies, and settings read only at start are listed as waiting for a restart
- Engine metrics: requests by kind of page, status and cache use; wait and request times; article outcomes; discovery lag; new items per feed check; link-score calibration; missing fields; extraction drift per site
- Tracing: one trace per article through discover, queue, throttle, fetch, extract, enrich, save and match, sampled (`tracing.sample`, failures always), written as JSON lines (`tracing.file`) and sent as OTLP/HTTP JSON (`tracing.endpoint`)
- `Config.OnFetch` reports every page fetch (kind, status, cache use, wait and request time)
- `notify.enabled: false` turns every notification off; watch matches are still recorded and listed
- Saved articles expire after `articles.ttl` (default 90 days; "off" keeps them), except starred ones and those a watch matched (`keep_starred`, `keep_matched`)
- Watches from clients: `gnews watches add/update/remove`, the `AddWatch`, `UpdateWatch` and `DeleteWatch` calls and the `add_watch`, `update_watch` and `remove_watch` MCP tools keep watches in the server's database, in force at once
- Watches follow IPTC Media Topics (by label or code, narrower topics included) and named entities (`Name` or `TYPE:Name`) as well as keywords and regexes
- News sources form one queue by due time kept in the database: each is crawled again after `max_interval / (1 + 4 × score)`, between `sources.min_interval` (15m) and `sources.max_interval` (24h); the sources job looks for due ones every 5 minutes
- Sites that are down: three timeouts, connection errors, 5xx or 429 in a row pause a site for a minute (doubling per outage, up to 30 minutes), and its queued links wait without a request or a used retry; a site job whose start page fails runs again after 1, 2, 4, 8 and 16 minutes. Pages and feeds on a site that is down are kept and checked at least daily for `retry.give_up_after` (default 30 days) instead of being given up on after a few errors. `newspaper_site_outages_total` counts the pauses
- Requests to one site are spaced by `politeness.delay` plus a random wait up to `politeness.delay_jitter` (default half the delay), so a site sees no fixed beat; library: `HostThrottle.Jitter`
- News sources are ranked in the database: each crawl updates a site's running averages of saved articles, watch matches and crawls that worked, and its score; the sources job crawls the highest first, and `gnews sources list`, `ListSources` and the client show the ranking. Runs record `matched`, the saved articles a watch matched
- Breaking news first: a link's freshness bonus is 0.7 when just listed and halves every three hours, instead of a flat bonus for anything from the last two days
- News search providers, as plugins: `SearchProvider`, `RegisterSearchProvider`, `SearchNews`, `CheckSearchQuery` and `Publishers`. Google News is the default provider, `google-news`; GDELT (`gdelt`, the GDELT Project's free DOC 2.0 API) is the second
- `newspaper search [WORDS]` with `--provider`, replacing `newspaper gnews` (kept as a hidden alias); `--publishers` lists the news sites the results come from, most stories first; `newspaper providers` lists the providers
- News sources: articles a client sends to a server (`AddArticles`, `FetchArticle`) are saved, and their sites become the server's news sources, crawled on the `sources` schedule once `sources.activate_after` articles have come from them; `newspaper sources` (list, add, schedule, approve, pause, reject, remove); a source added from a client can have its own crawl schedule (`--schedule`), run as its own job, the MCP tools `list_sources`, `add_source`, `set_source_status`, `remove_source`, and the matching client methods
- `newspaper db list -of json` (and jsonl) adds `saved_at`, when each article was saved
- CI and CodeQL run only for tagged releases (and by hand), not on every push. The newspaper4k comparison no longer runs in CI; run it locally with `make compare`
- Feeds are saved and scheduled: every crawl saves the feeds it finds (declared ones, feed links in the pages, the usual paths for a site with none saved, and news sitemaps), and the service checks each on its own schedule, adapted to how often it publishes (`feeds:` in `service.yaml`) or a cron schedule set by hand, with conditional requests. New items are saved as articles. A site with saved feeds is crawled from them without guessing feed paths. `newspaper feeds` (list, add, schedule, pause, resume, check, remove), the `ListFeeds`/`AddFeed`/`UpdateFeed`/`DeleteFeed`/`CheckFeeds` API, client methods and MCP tools manage them
- `newspaper.FetchFeed` fetches and parses one RSS, Atom or JSON feed or news sitemap, with ETag/Last-Modified validators; `BuildOptions.KnownFeeds` starts a build from known feeds; `Source.NewsSitemaps` lists the news sitemaps a build read
- A newly found feed is checked again after 10 minutes (was 30), then on the schedule its items show; feeds and sitemaps of videos, podcasts, audio, galleries, photos, puzzles and games are not saved or read, as they list no news stories
- `user_agent: legacy` (`Config.UserAgent = newspaper.UserAgentLegacy`) picks each site's User-Agent from the 9,371 browser strings of [uagent](https://github.com/rangertaha/uagent) (browsers from about 2005–2014); the default random pick stays with current desktop browsers. A site that refuses its pick still gets one retry under the library's name
- Service: a run cut short by a shutdown is recorded as stopped (`stopped` in the run history), and the next start runs that job again instead of waiting a full schedule interval. A run that never finished (the process died) counts as overdue too
- Article topic tags no longer depend on map order when two topics score the same
- Article text no longer repeats itself: a caption a page holds twice, or a paragraph inside a blockquote or list that was also kept whole, appears once (Dragnet learning set F1 0.896 → 0.912)
- Article text keeps prose sitting directly in the article container outside any paragraph, such as a standfirst before the first `<p>` (Dragnet learning set F1 0.886 → 0.896)
- Article text keeps list items and table rows inside the article container (recipes' ingredients and steps, data tables); Dragnet learning set F1 0.912 → 0.925
- Articles from a Source carry `ListedTitle`, the title they were listed under (a feed item's or news sitemap's headline, else the link text); the service ranks links whose listed title holds a watch's terms first, as it already did for terms in the URL
- A root site URL that redirects to a language edition (lemonde.fr to `/en/`, chosen from the request's Accept-Language) now ranks the root edition's stories ahead of the edition's within each freshness tier
- Sitemaps listed in robots.txt get the same name rules as index children (author, tag, section and earlier-month sitemaps are skipped), and a sitemap link whose URL names a day older than the cut-off is skipped even when its `lastmod` is recent
- Sitemaps cost fewer requests: `/news-sitemap.xml` and `/sitemap.xml` are guessed only when robots.txt lists none; once a news sitemap is read only other news sitemaps follow; child sitemaps named for an earlier month or day, and author, section, tag and election sitemaps, are skipped (in arena round 11, 154 of Go's first 500 requests went to sitemaps and XML, 89 of them failed)
- Builds no longer guess feed paths (`/feed`, `/rss.xml`, `/atom.xml`…) on a site whose pages declare feeds; in the arena these guesses were about 80 requests per pass, nearly all 404s
- Fixed: author boxes, comment forms and comment areas were kept as article text by the learned extractor (Dragnet learning set F1 0.875 → 0.886)
- Fixed: entity counts and topic and embedding passes "since" a time compared stored times as text, so on machines not on UTC they dropped or added hours of articles; a re-saved article now refreshes its story's metrics; a story written over an existing one keeps its creation time and metrics; ties between stories go to the most recently active; `ListEntities` accepts lower-case types, rejects unknown ones and no longer doubles a `TYPE:` prefix; the HTTP cache is pruned daily in a long-running service, and a body over the size limit is passed through whole instead of cut
- Fixed: a reader comment longer than the article could be taken for the article body; prose inside comment containers (`#comments`, `.commentlist`, `li#comment-123`, Disqus) no longer counts when choosing the body, unless comments are all the page has (Dragnet learning set F1 0.858 → 0.875)
- Querying by named entity: `gnews db list --entity NAME` (a name, an alias or `TYPE:name`), `gnews db entities [TEXT]` to look one up; the API's `ListArticles` takes `entity`, and new `ListStories`, `GetStory` and `ListEntities` RPCs (on the local socket and the public HTTP API) return stories with their metrics, sources, IPTC topics and entities; the client library has `Stories`, `Story` and `Entities`; MCP gains `search_stories`, `get_story` and `find_entities`, and `search_saved_articles` takes `entity`
- One download queue for the whole service, the frontier: every running
  crawl hands it its ranked links, and `politeness.workers` downloaders
  (default 32) take the best link from any site that can take a request
  now (fewer than `per_host` running, `delay` since its last). A site with
  a long queue no longer holds workers while other sites wait; links
  matching a watch go first across all crawls. It replaces each job's own
  workers (`concurrency` now sets only how many pages are fetched at once
  while finding a site's links).
- The sources job crawls `sources.at_once` sources at the same time
  (default 16) instead of one after another.
- Body extraction follows the article body a page marks itself
  (itemprop="articleBody", hAtom's entry-content, Blogger's post-body) when
  the density heuristic chose something else, such as a long sidebar bio
  beside a short post. Paragraphs marked one by one mark their common
  container; a page marking several posts is left to the heuristic.
- Overdue jobs start 200 ms apart (was 2 s), at most `overdue_at_once`
  (default 32) running at once: a restart with thousands of sources no
  longer takes hours to get going, nor opens them all together.
- A site whose first four sections all fail, none working, is not asked for
  the rest of its sections.
- Links matching a watch get the service's bandwidth first, across all the
  sites being crawled at once: a worker about to fetch another link waits
  (up to two seconds) while watched links are still waiting anywhere.
- Extraction strips reader comments under all their usual names
  (WordPress's `ol.commentlist` and `li#comment-123`) from the article's
  container, not only `.comments` and `#comments`.
- The HTTP cache remembers 404 and 410 answers for six hours: feed paths a
  site doesn't have are not asked for on every crawl.
- A site that declares no feed is tried at `/rss`, `/feed` and `/feeds`
  first, and at `/rss.xml`, `/feed.xml`, `/atom.xml` and `/index.xml` only
  when those find nothing: four fewer requests for most news sites.
- The fallback for pages without paragraphs no longer counts reader
  comments: a story above a long thread (Slashdot) came out as its byline.
- Crawls visit a section once however its links spell it (`/Politics`,
  `/politics/`), and skip sections that carry no news (ethics, corrections,
  weather, text-only copies) and other languages' editions (BBC's `/mundo`,
  `/portuguese`).
- Extraction skips CAPTCHA prompts, hidden boxes and comment sections with a
  prefixed id (TypePad's `#atp-comments`): blog posts no longer come out as
  "The letters and numbers you entered did not match the image".
- Sitemaps are judged by their path, not their URL: on a site whose domain
  holds "news" (euronews.com), every sitemap passed as a news sitemap, so
  tag, theme and contributor sitemaps were read.
- Extraction: a page with no paragraphs (its text in divs and spans between
  `<br>`s, as in old blog themes) no longer comes out empty: when the
  density heuristic finds under 150 characters, the learned extractor takes
  the element holding most of the page's prose. List items and table rows
  join the body only when under 30% of their words are links.
- `gnews sources import FILE` (and the `ImportSources` API call) adds a list
  of news sites to a server as candidates, listed but not crawled until
  approved. `deploy/news-sources.csv` ships 17,467 news sites (14,344
  enabled) from the gns spider catalogue.
- Paywalls: `Article.Paywalled` is set when a page declares
  `isAccessibleForFree: false` (JSON-LD or microdata), and JSON output adds
  `"paywalled": true`. The service saves such a story from its headline and
  lead (40+ words) instead of rejecting it as not an article, flagged
  `paywalled` in the database.
- Opening a new database from several processes at once no longer fails
  with "database is locked" when switching it to WAL mode.
- Service crawls stop sending a site's links after `politeness.dry_streak`
  (default 12) in a row saved nothing, leaving the rest for the next run, so a
  site that yields nothing stops using requests.
- Backfill: `gnews backfill SITE --since YYYY-MM-DD [--until ...]` (and
  `build --since/--until`, `BuildOptions.Since/Until` in the library) reads a
  site's archive sitemaps for a past window and downloads only the stories
  dated inside it.
- Named entities: entities found in saved articles are cleaned (leading sentence words and possessives stripped; placeholders, lower-case names and lone MISC words dropped) and kept in an `entities` table, linked to articles in `article_entities` with mention counts; `store.Query.Entity` lists the articles mentioning one. Each entity has a type, key, name, title, description, aliases (JSON) and meta (JSON), with times as RFC 3339 UTC text; keys drop dots and fold punctuation and spacing ("U.S." and "US" are one entity); queries take a name, an alias or `TYPE:name`. The schema is shared with newspaper-rs
- Fixed: story first/last times were wrong outside UTC; two crawls saving the same event at once could create two stories (and notify twice); topic tagging could stall on old stories; a watch match only credited the first site to cover a story; the sitemap early stop counted links the build then dropped and skipped feed discovery on sites with none known; `ollama.every: off` crashed the service; deleting an article left its story, vectors and topics behind
- HTTP cache: fetched pages are kept on disk (`~/.cache/newspaper/http`), served again while fresh (their `max-age`, capped at an hour) and revalidated with `If-None-Match`/`If-Modified-Since` once stale, so an unchanged page costs a 304; entries unused for a week are pruned. `http_cache:` in `service.yaml` and `Config.HTTPCache*` in the library control it
- The CLI is now called `gnews` (`go install github.com/rangertaha/gnews/cmd/gnews@latest`); the Go module, library, Docker image, data and config paths and `NEWSPAPER_*` variables keep their names
- Stories: every saved article joins a story (one from the last two days whose title shares most of its words, else a new one), and each story keeps metrics recomputed as articles join: articles, sites, languages, words, first and last seen, articles per hour and watch matches. Watches still match the articles' text, but each watch notifies once per story, not once per article
- Topics: with `ollama: {url: http://localhost:11434}` in `service.yaml`, the service embeds new articles with a local Ollama model (default `nomic-embed-text`) every 10 minutes and tags each with its closest [IPTC Media Topics](https://iptc.org/standards/media-topics/) (a top-level topic, and a narrower one when it scores at least `min_score`), stored in `article_topics`; each story is tagged with its `story_topics` (default 5) closest topics, ranked; the taxonomy (1,059 topics, labels in English, French, German and Spanish) is built in and embedded once
- Stories: the store keeps AI-written summary stories in their own `stories` table, linked to the articles they summarise in `story_sources`, and article embeddings in `article_vectors` (little-endian float32 blobs, per model)
- Builds read the sitemaps first; `BuildOptions.Enough` stops a build there when they already list that many articles from the last two days (service crawls use the job's `limit`), so the requests go to articles instead of section pages and feeds
- Capped crawls skip sections that carry no news (media, imprint, careers, help, subscriptions, shop, music, TV, radio, games, horoscopes); `Source.Categories` still lists them
- Service crawls visit at most `max_categories` section pages (default 15), the homepage's most prominent first; `BuildOptions.MaxCategories` does the same in the library (default: all, as newspaper4k)
- Sitemaps are read news first, the crawled section's own first (`/en/` for `dw.com/en`), and a sitemap index's chosen children right after it, so sites that list dozens of sitemaps (BBC lists 40) get their news sitemaps read; `build --feeds` lists the news sitemaps too
- A site that refuses the random browser User-Agent with a 403 is asked once more under the library's own name, and gets that name from then on if it works (NPR's bot protection refuses a browser User-Agent from a client that isn't that browser)
- Crawls read the sitemaps robots.txt lists (and `/news-sitemap.xml`, `/sitemap.xml`) and add the articles they date within `MaxAge` (48 hours if unset). robots.txt rules are no longer obeyed by default (`IgnoreRobotsTxt` defaults to true); `--obey-robots`, `obey_robots: true` in the service, or `IgnoreRobotsTxt = false` turns them on. The docs note the EU text-and-data-mining opt-out (Directive 2019/790, art. 4)
- Crawls find more of a site's articles: links on the host a site redirects to (abcnews.go.com → abcnews.com) count as its own; article URLs ending in a prefixed id (`/<slug>/a-80229498`) or a page name with an id in the query (`/<slug>/story?id=123`) are recognised; pages named only with site-furniture words (`/data-privacy-settings/privacy-settings-en`) are not
- A host that resets HTTP/2 requests is fetched over HTTP/1.1, and the robots.txt request sends the same User-Agent as the pages
- The default User-Agent is a current desktop browser's (it was `newspaper/<version>`), picked at random per site and kept for it (`UserAgentRandom`, `BrowserUserAgents`); `named` (`UserAgentNamed`, `NamedUserAgent()`) sends `newspaper-go/<version> (+url)`. robots.txt is fetched with the same User-Agent as the pages
- Continuous training: pages whose JSON-LD `articleBody` is on the page are labelled automatically (`training.auto`), and the body model is retrained after a run once `training.retrain_every` (20) new labels came in; retraining holds out whole sites
- The service retrains its body model from labelled pages (daily when there are new labels, `training.retrain`, or now with `TrainBodyModel` / MCP `train_body_model`): it fine-tunes the shipped model on four pages in five and uses the result, kept across restarts, only if it scores at least as well on the fifth as the shipped and the current model; `body_model_f1` metric
- Training data from crawls: the service keeps a sample of fetched pages (`training.sample`, `training.keep`) for labelling; `GetTrainingStatus`, `ListTrainingPages`, `GetTrainingPage` (the page as the body model's blocks, with scores) and `LabelTrainingPage`, in the client library and as MCP tools (`training_status`, `list_training_pages`, `get_training_page`, `label_training_page`)
- A trained body model: the default extractor, `learned`, is the density heuristic plus the blocks a logistic-regression block classifier is sure it missed (cross-validated text F1 0.857 → 0.903 over 232 labelled pages); `--extractor density` restores the old behaviour, and `tools/trainbody` trains and evaluates the model
- The service learns which links give wanted articles: an online logistic-regression link model, trained from every fetch (a hit is a saved, recent article that matched a watch) and kept in the database, ranks each run's links, with a fifth of the limit kept for exploration; runs log what it learned, and Prometheus has `link_model_examples` and `link_outcomes_total`
- Source building lists the freshest links first: those dated in the last two days by their feed item or URL, newest first, then undated links in page order, then older ones (it listed them alphabetically); `Article.Listed` holds the date, and `BuildOptions.MaxAge` drops older links
- The service skips links dated more than `max_age` ago (default `7d`, `off` to keep them); durations in `service.yaml` accept days such as `3d`
- The service starts overdue jobs when it starts: jobs that never ran or missed a run while it was down (`run_overdue`, default true)
- Watches in `service.yaml`: keywords or a regular expression matched against every saved article, recorded once per article and notified per run as desktop notifications or a command (rate-limited); matches steer crawling, as links whose words match are fetched first, sources with matches are crawled first with a larger limit, and a candidate source with a match becomes active. `newspaper watches`, `ListWatches`, a `watch` filter on article lists (`:watch` in the reader, `watch` in MCP `search_saved_articles`), the MCP tool `list_watches`, and Prometheus `watch_matches_total` and `notifications_total`
- News search runs in clients only: `newspaper search --save`, the reader's `:find` and the MCP tool `search_news` (any provider, with `save`) search on the user's machine and send the results to a server; `client.yaml` has a `search` section with the default provider and each provider's settings and options (e.g. an API key from the environment)
- `newspaper serve`: crawls the sites in its jobs and its news sources on cron schedules and saves new articles, with per-site rate limits, retries with backoff, failure tracking and bot-protection backoff; health checks and Prometheus metrics; optional MCP over HTTP at `/mcp`. Its configuration, `service.yaml`, is written with the defaults on first run (`--init` writes it and exits)
- The service API, `newspaper.v1.NewspaperService` (Connect): articles (list, search, read, star, delete, fetch a URL), sites, sources, jobs, runs, one-off collections followed with a `WatchRun` stream, and failures. Local clients use gRPC on a Unix socket every user on the machine may connect to (`/run/newspaper/newspaper.sock` under systemd, `$XDG_RUNTIME_DIR/newspaper/newspaper.sock` otherwise); others use HTTP with JSON on the `listen` address. No authentication. Definition in `proto/`, generated Go code in `api/newspaper/v1`
- Go client, `github.com/rangertaha/gnews/client`: gRPC to a socket, JSON to a URL, plain Go types, an iterator over every page of articles, `Watch` and `Wait` for runs, errors that match `ErrNotFound`, `ErrInvalidArgument`, `ErrConflict` and `ErrUnavailable`, and the client configuration `client.yaml` listing servers (created on first use); `client.Pool` switches between the servers, checks them all at once, and merges their articles into one list, in order and each article once (by canonical URL, then by headline and date), with starring, read and delete applied to every copy
- `newspaper tui`: a terminal reader for saved articles on the servers in `client.yaml`, one at a time or all together as one de-duplicated list (Servers screen, `--server '*'`), with Vim/Neovim keys (`hjkl`, `gg`/`G`, `^d`/`^u`, `H`/`M`/`L`, `dd`, `yy`, `gt`/`gT`, `^w` windows) and a `:` command line: a table of articles with infinite scroll and a reading pane that slides in from the right, with keywords, summary and entities; search and filters, summary mode, star and read/unread, delete, add by URL, refresh a site, news search (`:find`), open in the browser, copy the link
- Articles have `read` and `starred` flags, kept when an article is saved again
- Container image `rangertaha/gnews` for linux/amd64 and linux/arm64, published on releases; a hardened systemd unit and an example configuration in `deploy/`
- `HostThrottle` (`Config.Throttle`) limits concurrent requests and spaces them out per host
- Standard file locations: `service.yaml` and `client.yaml` in `$XDG_CONFIG_HOME/newspaper` (the service's in `/etc/newspaper` for a system service), and the database in `$XDG_DATA_HOME/newspaper/news.db`, which the `db` commands use by default
- MCP resources (`newspaper://article/{url}`, `newspaper://saved/{url}`, `newspaper://saved`, `newspaper://languages`) and prompts (`summarize_article`, `news_briefing`, `compare_coverage`, `site_digest`, `research_saved`, `catch_up`)
- MCP tool input schemas with enums, formats and limits; bad arguments are rejected before the tool runs
- `newspaper mcp` reads the servers in `client.yaml` through the client: `search_saved_articles` covers every server as one de-duplicated list (or one, with `server`), `get_saved_article`, `review_article` (read, starred, on every copy), and `list_servers`, `save_article`, `collect_articles`, `list_jobs`, `run_job`; the `catch_up` prompt. Its `--db` flag is gone: extracted articles are no longer saved locally, `save_article` saves them on a server
- The API's `GetArticle` also finds an article by URL; `client.ArticleByURL` and `Pool.Lookup`
- A benchmark history page in the docs, from past newspaper4k comparison runs
- 14 more labelled comparison fixtures: Arc, Hearst and Next.js layouts, a paywalled teaser, a live blog, a ranked list, and Italian, Portuguese, Dutch, Polish, Russian, Japanese, Turkish and Swedish articles

### Changed

- Files are in the Linux standard locations under the name gnews: /etc/gnews, /var/lib/gnews (database and article texts), /var/cache/gnews and /run/gnews/gnews.sock for the service; ~/.config/gnews, ~/.local/share/gnews and ~/.cache/gnews for a user. Article texts moved from the cache to the data directory. Folders under the old name `newspaper` are moved on the first run (and by the packages on install), and the `NEWSPAPER_*` variables are still read when the `GNEWS_*` ones are unset
- The .deb and .rpm packages are named gnews (they replace newspaper) and install, enable and start the systemd service gnews.service; a release runs CI first and publishes only if it passes
- The repository is now rangertaha/gnews and the Go module `github.com/rangertaha/gnews` (`go get github.com/rangertaha/gnews`, `go install github.com/rangertaha/gnews/cmd/gnews@latest`); the package name stays `newspaper`, and the Docker image and documentation moved to `rangertaha/gnews` and https://rangertaha.github.io/gnews/
- Notifications of watch matches are off by default (`notify.enabled: true`
  turns them on); matches are recorded either way.
- News search is gone: `gnews search`, `gnews providers`, the reader's
  `:find`, the MCP tool `search_news` with the `news_briefing` and
  `compare_coverage` prompts, and the Google News and GDELT back ends. A
  server finds sites by crawling, feeds, sitemaps and `gnews sources add`.
- Help output fits in 80 columns.
- The command is `gnews` (it was `news`), built from `cmd/gnews`; `gnews server`
  runs the service (`serve` still works). Its subcommands and options are the
  ones newspaper-rs's `rnews` has.
- Database tables and columns have one-word names, shared with newspaper-rs
  (`mentions`, `names`, `topics`, `vectors`, `members`, `sites`, `runs`…;
  `created`, `updated`, `published`…). Article, story and entity topics share
  one `topics` table, and article, entity and topic embeddings one `vectors`
  table. Older databases are renamed in place when opened. JSON output keeps
  the newspaper4k field names.

### Fixed

- The load governor no longer cuts its share without end when cutting does not lower its CPU. Under others' load it shrank the share because the service used more CPU than its room, but most of that CPU (parsing a backlog, database writes, entity merges) does not follow the share, so the share fell to 1% while the CPU stayed put. Each halving must now cut the service's CPU by a quarter; when it does not, the share goes back to where the cutting began and stays there while the CPU stays over. Memory still shrinks it as before

- Merging lone surnames and acronyms into their full names looks again only at those seen since its last pass, and those a newly seen full name ends with. Every pass looked at all of them, one query each: at 442,000 entities a pass took minutes and half the service's CPU for a few merges

- Listing the sites still to probe reads a partial index of those sites instead of walking every site: 0.3 ms instead of 8 ms at 14,344 sites. The probe loop lists them after every probe, and the query took a tenth of the service's CPU

- A busy machine no longer holds story assignment to one worker. The load budget, which shares out CPU, also capped the save and story stages, though they wait on the database rather than use the CPU; with the share low, articles queued for their story by the thousand and that queue cut downloads to two at a time. Only the extract stage is held to the budget now

- Stories keep up with saves: articles assigned at the same time share
  one write, each in its own savepoint, and the story stage runs up to 16
  at once. One article a turn of the write connection had left 1,016
  waiting five minutes into a live run, which held downloads to 2.
- Small writes (probe results, found feeds, sites, failures, host
  blocks, crawl records, training pages) are committed together, up to
  256 in one transaction, each in its own savepoint so one failure undoes
  only itself. Each had been its own transaction on the one write
  connection: in a live run about 420 goroutines queued for it, article
  saves waited behind them with 754 pages in line, and downloads were
  held to 8 at a time.

- `gnews server --once` stops the service's background loops before it
  exits, instead of leaving them to use a closed database.

- Saving an article no longer spends most of its time deciding whether a
  one-word name is a known person's surname: SQLite looked it up through
  the index every person shares (12 ms a name on a live database, now
  0.07 ms), and the store now gathers planner statistics when it opens
  and at each expiry sweep (`PRAGMA optimize`).

- The store reads beside its writer: four query-only connections serve
  lookups during crawls (failures, known URLs, feeds, blocked hosts, the
  next site to crawl or probe) and story reads, which WAL lets run while
  a save writes. A live blocking profile had them waiting behind every
  save for the one connection.
- Probes of sites never seen run beside the frontier, half the downloads
  the network share allows, so the cap on downloads while articles wait
  to be saved no longer holds them back: in a live run at that cap, Go
  probed 430 of 14,344 sites in 18 minutes.
- Without Ollama, lone surnames and acronyms are merged every ten minutes
  into the one full name that fits ("Starmer" into "Keir Starmer"),
  reading every short name in turn, 2,000 at a time. The
  merge ran only in the topic loop, which needs Ollama, so a surname seen
  before its full name stayed an entity of its own (203 people in one
  live hour).
- Given names match whatever their accents ("José", "Jose"), and
  `tools/learnnames` adds the names it finds in any run's bylines (a
  first word seen on two or more sites with two or more surnames, desks
  such as "Bloomberg News" and common words left out) to
  internal/nlp/givennames.txt; 95 names came from one live hour. Replayed
  on the entities the hourly Claude review marked, 35 of 36 typed wrong
  are now dropped or retyped, and 51 of 54 typed right are unchanged.
- Probing no longer stalls behind a busy crawl queue: the next sites to
  probe skip those the frontier is fetching. In a live hour, probing
  reached 1,274 sites in six minutes and then about 3 a minute, because
  the same busy sites headed every query.
- A stopping service drops story updates still queued and unqueues saves
  cancelled while waiting. A save left queued at shutdown waited for a
  batch that never ran, so Stop hit its 30 s limit and later writes met a
  closed database ("sql: database is closed").
- The database keeps an article's metadata only. Its text moves to one
  gzipped JSON file per article in the user cache directory,
  newspaper/articles/<2 hex>/<62 hex>.json.gz keyed by the SHA-256 of the
  URL (url, title, text, authors, publish_date, description, language,
  top_image, keywords, saved_at), the same files newspaper-rs keeps. The
  article's HTML is no longer stored (`gnews db show --html` is gone).
  Searches match the title, description and keywords; body words no
  longer match. Saves write a smaller row, and the database stops growing
  with every article's text.
- Each database keeps its own text files: the default one in the cache
  folder, any other in a folder beside it (`news.db`, `news-articles/`).
  All databases had shared the cache folder, so deleting or expiring an
  article in one removed the text another database still used.
- Entity types come from evidence, not a default. A country's name in any
  language (CLDR data from golang.org/x/text) is a place; a street ending
  ("Fair St", "Maloney Rd") is a place; more organisation words (Aerospace,
  Library, Township, Courant, Universidad, GmbH, ...). Two or three
  capitalised words are a person only when they start with a known given
  name (a starter list plus names learned from bylines, in
  internal/nlp/givennames.txt), a verb of speech stands beside them, or
  they read "Name of Town"; otherwise MISC. In German, where every noun is
  capitalised, and in all-capital headings, such a guess is dropped.
  Titles and job names before a name are stripped (Coroner, Sergeant,
  District Attorney, Alcalde, and German compounds such as Justizminister),
  and networks glued after one ("Scott Jennings CNN") are cut. In the
  hourly Claude review only 36% of Go's random PERSON entities were people.
- An entity is no longer stored once per type: a mention whose type was a
  guess (MISC) joins the entity of the same name, and a guessed entity
  takes the type a later mention decides.
- Article bodies keep the text a page ships hidden behind a paywall
  script: BLOX CMS (hundreds of local papers) sends the whole story with
  all but its first paragraphs in div.subscriber-only style="display:none",
  and Go kept only those first paragraphs (63 of 276 words on a Gazette
  Record article, 125 of about 1,200 on 27east). Hidden blocks with
  paragraphs inside a marked body (itemprop=articleBody) are kept too.
- The network share also follows the kernel's memory pressure (PSI
  "full avg10", `newspaper_memory_stall_percent`): past 5% of the time with
  every task waiting for memory it shrinks in proportion. On a live
  machine swapping 2-5 MB/s beside two compilers, MemAvailable still read
  4.5 GB and Go kept its downloads.
- Article bodies drop account and paywall prompts ("Already a
  subscriber? Log in here", "Join or sign in") and the reCAPTCHA notice a
  sign-up form leaves, whichever way the body was found.
- Article bodies drop short paragraphs that are almost all link text
  (related and most-read headlines, between or after the paragraphs), a
  menu of very short items at their start, and up to two headline-shaped
  lines at their end. On 232 labelled pages body F1 went from 0.957 to
  0.958 (precision 0.967 to 0.972); in a live sample, Go kept other
  stories' headlines after AP and Gray TV articles and a region menu
  before 20 Minutes ones.
- Linking a name to an entity applies the exact-name and lone-surname
  rules before it queries the candidates' vectors, topics and
  co-occurrence, so those queries run only for names the rules leave
  undecided. In a live profile they took over half of a save.
- Linking a name to an entity counts its co-occurrence with the article's
  other names over the candidate's latest 200 articles, not all of them:
  on a live database the query took 66 ms instead of 253 ms, and no longer
  grows with every article saved.
- The load governor keeps two shares. The CPU share sizes the stages
  after a download; the network share, which follows memory only, sizes
  downloads, probes, feed checks and sites crawled at once, since those
  wait on the network. When more than 256 articles wait to be parsed,
  saved or grouped into stories, downloads are held to 8 at once, and
  past 1,024 to 2: each waiting article holds its page. On a machine at load 15-22 the
  single share had cut Go to 17 downloads and 8 probes, so probing 14,344
  sites took most of an hour (`newspaper_load_net_share`).
- Feed rounds check up to 500 due feeds (`feeds.batch`, was 20) and save
  up to 1,000 new articles (`feeds.limit`, was 100), and 64 sources are
  crawled at once by default (`sources.at_once`, was 16). In a live hour
  Go checked about 320 of its 14,282 feeds and never reached 613 sites it
  had found live; the frontier still caps the downloads.
- Articles are saved in batches: whichever save reaches the save stage
  first writes every article queued by then, up to 32, in one
  transaction (`newspaper_save_batch_articles`). With one database
  connection a save spent most of its time waiting for it.
- A download gives its slot to the next one as soon as the page has
  arrived. Parsing, saving and story grouping run as stages of a small
  streaming engine (`internal/pipe`): each stage has a queue and replicas
  that a controller resizes every second from arrival rate × service
  time, within the load governor's budget, and reports `newspaper_stage_*`
  metrics; article traces show each stage's queue wait and run. Story
  grouping keeps recent stories' titles in memory and updates a story's
  totals as an article joins instead of reading all its sources (7-11 ms
  to about 2 ms an article).
- Crawls no longer hold a download slot while the saved article is put
  in its story and its watch matches are recorded: that runs in the
  background, one at a time, and each crawl waits for its own before it
  ends. A connect gives up on an address after 5 s instead of 15 s and
  tries at most three of a host's addresses.

- Named entities end at punctuation: "Facebook, Instagram, and TikTok"
  is three names, not the person "Facebook Instagram TikTok", and
  "Sports | Weather" is two. Paragraphs that are only an audio player's
  prompt ("Getting your Trinity Audio player ready...", "Listen to this
  article") are no longer body text: 40 local news sites in the live run
  carried one, and it became a "person".

- Downloads at once reach the limit the load governor allows: the
  frontier started only `politeness.workers` workers, so however far the
  governor scaled `requests` up, at most 32 downloads ran. It now grows
  its workers to the limit, and idle workers wait for work instead of
  looking for it every 20 ms (512 idle workers: under 0.1 ms of CPU in
  2 s); one timer wakes a worker when the next throttled site is free.

- A page whose head holds bytes that grow when lower-cased (invalid UTF-8,
  "İ") crashed the service while its head was checked: the `</head>`
  offset ran past what was read.
- A panic in one download, site crawl, feed check or job no longer stops
  the service: that piece fails, logged with its stack and counted in
  `newspaper_panics_total{where}`.
- A site whose page goes through a redirect back to a URL already in the
  same chain (bare domain to www, an ID service, back to www) is fetched
  instead of failing as "already visited".

- `gnews sources import` reads a plain list whose `#` comment lines contain
  commas (it took the comment for a CSV header), and skips `#` lines in a
  CSV.

- `gnews sources import` reads a plain list whose `#` comment lines contain
  commas (it took the comment for a CSV header), and skips `#` lines in a
  CSV.

- Bodies no longer carry page furniture: menu and section labels and a
  kicker before the text; date and byline lines ("Publisert: …", "Av …",
  "بقلم …") at the top; tags, "read also" lists ("Les også", "Lire aussi",
  "Antes de que te vayas", …), paywall prompts and follow-us lines at the
  end. On 300 Dragnet pages precision rose from 0.944 to 0.946 with F1
  unchanged (0.911): the text dropped is bylines and promos.
- A publish time written without a zone takes the zone of a modified time
  that is the same moment (same minutes and seconds, whole quarter-hours
  apart): Grupo Animal's times were 6 hours off.
- " | Site" endings are dropped from og:title when they name the site;
  the site's own name and a page section are no longer authors; names
  escaped twice (`&amp;amp;`) are decoded before splitting, and "A & B"
  splits.
- Links lose tracking parameters (utm_*, at_*, fbclid, …), fragments and
  default ports before they are fetched, so one page is one article.

- Feed items a check round left unread (over `feeds.limit`, or a run stopped
  early) are offered again by later checks while the feed still lists them,
  instead of being lost once seen.
- In a run over many sites (the feeds), `politeness.dry_streak` stops only
  the site that keeps failing; the others go on.
- A page declaring itself an article (og:type `article`, or a schema.org
  Article in JSON-LD) is kept from 80 words (`MinTypedBodyWords`), so short
  news and briefs are no longer dropped as not articles.
- A site whose robots.txt lists no sitemap also has `/sitemap-google-news.xml`
  and `/sitemap_news.xml` tried.

- Entity names: page furniture (`Getty Images`, `Independent Membership`,
  `Get ST`), words glued in front (`However Trump`, `Logoff Donald Trump`), a
  title inside the name (`G20 Mr Trump`, `Secretary of State Marco Rubio`)
  and possessives running into the next name (`Trump’s G20`) are cleaned. A
  byline naming a masthead or the publisher (`The Straits Times`, `DER
  SPIEGEL`, `Fox News Digital`) is an organisation, whatever the text made of
  it. A lone surname (`Trump`) resolves to the one person it fits instead of
  becoming an entity of its own, and such entities are merged into the full
  name.
- A site retried after its start page failed lost the retry when the failed run was still finishing as the retry came due; it now tries again after the same wait
- Feed checks wait for the site's turn like every other request; they had skipped the per-site delay
- A site's start page is fetched fresh, never from the page cache: a 404 remembered from a passing outage hid the whole site until it expired
- The CLI now stops cleanly on SIGTERM as well as Ctrl-C
- Article text dropped live blog posts and list entries that each carry a link
- Words on either side of a `<br>` were joined together
- Subtitles (dek, standfirst) were included in the article text
- Headings of list entries next to the article body were dropped
- Newsletter sign-up boxes and affiliate disclaimers were included in the article text

## [0.1.0] - 2026-12-15

### Added
- CLI with the same options and JSON output as newspaper4k, plus `jsonl` and `pretty` output
- `build`, `gnews`, `fulltext`, `topics`, `languages`, `popular`, `hot` and `cache` commands
- MCP server (`newspaper mcp`, stdio or HTTP)
- SQLite storage with GORM (`--db`, `newspaper db ...`)
- Google News search, topics and locations, with URL decoding
- 71 more languages (79 in all), CJK segmentation and language detection
- JSON-LD metadata, `<meta charset>` decoding, read-more links, meta refresh, proxies and cookies
- Side-by-side comparison with newspaper4k (`make compare`)
- Sphinx docs on GitHub Pages, `.deb` and `.rpm` packages

### Changed
- Go 1.27
- Default User-Agent is `newspaper/<version>`

### Fixed
- Article bodies split across sibling blocks were cut short
- Authors picked up site names, URL slugs and related-story bylines
- Sentence splitting on abbreviations (p.m., U.S., Jan.)

[1.0.0]: https://github.com/rangertaha/gnews/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/rangertaha/gnews/releases/tag/v0.1.0
