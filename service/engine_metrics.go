// SPDX-License-Identifier: MIT

package service

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	newspaper "github.com/rangertaha/gnews"
)

// engineMetrics measure where the crawl's requests and time go and how
// well its choices turn out, to find what to improve next:
//
//   - fetches_total and fetch_{wait,request}_seconds: every request by kind
//     of page (homepage, section, feed, sitemap, robots, article, search),
//     status class and cache use, and how long it waited for its turn and
//     took;
//   - article_outcomes_total: what each article fetch came to (new,
//     not_article, http_404, ...): the waste;
//   - discovery_lag_seconds: saved minus published, for news under 48h old;
//   - feed_new_items: new items per feed check (0: checked too often);
//   - link_calibration_total: articles saved or not per link-score bucket;
//   - extraction_drift_total: sites whose body length or field fill rate
//     fell by half against their own average (a changed layout).
type engineMetrics struct {
	fetches      *prometheus.CounterVec
	fetchWait    *prometheus.HistogramVec
	fetchBytes   *prometheus.HistogramVec
	fetchTime    *prometheus.HistogramVec
	outcomes     *prometheus.CounterVec
	lag          prometheus.Histogram
	feedNew      prometheus.Histogram
	calibration  *prometheus.CounterVec
	drift        prometheus.Counter
	fieldMissing *prometheus.CounterVec

	mu    sync.Mutex
	sites map[string]*siteShape // rolling extraction shape per site
}

func newEngineMetrics() *engineMetrics {
	const ns = "newspaper"
	secs := []float64{.01, .05, .1, .25, .5, 1, 2.5, 5, 10, 30, 60}
	return &engineMetrics{
		fetches: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: ns, Name: "fetches_total", Help: "Page requests by kind of page, status class and cache use.",
		}, []string{"kind", "status", "cache"}),
		fetchBytes: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: ns, Name: "fetch_bytes", Help: "Size of a fetched page, after decompression, by page kind.",
			Buckets: prometheus.ExponentialBuckets(1024, 4, 8), // 1 KiB to 16 MiB
		}, []string{"kind"}),
		fetchWait: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: ns, Name: "fetch_wait_seconds", Help: "Time a request waited for its site's turn (politeness).", Buckets: secs,
		}, []string{"kind"}),
		fetchTime: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: ns, Name: "fetch_request_seconds", Help: "Time a request took, after its wait.", Buckets: secs,
		}, []string{"kind"}),
		outcomes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: ns, Name: "article_outcomes_total", Help: "What article fetches came to: new, or why not.",
		}, []string{"outcome"}),
		lag: prometheus.NewHistogram(prometheus.HistogramOpts{
			Namespace: ns, Name: "discovery_lag_seconds", Help: "Saved time minus published time, for articles under 48h old.",
			Buckets: []float64{60, 300, 900, 1800, 3600, 7200, 14400, 28800, 57600, 86400, 172800},
		}),
		feedNew: prometheus.NewHistogram(prometheus.HistogramOpts{
			Namespace: ns, Name: "feed_new_items", Help: "New items found per feed check.",
			Buckets: []float64{0, 1, 2, 5, 10, 20, 50, 100},
		}),
		calibration: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: ns, Name: "link_calibration_total", Help: "Article links fetched, by link-model score bucket and whether an article was saved.",
		}, []string{"bucket", "article"}),
		drift: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: ns, Name: "extraction_drift_total", Help: "Times a site's body length or field fill rate fell by half against its own average.",
		}),
		fieldMissing: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: ns, Name: "article_fields_missing_total", Help: "Saved articles without a field: title, authors, publish_date, image.",
		}, []string{"field"}),
		sites: map[string]*siteShape{},
	}
}

func (e *engineMetrics) collectors() []prometheus.Collector {
	return []prometheus.Collector{e.fetches, e.fetchBytes, e.fetchWait, e.fetchTime, e.outcomes, e.lag, e.feedNew, e.calibration,
		e.drift, e.fieldMissing}
}

