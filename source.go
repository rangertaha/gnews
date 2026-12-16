// SPDX-License-Identifier: MIT

package newspaper

import (
	"encoding/json"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/mmcdole/gofeed"
	"golang.org/x/net/publicsuffix"

	"github.com/rangertaha/newspaper/internal/extractors"
	"github.com/rangertaha/newspaper/internal/urls"
)

// Source represents a news *site* (as opposed to a single Article) and discovers
// what to read on it: its sections, its RSS/Atom feeds, and candidate article
// URLs. This mirrors newspaper4k's Source / newspaper.build. See docs/sources.md.
//
// The usual flow is:
//
//	s := newspaper.NewSource("https://example.com")
//	s.Build()             // homepage → categories, feeds, article URLs
//	s.DownloadArticles()  // fetch every article (concurrently)
//	s.ParseArticles()     // parse, drop non-articles and duplicates
//	for _, a := range s.Articles { fmt.Println(a.Title) }
type Source struct {
	// URL is the site's base/home URL.
	URL string

	// Facts about the site, from its URL and homepage.
	Domain      string // e.g. "www.cnn.com"
	Scheme      string // "https"
	Brand       string // e.g. "cnn"
	Description string // homepage meta description
	Favicon     string
	LogoURL     string

	// Discovered during Build (sorted, de-duplicated).
	Categories []string
	Feeds      []string
	// NewsSitemaps are the news sitemaps the build read: like feeds, they
	// list the site's latest articles with their dates.
	NewsSitemaps []string

	// Articles holds one Article per discovered URL. After Build they are not
	// downloaded yet; DownloadArticles and ParseArticles fill them in.
	Articles []*Article

	// HTML is the homepage markup.
	HTML string

	cfg *Config
}

// BuildOptions tunes Source.BuildWith.
type BuildOptions struct {
	// OnlyHomepage takes links from the homepage only, without visiting the
	// category pages.
	OnlyHomepage bool
	// OnlyInPath keeps only articles under the source URL's path, so that
	// building "https://example.com/sport/" yields sport articles only.
	OnlyInPath bool
	// InputHTML is the homepage HTML to use instead of downloading it.
	InputHTML string
	// Limit caps the number of articles (default 5000).
	Limit int
	// MaxAge drops the links dated, by their feed item or their URL, more
	// than MaxAge ago; 0 keeps them all. Links with no date are kept.
	MaxAge time.Duration
	// Enough stops a build early: once the sitemaps (read first) list this
	// many articles dated in the last two days that the build would return,
	// no section page is visited, and the feeds are read only if KnownFeeds
	// is empty. 0 always crawls the sections and feeds.
	Enough int
	// MaxCategories caps the category pages visited, taking them in the
	// order the homepage links them, its most prominent first; 0 visits
	// them all.
	MaxCategories int
	// KnownFeeds are the site's feeds found before (by an earlier build,
	// say). When given, they are read and the usual feed paths (/feed,
	// /rss, ...) are not guessed; feeds the pages declare are still read.
	KnownFeeds []string
	// Since and Until make the build a backfill of the stories published
	// in [Since, Until) (Until zero: up to now). The site's archive
	// sitemaps, the monthly or daily ones a normal build skips as old, are
	// read for the window, and only links dated inside it (by a sitemap, a
	// feed or the URL) are kept: undated links, almost always current
	// stories, are dropped. MaxAge and Enough are ignored.
	Since, Until time.Time
}

// backfill reports whether opts ask for a window of past stories.
func (opts BuildOptions) backfill() bool { return !opts.Since.IsZero() }

// window returns the backfill's [from, to) range.
func (opts BuildOptions) window() (time.Time, time.Time) {
	to := opts.Until
	if to.IsZero() {
		to = time.Now()
	}
	return opts.Since, to
}

// NewSource creates a Source with the default configuration.
func NewSource(url string) *Source {
	return NewSourceWithConfig(url, DefaultConfig())
}

