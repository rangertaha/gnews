// SPDX-License-Identifier: MIT

package newspaper

import (
	"time"

	"github.com/PuerkitoBio/goquery"
)

// This file defines the library's extension seams. Every stage of the pipeline
// is an interface; each is held on Config and defaults to a built-in
// implementation when left nil. Implement any of these with your own type and
// assign it to the matching Config field to swap that stage out; nothing else
// has to change.
//
// All interfaces use only exported types (goquery, Config, time, strings) so
// they are implementable from outside the module. The built-in implementations
// are thin adapters over the pure functions in internal/.

// Downloader fetches raw HTML for a URL. The default is a Colly-backed client
// (network.go). Override Config.Downloader to read from a cache, local
// fixtures, or a headless browser.
type Downloader interface {
	// Download returns the page HTML and the final URL after redirects.
	Download(rawURL string) (html, finalURL string, err error)
}

// ContentResult is the output of a ContentExtractor: the article body text and,
// when available, the DOM subtree it was taken from (used to locate the top
// image within the body).
type ContentResult struct {
	Text    string
	TopNode *goquery.Selection
}

// ContentExtractor finds the article body within a parsed document. Two
// built-ins ship: the newspaper3k-faithful density heuristic and a train-free
// HMM (see Config.Extractor). Assign Config.ContentExtractor to supply a custom
// one, e.g. a trained CRF. lang is the resolved ISO-639-1 language code.
type ContentExtractor interface {
	// Name identifies the strategy (e.g. "density", "hmm").
	Name() string
	// Extract returns the article body for doc.
	Extract(doc *goquery.Document, lang string, cfg *Config) (ContentResult, error)
}

// Metadata is the structured, non-body information about an article.
type Metadata struct {
	Title        string
	Authors      []string
	PublishDate  time.Time
	Description  string
	MetaKeywords []string // publisher-declared <meta name="keywords">
	Language     string
	Canonical    string
	Favicon      string
	SiteName     string
	Publisher    string   // JSON-LD publisher.name, else og:site_name, else the domain
	OrgAuthors   []string // bylines naming an organisation
	Tags         []string
	MetaImage    string            // og:image / twitter:image
	Type         string            // og:type, e.g. "article"
	Typed        bool              // declared an article: og:type article or a JSON-LD Article
	Data         map[string]string // every named <meta> tag
}

// MetadataExtractor recovers structured fields from the document. pageURL is the
// final (post-redirect) URL, used to resolve relative links to absolute ones.
type MetadataExtractor interface {
	Extract(doc *goquery.Document, pageURL string) Metadata
}

// MediaResult holds discovered media URLs (already resolved to absolute form).
type MediaResult struct {
	TopImage string
	Images   []string
	Movies   []string
}

// MediaExtractor finds the lead image and other media. body is the extracted
// article subtree (may be nil) and lets the extractor prefer in-article images.
type MediaExtractor interface {
	Extract(doc *goquery.Document, body *goquery.Selection, pageURL string) MediaResult
}

// Keyworder ranks the most significant (non-stopword) terms in the text.
type Keyworder interface {
	Keywords(title, text, lang string, max int) []string
}

// KeywordScorer may additionally be implemented by a Keyworder to report the
// score of each keyword. Article.KeywordScores is filled from it when present.
type KeywordScorer interface {
	KeywordScores(title, text, lang string, max int) map[string]float64
}

// Summarizer produces an extractive summary (a selection of the text's own
// sentences) of at most the requested number of sentences.
type Summarizer interface {
	Summarize(title, text, lang string, sentences int) string
}

// Entity is a named entity with a coarse type and how often it occurred.
type Entity struct {
	Text  string `json:"text"`
	Type  string `json:"type"` // PERSON, ORG, LOCATION, or MISC
	Count int    `json:"count"`
	// Role is "author" for a byline, "publisher" for who published the
	// article, and empty for a name the text mentions.
	Role string `json:"role,omitempty"`
}

// EntityRecognizer extracts named entities (people, organizations, places) from
// the text. The default is a heuristic, train-free recognizer.
type EntityRecognizer interface {
	Entities(text, lang string) []Entity
}

// Topic is one latent topic: its top terms, highest-weight first, with weights.
type Topic struct {
	Words   []string  `json:"words"`
	Weights []float64 `json:"weights"`
}

// TopicModeler discovers latent topics across a corpus of documents (LDA). It is
// a corpus-level operation: a single article carries no topic structure, so this
// runs over a collection (e.g. a Source crawl).
type TopicModeler interface {
	Topics(docs []string, lang string, k int) []Topic
}

// URLClassifier decides whether a discovered link points at an article (vs. a
// section, tag, or pagination page). Used while crawling a Source.
type URLClassifier interface {
	IsArticle(rawURL string) bool
}
