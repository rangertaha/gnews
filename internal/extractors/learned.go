// SPDX-License-Identifier: MIT

package extractors

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"

	"github.com/rangertaha/newspaper/internal/learn"
	"github.com/rangertaha/newspaper/internal/stopwords"
)

// blockTags are the elements that start a new block of text.
var blockTags = map[string]bool{
	"p": true, "div": true, "section": true, "article": true, "main": true, "li": true, "ul": true, "ol": true,
	"table": true, "tbody": true, "thead": true, "tr": true, "td": true, "th": true, "h1": true, "h2": true,
	"h3": true, "h4": true, "h5": true, "h6": true, "pre": true, "blockquote": true, "header": true,
	"footer": true, "aside": true, "nav": true, "form": true, "figure": true, "figcaption": true, "dl": true,
	"dd": true, "dt": true, "center": true, "address": true, "fieldset": true, "details": true, "summary": true,
	"hr": true, "br": true,
}

// noTextTags hold no article text.
var noTextTags = map[string]bool{
	"script": true, "style": true, "noscript": true, "template": true, "svg": true, "iframe": true,
	"head": true, "select": true, "option": true, "button": true, "textarea": true, "input": true,
}

// LeafBlocks splits the page into the units the body model labels, in
// document order: each run of inline text between block-level elements
// (paragraphs, list items, headings, and the text sitting directly in a
// div or between <br>s), attributed to the element that holds it.
func LeafBlocks(doc *goquery.Document, set *stopwords.Set) []Block {
	var out []Block
	var walk func(n *html.Node)
	emit := func(holder *html.Node, run []*html.Node) {
		var b strings.Builder
		links := 0
		for _, c := range run {
			t := nodeTextOf(c)
			b.WriteString(t)
			if c.Type == html.ElementNode && c.Data == "a" {
				links += wordCount(t)
			} else if c.Type == html.ElementNode {
				links += linkWordCount(goquery.NewDocumentFromNode(c).Selection)
			}
		}
		text := NormalizeWS(b.String())
		if text == "" {
			return
		}
		st := set.Stats(text)
		sel := goquery.NewDocumentFromNode(holder).Selection
		out = append(out, Block{Sel: sel, Text: text, Tag: holder.Data, WordCount: st.WordCount,
			Stopwords: st.StopwordCount, LinkWords: min(links, st.WordCount)})
	}
	walk = func(n *html.Node) {
		var run []*html.Node
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			switch {
			case c.Type == html.ElementNode && noTextTags[c.Data]:
			case c.Type == html.ElementNode && (blockTags[c.Data] || hasBlock(c)):
				emit(n, run)
				run = nil
				walk(c)
			case c.Type == html.TextNode || c.Type == html.ElementNode:
				run = append(run, c)
			}
		}
		emit(n, run)
	}
	if body := doc.Find("body").Nodes; len(body) > 0 {
		walk(body[0])
	} else if len(doc.Nodes) > 0 {
		walk(doc.Nodes[0])
	}
	return out
}

// hasBlock reports whether n holds a block-level element.
func hasBlock(n *html.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && (blockTags[c.Data] || hasBlock(c)) {
			return true
		}
	}
	return false
}

// nodeTextOf is n's text without its script and style.
func nodeTextOf(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	if n.Type != html.ElementNode || noTextTags[n.Data] {
		return ""
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(nodeTextOf(c))
	}
	return b.String()
}

// BodyContext is what the body model knows about a page beyond each block:
// which blocks the density heuristic chose.
type BodyContext struct {
	Blocks  []Block
	InTop   []bool // inside the density heuristic's top node
	InText  []bool // in the density heuristic's cleaned text
	Density Result
	Top     *html.Node // the density heuristic's top node, nil if none
	// Marked is the element the page itself marks as the article's body
	// (schema.org's articleBody, hAtom's entry-content, Blogger's
	// post-body), nil if none.
	Marked *html.Node
}

// markedBodySelector matches the elements pages mark as their article's
// body, by schema.org, the hAtom microformat, or the blog platforms' own
// class names.
const markedBodySelector = `[itemprop="articleBody"], .entry-content, .post-body, .storycontent, .post-content, .article-body`

