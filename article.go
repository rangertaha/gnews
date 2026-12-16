// SPDX-License-Identifier: MIT

package newspaper

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"
	"github.com/antchfx/htmlquery"

	"github.com/rangertaha/newspaper/internal/extractors"
	"github.com/rangertaha/newspaper/internal/nlp"
	"github.com/rangertaha/newspaper/internal/stopwords"
	"github.com/rangertaha/newspaper/internal/urls"
)

// DownloadState records how an Article's download went.
type DownloadState int

const (
	// NotStarted means Download (or SetHTML) has not run yet.
	NotStarted DownloadState = iota
	// Success means HTML is available.
	Success
	// Failed means the last Download attempt failed; see DownloadError.
	Failed
)

func (s DownloadState) String() string {
	switch s {
	case Success:
		return "success"
	case Failed:
		return "failed"
	default:
		return "not_started"
	}
}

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
// each stage runs. An Article marshals to the same JSON object newspaper4k's
// Article.to_json produces (see MarshalJSON).
type Article struct {
	// URL is the address of the article. It changes when a read-more link is
	// followed.
	URL string
	// OriginalURL is the URL the Article was created with.
	OriginalURL string
	// SourceURL is the site or section page the article was found on, when it
	// came from a Source.
	SourceURL string
	// Listed is when the Source's feed dated the article, else the date in
	// its URL; zero if neither says.
	Listed time.Time
	// ListedTitle is the title the Source saw the link under before
	// downloading it: the feed item's or news sitemap's title, else the
	// link's text. Empty if none.
	ListedTitle string
	// ReadMoreLink is an XPath expression selecting a "read more" link. When
	// set, Download follows the first match and parses that page instead.
	// Use it for sites whose article URL shows only a teaser.
	ReadMoreLink string

	// Metadata (filled by Parse).
	Title        string
	Authors      []string
	PublishDate  time.Time // zero when unknown
	Description  string
	MetaKeywords []string
	Language     string // language used for extraction and NLP
	MetaLang     string // language the page declares, if any
	CanonicalURL string
	Favicon      string
	SiteName     string
	Publisher    string   // JSON-LD publisher.name, else og:site_name, else the domain
	OrgAuthors   []string // bylines naming an organisation (a wire agency, a desk)
	Tags         []string
	MetaImg      string            // og:image / twitter:image
	MetaData     map[string]string // every named <meta> tag
	// Paywalled is set when the page declares it is not free to read
	// (schema.org isAccessibleForFree: false): Text is then usually only
	// the lead shown before the paywall.
	Paywalled bool

	// Body and media (filled by Parse).
	Text        string
	ArticleHTML string // the body as HTML (cleaned when Config.CleanArticleHTML)
	TopImage    string
	Images      []string
	Movies      []string

	// NLP results (filled by NLP).
	Keywords      []string
	KeywordScores map[string]float64
	Summary       string
	Entities      []Entity

	// HTML is the downloaded markup.
	HTML string

	// Download bookkeeping.
	DownloadState DownloadState
	DownloadError string   // message of the last failed Download
	History       []string // redirect chain that led to URL

	cfg      *Config
	finalURL string
	doc      *goquery.Document
	topNode  *goquery.Selection
	metaType string
	typed    bool // declared an article by og:type or JSON-LD
	isParsed bool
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
	return &Article{URL: url, OriginalURL: url, cfg: cfg}
}

// Download fetches the page via the configured Downloader and stores its HTML.
// If ReadMoreLink is set, the first link it selects is followed and that page
// replaces the original.
func (a *Article) Download() error {
	html, finalURL, history, err := a.fetch(a.URL)
	if err != nil {
		a.DownloadState = Failed
		a.DownloadError = err.Error()
		a.isParsed = false
		return err
	}
	html = toUTF8(html)
	a.HTML, a.finalURL, a.History = html, finalURL, history

	if a.ReadMoreLink != "" {
		if next := readMoreURL(html, a.ReadMoreLink, finalURL); next != "" && canFollow(finalURL, next) {
			// A broken read-more link keeps the teaser rather than failing.
			if h, f, hist, err := a.fetch(next); err == nil {
				a.HTML, a.finalURL, a.URL = toUTF8(h), f, next
				a.History = append(a.History, hist...)
			}
		}
	}

	a.DownloadState = Success
	a.DownloadError = ""
	a.isParsed = false
	return nil
}

