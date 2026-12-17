// SPDX-License-Identifier: MIT

package extractors

import (
	"math"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"

	"github.com/rangertaha/newspaper/internal/stopwords"
)

// Density implements the newspaper3k/goose content-extraction heuristic.
//
// The idea (see docs/extraction.md): score every text node by its stopword
// count, then bubble each node's score up to its parent and (half) to its
// grandparent. The container that accumulates the most "prose weight" from its
// children is the article body. We then clean that subtree and emit its text.
//
// This is faithful to the original algorithm, including its positional boost
// (rewarding early paragraphs) and end-of-article penalty.
func Density(doc *goquery.Document, set *stopwords.Set, opts Options) Result {
	revealHiddenBody(doc)
	// 1+2. Gather candidate nodes and keep those that look like prose: more than
	// two stopwords and not dominated by links.
	texty := proseParagraphs(doc, set)
	if len(texty) == 0 {
		return Result{}
	}

	// Scores and child-counts are keyed by the underlying DOM node for identity;
	// selByNode lets us recover a goquery.Selection for the winner.
	scoreByNode := map[*html.Node]float64{}
	countByNode := map[*html.Node]int{}
	selByNode := map[*html.Node]*goquery.Selection{}
	var parents []*html.Node

	n := len(texty)
	bottomNegThreshold := float64(n) * 0.25
	startingBoost := 1.0
	var negativeScoring float64

	for i, node := range texty {
		var boost float64

		// Positional boost: reward early prose paragraphs, decaying each time.
		if isBoostable(node, set) {
			boost = (1.0 / startingBoost) * 50.0
			startingBoost++
		}

		// End-of-article penalty: the last ~25% of candidates get pushed down,
		// where "read more"/related filler tends to cluster.
		if n > 15 && float64(n-i) <= bottomNegThreshold {
			booster := bottomNegThreshold - float64(n-i)
			boost = -(booster * booster)
			if math.Abs(boost)+negativeScoring > 40 {
				boost = 5
			}
		}

		upscore := float64(set.Stats(node.Text()).StopwordCount) + boost

		parent := node.Parent()
		pn := nodeOf(parent)
		if pn == nil {
			continue
		}
		if _, seen := scoreByNode[pn]; !seen {
			parents = append(parents, pn)
			selByNode[pn] = parent
		}
		scoreByNode[pn] += upscore
		countByNode[pn]++

		grand := parent.Parent()
		if gn := nodeOf(grand); gn != nil {
			if _, seen := scoreByNode[gn]; !seen {
				parents = append(parents, gn)
				selByNode[gn] = grand
			}
			scoreByNode[gn] += upscore / 2
			countByNode[gn]++
		}
	}

	// 5. The highest-scoring container is the article body.
	var top *html.Node
	best := math.Inf(-1)
	for _, p := range parents {
		if s := scoreByNode[p]; s > best {
			best = s
			top = p
		}
	}
	if top == nil {
		return Result{}
	}

	topSel := complementSiblings(selByNode[top], set)
	cleanBody(topSel, set, opts)
	return Result{Text: nodeText(topSel, opts), TopNode: topSel}
}

// proseParagraphs returns the paragraphs (p, pre, td) that look like prose: more than
// two stopwords and not dominated by links. Paragraphs in reader comments
// are left out unless the page has no other prose, so a long comment can't
// outscore the article it is under.
func proseParagraphs(doc *goquery.Document, set *stopwords.Set) []*goquery.Selection {
	var all, own []*goquery.Selection
	doc.Find("p, pre, td").Each(func(_ int, s *goquery.Selection) {
		if set.Stats(s.Text()).StopwordCount > 2 && !highLinkDensity(s, set) && s.Closest(unseenSelector).Length() == 0 {
			all = append(all, s)
			if !inComments(s) {
				own = append(own, s)
			}
		}
	})
	if len(own) > 0 {
		return own
	}
	return all
}

// commentToken matches the class and id words of reader-comment containers:
// WordPress's #comments, .commentlist, li#comment-123, Disqus's
// #disqus_thread, and the like. Words that merely mention comments
// ("comments-open", "comment-count") don't match.
var commentToken = regexp.MustCompile(`^([a-z0-9]+[-_]comments|comments?|commentlist|comment[-_]?(list|body|content|entry|text|thread|wrap|wrapper|area|section|item|container)|comments[-_](list|area|section|wrap|wrapper|container|block|template)|comment[-_]?(form|footer|respond|reply)|commentform|div-comment-\d+|comment-\d+|disqus_thread|respond|replies)$`)

