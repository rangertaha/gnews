// SPDX-License-Identifier: MIT

package newspaper

import (
	"crypto/tls"
	"errors"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/rangertaha/newspaper/internal/urls"
	"golang.org/x/net/html"
)

// SiteProbe is what one look at a site's homepage says about it: that it
// answers, where it ends up after redirects, and what it links to.
type SiteProbe struct {
	FinalURL string   // the homepage after redirects
	Articles []string // links on it to articles on the site, as a crawl would take them
	Feeds    []string // feeds it declares
}

// ProbeSite fetches a site's homepage once, the way a crawl starts, and
// reads its article links and feeds without following any of them: a cheap
// first look to tell a live site from a dead one and to rank it before
// crawling it. An error means the site did not answer with a page.
func ProbeSite(siteURL string, cfg *Config) (*SiteProbe, error) {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	f := newFetcherFor(cfg, "homepage")
	r, err := f.fetch(siteURL)
	if err != nil && dnsTemporary(err) { // the resolver failed, not the name
		time.Sleep(probeDNSRetry)
		r, err = f.fetch(siteURL)
	}
	if err != nil && tlsFailed(err) && strings.HasPrefix(siteURL, "https://") {
		// Many small sites serve a broken certificate but plain HTTP fine.
		if r2, err2 := f.fetch("http://" + strings.TrimPrefix(siteURL, "https://")); err2 == nil {
			r, err = r2, nil
		}
	}
	if err != nil {
		return nil, err
	}
	return probePage(toUTF8(r.HTML), r.FinalURL, siteURL, cfg), nil
}

// probeDNSRetry is how long a probe waits before asking the resolver
// again after it failed (not the name): a home router answers SERVFAIL
// for a moment under a burst of lookups.
var probeDNSRetry = 2 * time.Second

// dnsTemporary reports a lookup the resolver failed (SERVFAIL, timeout),
// as opposed to a name that does not exist.
func dnsTemporary(err error) bool {
	var de *net.DNSError
	if errors.As(err, &de) {
		return !de.IsNotFound && (de.IsTemporary || de.IsTimeout || strings.Contains(de.Err, "misbehaving"))
	}
	msg := err.Error()
	return strings.Contains(msg, "server misbehaving") || strings.Contains(msg, "lookup") && strings.Contains(msg, "timeout")
}

// tlsFailed reports a failed TLS handshake or certificate check, or a
// server that answers https in plain HTTP.
func tlsFailed(err error) bool {
	var ce *tls.CertificateVerificationError
	var re tls.RecordHeaderError
	if errors.As(err, &ce) || errors.As(err, &re) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "x509:") || strings.Contains(msg, "tls:") || strings.Contains(msg, "certificate") ||
		strings.Contains(msg, "http response to https client") // https not served at all
}

// probePage reads a homepage's article links and feeds the way a crawl
// would (Source.BuildWith), streaming its tokens instead of building a
// document: a probe reads thousands of homepages, so only what it needs.
func probePage(page, pageURL, siteURL string, cfg *Config) *SiteProbe {
	p := &SiteProbe{FinalURL: pageURL}
	classifier := cfg.urlClassifier()
	seen := map[string]bool{}
	feedAnchors := 0
	z := html.NewTokenizer(strings.NewReader(page))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		name, more := z.TagName()
		isA, isLink := len(name) == 1 && name[0] == 'a', string(name) == "link"
		if !more || !isA && !isLink {
			continue
		}
		var href, rel, typ, title string
		for more {
			var k, v []byte
			k, v, more = z.TagAttr()
			switch string(k) {
			case "href":
				href = string(v)
			case "rel":
				rel = string(v)
			case "type":
				typ = strings.ToLower(string(v))
			case "title":
				title = string(v)
			}
		}
		u := urls.Resolve(pageURL, href)
		if u == "" {
			continue
		}
		if isLink {
			if rel == "alternate" && (strings.Contains(typ, "rss") || strings.Contains(typ, "atom") ||
				strings.Contains(typ, "xml") || strings.Contains(typ, "feed+json")) && !mediaFeed(u, title) {
				p.Feeds = append(p.Feeds, u)
			}
			continue
		}
		if feedAnchors < maxFeedAnchors && looksLikeFeed(u) && !mediaFeed(u, "") {
			p.Feeds = append(p.Feeds, urls.Clean(u))
			feedAnchors++
		}
		if !urls.SameHost(u, siteURL) && !urls.SameHost(u, pageURL) {
			continue
		}
		u = urls.Clean(u)
		if !seen[u] && classifier.IsArticle(u) {
			seen[u] = true
			p.Articles = append(p.Articles, u)
		}
	}
	slices.Sort(p.Feeds)
	p.Feeds = slices.Compact(p.Feeds)
	return p
}
