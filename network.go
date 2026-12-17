// SPDX-License-Identifier: MIT

package newspaper

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gocolly/colly/v2"

	"github.com/rangertaha/newspaper/internal/urls"
)

// ErrBinaryContent is returned (wrapped) when a URL serves something other than
// text, such as a PDF or an image, and Config.AllowBinaryContent is false.
var ErrBinaryContent = errors.New("newspaper: binary content")

// HTTPError reports a response with status >= 400. Protection names the
// anti-bot service the error page came from (Cloudflare, PerimeterX, …) when
// one is recognised.
type HTTPError struct {
	URL        string
	StatusCode int
	Protection string
}

func (e *HTTPError) Error() string {
	if e.Protection != "" {
		return fmt.Sprintf("fetch %s: status %d (site protected by %s)", e.URL, e.StatusCode, e.Protection)
	}
	return fmt.Sprintf("fetch %s: status %d", e.URL, e.StatusCode)
}

// fetchResult is everything the default fetcher learns about a response.
type fetchResult struct {
	HTML       string
	FinalURL   string
	StatusCode int
	History    []string // URLs passed through on the way to FinalURL
}

// fetcher performs the single network responsibility of the library: given a
// URL, return the page's raw HTML. Everything downstream (parsing, extraction,
// NLP) is pure and offline, which is what makes the library easy to unit-test:
// you can skip this stage entirely with Article.SetHTML.
//
// The implementation is built on Colly, so the same machinery powers both
// single-article downloads and whole-site crawling (see source.go), and we get
// User-Agent handling, body-size limits, timeouts, proxies, and optional
// robots.txt compliance for free. file:// URLs are read from disk.
//
// fetcher is the default Downloader. Callers can swap in their own by setting
// Config.Downloader (e.g. a cache, a fixture loader, or a headless browser).
// FetchEvent is one page fetch, as Config.OnFetch sees it.
type FetchEvent struct {
	URL      string
	FinalURL string // after redirects
	// Kind is what the page was fetched as: homepage, section, feed,
	// sitemap, robots or article.
	Kind   string
	Status int    // HTTP status, 0 when none came back
	Cache  string // "hit", "revalidated", or "" when fetched from the site
	Start  time.Time
	Wait   time.Duration // waiting for the site's turn (politeness)
	Took   time.Duration // the request itself, after the wait
	Bytes  int64         // body received, after decompression; 0 when none
	Err    error
}

type fetcher struct {
	cfg  *Config
	kind string // what the page is fetched as, for Config.OnFetch
	// fresh asks for the page itself, never a cached copy (Cache-Control:
	// no-cache), as a browser reload does: a site's start page is fetched
	// so, since a remembered 404 or a stale copy of it would hide the site.
	fresh bool
}

// newFetcherFor returns a fetcher for a page of kind (see FetchEvent.Kind).
func newFetcherFor(cfg *Config, kind string) *fetcher { return &fetcher{cfg: cfg, kind: kind} }

// newCollector builds a Colly collector configured from cfg. A fresh collector
// per fetch keeps per-request callbacks from colliding across concurrent
// downloads.
func newCollector(cfg *Config, host string, opts ...colly.CollectorOption) *colly.Collector {
	return newCollectorVia(cfg, host, nil, opts...)
}

// newCollectorVia is newCollector with wrap (when not nil) between the
// page cache and the network.
func newCollectorVia(cfg *Config, host string, wrap func(http.RoundTripper) http.RoundTripper, opts ...colly.CollectorOption) *colly.Collector {
	opts = append([]colly.CollectorOption{
		colly.UserAgent(robotsAgent(cfg.UserAgent, host)),
		colly.MaxBodySize(int(cfg.MaxBytes)),
		// One collector per fetch: its visited set would only refuse a
		// redirect back to a URL of the same chain (a site setting a
		// cookie and sending the page to itself). The HTTP client still
		// stops a redirect loop.
		colly.AllowURLRevisit(),
	}, opts...)
	c := colly.NewCollector(opts...)

	var rt http.RoundTripper = newFallbackTransport(cfg.InsecureSkipVerify, cfg.UserAgent)
	if wrap != nil {
		rt = wrap(rt)
	}
	c.WithTransport(newCacheTransport(rt, cfg))
	if cfg.Proxy != "" {
		if err := c.SetProxy(cfg.Proxy); err != nil {
			// Fail every request rather than silently connecting directly.
			perr := fmt.Errorf("invalid proxy %q: %w", cfg.Proxy, err)
			c.SetProxyFunc(func(*http.Request) (*url.URL, error) { return nil, perr })
		}
	}
	c.SetRequestTimeout(cfg.RequestTimeout)
	c.IgnoreRobotsTxt = cfg.IgnoreRobotsTxt

	cookie := cookieHeader(cfg.Cookies)
	c.OnRequest(func(r *colly.Request) {
		r.Headers.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
		r.Headers.Set("Accept-Language", "en-US,en;q=0.9")
		r.Headers.Set("User-Agent", userAgentFor(cfg.UserAgent, r.URL.Hostname()))
		if cookie != "" {
			r.Headers.Set("Cookie", cookie)
		}
		for k, v := range cfg.Headers {
			r.Headers.Set(k, v)
		}
	})
	return c
}

