// SPDX-License-Identifier: MIT

package newspaper

import "time"

// Config holds every tunable knob for the download → parse → NLP pipeline.
//
// In newspaper3k this is the `Configuration` object. We bundle the settings in
// one struct (instead of scattering function arguments) so that an Article and
// a Source can share identical behaviour, and so callers can tweak one field
// without re-specifying the rest. Use DefaultConfig() and then override.
type Config struct {
	// --- Networking ---------------------------------------------------------

	// UserAgent is sent on every HTTP request. The default, UserAgentRandom,
	// sends a current desktop browser's User-Agent, one per host
	// (BrowserUserAgents). UserAgentNamed sends the library's own
	// ("newspaper-go/<version> (+https://github.com/rangertaha/newspaper)");
	// any other value is sent as given. robots.txt is fetched with, and its
	// rules looked up under, the same User-Agent as the pages.
	UserAgent string

	// RequestTimeout bounds a single HTTP fetch end-to-end.
	RequestTimeout time.Duration

	// MaxBytes caps how much of a response body we read. Article pages are
	// small; this protects against accidentally downloading a huge file.
	MaxBytes int64

	// SkipNonArticles stops an article's download after its <head> when
	// the page's og:type says it is not an article (a section page, a
	// profile, a radio station...), returning ErrNotArticleHead: the rest
	// of the page is not downloaded. Pages saying nothing are kept.
	SkipNonArticles bool
	// MaxArticleAge, when set, does the same for an article the head says
	// was published longer ago. Updated stories keep their first date, so
	// it drops a few current ones too.
	MaxArticleAge time.Duration

	// Headers are extra request headers merged into every fetch.
	Headers map[string]string

	// Throttle, when set, limits concurrent requests and the request rate
	// per host for the default fetcher. Clones share it.
	Throttle *HostThrottle

	// OnFetch, when set, is called after every page fetch with what was
	// fetched and how it went: for metrics and tracing. It is called from
	// the fetching goroutine and must not block.
	OnFetch func(FetchEvent)

	// IgnoreRobotsTxt turns off robots.txt rules while crawling: Source
	// builds and the articles they discover. It defaults to true: robots.txt
	// is read only for the sitemaps it lists, which Source builds use to find
	// articles. Set it to false to obey the rules: in the EU, for one,
	// robots.txt is a machine-readable opt-out from text and data mining
	// (Directive 2019/790, article 4), and you are responsible for honouring
	// it where it applies. An Article you create for a URL yourself is a
	// single request, not a crawl, and is fetched regardless.
	IgnoreRobotsTxt bool

	// Proxy routes every request through an HTTP(S) or SOCKS5 proxy, e.g.
	// "http://10.10.1.1:8080". Empty means a direct connection (or whatever
	// HTTP_PROXY/HTTPS_PROXY say).
	Proxy string

	// Cookies are sent with every request as a Cookie header.
	Cookies map[string]string

	// InsecureSkipVerify disables TLS certificate verification. Only for
	// testing or sites with broken certificates you trust anyway.
	InsecureSkipVerify bool

	// FollowMetaRefresh follows one <meta http-equiv="refresh"> redirect after
	// downloading a page.
	FollowMetaRefresh bool

	// HTTPSuccessOnly makes a response with status >= 400 a download error.
	// When false the error page's HTML is kept and parsed.
	HTTPSuccessOnly bool

	// AllowBinaryContent accepts responses that are not text (PDFs, images,
	// archives). By default they fail the download with ErrBinaryContent.
	AllowBinaryContent bool

	// --- Language / extraction ---------------------------------------------

	// Language is an ISO-639-1 code ("en", "es", "de", …). It selects the
	// stopword set, which in turn drives BOTH content extraction (text-density
	// scoring) and NLP (keyword filtering). Empty means "auto-detect from the
	// page's lang attribute / meta tags, falling back to English."
	Language string

	// MinWordCount is the minimum number of words a block of text must have to
	// be considered part of the article body. Filters out one-line cruft.
	MinWordCount int

	// MinSentenceLength (in words) below which a "sentence" is treated as a
	// caption/label rather than prose during cleaning.
	MinSentenceLength int

	// MinBodyWords and MinBodySentences are the thresholds Article.IsValidBody
	// (and therefore Source.ParseArticles) uses to drop pages that are too short
	// to be articles.
	MinBodyWords     int
	MinBodySentences int
	// MinTypedBodyWords is the fewer words enough for a page that declares
	// itself an article (og:type article, a JSON-LD Article): short news
	// and briefs (default 80; 0 holds them to MinBodyWords).
	MinTypedBodyWords int

	// Truncation limits applied by Parse and NLP. Zero means no limit.
	MaxTitle   int // characters of Title
	MaxText    int // characters of Text
	MaxAuthors int // entries in Authors
	MaxSummary int // characters of Summary

	// CleanArticleHTML strips ArticleHTML down to a small set of structural
	// tags (p, a, lists, headings, emphasis, …). When false ArticleHTML is the
	// top node's markup as found on the page.
	CleanArticleHTML bool

	// --- NLP -----------------------------------------------------------------

	// MaxKeywords is how many keywords NLP() keeps.
	MaxKeywords int

	// SummarySentences is how many sentences the extractive summary keeps.
	SummarySentences int

	// --- Source crawling -----------------------------------------------------

	// MaxConcurrency caps parallel downloads when crawling a Source.
	MaxConcurrency int

	// FetchImages toggles whether Parse() bothers locating the top image.
	FetchImages bool

	// MemoizeArticles remembers the article URLs each Source has returned, so
	// that a later Build of the same site returns only new ones. The memo lives
	// under CacheDir.
	MemoizeArticles bool

	// MaxFileMemo caps the URLs remembered per domain.
	MaxFileMemo int

	// CacheDir is where memoized URLs are kept. Empty means
	// os.UserCacheDir()/newspaper.
	CacheDir string

	// HTTPCache keeps fetched pages on disk (nil or false: off), serves a
	// page again while it is fresh, and revalidates it with If-None-Match
	// and If-Modified-Since once stale. DefaultConfig turns it on.
	HTTPCache *bool
	// HTTPCacheDir is where pages are cached; empty means CacheDir/http.
	HTTPCacheDir string
	// HTTPCacheMinTTL is how long a page stays fresh when its
	// Cache-Control max-age says less (or nothing); 0 revalidates every time.
	HTTPCacheMinTTL time.Duration
	// HTTPCacheMaxTTL caps how long a page stays fresh (0: no cap). A 404
	// or 410 is kept for six hours regardless.
	HTTPCacheMaxTTL time.Duration

	// --- Swappable components (the extension seams) -------------------------
	//
	// Each is optional: leave it nil to use the built-in default. See
	// interfaces.go and docs/extending.md.

	// Extractor selects which built-in body extractor to use when
	// ContentExtractor is nil. Defaults to ExtractorLearned.
	Extractor ExtractorKind

	Downloader        Downloader        // default: Colly-backed fetcher
	ContentExtractor  ContentExtractor  // default: per Extractor (learned/density/hmm)
	MetadataExtractor MetadataExtractor // default: priority-ladder extractor
	MediaExtractor    MediaExtractor    // default: og:image + largest-in-body
	Keyworder         Keyworder         // default: frequency + title bonus
	Summarizer        Summarizer        // default: Luhn-style sentence scoring
	EntityRecognizer  EntityRecognizer  // default: heuristic proper-noun NER
	TopicModeler      TopicModeler      // default: collapsed-Gibbs LDA
	URLClassifier     URLClassifier     // default: URL-shape heuristic
}