// NewSourceWithConfig creates a Source with a custom configuration. A nil cfg
// uses the defaults.
func NewSourceWithConfig(rawURL string, cfg *Config) *Source {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	s := &Source{URL: rawURL, cfg: cfg}
	if u, err := url.Parse(rawURL); err == nil {
		s.Domain = u.Hostname()
		s.Scheme = u.Scheme
		s.Brand = brand(u.Hostname())
	}
	return s
}

// Config returns the source's configuration.
func (s *Source) Config() *Config { return s.cfg }

// brand is the registrable name of a host: "www.bbc.co.uk" → "bbc".
func brand(host string) string {
	etld1, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return strings.TrimPrefix(host, "www.")
	}
	suffix, _ := publicsuffix.PublicSuffix(host)
	return strings.TrimSuffix(etld1, "."+suffix)
}

// Build discovers categories, feeds, and article URLs with default options.
func (s *Source) Build() error { return s.BuildWith(BuildOptions{}) }

// BuildWith discovers the site's categories, feeds, and article URLs. It reads
// the homepage, visits each category page (unless OnlyHomepage), probes the
// usual feed locations, reads every feed, and turns the article-shaped links it
// found into Articles. Articles are not downloaded. With
// Config.MemoizeArticles, URLs returned by an earlier build of the same site
// are left out.
func (s *Source) BuildWith(opts BuildOptions) error {
	html := opts.InputHTML
	homeURL := s.URL
	if html == "" {
		f := newFetcherFor(s.cfg, "homepage")
		f.fresh = true
		r, err := f.fetch(s.URL)
		if err != nil {
			return err
		}
		html, homeURL = r.HTML, r.FinalURL
	}
	html = toUTF8(html)
	s.HTML = html

	home, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return err
	}
	s.Description = firstMetaContent(home, "og:description", "description")
	s.Favicon, s.LogoURL = siteIcons(home, homeURL)

	var (
		mu      sync.Mutex
		cats    = map[string]struct{}{}
		catKeys = map[string]struct{}{}
		order   []string // the category links in the order the homepage gives them
		feeds   = map[string]struct{}{}
		found   = map[string]*listing{} // article URL → where and when it was listed
	)
	// fromFeed: a feed's or news sitemap's title, the story's headline, is
	// kept over a link's text ("Read more", a teaser).
	add := func(link, page string, date time.Time, title string, fromFeed bool) {
		l, ok := found[link]
		if !ok {
			found[link] = &listing{page: page, date: date, seq: len(found), title: title, feedTitle: fromFeed && title != ""}
			return
		}
		if title != "" && (l.title == "" || fromFeed && !l.feedTitle) {
			l.title, l.feedTitle = title, fromFeed
		}
		if l.date.IsZero() {
			l.date = date
		}
	}
	classifier := s.cfg.urlClassifier()
	// A site that redirects to another host (abcnews.go.com → abcnews.com)
	// lives on both: links to either are its own.
	onSite := func(href string) bool {
		return urls.SameHost(href, s.URL) || urls.SameHost(href, homeURL)
	}
	siteLinks := 0 // links to the site itself on the homepage
	scan := func(doc *goquery.Document, pageURL string, collectCats bool) {
		mu.Lock()
		defer mu.Unlock()
		for _, f := range feedLinks(doc, pageURL) {
			feeds[f] = struct{}{}
		}
		doc.Find("a[href]").Each(func(_ int, e *goquery.Selection) {
			href := urls.Resolve(pageURL, e.AttrOr("href", ""))
			if href == "" || !onSite(href) {
				return
			}
			if collectCats {
				siteLinks++
			}
			href = urls.StripFragment(href)
			switch {
			case classifier.IsArticle(href):
				add(href, pageURL, urls.Date(href), extractors.NormalizeWS(e.Text()), false)
			case collectCats && urls.IsSection(href):
				// /Politics and /politics/ are one section.
				key := strings.ToLower(strings.TrimSuffix(href, "/"))
				if _, ok := catKeys[key]; !ok {
					catKeys[key] = struct{}{}
					cats[href] = struct{}{}
					order = append(order, href)
				}
			}
		})
	}
	scan(home, homeURL, true)
	s.Categories = sortedKeys(cats)

	// Sitemaps, as robots.txt lists them: news sitemaps date every recent
	// article, so they come first, and a site whose sitemaps already list
	// opts.Enough fresh articles is not crawled further.
	if opts.InputHTML == "" {
		for _, it := range s.sitemapItems(homeURL, onSite, classifier.IsArticle, opts) {
			add(urls.StripFragment(it.link), "sitemap", it.date, it.title, true)
		}
	}
	// Enough fresh links (of those this build would return) make the
	// section pages unnecessary. The feeds are still found on a site with
	// none known yet; a site with known feeds has them checked on their own
	// schedule, so they are not read again here.
	early := opts.Enough > 0 && !opts.backfill() && s.freshCount(found, opts) >= opts.Enough
	if early && len(opts.KnownFeeds) > 0 {
		for _, f := range opts.KnownFeeds {
			feeds[f] = struct{}{}
		}
		s.Feeds = sortedKeys(feeds)
		return s.finish(found, opts, homeURL)
	}

	if !opts.OnlyHomepage && !early {
		visit := order
		if opts.MaxCategories > 0 {
			// A capped crawl spends its visits on sections that can carry news.
			visit = slices.DeleteFunc(slices.Clone(order), func(c string) bool { return !newsSection(c) })
		}
		if opts.MaxCategories > 0 && len(visit) > opts.MaxCategories {
			visit = visit[:opts.MaxCategories] // the homepage's most prominent first
		}
		// A site whose first sections all fail (blocked, or gone) is not
		// asked for the rest, nor is one whose first sections list no
		// article it had not shown already: the yield budget of a site that
		// is not news, or whose sections repeat its homepage.
		var failed, worked, gained atomic.Int32
		parallel(s.cfg.MaxConcurrency, visit, func(cat string) {
			if worked.Load() == 0 && failed.Load() >= maxSectionFailures {
				return
			}
			if worked.Load() >= sectionProbe && gained.Load() == 0 {
				return
			}
			r, err := newFetcherFor(s.cfg, "section").fetch(cat)
			if err != nil {
				failed.Add(1)
				return
			}
			worked.Add(1)
			if doc, err := goquery.NewDocumentFromReader(strings.NewReader(r.HTML)); err == nil {
				mu.Lock()
				before := len(found)
				mu.Unlock()
				scan(doc, r.FinalURL, false)
				mu.Lock()
				gained.Add(int32(len(found) - before))
				mu.Unlock()
			}
		})
	}

	// Feeds: the declared ones, the known ones, and, for a site that
	// declares none and has none known, whatever answers at the usual
	// paths. Guessing on a site that declares its feeds mostly costs 404s.
	declared := len(feeds)
	for _, f := range opts.KnownFeeds {
		feeds[f] = struct{}{}
	}
	// Guessing is spent only on a site that showed articles, or on a
	// homepage too bare to show any (a page built by script): a site with
	// plenty of links and no article among them is not news.
	mu.Lock()
	looksNews := len(found) > 0 || siteLinks < bareHomepage
	mu.Unlock()
	guess := len(opts.KnownFeeds) == 0 && declared == 0 && looksNews
	if guess {
		for _, p := range guessedFeeds[0] {
			feeds[urls.Resolve(homeURL, p)] = struct{}{}
		}
	}
	var good []string
	read := func(f string) {
		items, ok := s.readFeed(f)
		if !ok {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		good = append(good, f)
		for _, it := range items {
			date := it.date
			if date.IsZero() {
				date = urls.Date(it.link)
			}
			add(urls.StripFragment(it.link), f, date, it.title, true)
		}
	}
	parallel(s.cfg.MaxConcurrency, sortedKeys(feeds), read)
	if guess && len(good) == 0 {
		// The blog paths, only when the usual ones gave nothing.
		var more []string
		for _, p := range guessedFeeds[1] {
			more = append(more, urls.Resolve(homeURL, p))
		}
		parallel(s.cfg.MaxConcurrency, more, read)
	}
	sort.Strings(good)
	s.Feeds = good
	return s.finish(found, opts, homeURL)
}