// unseenSelector matches text a reader never sees as the article: CAPTCHA
// prompts and hidden boxes.
const unseenSelector = `[id*="captcha"], [class*="captcha"], .hiddenBox, [style*="display:none"], [style*="display: none"]`

// hiddenBodySelector matches article text a page ships hidden behind a
// paywall script: BLOX CMS (hundreds of local papers) sends the whole
// story with all but the first paragraphs in div.subscriber-only
// style="display:none", and other pages hide the rest of a marked body
// (itemprop=articleBody) the same way.
const hiddenBodySelector = `.subscriber-only[style*="display:none"], .subscriber-only[style*="display: none"], ` +
	`[itemprop="articleBody"] [style*="display:none"], [itemprop="articleBody"] [style*="display: none"]`

// revealHiddenBody drops the hiding style from hidden article text that
// holds paragraphs, so the passes that skip hidden boxes (unseenSelector)
// keep it. Idempotent; the document is shared by the extractors.
func revealHiddenBody(doc *goquery.Document) {
	doc.Find(hiddenBodySelector).Each(func(_ int, s *goquery.Selection) {
		if s.Find("p").Length() == 0 && !s.Is("p") {
			return
		}
		if s.Closest(`[id*="captcha"], [class*="captcha"], .hiddenBox`).Length() > 0 {
			return
		}
		s.RemoveAttr("style")
	})
}

// authorBoxWords are in the class and id words of author boxes: the
// "about the author" panel under an article.
var authorBoxWords = []string{"author-box", "authorbox", "author_box", "author-bio", "author_bio", "authorbio", "about-author", "about_author", "aboutauthor"}

// inAuthorBox reports whether sel sits inside an author box.
func inAuthorBox(sel *goquery.Selection) bool {
	for n := nodeOf(sel); n != nil; n = n.Parent {
		if n.Type != html.ElementNode {
			continue
		}
		if n.Data == "body" || n.Data == "html" {
			return false
		}
		for _, a := range n.Attr {
			if a.Key != "class" && a.Key != "id" {
				continue
			}
			v := strings.ToLower(a.Val)
			for _, w := range authorBoxWords {
				if strings.Contains(v, w) {
					return true
				}
			}
		}
	}
	return false
}

// inComments reports whether sel sits inside a reader-comment container.
func inComments(sel *goquery.Selection) bool {
	for n := nodeOf(sel); n != nil; n = n.Parent {
		if n.Type == html.ElementNode && (n.Data == "body" || n.Data == "html") {
			return false
		}
		if commentNode(n) {
			return true
		}
	}
	return false
}

// commentNode reports whether n's own class or id names a reader-comment
// container.
func commentNode(n *html.Node) bool {
	if n == nil || n.Type != html.ElementNode {
		return false
	}
	for _, a := range n.Attr {
		if a.Key != "class" && a.Key != "id" {
			continue
		}
		for _, w := range strings.Fields(strings.ToLower(a.Val)) {
			if commentToken.MatchString(w) {
				return true
			}
		}
	}
	return false
}