// ExtractorKind names a built-in content-extraction strategy.
type ExtractorKind string

const (
	// ExtractorDensity is the newspaper3k-faithful stopword-density heuristic.
	ExtractorDensity ExtractorKind = "density"
	// ExtractorHMM is the train-free HMM extractor (Viterbi over the block
	// sequence) that adds a contiguity prior the density heuristic lacks.
	ExtractorHMM ExtractorKind = "hmm"
	// ExtractorLearned is the density heuristic plus the blocks a trained
	// body model is sure it missed (the default).
	ExtractorLearned ExtractorKind = "learned"
)

// DefaultConfig returns sensible defaults. Copy and tweak:
//
//	cfg := newspaper.DefaultConfig()
//	cfg.Language = "es"
//	a := newspaper.NewArticleWithConfig(url, cfg)
func DefaultConfig() *Config {
	return &Config{
		UserAgent:         UserAgentRandom,
		IgnoreRobotsTxt:   true,
		RequestTimeout:    20 * time.Second,
		MaxBytes:          15 << 20, // 15 MiB
		HTTPCache:         new(true),
		HTTPCacheMaxTTL:   time.Hour,
		Headers:           map[string]string{},
		Language:          "", // auto-detect, fall back to English
		MinWordCount:      30,
		MinSentenceLength: 3,
		MinBodyWords:      300,
		MinTypedBodyWords: 80,
		MinBodySentences:  7,
		MaxTitle:          200,
		MaxText:           100000,
		MaxAuthors:        10,
		MaxSummary:        5000,
		CleanArticleHTML:  true,
		HTTPSuccessOnly:   true,
		MaxKeywords:       10,
		SummarySentences:  5,
		MaxConcurrency:    10,
		FetchImages:       true,
		MemoizeArticles:   true,
		MaxFileMemo:       20000,
	}
}