// fetch downloads one URL, keeping the redirect history when the default
// downloader is in use.
func (a *Article) fetch(rawURL string) (html, finalURL string, history []string, err error) {
	if a.cfg.Downloader == nil {
		cfg := a.cfg
		if a.SourceURL == "" && !cfg.IgnoreRobotsTxt {
			// Requested directly, not discovered by a crawl: robots.txt
			// does not apply (see Config.IgnoreRobotsTxt).
			cfg = cfg.Clone()
			cfg.IgnoreRobotsTxt = true
		}
		r, err := newFetcherFor(cfg, "article").fetch(rawURL)
		if err != nil {
			return "", "", nil, err
		}
		return r.HTML, r.FinalURL, r.History, nil
	}
	html, finalURL, err = a.cfg.Downloader.Download(rawURL)
	return html, finalURL, nil, err
}

// readMoreURL evaluates xpath against html and returns the first matching
// element's href, resolved against base.
func readMoreURL(html, xpath, base string) string {
	doc, err := htmlquery.Parse(strings.NewReader(html))
	if err != nil {
		return ""
	}
	nodes, err := htmlquery.QueryAll(doc, xpath)
	if err != nil {
		return ""
	}
	for _, n := range nodes {
		if href := htmlquery.SelectAttr(n, "href"); href != "" {
			return urls.Resolve(base, href)
		}
	}
	return ""
}

// SetHTML supplies HTML directly, bypassing the network. Use it to parse cached
// or fixture markup. The article's URL (if set) is used to resolve relative
// links.
func (a *Article) SetHTML(html string) {
	a.HTML = toUTF8(html)
	if a.finalURL == "" {
		a.finalURL = a.URL
	}
	a.DownloadState = Success
	a.isParsed = false
}