// NewBodyContext segments doc and runs the density heuristic on it.
func NewBodyContext(doc *goquery.Document, set *stopwords.Set, opts Options) BodyContext {
	top := densityTop(doc, set)
	d := Density(doc, set, opts)
	blocks := LeafBlocks(doc, set)
	c := BodyContext{Blocks: blocks, InTop: make([]bool, len(blocks)), InText: make([]bool, len(blocks)), Density: d, Top: top}
	c.Marked = markedBody(doc)
	for i, b := range blocks {
		if top != nil {
			for n := nodeOf(b.Sel); n != nil; n = n.Parent {
				if n == top {
					c.InTop[i] = true
					break
				}
			}
		}
		c.InText[i] = len(b.Text) > 0 && strings.Contains(d.Text, b.Text)
	}
	return c
}

// densityTop is the container the density heuristic scores highest, in the
// document itself.
func densityTop(doc *goquery.Document, set *stopwords.Set) *html.Node {
	score := map[*html.Node]float64{}
	var best *html.Node
	for _, s := range proseParagraphs(doc, set) {
		if p := nodeOf(s.Parent()); p != nil {
			score[p] += float64(set.Stats(s.Text()).StopwordCount)
			if best == nil || score[p] > score[best] {
				best = p
			}
		}
	}
	return best
}

// BlockFeatures returns block i's features for the body model.
func BlockFeatures(c BodyContext, i int) learn.Features {
	b := c.Blocks[i]
	n := len(c.Blocks)
	var f []string
	add := func(s ...string) { f = append(f, s...) }
	words := b.WordCount
	add("tag:"+b.Tag, "words:"+bin(words), "sw:"+ratioBin(b.StopwordRatio()), "link:"+ratioBin(b.LinkDensity()),
		"pos:"+strconv.Itoa(min(i*10/max(n, 1), 9)), "intop:"+yn(c.InTop[i]), "intext:"+yn(c.InText[i]),
		"tag+intext:"+b.Tag+yn(c.InText[i]), "words+intop:"+bin(words)+yn(c.InTop[i]))
	text := b.Text
	if text != "" {
		last := []rune(text)[len([]rune(text))-1]
		add("endpunct:" + yn(strings.ContainsRune(".!?。！？\"'”’»)", last)))
		first := []rune(text)[0]
		add("startupper:" + yn(unicode.IsUpper(first)))
		add("commas:" + bin(strings.Count(text, ",")))
		digits := 0
		for _, r := range text {
			if unicode.IsDigit(r) {
				digits++
			}
		}
		add("digits:" + ratioBin(float64(digits)/float64(len([]rune(text)))))
		lower := strings.ToLower(text)
		for _, cue := range cruftCues {
			if strings.Contains(lower, cue) {
				add("cue:" + cue)
			}
		}
	}
	// Where it sits: its parents' tags and their class and id words.
	depth := 0
	for p := b.Sel; p.Length() > 0 && depth < 6; p = p.Parent() {
		tag := goquery.NodeName(p)
		if tag == "body" || tag == "html" {
			break
		}
		depth++
		if depth <= 2 {
			add("p" + strconv.Itoa(depth) + ":" + tag)
		}
		switch tag {
		case "article", "main", "aside", "nav", "footer", "header", "form", "figure", "figcaption", "ul", "ol", "table":
			add("in:" + tag)
		}
		for _, attr := range []string{"class", "id", "role", "itemprop"} {
			v, _ := p.Attr(attr)
			for _, w := range strings.FieldsFunc(strings.ToLower(v), func(r rune) bool { return !unicode.IsLetter(r) }) {
				if len(w) >= 3 && len(w) <= 20 {
					add("anc:"+w, "anc"+strconv.Itoa(min(depth, 3))+":"+w)
				}
			}
		}
	}
	add("depth:" + strconv.Itoa(depth))
	// Inside the run of blocks the heuristic chose?
	first, last := -1, -1
	for j, in := range c.InText {
		if in {
			if first < 0 {
				first = j
			}
			last = j
		}
	}
	switch {
	case first < 0:
		add("span:none")
	case i < first:
		add("span:before", "spanbefore:"+bin(first-i))
	case i > last:
		add("span:after", "spanafter:"+bin(i-last))
	default:
		add("span:in")
	}
	for _, d := range []int{-2, 2} {
		if j := i + d; j >= 0 && j < n {
			add("ctx"+strconv.Itoa(d)+"intext:"+yn(c.InText[j]), "ctx"+strconv.Itoa(d)+"words:"+bin(c.Blocks[j].WordCount))
		}
	}
	// Its neighbours: prose next to prose is prose.
	for _, d := range []int{-1, 1} {
		j := i + d
		side := map[int]string{-1: "prev", 1: "next"}[d]
		if j < 0 || j >= n {
			add(side + ":none")
			continue
		}
		o := c.Blocks[j]
		add(side+"words:"+bin(o.WordCount), side+"link:"+ratioBin(o.LinkDensity()), side+"intext:"+yn(c.InText[j]),
			side+"sametag:"+yn(o.Tag == b.Tag), side+"sameparent:"+yn(nodeOf(o.Sel) == nodeOf(b.Sel)))
	}
	add("bias")
	return learn.Hash(f)
}

