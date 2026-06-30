// SPDX-License-Identifier: MIT

package newspaper

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
)

// Article is the central type: it represents one web article and walks it
// through the pipeline. The three stages mirror newspaper3k and are meant to be
// called in order:
//
//	a := newspaper.NewArticle(url)
//	a.Download()  // network: URL → raw HTML
//	a.Parse()     // HTML → Title, Authors, Text, TopImage, …
//	a.NLP()       // Text → Keywords, Summary, Entities
//
// Build() runs all three. For offline use (tests, cached HTML), skip Download
// and call SetHTML before Parse.
//
// The struct's exported fields are the result of parsing; they are populated as
// each stage runs. Fields are JSON-tagged so the whole Article serialises
// cleanly (the raw HTML and internal DOM are excluded).
type Article struct {
	// URL is the address requested.
	URL string `json:"url"`

	// Metadata (filled by Parse).
	Title        string    `json:"title"`
	Authors      []string  `json:"authors"`
	PublishDate  time.Time `json:"publish_date"`
	Description  string    `json:"description"`
	MetaKeywords []string  `json:"meta_keywords"`
	Language     string    `json:"language"`
	CanonicalURL string    `json:"canonical_url"`
	Favicon      string    `json:"favicon"`
	SiteName     string    `json:"site_name"`
	Tags         []string  `json:"tags"`

	// Body and media (filled by Parse).
	Text     string   `json:"text"`
	TopImage string   `json:"top_image"`
	Images   []string `json:"images"`
	Movies   []string `json:"movies"`

	// NLP results (filled by NLP).
	Keywords []string `json:"keywords"`
	Summary  string   `json:"summary"`
	Entities []Entity `json:"entities"`

	// HTML is the downloaded markup, kept for re-parsing but excluded from JSON.
	HTML string `json:"-"`

	cfg          *Config
	finalURL     string
	doc          *goquery.Document
	topNode      *goquery.Selection
	isDownloaded bool
	isParsed     bool
}

// NewArticle creates an Article for url using the default configuration.
func NewArticle(url string) *Article {
	return NewArticleWithConfig(url, DefaultConfig())
}

// NewArticleWithConfig creates an Article with a custom configuration. A nil cfg
// uses the defaults.
func NewArticleWithConfig(url string, cfg *Config) *Article {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	return &Article{URL: url, cfg: cfg}
}

// Download fetches the page via the configured Downloader and stores its HTML.
func (a *Article) Download() error {
	html, finalURL, err := a.cfg.downloader().Download(a.URL)
	if err != nil {
		return err
	}
	a.HTML = html
	a.finalURL = finalURL
	a.isDownloaded = true
	return nil
}

// SetHTML supplies HTML directly, bypassing the network. Use it to parse cached
// or fixture markup. The article's URL (if set) is used to resolve relative
// links.
func (a *Article) SetHTML(html string) {
	a.HTML = html
	if a.finalURL == "" {
		a.finalURL = a.URL
	}
	a.isDownloaded = true
}

// Parse turns the downloaded HTML into structured fields: metadata, body text,
// and media. Call Download or SetHTML first.
func (a *Article) Parse() error {
	if !a.isDownloaded {
		return errors.New("newspaper: Parse called before Download/SetHTML")
	}

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(a.HTML))
	if err != nil {
		return fmt.Errorf("newspaper: parse HTML: %w", err)
	}
	a.doc = doc

	pageURL := a.finalURL
	if pageURL == "" {
		pageURL = a.URL
	}

	// Metadata first — it also yields the page language we feed to extraction.
	md := a.cfg.metadataExtractor().Extract(doc, pageURL)
	a.Title = md.Title
	a.Authors = md.Authors
	a.PublishDate = md.PublishDate
	a.Description = md.Description
	a.MetaKeywords = md.MetaKeywords
	a.CanonicalURL = md.Canonical
	a.Favicon = md.Favicon
	a.SiteName = md.SiteName
	a.Tags = md.Tags

	// Resolve the working language: explicit config wins, then the page's own
	// declaration, then English.
	a.Language = a.cfg.Language
	if a.Language == "" {
		a.Language = md.Language
	}
	if a.Language == "" {
		a.Language = "en"
	}

	// Body text.
	content, err := a.cfg.contentExtractor().Extract(doc, a.Language, a.cfg)
	if err != nil {
		return fmt.Errorf("newspaper: extract content: %w", err)
	}
	a.Text = content.Text
	a.topNode = content.TopNode

	// Media.
	if a.cfg.FetchImages {
		media := a.cfg.mediaExtractor().Extract(doc, a.topNode, pageURL)
		a.TopImage = media.TopImage
		a.Images = media.Images
		a.Movies = media.Movies
	}

	a.isParsed = true
	return nil
}

// NLP derives keywords, an extractive summary, and named entities from the
// parsed text. Call Parse first.
func (a *Article) NLP() error {
	if !a.isParsed {
		return errors.New("newspaper: NLP called before Parse")
	}
	a.Keywords = a.cfg.keyworder().Keywords(a.Title, a.Text, a.Language, a.cfg.MaxKeywords)
	a.Summary = a.cfg.summarizer().Summarize(a.Title, a.Text, a.Language, a.cfg.SummarySentences)
	a.Entities = a.cfg.entityRecognizer().Entities(a.Text, a.Language)
	return nil
}

// Build runs the full pipeline: Download, Parse, then NLP.
func (a *Article) Build() error {
	if err := a.Download(); err != nil {
		return err
	}
	if err := a.Parse(); err != nil {
		return err
	}
	return a.NLP()
}

// Config returns the article's configuration, allowing callers to inspect or
// adjust it before running stages.
func (a *Article) Config() *Config { return a.cfg }