// freshCount is the number of links dated in the last two days that
// finish would keep (in the source's path when OnlyInPath, within MaxAge).
func (s *Source) freshCount(found map[string]*listing, opts BuildOptions) int {
	recent := time.Now().UTC().Add(-48 * time.Hour)
	if opts.MaxAge > 0 {
		recent = later(recent, time.Now().Add(-opts.MaxAge))
	}
	n := 0
	for u, l := range found {
		if opts.OnlyInPath && !inPath(u, s.URL) {
			continue
		}
		if !l.date.IsZero() && l.date.After(recent) {
			n++
		}
	}
	return n
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// finish turns the links found into the Source's Articles, freshest first.
func (s *Source) finish(found map[string]*listing, opts BuildOptions, homeURL string) error {
	list := make([]string, 0, len(found))
	cut := time.Time{}
	if opts.MaxAge > 0 {
		cut = time.Now().Add(-opts.MaxAge)
	}
	from, to := opts.window()
	for u, l := range found {
		if opts.OnlyInPath && !inPath(u, s.URL) {
			continue
		}
		if opts.backfill() {
			// Only stories dated inside the window; a URL's date is a
			// whole day, so it counts if the day overlaps.
			if l.date.IsZero() || !l.date.Before(to) || l.date.Before(from.Truncate(24*time.Hour)) {
				continue
			}
		} else if !cut.IsZero() && !l.date.IsZero() && l.date.Before(cut) {
			continue
		}
		list = append(list, u)
	}
	// Freshest first, so a limit keeps the news: links dated in the last two
	// days, newest first; then undated links in the order they were found
	// (homepage first); then older dated links.
	// URL dates are whole days: count from the start of the day.
	recent := time.Now().UTC().Add(-48 * time.Hour).Truncate(24 * time.Hour)
	tier := func(l *listing) int {
		switch {
		case !l.date.IsZero() && !l.date.Before(recent):
			return 0
		case l.date.IsZero():
			return 1
		}
		return 2
	}
	// A root URL redirected to a language edition (lemonde.fr to /en/,
	// for our Accept-Language): the root's own edition is what was asked
	// for, so its links come before the edition's within a tier.
	edition := languageEdition(s.URL, homeURL)
	other := func(u string) bool {
		if edition == "" {
			return false
		}
		p, err := url.Parse(u)
		return err == nil && strings.HasPrefix(strings.ToLower(p.Path), edition)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := found[list[i]], found[list[j]]
		if ta, tb := tier(a), tier(b); ta != tb {
			return ta < tb
		}
		if oa, ob := other(list[i]), other(list[j]); oa != ob {
			return ob
		}
		if !a.date.Equal(b.date) {
			return a.date.After(b.date)
		}
		return a.seq < b.seq
	})
	limit := opts.Limit
	if limit <= 0 {
		limit = 5000
	}
	if s.cfg.MemoizeArticles {
		list = memoize(s.cfg, s.Domain, list, limit)
	}
	if len(list) > limit {
		list = list[:limit]
	}

	s.Articles = make([]*Article, len(list))
	for i, u := range list {
		a := NewArticleWithConfig(u, s.cfg)
		a.SourceURL, a.Listed, a.ListedTitle = found[u].page, found[u].date, found[u].title
		s.Articles[i] = a
	}
	return nil
}

