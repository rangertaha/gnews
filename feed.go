// SPDX-License-Identifier: MIT

package newspaper

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mmcdole/gofeed"
)

// FeedItem is one entry of an RSS, Atom or JSON feed.
type FeedItem struct {
	Link      string
	Title     string
	Published time.Time // zero when the feed gives no date
}

// FeedResult is what FetchFeed got: the feed's items, or nothing new.
type FeedResult struct {
	// Kind is "rss", "atom", "json" or, for a news sitemap, "sitemap".
	Kind  string
	Title string
	Items []FeedItem
	// NotModified is true when the server answered 304 to the validators
	// given: the feed has not changed since they were taken.
	NotModified bool
	// ETag and LastModified are the validators for the next fetch.
	ETag         string
	LastModified string
	Status       int // the HTTP status
}

// ErrNotFeed is returned for a URL that answers with something other
// than an RSS, Atom or JSON feed.
var ErrNotFeed = errors.New("newspaper: not a feed")

// FetchFeed downloads and parses one feed. etag and lastModified, when
// set, come from the previous FeedResult: the server can then answer 304,
// and NotModified is set. It sends the User-Agent cfg chooses for the
// feed's host, as page requests do.
func FetchFeed(ctx context.Context, feedURL, etag, lastModified string, cfg *Config) (res *FeedResult, err error) {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	ev := FetchEvent{URL: feedURL, FinalURL: feedURL, Kind: "feed", Start: time.Now()}
	release := cfg.Throttle.acquire(feedURL)
	defer release()
	ev.Wait = time.Since(ev.Start)
	if cfg.OnFetch != nil {
		reqFrom := time.Now()
		defer func() {
			ev.Took, ev.Err = time.Since(reqFrom), err
			if res != nil {
				ev.Status = res.Status
				if res.NotModified {
					ev.Cache = "revalidated"
				}
			}
			cfg.OnFetch(ev)
		}()
	}
	if cfg.RequestTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, cfg.RequestTimeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/feed+json, application/xml;q=0.9, text/xml;q=0.8, */*;q=0.5")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if lastModified != "" {
		req.Header.Set("If-Modified-Since", lastModified)
	}
	client := &http.Client{Transport: newFallbackTransport(cfg.InsecureSkipVerify, cfg.UserAgent)}
	sent := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		cfg.Throttle.Observe(feedURL, 0, time.Since(sent), 0)
		return nil, fmt.Errorf("fetch %s: %w", feedURL, err)
	}
	cfg.Throttle.Observe(feedURL, resp.StatusCode, time.Since(sent), ParseRetryAfter(resp.Header.Get("Retry-After"), time.Now()))
	defer func() { _ = resp.Body.Close() }()
	res = &FeedResult{Status: resp.StatusCode, ETag: resp.Header.Get("ETag"), LastModified: resp.Header.Get("Last-Modified")}
	if resp.StatusCode == http.StatusNotModified {
		res.NotModified = true
		if res.ETag == "" {
			res.ETag = etag
		}
		if res.LastModified == "" {
			res.LastModified = lastModified
		}
		return res, nil
	}
	if resp.StatusCode >= 400 {
		return res, fmt.Errorf("fetch %s: HTTP %d", feedURL, resp.StatusCode)
	}
	limit := cfg.MaxBytes
	if limit <= 0 {
		limit = 20 << 20
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	ev.Bytes = int64(len(body))
	if err != nil {
		return res, fmt.Errorf("fetch %s: %w", feedURL, err)
	}
	feed, err := gofeed.NewParser().ParseString(string(body))
	if err != nil {
		if items, ok := sitemapFeedItems(body); ok {
			res.Kind, res.Items = "sitemap", items
			return res, nil
		}
		return res, fmt.Errorf("%w: %s", ErrNotFeed, feedURL)
	}
	res.Kind = feed.FeedType
	res.Title = strings.TrimSpace(feed.Title)
	for _, item := range feed.Items {
		if !strings.HasPrefix(item.Link, "http") {
			continue
		}
		it := FeedItem{Link: item.Link, Title: strings.TrimSpace(item.Title)}
		if item.PublishedParsed != nil {
			it.Published = *item.PublishedParsed
		} else if item.UpdatedParsed != nil {
			it.Published = *item.UpdatedParsed
		}
		res.Items = append(res.Items, it)
	}
	return res, nil
}

// sitemapFeedItems reads a sitemap's entries as feed items, dated by their
// news publication date or else their lastmod; ok is false for anything
// but a sitemap that lists pages (an index lists sitemaps).
func sitemapFeedItems(body []byte) ([]FeedItem, bool) {
	var doc sitemapDoc
	if xml.Unmarshal(body, &doc) != nil || doc.XMLName.Local != "urlset" || len(doc.URLs) == 0 {
		return nil, false
	}
	items := make([]FeedItem, 0, len(doc.URLs))
	for _, e := range doc.URLs {
		link := strings.TrimSpace(e.Loc)
		if !strings.HasPrefix(link, "http") {
			continue
		}
		date := sitemapDate(e.News.Published)
		if date.IsZero() {
			date = sitemapDate(e.LastMod)
		}
		items = append(items, FeedItem{Link: link, Title: strings.TrimSpace(e.News.Title), Published: date})
	}
	return items, true
}