// Download fetches rawURL and returns the page HTML plus the final URL after any
// redirects (which matters for resolving relative links during parsing). It
// satisfies the Downloader interface.
func (f *fetcher) Download(rawURL string) (html, finalURL string, err error) {
	r, err := f.fetch(rawURL)
	if err != nil {
		return "", "", err
	}
	return r.HTML, r.FinalURL, nil
}

func (f *fetcher) fetch(rawURL string) (*fetchResult, error) {
	if f.cfg.OnFetch == nil {
		res, _, err := f.fetchPage(rawURL)
		return res, err
	}
	ev := FetchEvent{URL: rawURL, Kind: f.kind, Start: time.Now()}
	if ev.Kind == "" {
		ev.Kind = "page"
	}
	res, t, err := f.fetchPage(rawURL)
	ev.Wait, ev.Took, ev.Cache, ev.Err = t.wait, t.took, t.cache, err
	if res != nil {
		ev.FinalURL, ev.Status, ev.Bytes = res.FinalURL, res.StatusCode, int64(len(res.HTML))
	}
	var he *HTTPError
	if errors.As(err, &he) {
		ev.Status = he.StatusCode
	}
	f.cfg.OnFetch(ev)
	return res, err
}

// fetchTimes is how a fetch went, for Config.OnFetch.
type fetchTimes struct {
	wait, took time.Duration
	cache      string
}

func (f *fetcher) fetchPage(rawURL string) (*fetchResult, fetchTimes, error) {
	var t fetchTimes
	res, err := f.fetchInto(rawURL, &t)
	return res, t, err
}

func (f *fetcher) fetchInto(rawURL string, t *fetchTimes) (*fetchResult, error) {
	if err := checkFetchURL(rawURL); err != nil {
		return nil, err
	}
	if path, ok := filePath(rawURL); ok {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("fetch %s: %w", rawURL, err)
		}
		return &fetchResult{HTML: string(data), FinalURL: rawURL, StatusCode: 200}, nil
	}

	host := ""
	if u, err := url.Parse(rawURL); err == nil {
		host = u.Hostname()
	}
	// An article's download stops after its <head> when that shows it is
	// not one (Config.SkipNonArticles, MaxArticleAge).
	var cut atomic.Pointer[string]
	var wrap func(http.RoundTripper) http.RoundTripper
	if f.kind == "article" && (f.cfg.SkipNonArticles || f.cfg.MaxArticleAge > 0) {
		wrap = func(next http.RoundTripper) http.RoundTripper { return headCheck{next: next, cfg: f.cfg, cut: &cut} }
	}
	c := newCollectorVia(f.cfg, host, wrap)
	c.ParseHTTPErrorResponse = true // we judge the status ourselves
	if f.fresh {
		c.OnRequest(func(r *colly.Request) { r.Headers.Set("Cache-Control", "no-cache") })
	}

	res := &fetchResult{}
	var fetchErr error
	var retryAfter time.Duration
	c.SetRedirectHandler(func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		res.History = append(res.History, via[len(via)-1].URL.String())
		return nil
	})
	c.OnResponse(func(r *colly.Response) {
		res.HTML = string(r.Body)
		res.FinalURL = r.Request.URL.String()
		res.StatusCode = r.StatusCode
		t.cache = strings.ToLower(r.Headers.Get("X-Newspaper-Cache"))
		retryAfter = ParseRetryAfter(r.Headers.Get("Retry-After"), time.Now())
		if !f.cfg.AllowBinaryContent && isBinary(r.Headers.Get("Content-Type"), r.Body) {
			fetchErr = fmt.Errorf("fetch %s: %w (%s)", rawURL, ErrBinaryContent, r.Headers.Get("Content-Type"))
		}
	})
	c.OnError(func(r *colly.Response, e error) {
		if r != nil && r.StatusCode >= 400 {
			// With ParseHTTPErrorResponse set this only fires for transport
			// errors, but stay defensive.
			res.StatusCode = r.StatusCode
			res.HTML = string(r.Body)
		}
		fetchErr = e
	})

	waitFrom := time.Now()
	release := f.cfg.Throttle.acquire(rawURL)
	defer release()
	t.wait = time.Since(waitFrom)
	reqFrom := time.Now()
	err := c.Visit(rawURL)
	if err == nil {
		c.Wait()
	}
	t.took = time.Since(reqFrom)
	if t.cache != "hit" { // a cached page says nothing about the site
		f.cfg.Throttle.Observe(rawURL, res.StatusCode, t.took, retryAfter)
	}
	if why := cut.Load(); why != nil {
		return nil, fmt.Errorf("fetch %s: %w (%s)", rawURL, ErrNotArticleHead, *why)
	}
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", rawURL, err)
	}

	if fetchErr != nil {
		return nil, fetchErr
	}
	if res.StatusCode >= 400 && f.cfg.HTTPSuccessOnly {
		return nil, &HTTPError{URL: rawURL, StatusCode: res.StatusCode, Protection: detectProtection(res.HTML)}
	}
	if res.HTML == "" {
		return nil, fmt.Errorf("fetch %s: empty response body", rawURL)
	}
	if f.cfg.FollowMetaRefresh {
		if next := metaRefreshURL(res.HTML); next != "" {
			next = urls.Resolve(res.FinalURL, next)
			if next != res.FinalURL && canFollow(res.FinalURL, next) {
				cfg := f.cfg.Clone()
				cfg.FollowMetaRefresh = false // follow at most one hop
				nr, err := newFetcherFor(cfg, f.kind).fetch(next)
				if err != nil {
					return nil, err
				}
				nr.History = append(append(res.History, res.FinalURL), nr.History...)
				return nr, nil
			}
		}
	}
	return res, nil
}