// languageEdition returns the language path ("/en/") a root site URL was
// redirected to, or "" when the URL is not a root or the redirect went
// elsewhere.
func languageEdition(siteURL, finalURL string) string {
	a, err1 := url.Parse(siteURL)
	b, err2 := url.Parse(finalURL)
	if err1 != nil || err2 != nil || strings.Trim(a.Path, "/") != "" || !strings.EqualFold(urls.Host(a.String()), urls.Host(b.String())) {
		return ""
	}
	seg, _, _ := strings.Cut(strings.Trim(strings.ToLower(b.Path), "/"), "/")
	if langSegment.MatchString(seg) {
		return "/" + seg + "/"
	}
	return ""
}

var langSegment = regexp.MustCompile(`^[a-z]{2}(-[a-z]{2})?$`)

// listing is where and when a Source found an article link.
type listing struct {
	page  string    // the page or feed it was on
	date  time.Time // its feed item's date, else its URL's; zero if unknown
	seq   int       // the order it was found in
	title string    // the feed's, sitemap's or link's title for it
	// feedTitle: title came from a feed or news sitemap, not link text.
	feedTitle bool
}

type feedItem struct {
	link  string
	date  time.Time
	title string
}

// readFeed downloads and parses one RSS/Atom feed, returning its items.
func (s *Source) readFeed(feedURL string) ([]feedItem, bool) {
	r, err := newFetcherFor(s.cfg, "feed").fetch(feedURL)
	if err != nil {
		return nil, false
	}
	feed, err := gofeed.NewParser().ParseString(r.HTML)
	if err != nil {
		return nil, false
	}
	var items []feedItem
	for _, item := range feed.Items {
		if item.Link != "" && strings.HasPrefix(item.Link, "http") {
			it := feedItem{link: item.Link, title: strings.TrimSpace(item.Title)}
			if item.PublishedParsed != nil {
				it.date = *item.PublishedParsed
			} else if item.UpdatedParsed != nil {
				it.date = *item.UpdatedParsed
			}
			items = append(items, it)
		}
	}
	return items, true
}

