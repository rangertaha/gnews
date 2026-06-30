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

	// UserAgent is sent on every HTTP request. Many news sites serve different
	// (or no) markup to clients that look like bots, so we default to a
	// realistic desktop browser string.
	UserAgent string

	// RequestTimeout bounds a single HTTP fetch end-to-end.
	RequestTimeout time.Duration

	// MaxBytes caps how much of a response body we read. Article pages are
	// small; this protects against accidentally downloading a huge file.
	MaxBytes int64

	// Headers are extra request headers merged into every fetch.
	Headers map[string]string

	// IgnoreRobotsTxt disables robots.txt compliance during crawling. It
	// defaults to false (we respect robots.txt). Set true only for sites you
	// own or are authorised to crawl.
	IgnoreRobotsTxt bool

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

	// --- Swappable components (the extension seams) -------------------------
	//
	// Each is optional: leave it nil to use the built-in default. See
	// interfaces.go and docs/extending.md.

	// Extractor selects which built-in body extractor to use when
	// ContentExtractor is nil. Defaults to ExtractorDensity.
	Extractor ExtractorKind

	Downloader        Downloader        // default: Colly-backed fetcher
	ContentExtractor  ContentExtractor  // default: per Extractor (density/hmm)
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
)

// DefaultConfig returns sensible defaults. Copy and tweak:
//
//	cfg := newspaper.DefaultConfig()
//	cfg.Language = "es"
//	a := newspaper.NewArticleWithConfig(url, cfg)
func DefaultConfig() *Config {
	return &Config{
		UserAgent: "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 " +
			"(KHTML, like Gecko) Chrome/124.0 Safari/537.36",
		RequestTimeout:    20 * time.Second,
		MaxBytes:          15 << 20, // 15 MiB
		Headers:           map[string]string{},
		Language:          "", // auto-detect, fall back to English
		MinWordCount:      30,
		MinSentenceLength: 3,
		MaxKeywords:       10,
		SummarySentences:  5,
		MaxConcurrency:    10,
		FetchImages:       true,
	}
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

func (c *Config) downloader() Downloader {
	if c.Downloader != nil {
		return c.Downloader
	}
	return newFetcher(c)
}

func (c *Config) contentExtractor() ContentExtractor {
	if c.ContentExtractor != nil {
		return c.ContentExtractor
	}
	if c.Extractor == ExtractorHMM {
		return hmmStrategy{}
	}
	return densityStrategy{}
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