var cruftCues = []string{"©", "copyright", "all rights", "cookie", "subscribe", "newsletter", "sign up", "log in",
	"advert", "related", "read more", "share", "comment", "follow us", "click", "photo", "getty", "reuters",
	"associated press", "updated", "published", "minute read", "min read"}

func yn(b bool) string {
	if b {
		return "y"
	}
	return "n"
}

func bin(n int) string {
	if n <= 0 {
		return "0"
	}
	return strconv.Itoa(int(math.Log2(float64(n))) + 1)
}

func ratioBin(x float64) string {
	return strconv.Itoa(min(int(x*10), 9))
}

// Body-model settings, chosen by tools/trainbody's cross-validation.
const (
	// AddThreshold is the smoothed score at which the model adds a block
	// the density heuristic left out.
	AddThreshold = 0.8
	// SmoothWeight is each neighbour's share of a block's smoothed score.
	SmoothWeight = 0.25
)

// Learned is the density heuristic's body plus the blocks it left out that
// the body model is sure are article text (smoothed score at least add).
// When the model adds nothing the heuristic's text is kept as is. TopNode
// is the heuristic's, for the images.
func Learned(doc *goquery.Document, set *stopwords.Set, m *learn.Model, add float64, opts Options) Result {
	return LearnedText(NewBodyContext(doc, set, opts), m, add)
}

// LearnedText is Learned on a page already split into its BodyContext.
func LearnedText(c BodyContext, m *learn.Model, add float64) Result {
	probs := make([]float64, len(c.Blocks))
	for i := range c.Blocks {
		probs[i] = m.Score(BlockFeatures(c, i))
	}
	probs = Smooth(probs, SmoothWeight)
	if c.Marked != nil && (c.Top == nil || !contains(c.Marked, c.Top)) {
		// The page marks its article's body, and the heuristic chose
		// nothing, or something outside it or around it (a short post
		// beside a long sidebar bio): the page knows better.
		if text := blocksWithin(c, c.Marked); len(strings.Fields(text)) >= 8 {
			return Result{Text: text, TopNode: c.Density.TopNode}
		}
	}
	chars := utf8.RuneCountInString(c.Density.Text)
	if inThread := c.Density.TopNode != nil && inComments(c.Density.TopNode); inThread || chars < 150 {
		// A page whose only paragraphs are comments: its story, if any,
		// is outside them.
		if inThread {
			chars = 0
		}
		// The heuristic found no article container (a page whose text is
		// in divs and spans between <br>s, with no paragraphs): take the
		// prose's own container instead. Characters, not words, so that
		// unspaced scripts (Japanese, Chinese) are measured too.
		if text := proseFallback(c); utf8.RuneCountInString(text) > chars {
			return Result{Text: text, TopNode: c.Density.TopNode}
		}
	}
	var parts []string
	added := false
	for i, b := range c.Blocks {
		switch {
		case linkTeaser(b):
			// A headline linking to another story (a related or most-read
			// list between or after the paragraphs): not this article.
			added = added || c.InText[i]
		case c.InText[i]:
			parts = append(parts, b.Text)
		case looseProse(c, i):
			// Prose sitting directly in the article's container, outside
			// any paragraph (a standfirst before the first <p>, text between
			// <br>s): the density text skips it.
			parts = append(parts, b.Text)
			added = true
		case probs[i] >= add && !inComments(b.Sel) && !inAuthorBox(b.Sel):
			// Reader comments and author boxes can read like prose; the
			// model doesn't add them.
			parts = append(parts, b.Text)
			added = true
		}
	}
	if !added {
		return dropWidgetLines(c.Density)
	}
	return Result{Text: strings.Join(trimHeadlineTail(trimNavRun(dedupeParts(parts))), "\n\n"), TopNode: c.Density.TopNode}
}

// dropWidgetLines removes player, reader-tool and account prompts from a
// body taken whole from the density heuristic.
func dropWidgetLines(r Result) Result {
	parts := strings.Split(r.Text, "\n\n")
	kept := slices.DeleteFunc(slices.Clone(parts), widgetLine)
	if len(kept) == len(parts) || len(kept) == 0 {
		return r
	}
	r.Text = strings.Join(kept, "\n\n")
	return r
}