// DownloadArticles downloads every article concurrently (at most
// Config.MaxConcurrency at a time). Failures are recorded on each Article's
// DownloadState and DownloadError rather than returned.
func (s *Source) DownloadArticles() []*Article {
	parallel(s.cfg.MaxConcurrency, s.Articles, func(a *Article) { _ = a.Download() })
	return s.Articles
}

// ParseArticles parses every downloaded article, then keeps only those that
// pass IsValidBody, dropping duplicates (same title and text under different
// URLs).
func (s *Source) ParseArticles() {
	parallel(s.cfg.MaxConcurrency, s.Articles, func(a *Article) {
		if a.DownloadState == Success {
			_ = a.Parse()
		}
	})
	seen := map[string]struct{}{}
	// A new slice: callers may still hold the one DownloadArticles returned.
	kept := make([]*Article, 0, len(s.Articles))
	for _, a := range s.Articles {
		if !a.IsValidBody() {
			continue
		}
		fp := a.Fingerprint()
		if _, dup := seen[fp]; dup {
			continue
		}
		seen[fp] = struct{}{}
		kept = append(kept, a)
	}
	s.Articles = kept
}

// Size returns the number of articles.
func (s *Source) Size() int { return len(s.Articles) }

// ArticleURLs returns the URL of every article.
func (s *Source) ArticleURLs() []string {
	out := make([]string, len(s.Articles))
	for i, a := range s.Articles {
		out[i] = a.URL
	}
	return out
}

// ArticleList returns up to limit article URLs (all of them when limit <= 0).
func (s *Source) ArticleList(limit int) []string {
	all := s.ArticleURLs()
	if limit <= 0 || limit >= len(all) {
		return all
	}
	return all[:limit]
}

// CleanMemoCache forgets the article URLs remembered for this site, so the
// next Build returns all of them again.
func (s *Source) CleanMemoCache() error { return clearMemo(s.cfg, s.Domain) }

// MarshalJSON emits the site facts plus the categories, feeds, and article
// URLs.
func (s *Source) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		URL         string   `json:"url"`
		Domain      string   `json:"domain"`
		Brand       string   `json:"brand"`
		Description string   `json:"description"`
		Favicon     string   `json:"favicon"`
		LogoURL     string   `json:"logo_url"`
		Categories  []string `json:"categories"`
		Feeds       []string `json:"feeds"`
		Articles    []string `json:"articles"`
	}{s.URL, s.Domain, s.Brand, s.Description, s.Favicon, s.LogoURL,
		nonNil(s.Categories), nonNil(s.Feeds), s.ArticleURLs()})
}