// Parse turns the downloaded HTML into structured fields: metadata, body text,
// and media. Call Download or SetHTML first.
func (a *Article) Parse() error {
	if a.DownloadState != Success {
		return errors.New("newspaper: Parse called before a successful Download/SetHTML")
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

	// Metadata first, since it also yields the page language we feed to extraction.
	md := a.cfg.metadataExtractor().Extract(doc, pageURL)
	a.Title = truncate(md.Title, a.cfg.MaxTitle)
	a.Authors = md.Authors
	if a.cfg.MaxAuthors > 0 && len(a.Authors) > a.cfg.MaxAuthors {
		a.Authors = a.Authors[:a.cfg.MaxAuthors]
	}
	a.PublishDate = md.PublishDate
	a.Description = md.Description
	a.MetaKeywords = md.MetaKeywords
	a.CanonicalURL = md.Canonical
	a.Favicon = md.Favicon
	a.SiteName = md.SiteName
	a.Publisher = md.Publisher
	a.OrgAuthors = md.OrgAuthors
	a.Tags = md.Tags
	a.MetaImg = md.MetaImage
	a.MetaData = md.Data
	a.MetaLang = md.Language
	a.metaType = md.Type
	a.typed = md.Typed
	a.Paywalled = extractors.Paywalled(doc)

	// Resolve the working language: explicit config wins, then the page's own
	// declaration, then English.
	a.Language = a.cfg.Language
	if a.Language == "" {
		a.Language = md.Language
	}
	if a.Language == "" {
		// Undeclared: guess from the paragraphs, so a French page is not
		// scored against English stopwords (which would find no article).
		a.Language = stopwords.Detect(doc.Find("p").Text())
	}
	if a.Language == "" {
		a.Language = "en"
	}

	// Body text.
	content, err := a.cfg.contentExtractor().Extract(doc, a.Language, a.cfg)
	if err != nil {
		return fmt.Errorf("newspaper: extract content: %w", err)
	}
	a.Text = truncate(trimTailMatter(trimHeadMatter(content.Text, a.Title, a.Authors)), a.cfg.MaxText)
	a.topNode = content.TopNode
	if a.topNode != nil && a.topNode.Length() > 0 {
		a.ArticleHTML = extractors.ArticleHTML(a.topNode, pageURL, a.cfg.CleanArticleHTML)
	} else {
		a.ArticleHTML = extractors.ParagraphsHTML(a.Text)
	}

	// Media.
	a.TopImage, a.Images, a.Movies = "", nil, nil
	if a.cfg.FetchImages {
		media := a.cfg.mediaExtractor().Extract(doc, a.topNode, pageURL)
		a.TopImage = media.TopImage
		a.Images = media.Images
		a.Movies = media.Movies
	} else {
		a.TopImage = a.MetaImg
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
	kw := a.cfg.keyworder()
	a.Keywords = kw.Keywords(a.Title, a.Text, a.Language, a.cfg.MaxKeywords)
	a.KeywordScores = nil
	if ks, ok := kw.(KeywordScorer); ok {
		a.KeywordScores = ks.KeywordScores(a.Title, a.Text, a.Language, a.cfg.MaxKeywords)
	}
	a.Summary = truncate(a.cfg.summarizer().Summarize(a.Title, a.Text, a.Language, a.cfg.SummarySentences), a.cfg.MaxSummary)
	pub := a.Publisher
	if pub == strings.TrimPrefix(urls.Host(a.URL), "www.") { // only the domain: not a name to record
		pub = ""
	}
	a.Entities = WithBylines(a.cfg.entityRecognizer().Entities(a.Text, a.Language), a.Authors, a.OrgAuthors, pub)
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

// ErrNoContent is returned by HasContent's callers when a parsed page has
// neither a title nor any text, typically a JavaScript-only page or a bot
// check served instead of the article.
var ErrNoContent = errors.New("newspaper: no article content found (the page may need JavaScript, or the site served a bot check)")

// HasContent reports whether parsing found a title or some text.
func (a *Article) HasContent() bool {
	return strings.TrimSpace(a.Title) != "" || strings.TrimSpace(a.Text) != ""
}

// IsParsed reports whether Parse has completed since the last download.
func (a *Article) IsParsed() bool { return a.isParsed }

// IsValidURL reports whether the URL has the shape of a news article (a date in
// the path, a long slug, or a numeric story id) rather than a section, tag, or
// utility page.
func (a *Article) IsValidURL() bool { return a.cfg.urlClassifier().IsArticle(a.URL) }

// IsMediaNews reports whether the URL points at media-centred content (video,
// gallery, slideshow, …), which is allowed to have little text.
func (a *Article) IsMediaNews() bool {
	for _, s := range []string{"/video", "/slide", "/gallery", "/powerpoint", "/fashion", "/glamour", "/cloth"} {
		if strings.Contains(a.URL, s) {
			return true
		}
	}
	return false
}

// IsValidBody reports whether the parsed article is substantial enough to be a
// real article: a page declaring itself an article (og:type or a JSON-LD
// Article) with a two-word title and Config.MinTypedBodyWords words, or
// else a two-word title, at least Config.MinBodyWords words and
// Config.MinBodySentences sentences. Media pages (IsMediaNews) may have no text.
func (a *Article) IsValidBody() bool {
	if !a.isParsed {
		return false
	}
	words := len(strings.Fields(a.Text))
	if a.metaType == "article" && words > a.cfg.MinBodyWords {
		return true
	}
	// A page declaring itself an article (og:type, JSON-LD) needs fewer
	// words: short news and briefs are articles.
	if a.typed && a.cfg.MinTypedBodyWords > 0 && words >= a.cfg.MinTypedBodyWords && len(strings.Fields(a.Title)) >= 2 {
		return true
	}
	if a.Text == "" && !a.IsMediaNews() {
		return false
	}
	if len(strings.Fields(a.Title)) < 2 {
		return false
	}
	if words < a.cfg.MinBodyWords {
		return false
	}
	if len(nlp.SplitSentences(a.Text)) < a.cfg.MinBodySentences {
		return false
	}
	return a.HTML != ""
}

// Fingerprint is a hash of the title and text, used to spot the same story
// published under different URLs.
func (a *Article) Fingerprint() string {
	h := sha256.Sum256([]byte(strings.TrimSpace(a.Title) + "\x00" + strings.TrimSpace(a.Text)))
	return hex.EncodeToString(h[:])
}

// JSONFields are the keys of an Article's JSON object, in order. They match
// newspaper4k's Article.to_json, so output from either tool can be consumed by
// the same code. Extra keys this library adds come after them.
var JSONFields = []string{
	"url", "read_more_link", "language", "title", "top_image", "meta_img",
	"images", "movies", "keywords", "meta_keywords", "tags", "authors",
	"publish_date", "summary", "meta_description", "meta_lang",
	"meta_favicon", "meta_site_name", "canonical_link", "text",
}

// Field returns the value of one JSONFields key. Lists are never nil, and
// publish_date is an RFC 3339 string or nil.
func (a *Article) Field(name string) any {
	switch name {
	case "url":
		return a.URL
	case "read_more_link":
		return a.ReadMoreLink
	case "language":
		return a.Language
	case "title":
		return a.Title
	case "top_image":
		return a.TopImage
	case "meta_img":
		return a.MetaImg
	case "images":
		return nonNil(a.Images)
	case "movies":
		return nonNil(a.Movies)
	case "keywords":
		return nonNil(a.Keywords)
	case "meta_keywords":
		return nonNil(a.MetaKeywords)
	case "tags":
		return nonNil(a.Tags)
	case "authors":
		return nonNil(a.Authors)
	case "publish_date":
		if a.PublishDate.IsZero() {
			return nil
		}
		return a.PublishDate.Format(time.RFC3339)
	case "summary":
		return a.Summary
	case "meta_description":
		return a.Description
	case "meta_lang":
		return a.MetaLang
	case "meta_favicon":
		return a.Favicon
	case "meta_site_name":
		return a.SiteName
	case "canonical_link":
		return a.CanonicalURL
	case "text":
		return a.Text
	}
	return nil
}

// MarshalJSON emits the JSONFields in order, then this library's extras:
// publisher, keyword_scores and entities.
func (a *Article) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteByte('{')
	write := func(key string, v any) error {
		if b.Len() > 1 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(key)
		var val bytes.Buffer
		enc := json.NewEncoder(&val)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			return err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(bytes.TrimRight(val.Bytes(), "\n"))
		return nil
	}
	for _, f := range JSONFields {
		if err := write(f, a.Field(f)); err != nil {
			return nil, err
		}
	}
	if err := write("publisher", a.Publisher); err != nil {
		return nil, err
	}
	scores := a.KeywordScores
	if scores == nil {
		scores = map[string]float64{}
	}
	if err := write("keyword_scores", scores); err != nil {
		return nil, err
	}
	ents := a.Entities
	if ents == nil {
		ents = []Entity{}
	}
	if err := write("entities", ents); err != nil {
		return nil, err
	}
	if a.Paywalled {
		if err := write("paywalled", true); err != nil {
			return nil, err
		}
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// truncate cuts s to at most n characters (runes); n <= 0 means no limit.
func truncate(s string, n int) string {
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// trimHeadMatter drops leading paragraphs that repeat the headline or are the
// byline ("By Jane Reporter", "Por Lucía Ferrer | 21 oct 2026"): extractors
// that take the whole article container pick them up, but they are metadata,
// already in Title and Authors, not body text.
func trimHeadMatter(text, title string, authors []string) string {
	paras := strings.Split(text, "\n\n")
	normTitle := normText(title)
	drop := 0
	for drop < len(paras)-1 && drop < 10 {
		p := strings.TrimSpace(paras[drop])
		np := normText(p)
		switch {
		case np == "":
		case normTitle != "" && np == normTitle:
		// A kicker before the headline: "Nekrolog: <title>".
		case normTitle != "" && strings.HasSuffix(np, " "+normTitle) && len(strings.Fields(np))-len(strings.Fields(normTitle)) <= 3:
		case len(strings.Fields(p)) <= 12 && mentionsAll(np, authors):
		case isLabel(p): // a menu or section name: "Sport", "Mjøndalen IF"
		case isDateline(p):
		default:
			return strings.Join(keepBody(paras[drop:], 4), "\n\n")
		}
		drop++
	}
	return strings.Join(keepBody(paras[drop:], 4), "\n\n")
}

// keepBody drops dateline and byline paragraphs among the first n:
// "Publisert: 16.12.2026 19:30", "Av Odd Inge Skjævesland".
func keepBody(paras []string, n int) []string {
	out := paras[:0:0]
	for i, p := range paras {
		if i > 0 && i < n && isDateline(p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// isLabel reports whether a paragraph is a bare label: at most three words
// and no sentence punctuation, as menus, section names and tags are.
func isLabel(p string) bool {
	p = strings.TrimSpace(p)
	words := strings.Fields(p)
	if len(words) == 0 || len(words) > 3 || len([]rune(p)) > 40 {
		return false
	}
	return !strings.ContainsAny(p, ".!?:;,\"“”«»…")
}

// datelinePrefixes open the date and byline lines a body extraction can
// keep, in the languages the library knows.
var datelinePrefixes = []string{
	"published", "updated", "posted", "last updated", "by ",
	"publisert", "oppdatert", "av ", "publicerad", "uppdaterad", "publiceret", "opdateret", "af ",
	"publié", "mis à jour", "modifié", "par ",
	"publicado", "actualizado", "por ",
	"veröffentlicht", "aktualisiert", "von ",
	"pubblicato", "aggiornato", "di ",
	"gepubliceerd", "bijgewerkt", "door ",
	"objavljeno", "ažurirano",
	"بقلم", "نشر في", "تاريخ النشر",
}

// isDateline reports whether a short paragraph is a date or byline line.
func isDateline(p string) bool {
	p = strings.TrimSpace(p)
	if len(strings.Fields(p)) > 10 {
		return false
	}
	lp := strings.ToLower(p)
	for _, pre := range datelinePrefixes {
		if strings.HasPrefix(lp, pre) {
			if strings.HasSuffix(pre, " ") { // "By Jane Doe": a name follows
				rest := strings.Fields(p[len(pre):])
				return len(rest) >= 1 && len(rest) <= 5 && !strings.ContainsAny(p, ".!?")
			}
			return true
		}
	}
	return false
}

// relatedMarkers open the "read also" lists and paywall prompts that
// follow an article's last paragraph; the body ends before them.
var relatedMarkers = []string{
	"read more", "read also", "related", "more from", "you may also like", "recommended",
	"les også", "les hele saken", "les mer", "les flere", "läs också", "läs mer", "læs også", "læs mere",
	"lire aussi", "à lire aussi", "a lire aussi", "lire la suite", "voir aussi",
	"antes de que te vayas", "lee también", "leer más", "te puede interesar", "también te puede interesar", "ver también",
	"leia também", "leia mais", "veja também",
	"mehr zum thema", "auch interessant", "das könnte sie auch interessieren", "lesen sie auch", "weiterlesen",
	"leggi anche", "potrebbe interessarti",
	"lees ook", "lees meer",
	"pročitajte i", "pročitajte još", "vezane vijesti",
}

// promoPhrases mark a single paragraph that sells something other than the
// article: follow us, subscribe, add us as a source.
var promoPhrases = []string{
	"preferred source on google", "follow us on", "sign up for our", "subscribe to our",
	"sur les réseaux sociaux", "suivez-nous", "abonnez-vous", "personnalisez votre actualité",
	"síguenos en", "suscríbete", "folgen sie uns", "abonnieren sie", "følg oss", "seguici su",
	"more action network content",
}

// trimTailMatter drops what follows an article's last paragraph: tags (a
// run of bare labels), a "read also" list and promotion lines; and promotion
// lines at the top.
func trimTailMatter(text string) string {
	paras := strings.Split(text, "\n\n")
	if len(paras) < 3 {
		return text
	}
	// A "read also" marker in the last third ends the body; so do tags (a
	// run of labels) and a paywall prompt left at the end, in any order.
	for cut := true; cut && len(paras) > 1; {
		cut = false
		for i := max(1, len(paras)*2/3); i < len(paras); i++ {
			if startsRelated(paras[i]) {
				paras, cut = paras[:i], true
				break
			}
		}
		for len(paras) > 1 && isLabel(paras[len(paras)-1]) {
			paras, cut = paras[:len(paras)-1], true
		}
	}
	out := paras[:0:0]
	for i, p := range paras {
		if (i < 2 || i >= len(paras)-3) && isPromo(p) {
			continue
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return text
	}
	return strings.Join(out, "\n\n")
}

// startsRelated reports whether a paragraph opens a "read also" list or a
// paywall prompt: it starts with a marker and is short or continues after
// a colon.
func startsRelated(p string) bool {
	lp := strings.ToLower(strings.TrimSpace(p))
	for _, m := range relatedMarkers {
		if !strings.HasPrefix(lp, m) {
			continue
		}
		rest := strings.TrimSpace(lp[len(m):])
		if rest == "" || strings.HasPrefix(rest, ":") || len(strings.Fields(rest)) <= 4 {
			return true
		}
	}
	return false
}

// isPromo reports whether a short paragraph promotes the site.
func isPromo(p string) bool {
	if len(strings.Fields(p)) > 40 {
		return false
	}
	lp := strings.ToLower(p)
	for _, ph := range promoPhrases {
		if strings.Contains(lp, ph) {
			return true
		}
	}
	return false
}

// mentionsAll reports whether the normalised text names every author (and
// there is at least one).
func mentionsAll(norm string, authors []string) bool {
	if len(authors) == 0 {
		return false
	}
	for _, a := range authors {
		if na := normText(a); na == "" || !strings.Contains(norm, na) {
			return false
		}
	}
	return true
}

// normText lowercases s and keeps only letters and digits, single-spaced.
func normText(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}), " ")
}