// canFollow reports whether a URL found inside the page at from may be fetched:
// http(s) always, file:// only when from is itself a local file, so a remote
// page cannot make us read files from disk.
func canFollow(from, to string) bool {
	u, err := url.Parse(to)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return true
	case "file":
		_, local := filePath(from)
		return local
	}
	return false
}

// checkFetchURL rejects what cannot be downloaded before any request is made,
// with a clearer message than the HTTP client's.
func checkFetchURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	switch {
	case strings.TrimSpace(rawURL) == "":
		return errors.New("newspaper: empty URL")
	case err != nil:
		return fmt.Errorf("newspaper: invalid URL %q: %w", rawURL, err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" {
			return fmt.Errorf("newspaper: invalid URL %q: no host", rawURL)
		}
		return nil
	case "file":
		return nil
	case "":
		if host := strings.TrimPrefix(rawURL, "//"); strings.Contains(host, ".") && !strings.ContainsAny(host, " \t") {
			return fmt.Errorf("newspaper: invalid URL %q: no scheme; did you mean https://%s?", rawURL, host)
		}
		return fmt.Errorf("newspaper: invalid URL %q: want an absolute http(s) URL", rawURL)
	}
	return fmt.Errorf("newspaper: unsupported URL scheme %q in %q: want http, https or file", u.Scheme, rawURL)
}

// filePath returns the local path of a file:// URL.
func filePath(rawURL string) (string, bool) {
	if !strings.HasPrefix(strings.ToLower(rawURL), "file://") {
		return "", false
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", false
	}
	return u.Path, true
}

func cookieHeader(cookies map[string]string) string {
	if len(cookies) == 0 {
		return ""
	}
	parts := make([]string, 0, len(cookies))
	for k, v := range cookies {
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, "; ")
}

// ParseCookies parses "name=value; name2=value2" into a map.
func ParseCookies(s string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(s, ";") {
		k, v, ok := strings.Cut(part, "=")
		if k = strings.TrimSpace(k); ok && k != "" {
			out[k] = strings.TrimSpace(v)
		}
	}
	return out
}

// isBinary decides whether a response is something other than a web page. The
// declared Content-Type wins; without one we sniff the body.
func isBinary(contentType string, body []byte) bool {
	if contentType == "" {
		contentType = http.DetectContentType(body)
	}
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	switch {
	case strings.HasPrefix(mt, "text/"),
		strings.Contains(mt, "html"),
		strings.Contains(mt, "xml"),
		strings.Contains(mt, "json"),
		strings.Contains(mt, "javascript"):
		return false
	case mt == "application/octet-stream":
		// Often mislabelled HTML: trust the bytes.
		return !strings.HasPrefix(http.DetectContentType(body), "text/")
	}
	return true
}

// detectProtection names the anti-bot service an error page came from.
func detectProtection(html string) string {
	switch {
	case strings.Contains(html, "cloudflare"),
		strings.Contains(html, "/cdn-cgi/challenge-platform/"),
		strings.Contains(html, "cloud-flare"):
		return "Cloudflare"
	case strings.Contains(html, "CloudFront"):
		return "CloudFront"
	case strings.Contains(html, "perimeterx"),
		strings.Contains(html, "geo.captcha-delivery.com"):
		return "PerimeterX"
	}
	return ""
}

var (
	metaRefreshTagRe = regexp.MustCompile(`(?is)<meta[^>]+http-equiv\s*=\s*["']?refresh["']?[^>]*>`)
	metaContentRe    = regexp.MustCompile(`(?is)content\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	refreshURLRe     = regexp.MustCompile(`(?i)url\s*=\s*['"]?([^'"\s;]+)`)
)

// metaRefreshURL returns the target of a <meta http-equiv="refresh"> tag.
func metaRefreshURL(html string) string {
	tag := metaRefreshTagRe.FindString(html)
	if tag == "" {
		return ""
	}
	m := metaContentRe.FindStringSubmatch(tag)
	if m == nil {
		return ""
	}
	if u := refreshURLRe.FindStringSubmatch(m[1] + m[2]); u != nil {
		return strings.TrimSpace(u[1])
	}
	return ""
}