// feedLinks returns the RSS/Atom feeds a page declares in <link rel=alternate>.
func feedLinks(doc *goquery.Document, pageURL string) []string {
	var out []string
	doc.Find(`link[rel="alternate"]`).Each(func(_ int, e *goquery.Selection) {
		typ := strings.ToLower(e.AttrOr("type", ""))
		if strings.Contains(typ, "rss") || strings.Contains(typ, "atom") || strings.Contains(typ, "xml") || strings.Contains(typ, "feed+json") {
			if href := urls.Resolve(pageURL, e.AttrOr("href", "")); href != "" && !mediaFeed(href, e.AttrOr("title", "")) {
				out = append(out, href)
			}
		}
	})
	// Links in the page that point at feeds (a footer's "RSS" link, say).
	n := 0
	doc.Find("a[href]").Each(func(_ int, e *goquery.Selection) {
		if n >= maxFeedAnchors {
			return
		}
		href := urls.Resolve(pageURL, e.AttrOr("href", ""))
		if href != "" && looksLikeFeed(href) && !mediaFeed(href, e.Text()) {
			out = append(out, urls.StripFragment(href))
			n++
		}
	})
	return out
}

// maxSectionFailures is how many of a site's sections may fail, with none
// working, before the rest are skipped.
const maxSectionFailures = 4

// sectionProbe is how many of a site's section pages are read before the
// rest are skipped when none of them listed a new article.
const sectionProbe = 3

// bareHomepage is the number of links to the site itself below which a
// homepage is taken as built by script: it may show no article and still
// have feeds worth guessing.
const bareHomepage = 15

// guessedFeeds are the paths tried for a site that declares no feed, in
// two tiers: the second (static-site generators' paths) only when the
// first finds nothing. Over 30 arena rounds on 12 news sites only the
// first tier ever answered.
var guessedFeeds = [2][]string{{"/rss", "/feed", "/feeds"}, {"/rss.xml", "/feed.xml", "/atom.xml", "/index.xml"}}

// maxFeedAnchors caps the feed-looking links taken from one page.
const maxFeedAnchors = 12

// feedPathRe matches the paths feeds are usually served at.
var feedPathRe = regexp.MustCompile(`(?i)(^|/)(rss|feeds?|atom)(/|\.xml$|\.rss$|$)|\.(rss|atom)$|/rss[^/]*\.xml$|[/_-](rss|feed|atom)\.xml$`)

// serviceSectionRe matches the sections of a news site that carry no
// news: the site's own pages (imprint, careers, help, subscriptions,
// shop) and its entertainment (TV, music, games, horoscopes).
var serviceSectionRe = regexp.MustCompile(`(?i)^/(about|about-?us|impressum|imprint|kontakt|contact|contact-?us|help|hilfe|faq|support|careers?|jobs|karriere|barrierefreiheit|accessibility|privacy|datenschutz|terms|legal|cookies?|subscribe|subscriptions?|abo|newsletters?|account|login|register|shop|store|advertise|advertising|music|tv|television|radio|listen|horoscopes?|tickets|events|torontostudios|independentproducers|games|spiele|quiz|ethics|corrections|diversity|standards|masthead|staff|contributors|transcripts|network|weather|lite|text-?only|amp)/?$`)

// editionSectionRe matches the sections that are another language's
// edition of the site (BBC's /mundo, /portuguese, /burmese): a crawl of the
// English site gains nothing from them.
var editionSectionRe = regexp.MustCompile(`(?i)^/(afrique|afaanoromoo|amharic|arabic|azeri|bengali|burmese|chinese|dari|gahuza|gujarati|hausa|hindi|igbo|indonesia|japanese|korean|kyrgyz|marathi|mundo|nepali|pashto|persian|pidgin|portuguese|brasil|punjabi|russian|serbian|sinhala|somali|swahili|tamil|telugu|thai|tigrinya|turkce|ukrainian|urdu|uzbek|vietnamese|yoruba|zhongwen)/?$`)

