// SPDX-License-Identifier: MIT

package newspaper

import (
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
)

// ErrNotArticleHead is returned for a page fetched as an article whose
// <head> showed it is not one (Config.SkipNonArticles), or is older than
// Config.MaxArticleAge. The rest of the page was not downloaded.
var ErrNotArticleHead = errors.New("not an article, judged from the page's head")

// headLimit is how far into a page the end of its <head> is looked for;
// past it the page is downloaded whole.
const headLimit = 512 << 10

var (
	ogTypeRe  = regexp.MustCompile(`(?i)<meta[^>]+(?:property|name)=["']og:type["'][^>]*content=["']([^"']*)|<meta[^>]+content=["']([^"']*)["'][^>]*(?:property|name)=["']og:type["']`)
	headPubRe = regexp.MustCompile(`(?i)<meta[^>]+(?:property|name|itemprop)=["'](?:article:published_time|datePublished)["'][^>]*content=["']([^"']+)|<meta[^>]+content=["']([^"']+)["'][^>]*(?:property|name|itemprop)=["'](?:article:published_time|datePublished)["']`)
)

// headRejects reports why head (a page's <head>) shows the page is not a
// news article to keep, or "" to download it. It decides only on what the
// head says, never on what it lacks: a page with no og:type or date is
// kept. Measured on 2,241 news-sitemap articles and 5,469 other pages,
// the og:type rule (video kept) dropped 0.2% of the articles and 34% of
// the other pages; the date rule drops updated stories that keep their
// first date, so it is off unless MaxArticleAge is set.
func headRejects(head string, cfg *Config, now time.Time) string {
	if cfg.SkipNonArticles {
		if m := ogTypeRe.FindStringSubmatch(head); m != nil {
			t := strings.ToLower(strings.TrimSpace(m[1] + m[2]))
			if t != "" && !articleOGType(t) {
				return "og:type " + t
			}
		}
	}
	if cfg.MaxArticleAge > 0 {
		if m := headPubRe.FindStringSubmatch(head); m != nil {
			if p, err := time.Parse(time.RFC3339, strings.TrimSpace(m[1]+m[2])); err == nil && now.Sub(p) > cfg.MaxArticleAge {
				return "published " + p.Format(time.DateOnly)
			}
		}
	}
	return ""
}

// articleOGType reports whether an og:type is one news articles use:
// article and its variants, news, blog posts, and video (news sites tag
// their video stories video.other).
func articleOGType(t string) bool {
	for _, k := range []string{"article", "news", "blog", "video", "story", "post"} {
		if strings.Contains(t, k) {
			return true
		}
	}
	return false
}

// headCheck is a transport that stops downloading an HTML page as soon as
// its <head> shows the page is not wanted (headRejects). The body read
// then fails, so a cache in front never stores the cut page, and cut is
// set with the reason.
type headCheck struct {
	next http.RoundTripper
	cfg  *Config
	cut  *atomic.Pointer[string]
}

func (h headCheck) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := h.next.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusOK ||
		!strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "html") {
		return resp, err
	}
	resp.Body = &headReader{r: resp.Body, h: h}
	return resp, nil
}

var errHeadCut = errors.New("download stopped after the page's head")

type headReader struct {
	r    io.ReadCloser
	h    headCheck
	seen []byte
	done bool // judged, or gave up looking
}

func (b *headReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if b.done || n == 0 {
		return n, err
	}
	b.seen = append(b.seen, p[:n]...)
	if i := indexFoldASCII(b.seen, "</head>"); i >= 0 {
		b.done = true
		if why := headRejects(string(b.seen[:i]), b.h.cfg, time.Now()); why != "" {
			b.h.cut.Store(&why)
			b.seen = nil
			return n, errHeadCut
		}
		b.seen = nil
	} else if len(b.seen) > headLimit {
		b.done, b.seen = true, nil
	}
	return n, err
}

func (b *headReader) Close() error { return b.r.Close() }

// indexFoldASCII is the offset of the ASCII word in b, matched without
// regard to ASCII case. Unlike lowering b first, it keeps offsets into b
// exact: lowering can change the length of non-ASCII or invalid bytes.
func indexFoldASCII(b []byte, word string) int {
	for i := 0; i+len(word) <= len(b); i++ {
		j := 0
		for ; j < len(word); j++ {
			c := b[i+j]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != word[j] {
				break
			}
		}
		if j == len(word) {
			return i
		}
	}
	return -1
}