// linkTeaser reports a short block that is almost all link text: a
// headline linking elsewhere. Short, as a paragraph of the article that
// links a few of its words is not.
func linkTeaser(b Block) bool {
	return b.WordCount > 0 && b.WordCount <= 25 && float64(b.LinkWords) >= 0.8*float64(b.WordCount)
}

// navRunMin is how many very short items in a row at the start of a body
// make a menu (regions, sections) rather than a dateline or a heading.
const navRunMin = 3

// trimNavRun drops a menu at the start of a body: navRunMin or more parts
// in a row of at most three words without sentence punctuation.
func trimNavRun(parts []string) []string {
	n := 0
	for n < len(parts) && menuItem(parts[n]) {
		n++
	}
	if n >= navRunMin && n < len(parts) {
		return parts[n:]
	}
	return parts
}

// trimHeadlineTail drops up to two headline-shaped parts from the end of a
// body: at most 12 words, not ending a sentence. An article ends on a
// sentence; a list of other stories' headlines after it does not.
func trimHeadlineTail(parts []string) []string {
	for k := 0; k < 2 && len(parts) > 2; k++ {
		last := strings.TrimSpace(parts[len(parts)-1])
		if len(strings.Fields(last)) > 12 || endsSentence(last) {
			break
		}
		parts = parts[:len(parts)-1]
	}
	return parts
}

func endsSentence(p string) bool {
	p = strings.TrimRight(p, " \"'”’»)]*")
	return p == "" || strings.ContainsAny(p[len(p)-1:], ".!?…:;") || strings.HasSuffix(p, "。") || strings.HasSuffix(p, "؟") || strings.HasSuffix(p, "।")
}

func menuItem(p string) bool {
	return len(strings.Fields(p)) <= 3 && !strings.ContainsAny(p, ".!?:;,،。")
}

// dedupeParts drops repeated text: a part seen before (pages hold captions
// twice, once for a lightbox), and text nested in another part (a
// blockquote and its paragraphs, a list and its items). Of a container and
// the parts inside it, the inner parts stay when they hold all its text,
// the container stays otherwise.
func dedupeParts(parts []string) []string {
	parts = slices.DeleteFunc(slices.Clone(parts), widgetLine)
	drop := make([]bool, len(parts))
	seen := map[string]bool{}
	for i, p := range parts {
		if seen[p] && len(p) >= 30 { // short repeats ("Update", "Read more") can be real
			drop[i] = true
		}
		seen[p] = true
	}
	for i, q := range parts {
		if drop[i] {
			continue
		}
		var inner []int
		rest := q
		for j, p := range parts {
			// Under 30 characters (a table cell, "3.2%") a match is chance.
			if j != i && !drop[j] && len(p) >= 30 && len(p) < len(q) && strings.Contains(q, p) {
				inner = append(inner, j)
				rest = strings.Replace(rest, p, " ", 1)
			}
		}
		if len(inner) == 0 {
			continue
		}
		if wordCount(rest) <= 2 {
			drop[i] = true // the container only repeats its parts
			continue
		}
		for _, j := range inner {
			drop[j] = true
		}
	}
	out := make([]string, 0, len(parts))
	for i, p := range parts {
		if !drop[i] {
			out = append(out, p)
		}
	}
	return out
}

// looseProse reports whether block i is sentence-like text held directly by
// the density heuristic's top node, not by a paragraph inside it.
func looseProse(c BodyContext, i int) bool {
	b := c.Blocks[i]
	if c.Top == nil || nodeOf(b.Sel) != c.Top || c.InText[i] {
		return false
	}
	return b.WordCount >= 15 && b.Stopwords >= 4 && float64(b.LinkWords) < 0.3*float64(b.WordCount)
}

// Smooth mixes each block's score with its neighbours': w of each
// neighbour's, the rest its own. Article text comes in runs, so a lone
// block between two article blocks is likely article text too.
func Smooth(p []float64, w float64) []float64 {
	if w <= 0 || len(p) < 2 {
		return p
	}
	out := make([]float64, len(p))
	for i := range p {
		prev, next := p[i], p[i]
		if i > 0 {
			prev = p[i-1]
		}
		if i < len(p)-1 {
			next = p[i+1]
		}
		out[i] = (1-2*w)*p[i] + w*prev + w*next
	}
	return out
}