// newsSection reports whether the section at u can carry news stories,
// so is worth visiting: not media, nor the site's service pages.
func newsSection(u string) bool {
	p, err := url.Parse(u)
	if err != nil {
		return false
	}
	return !mediaFeed(u, "") && !serviceSectionRe.MatchString(p.Path) && !editionSectionRe.MatchString(p.Path)
}

// mediaRe matches the words that name a feed (or sitemap) of media
// rather than news stories: videos, podcasts, audio, photo galleries,
// puzzles and games.
var mediaRe = regexp.MustCompile(`(?i)(^|[^a-z])(videos?|podcasts?|audio|radio|galler(y|ies)|photos?|images?|pictures?|puzzles?|crosswords?|games?|quiz(zes)?|live-?tv)([^a-z]|$)`)

// mediaFeed reports whether the feed at u, titled title, carries media
// rather than news stories: its items would cost requests and give no
// articles.
func mediaFeed(u, title string) bool {
	if p, err := url.Parse(u); err == nil {
		u = p.Path + "?" + p.RawQuery
	}
	return mediaRe.MatchString(u) || mediaRe.MatchString(title)
}

// looksLikeFeed reports whether u's path looks like a feed's.
func looksLikeFeed(u string) bool {
	p, err := url.Parse(u)
	if err != nil || (p.Scheme != "http" && p.Scheme != "https") {
		return false
	}
	if strings.EqualFold(p.Query().Get("format"), "rss") || strings.EqualFold(p.Query().Get("feed"), "rss") {
		return true
	}
	return feedPathRe.MatchString(p.Path)
}

func firstMetaContent(doc *goquery.Document, names ...string) string {
	for _, n := range names {
		sel := doc.Find(`meta[property="` + n + `"], meta[name="` + n + `"]`).First()
		if v := strings.TrimSpace(sel.AttrOr("content", "")); v != "" {
			return v
		}
	}
	return ""
}

// siteIcons returns the homepage's favicon and its best logo-like image.
func siteIcons(doc *goquery.Document, pageURL string) (favicon, logo string) {
	if h := doc.Find(`link[rel~="icon"]`).First().AttrOr("href", ""); h != "" {
		favicon = urls.Resolve(pageURL, h)
	}
	for _, sel := range []string{`link[rel="apple-touch-icon"]`, `meta[property="og:logo"]`, `meta[itemprop="logo"]`} {
		e := doc.Find(sel).First()
		if v := e.AttrOr("href", e.AttrOr("content", "")); v != "" {
			return favicon, urls.Resolve(pageURL, v)
		}
	}
	doc.Find("img").EachWithBreak(func(_ int, e *goquery.Selection) bool {
		hint := strings.ToLower(e.AttrOr("class", "") + " " + e.AttrOr("id", "") + " " + e.AttrOr("alt", "") + " " + e.AttrOr("src", ""))
		if strings.Contains(hint, "logo") {
			if src := e.AttrOr("src", ""); src != "" {
				logo = urls.Resolve(pageURL, src)
				return false
			}
		}
		return true
	})
	return favicon, logo
}

// inPath reports whether article lives on base's host under base's path.
func inPath(article, base string) bool {
	a, err1 := url.Parse(article)
	b, err2 := url.Parse(base)
	if err1 != nil || err2 != nil || !urls.SameHost(article, base) {
		return false
	}
	dir := b.Path
	if ext := path.Ext(dir); ext == ".html" || ext == ".php" {
		dir = path.Dir(dir)
	}
	dir = strings.Trim(dir, "/")
	if dir == "" {
		return true
	}
	return strings.HasPrefix(strings.Trim(a.Path, "/")+"/", dir+"/")
}

// parallel runs fn over items with at most n goroutines.
func parallel[T any](n int, items []T, fn func(T)) {
	n = max(1, n)
	sem := make(chan struct{}, n)
	var wg sync.WaitGroup
	for _, it := range items {
		wg.Add(1)
		sem <- struct{}{}
		go func(it T) {
			defer func() { <-sem; wg.Done() }()
			fn(it)
		}(it)
	}
	wg.Wait()
}

func sortedKeys(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
