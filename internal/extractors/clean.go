// SPDX-License-Identifier: MIT

package extractors

import (
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/rangertaha/newspaper/internal/stopwords"
)

// junkSelector matches elements that are never article prose. We strip them from
// the chosen body subtree before emitting text.
const junkSelector = "script, style, noscript, nav, aside, footer, form, " +
	"figure, figcaption, button, iframe, .ad, .ads, .advert, .social, " +
	".share, .related, .newsletter, .comments, .comment, #comments, .comment-form, #respond, .comments-template, " +
	`[class*="author-box"], [class*="authorbox"], [class*="author-bio"], [class*="about-author"], ` +
	`[class*="newsletter"], [class*="signup"], [class*="sign-up"], [class*="disclaimer"], ` +
	// CAPTCHAs, comment sections with a prefixed id (TypePad's
	// #atp-comments), and text a reader never sees.
	`[id$="-comments"], [id$="_comments"], ` + unseenSelector

// bodyTextSelector matches the block elements we join into the final article
// text. These rarely nest one another, which keeps text from being duplicated.
const bodyTextSelector = "p, h2, h3, h4, blockquote, pre, li, tr"

// cleanBody mutates sel in place, removing structural junk and link-dominated
// children so the subsequent text emission sees only prose.
func cleanBody(sel *goquery.Selection, set *stopwords.Set, _ Options) {
	if sel == nil {
		return
	}
	// Remove obvious non-content elements outright.
	sel.Find(junkSelector).Remove()
	// Reader comments under any of their usual names (WordPress's
	// ol.commentlist and li#comment-123), not only .comments and #comments.
	sel.Find("[class], [id]").FilterFunction(func(_ int, e *goquery.Selection) bool { return commentNode(nodeOf(e)) }).Remove()
	sel.Find("p").FilterFunction(func(_ int, p *goquery.Selection) bool { return isDek(p) }).Remove()

	// A <br> separates words even when the markup has no whitespace around
	// it ("Title A<br>Title B"); Text() would glue them together.
	sel.Find("br").ReplaceWithHtml("\n")

	// Remove link-dominated children (related-link boxes, tag clouds, menus
	// that survived the structural pass).
	sel.Find("p").Each(func(_ int, s *goquery.Selection) {
		if highLinkDensity(s, set) {
			s.Remove()
		}
	})
	// Lists and containers are judged by the share of their words that are
	// links: the goose formula above grows with the number of links, so it
	// would throw away a long block of prose, or a list of prose items (live
	// blog posts, ranked list entries), that merely has many inline links.
	sel.Find("ul, ol, div, section").Each(func(_ int, s *goquery.Selection) {
		if linkWordShare(s) > 0.5 {
			s.Remove()
		}
	})
}

// linkWordShare is the fraction of sel's words that sit inside links.
func linkWordShare(sel *goquery.Selection) float64 {
	words := wordCount(sel.Text())
	if words == 0 {
		return 0
	}
	linkWords := 0
	sel.Find("a").Each(func(_ int, a *goquery.Selection) {
		linkWords += wordCount(a.Text())
	})
	return float64(linkWords) / float64(words)
}

// nodeText emits the article text from a cleaned subtree by joining its block
// elements with blank lines. Falls back to the subtree's whole text when no
// block elements are present.
func nodeText(sel *goquery.Selection, opts Options) string {
	if sel == nil {
		return ""
	}

	var paras []string
	sel.Find(bodyTextSelector).Each(func(_ int, s *goquery.Selection) {
		text := NormalizeWS(s.Text())
		if text == "" {
			return
		}
		// Drop sub-sentence fragments (captions, "Advertisement", labels) unless
		// they are headings, which are legitimately short.
		if !isHeading(s.Get(0).Data) && wordCount(text) < opts.MinSentenceLength {
			return
		}
		if tag := s.Get(0).Data; tag == "li" || tag == "tr" {
			// List items and table rows are body text only when they read
			// like it: menus, related-story lists and link tables are mostly
			// links. One holding paragraphs is read through them instead.
			if s.Find("p").Length() > 0 || float64(linkWordCount(s)) >= 0.3*float64(wordCount(text)) {
				return
			}
		}
		paras = append(paras, text)
	})

	if len(paras) == 0 {
		return NormalizeWS(sel.Text())
	}
	return strings.Join(dedupeParts(paras), "\n\n")
}

func isHeading(tag string) bool {
	switch tag {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		return true
	default:
		return false
	}
}

// joinBlocks renders a sequence of blocks (as chosen by the HMM) into article
// text, skipping empties and sub-sentence fragments.
func joinBlocks(blocks []Block, opts Options) string {
	var paras []string
	for _, b := range blocks {
		text := NormalizeWS(b.Text)
		if text == "" {
			continue
		}
		if !isHeading(b.Tag) && b.WordCount < opts.MinSentenceLength {
			continue
		}
		paras = append(paras, text)
	}
	return strings.Join(dedupeParts(paras), "\n\n")
}