// complementSiblings handles bodies split across sibling containers (a common
// layout: <div class="group"> after <div class="group">). Like newspaper's
// sibling step, it measures the top node's paragraphs and then takes the
// paragraphs of the top node's siblings that are at least 30% as dense in
// stopwords, before and after it. When any are found it returns a detached
// container holding copies of them and the top node, in document order;
// otherwise it returns a copy of top. Either way the result is detached from
// the document, so it can be cleaned without side effects.
func complementSiblings(top *goquery.Selection, set *stopwords.Set) *goquery.Selection {
	var total, count int
	top.Find("p").Each(func(_ int, p *goquery.Selection) {
		if st := set.Stats(p.Text()); st.StopwordCount > 2 && !highLinkDensity(p, set) {
			total += st.StopwordCount
			count++
		}
	})
	if count == 0 {
		return detached(top)
	}
	baseline := float64(total) / float64(count) * 0.3

	qualifying := func(sib *goquery.Selection) []*html.Node {
		// Only the paragraphs are judged on link density: goose's formula
		// scales with the number of links, so a whole block of ordinary
		// prose with inline links would look like a link list.
		if sib.Is(junkSelector) || commentNode(nodeOf(sib)) {
			return nil
		}
		var out []*html.Node
		var heading *html.Node // the last heading seen, kept if prose follows it
		check := func(p *goquery.Selection) {
			if isHeading(goquery.NodeName(p)) {
				heading = p.Get(0)
				return
			}
			if p.Closest(junkSelector).Length() > 0 || isDek(p) || inComments(p) {
				return
			}
			if float64(set.Stats(p.Text()).StopwordCount) > baseline && !highLinkDensity(p, set) {
				if heading != nil {
					out = append(out, heading)
					heading = nil
				}
				out = append(out, p.Get(0))
			}
		}
		if goquery.NodeName(sib) == "p" {
			check(sib)
		} else {
			// Headings come along with the paragraphs they introduce (list
			// entries, live blog posts), never on their own.
			sib.Find("p, h2, h3, h4").Each(func(_ int, p *goquery.Selection) { check(p) })
		}
		return out
	}

	var before, after []*html.Node
	top.PrevAll().Each(func(_ int, sib *goquery.Selection) {
		before = append(qualifying(sib), before...) // PrevAll walks backwards
	})
	top.NextAll().Each(func(_ int, sib *goquery.Selection) {
		after = append(after, qualifying(sib)...)
	})
	if len(before) == 0 && len(after) == 0 {
		return detached(top)
	}

	wrap := &html.Node{Type: html.ElementNode, Data: "div"}
	for _, n := range before {
		wrap.AppendChild(cloneNode(n))
	}
	wrap.AppendChild(cloneNode(top.Get(0)))
	for _, n := range after {
		wrap.AppendChild(cloneNode(n))
	}
	return goquery.NewDocumentFromNode(wrap).Selection
}

// dekRe matches the class or id of a subtitle printed between the headline
// and the article (a dek, standfirst or kicker). It repeats or teases the
// story, so it is not part of the body.
var dekRe = regexp.MustCompile(`(?i)(^|[\s_-])(dek|standfirst|strapline|kicker|sub-?title|subtitulo|sous-titre|untertitel|sub-?head(line)?)($|[\s_-])`)

// isDek reports whether p, or the element that wraps it, is marked as a
// subtitle.
func isDek(p *goquery.Selection) bool {
	for s, i := p, 0; i < 2 && s.Length() > 0; s, i = s.Parent(), i+1 {
		if dekRe.MatchString(s.AttrOr("class", "")) || dekRe.MatchString(s.AttrOr("id", "")) {
			return true
		}
	}
	return false
}

// detached returns a deep copy of sel's node, so that cleaning it does not
// alter the page document (later stages still need its images and links).
func detached(sel *goquery.Selection) *goquery.Selection {
	return goquery.NewDocumentFromNode(cloneNode(sel.Get(0))).Selection
}

// cloneNode deep-copies n, detached from its tree.
func cloneNode(n *html.Node) *html.Node {
	c := &html.Node{Type: n.Type, DataAtom: n.DataAtom, Data: n.Data, Namespace: n.Namespace}
	c.Attr = append([]html.Attribute(nil), n.Attr...)
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		c.AppendChild(cloneNode(ch))
	}
	return c
}

// highLinkDensity reports whether sel is dominated by link text, using the
// original goose score: (linkWords/totalWords) * numberOfLinks >= 1.
func highLinkDensity(sel *goquery.Selection, _ *stopwords.Set) bool {
	links := sel.Find("a")
	if links.Length() == 0 {
		return false
	}
	words := wordCount(sel.Text())
	if words == 0 {
		return false
	}
	linkWords := 0
	links.Each(func(_ int, a *goquery.Selection) {
		linkWords += wordCount(a.Text())
	})
	score := (float64(linkWords) / float64(words)) * float64(links.Length())
	return score >= 1.0
}

// isBoostable reports whether a node deserves the positional boost: it qualifies
// when a nearby (within 3) preceding <p> sibling is itself stopword-dense
// (>5), i.e. we are inside a run of real paragraphs.
func isBoostable(sel *goquery.Selection, set *stopwords.Set) bool {
	const maxStepsAway = 3
	stepsAway := 0
	for prev := sel.Prev(); prev.Length() > 0; prev = prev.Prev() {
		if goquery.NodeName(prev) == "p" {
			if stepsAway >= maxStepsAway {
				return false
			}
			if set.Stats(prev.Text()).StopwordCount > 5 {
				return true
			}
			stepsAway++
		}
	}
	return false
}

// nodeOf returns the single underlying DOM node of a selection, or nil.
func nodeOf(sel *goquery.Selection) *html.Node {
	if sel == nil || sel.Length() == 0 {
		return nil
	}
	return sel.Get(0)
}