// proseFallback finds the article on a page the density heuristic could
// not read: the deepest element holding 80% of the page's prose (blocks of
// 10+ words with stopwords and few links), whose blocks, links lists
// aside, are returned in order. "" when the page has no prose.
func proseFallback(c BodyContext) string {
	// Comments and junk are left out of the count: on a page with a long
	// thread they would outweigh the story and pick the comment section.
	prose := func(b Block) bool {
		return b.WordCount >= 10 && b.Stopwords >= 2 && b.LinkDensity() < 0.3 &&
			!inComments(b.Sel) && b.Sel.Closest(junkSelector).Length() == 0
	}
	words := map[*html.Node]int{}
	total := 0
	for _, b := range c.Blocks {
		if !prose(b) {
			continue
		}
		total += b.WordCount
		for n := nodeOf(b.Sel); n != nil; n = n.Parent {
			words[n] += b.WordCount
		}
	}
	if total < 30 {
		return ""
	}
	depth := func(n *html.Node) int {
		d := 0
		for ; n != nil; n = n.Parent {
			d++
		}
		return d
	}
	var top *html.Node
	for n, w := range words {
		if 10*w >= 8*total && (top == nil || depth(n) > depth(top)) {
			top = n
		}
	}
	if top == nil {
		return ""
	}
	return blocksWithin(c, top)
}

// markedBody is the element doc marks as its article's body, nil if none.
// Some pages mark each paragraph instead of their container (the New York
// Times puts itemprop="articleBody" on every <p>): their body is the
// paragraphs' nearest common ancestor. A page marking several containers
// (a blog's front page, one per post) has none.
func markedBody(doc *goquery.Document) *html.Node {
	m := doc.Find(markedBodySelector)
	if m.Length() == 0 {
		return nil
	}
	first := m.Get(0)
	if m.Length() == 1 {
		return first
	}
	if first.Data != "p" {
		return nil // several posts on one page: which is the article is a guess
	}
	anc := first.Parent
	for _, n := range m.Nodes[1:] {
		for anc != nil && !contains(anc, n) {
			anc = anc.Parent
		}
	}
	return anc
}

// contains reports whether n is anc or inside it.
func contains(anc, n *html.Node) bool {
	for ; n != nil; n = n.Parent {
		if n == anc {
			return true
		}
	}
	return false
}

// blocksWithin is the text of the blocks inside top, leaving out links,
// comments, junk and short labels ("Search", "Recent Posts").
func blocksWithin(c BodyContext, top *html.Node) string {
	var parts []string
	for _, b := range c.Blocks {
		if !contains(top, nodeOf(b.Sel)) || b.LinkDensity() >= 0.5 || inComments(b.Sel) || b.Sel.Closest(junkSelector).Length() > 0 {
			continue
		}
		if b.WordCount < 4 && !isHeading(b.Tag) {
			continue // "Search", "Recent Posts": sidebar labels, not text
		}
		parts = append(parts, b.Text)
	}
	return strings.Join(dedupeParts(parts), "\n\n")
}

// widgetPrompt matches the text an embedded player or reader tool puts
// at the top of an article ("Getting your Trinity Audio player ready...",
// "Listen to this article", "Your browser does not support the audio
// element"): page furniture, not prose.
var widgetPrompt = regexp.MustCompile(`(?i)^(getting your [\p{L} ]{0,40}player ready|` +
	`listen to (this|the) (article|story)\b|your browser does not support the (audio|video)|` +
	`(this|the) (article|story) is (also )?available (as|in) audio|press play to listen|` +
	`audio (version|article)( is)? (ai|automatically)[- ]generated|` +
	// Account and paywall prompts, and the reCAPTCHA notice a sign-up
	// form leaves: a live sample found them kept as paragraphs.
	`already (a |an )?(subscriber|member|registered)\b|join or sign in\b|(log|sign) ?in (here|to (continue|read|comment))\b|` +
	`(this site|this form) is protected by recaptcha|create (a )?free account\b|subscribe (now )?to (continue|keep) reading)`)

// widgetLine reports a paragraph that is only a player or reader-tool
// prompt.
func widgetLine(p string) bool {
	return len(p) < 200 && (widgetPrompt.MatchString(strings.TrimSpace(p)) || accountLine(p))
}

// accountNotice matches notices a sign-up or comment form leaves anywhere
// in a short line ("You also acknowledge that this site is protected by
// reCAPTCHA...").
var accountNotice = regexp.MustCompile(`(?i)\bprotected by recaptcha\b|\bgoogle privacy policy and terms of service apply\b`)

// accountLine reports a short line that is only such a notice.
func accountLine(p string) bool {
	return len(p) < 200 && accountNotice.MatchString(p)
}
