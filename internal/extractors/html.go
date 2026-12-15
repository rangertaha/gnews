// SPDX-License-Identifier: MIT

package extractors

import (
	"html"
	neturl "net/url"
	"strings"

	"github.com/PuerkitoBio/goquery"
	nethtml "golang.org/x/net/html"

	"github.com/rangertaha/newspaper/internal/urls"
)

// allowedTags are the elements kept in cleaned article HTML. Anything else is
// unwrapped (its children survive, the tag does not).
var allowedTags = map[string]bool{
	"a": true, "span": true, "p": true, "br": true, "strong": true, "b": true,
	"em": true, "i": true, "tt": true, "code": true, "pre": true,
	"blockquote": true, "img": true, "h1": true, "h2": true, "h3": true,
	"h4": true, "h5": true, "h6": true, "ul": true, "ol": true, "li": true,
	"dl": true, "dt": true, "dd": true,
}

// allowedAttrs are the attributes kept on the allowed tags.
var allowedAttrs = map[string]bool{"href": true, "src": true, "alt": true, "title": true}

// ArticleHTML renders the body subtree as HTML. With clean set, junk elements
// are dropped, only structural tags and a few attributes survive, and links and
// images are made absolute. sel is not modified.
func ArticleHTML(sel *goquery.Selection, pageURL string, clean bool) string {
	if sel == nil || sel.Length() == 0 {
		return ""
	}
	node := sel.Get(0)
	if !clean {
		h, err := goquery.OuterHtml(sel.First())
		if err != nil {
			return ""
		}
		return h
	}
	var b strings.Builder
	for c := node.FirstChild; c != nil; c = c.NextSibling {
		renderClean(&b, c, pageURL)
	}
	return strings.TrimSpace(collapseBlankLines(b.String()))
}

// skipTags are dropped together with their content.
var skipTags = map[string]bool{
	"script": true, "style": true, "noscript": true, "nav": true, "aside": true,
	"footer": true, "form": true, "button": true, "iframe": true, "svg": true,
	"figcaption": true, "template": true,
}

func renderClean(b *strings.Builder, n *nethtml.Node, pageURL string) {
	switch n.Type {
	case nethtml.TextNode:
		b.WriteString(html.EscapeString(n.Data))
		return
	case nethtml.ElementNode:
	default:
		return
	}
	if skipTags[n.Data] {
		return
	}
	keep := allowedTags[n.Data]
	if keep {
		b.WriteString("<" + n.Data)
		for _, a := range n.Attr {
			if !allowedAttrs[a.Key] {
				continue
			}
			v := a.Val
			if a.Key == "href" || a.Key == "src" {
				v = urls.Resolve(pageURL, v)
				if !safeURL(n.Data, a.Key, v) {
					continue
				}
			}
			b.WriteString(" " + a.Key + `="` + html.EscapeString(v) + `"`)
		}
		b.WriteString(">")
		if n.Data == "br" || n.Data == "img" {
			return
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		renderClean(b, c, pageURL)
	}
	if keep {
		b.WriteString("</" + n.Data + ">")
	}
	if isBlock(n.Data) {
		b.WriteString("\n")
	}
}

// safeURL reports whether a link or image URL may be kept in cleaned HTML:
// relative, http(s), mailto (links), or an inline data:image (images).
// javascript:, vbscript:, other data: URLs and the rest are dropped.
func safeURL(tag, attr, v string) bool {
	u, err := neturl.Parse(strings.TrimSpace(v))
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "", "http", "https":
		return true
	case "mailto":
		return attr == "href"
	case "data":
		return tag == "img" && attr == "src" && strings.HasPrefix(strings.ToLower(u.Opaque), "image/")
	}
	return false
}

func isBlock(tag string) bool {
	switch tag {
	case "p", "div", "section", "article", "blockquote", "pre", "ul", "ol",
		"li", "dl", "h1", "h2", "h3", "h4", "h5", "h6", "table", "tr":
		return true
	}
	return false
}

func collapseBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	out := lines[:0]
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			out = append(out, strings.TrimRight(l, " \t"))
		}
	}
	return strings.Join(out, "\n")
}

// ParagraphsHTML renders plain article text (paragraphs separated by blank
// lines) as <p> elements. Used when an extractor found text but no single DOM
// subtree holding it.
func ParagraphsHTML(text string) string {
	var b strings.Builder
	for _, p := range strings.Split(text, "\n\n") {
		if p = strings.TrimSpace(p); p != "" {
			b.WriteString("<p>" + html.EscapeString(p) + "</p>\n")
		}
	}
	return strings.TrimSpace(b.String())
}