// Clone returns a copy of c whose maps can be changed without affecting c.
func (c *Config) Clone() *Config {
	cp := *c
	cp.Headers = cloneMap(c.Headers)
	cp.Cookies = cloneMap(c.Cookies)
	if c.HTTPCache != nil {
		cp.HTTPCache = new(*c.HTTPCache)
	}
	return &cp
}

func cloneMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// LanguageOrDefault returns the configured language, or "en" when unset.
// Extraction always needs *some* stopword set to score against.
func (c *Config) LanguageOrDefault() string {
	if c.Language == "" {
		return "en"
	}
	return c.Language
}

// The methods below resolve each pluggable component, returning the caller's
// override when set or the built-in default otherwise. The pipeline always goes
// through these so a nil Config field transparently means "use the default".

func (c *Config) contentExtractor() ContentExtractor {
	if c.ContentExtractor != nil {
		return c.ContentExtractor
	}
	switch c.Extractor {
	case ExtractorHMM:
		return hmmStrategy{}
	case ExtractorDensity:
		return densityStrategy{}
	}
	return learnedStrategy{}
}

func (c *Config) metadataExtractor() MetadataExtractor {
	if c.MetadataExtractor != nil {
		return c.MetadataExtractor
	}
	return defaultMetadataExtractor{}
}

func (c *Config) mediaExtractor() MediaExtractor {
	if c.MediaExtractor != nil {
		return c.MediaExtractor
	}
	return defaultMediaExtractor{}
}

func (c *Config) keyworder() Keyworder {
	if c.Keyworder != nil {
		return c.Keyworder
	}
	return defaultKeyworder{}
}

func (c *Config) summarizer() Summarizer {
	if c.Summarizer != nil {
		return c.Summarizer
	}
	return defaultSummarizer{}
}

func (c *Config) entityRecognizer() EntityRecognizer {
	if c.EntityRecognizer != nil {
		return c.EntityRecognizer
	}
	return defaultEntityRecognizer{}
}

func (c *Config) topicModeler() TopicModeler {
	if c.TopicModeler != nil {
		return c.TopicModeler
	}
	return defaultTopicModeler{}
}

func (c *Config) urlClassifier() URLClassifier {
	if c.URLClassifier != nil {
		return c.URLClassifier
	}
	return defaultURLClassifier{}
}