// fetched records one request (Config.OnFetch).
func (e *engineMetrics) fetched(ev newspaper.FetchEvent) {
	status := "error"
	if ev.Status > 0 {
		status = fmt.Sprintf("%dxx", ev.Status/100)
	}
	cache := ev.Cache
	if cache == "" {
		cache = "miss"
	}
	e.fetches.WithLabelValues(ev.Kind, status, cache).Inc()
	e.fetchWait.WithLabelValues(ev.Kind).Observe(ev.Wait.Seconds())
	e.fetchTime.WithLabelValues(ev.Kind).Observe(ev.Took.Seconds())
	if ev.Bytes > 0 {
		e.fetchBytes.WithLabelValues(ev.Kind).Observe(float64(ev.Bytes))
	}
}

// articleDone records what an article fetch came to, with the link score
// it was fetched at.
func (e *engineMetrics) articleDone(outcome string, score float64) {
	e.outcomes.WithLabelValues(outcome).Inc()
	if math.IsNaN(score) {
		return
	}
	b := min(max(int(score*10), 0), 9)
	e.calibration.WithLabelValues(fmt.Sprintf("%.1f", float64(b)/10), fmt.Sprint(outcome == "new")).Inc()
}

// saved records a saved article: how late it was found, which fields it
// lacks, and whether its site's extraction changed shape.
func (e *engineMetrics) saved(a *newspaper.Article, site string, now time.Time) {
	published := a.PublishDate
	if published.IsZero() {
		published = a.Listed
	}
	if !published.IsZero() {
		if lag := now.Sub(published); lag >= 0 && lag < 48*time.Hour {
			e.lag.Observe(lag.Seconds())
		}
	}
	filled := 0
	for _, f := range []struct {
		name string
		ok   bool
	}{
		{"title", strings.TrimSpace(a.Title) != ""},
		{"authors", len(a.Authors) > 0},
		{"publish_date", !a.PublishDate.IsZero()},
		{"image", a.TopImage != ""},
	} {
		if f.ok {
			filled++
		} else {
			e.fieldMissing.WithLabelValues(f.name).Inc()
		}
	}
	if e.shape(site).add(float64(len(a.Text)), float64(filled)/4) {
		e.drift.Inc()
	}
}

func (e *engineMetrics) shape(site string) *siteShape {
	e.mu.Lock()
	defer e.mu.Unlock()
	sh := e.sites[site]
	if sh == nil {
		sh = &siteShape{}
		e.sites[site] = sh
	}
	return sh
}

// siteShape is a site's rolling body length and field fill rate: a slow
// average (its usual shape) and a fast one (its last few articles).
type siteShape struct {
	mu                 sync.Mutex
	n                  int
	slowLen, fastLen   float64
	slowFill, fastFill float64
	drifted            bool
}

// add takes one article's body length and fill rate and reports whether
// the site just drifted: after 20 articles, its last few averaging under
// half its usual body length or fill rate. A drift is reported once, until
// the site recovers.
func (s *siteShape) add(length, fill float64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	const slow, fast = 0.02, 0.3
	if s.n == 0 {
		s.slowLen, s.fastLen, s.slowFill, s.fastFill = length, length, fill, fill
	}
	s.n++
	s.fastLen += fast * (length - s.fastLen)
	s.fastFill += fast * (fill - s.fastFill)
	low := s.n >= 20 && (s.fastLen < s.slowLen/2 || s.fastFill < s.slowFill/2)
	if !low {
		// Only learn the usual shape from articles that look usual.
		s.slowLen += slow * (length - s.slowLen)
		s.slowFill += slow * (fill - s.slowFill)
	}
	switch {
	case low && !s.drifted:
		s.drifted = true
		return true
	case !low:
		s.drifted = false
	}
	return false
}
