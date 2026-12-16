// SPDX-License-Identifier: MIT

package newspaper

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// cacheTransport is an on-disk HTTP cache in front of the fetcher: a GET
// it answered 200 to before is served from disk while fresh, and is
// revalidated with If-None-Match / If-Modified-Since once stale, so an
// unchanged page costs a 304 instead of its body.
//
// A response is fresh for its Cache-Control max-age (capped at maxTTL),
// else for minTTL. Responses marked no-store, larger than maxBytes, or not
// 200 are not kept.
type cacheTransport struct {
	next     http.RoundTripper
	dir      string
	minTTL   time.Duration
	maxTTL   time.Duration
	maxBytes int64
	now      func() time.Time
}

// cacheKeep is how long an entry nobody asked for is kept on disk.
const cacheKeep = 7 * 24 * time.Hour

// pruned holds, per cache dir, when this process last pruned it (Unix
// seconds, an *atomic.Int64). A long-running service prunes once a day.
var pruned sync.Map

// pruneEvery is how often a cache dir is pruned.
const pruneEvery = 24 * time.Hour

// cacheMeta is the first line of a cache file; the body follows it.
type cacheMeta struct {
	URL      string      `json:"url"`
	Status   int         `json:"status"`
	Header   http.Header `json:"header"`
	StoredAt time.Time   `json:"stored_at"` // when the entry was last fetched or revalidated
	FreshFor int64       `json:"fresh_for"` // seconds it is fresh for after StoredAt
}

func newCacheTransport(next http.RoundTripper, cfg *Config) http.RoundTripper {
	if cfg.HTTPCache == nil || !*cfg.HTTPCache {
		return next
	}
	dir := cfg.HTTPCacheDir
	if dir == "" {
		base := cfg.CacheDir
		if base == "" {
			ucd, err := os.UserCacheDir()
			if err != nil {
				return next
			}
			base = filepath.Join(ucd, "newspaper")
		}
		dir = filepath.Join(base, "http")
	}
	t := &cacheTransport{next: next, dir: dir, minTTL: cfg.HTTPCacheMinTTL, maxTTL: cfg.HTTPCacheMaxTTL,
		maxBytes: cfg.MaxBytes, now: time.Now}
	t.maybePrune()
	return t
}

// maybePrune starts pruning the cache dir if this process hasn't in the
// last pruneEvery.
func (t *cacheTransport) maybePrune() {
	v, _ := pruned.LoadOrStore(t.dir, new(atomic.Int64))
	last := v.(*atomic.Int64)
	now := time.Now()
	prev := last.Load()
	if prev != 0 && now.Sub(time.Unix(prev, 0)) < pruneEvery {
		return
	}
	if last.CompareAndSwap(prev, now.Unix()) {
		go t.prune(now)
	}
}

func (t *cacheTransport) path(rawURL string) string {
	sum := sha256.Sum256([]byte(rawURL))
	h := hex.EncodeToString(sum[:])
	return filepath.Join(t.dir, h[:2], h)
}

func cacheable(req *http.Request) bool {
	return req.Method == http.MethodGet && req.Header.Get("Range") == "" &&
		!strings.Contains(strings.ToLower(req.Header.Get("Cache-Control")), "no-cache")
}

func (t *cacheTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !cacheable(req) {
		return t.next.RoundTrip(req)
	}
	t.maybePrune()
	key := req.URL.String()
	meta, body, ok := t.load(key)
	if ok && t.now().Before(meta.StoredAt.Add(time.Duration(meta.FreshFor)*time.Second)) {
		return cachedResponse(req, meta, body, "HIT"), nil
	}
	if ok {
		req = req.Clone(req.Context())
		if v := meta.Header.Get("ETag"); v != "" {
			req.Header.Set("If-None-Match", v)
		}
		if v := meta.Header.Get("Last-Modified"); v != "" {
			req.Header.Set("If-Modified-Since", v)
		}
	}
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if ok && resp.StatusCode == http.StatusNotModified {
		_ = resp.Body.Close()
		for _, h := range []string{"ETag", "Last-Modified", "Cache-Control", "Expires", "Date"} {
			if v := resp.Header.Get(h); v != "" {
				meta.Header.Set(h, v)
			}
		}
		meta.StoredAt, meta.FreshFor = t.now(), t.freshFor(meta.Header)
		t.store(meta, body)
		return cachedResponse(req, meta, body, "REVALIDATED"), nil
	}
	if strings.Contains(strings.ToLower(resp.Header.Get("Cache-Control")), "no-store") {
		return resp, nil
	}
	if gone := resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone; gone {
		// A missing page is remembered (RFC 9111 lets a cache keep 404s and
		// 410s): a site with no /feed is not asked for it on every crawl.
		t.store(cacheMeta{URL: key, Status: resp.StatusCode, Header: resp.Header.Clone(), StoredAt: t.now(),
			FreshFor: max(t.freshFor(resp.Header), int64(notFoundTTL/time.Second))}, nil)
		return resp, nil
	}
	if resp.StatusCode != http.StatusOK {
		return resp, nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, t.limit()+1))
	if err != nil {
		_ = resp.Body.Close()
		return nil, err
	}
	if int64(len(data)) > t.limit() {
		// Too big to cache: hand the fetcher the whole body, read so far
		// and the rest, and let its own size limit apply.
		resp.Body = readCloser{io.MultiReader(bytes.NewReader(data), resp.Body), resp.Body}
		return resp, nil
	}
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(data))
	t.store(cacheMeta{URL: key, Status: resp.StatusCode, Header: resp.Header.Clone(), StoredAt: t.now(),
		FreshFor: t.freshFor(resp.Header)}, data)
	return resp, nil
}

// notFoundTTL is how long a 404 or 410 stays fresh, whatever the cap on
// pages' freshness: a missing page rarely appears.
const notFoundTTL = 6 * time.Hour

func (t *cacheTransport) limit() int64 {
	if t.maxBytes > 0 {
		return t.maxBytes
	}
	return 10 << 20
}

// freshFor is how many seconds a response with header h is fresh for.
func (t *cacheTransport) freshFor(h http.Header) int64 {
	ttl := t.minTTL
	cc := strings.ToLower(h.Get("Cache-Control"))
	if !strings.Contains(cc, "no-cache") && !strings.Contains(cc, "must-revalidate") {
		for _, part := range strings.Split(cc, ",") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(part), "max-age="); ok {
				if n, err := strconv.ParseInt(v, 10, 64); err == nil {
					ttl = max(ttl, time.Duration(n)*time.Second)
				}
			}
		}
	}
	if t.maxTTL > 0 {
		ttl = min(ttl, t.maxTTL)
	}
	return int64(ttl / time.Second)
}

func cachedResponse(req *http.Request, meta cacheMeta, body []byte, how string) *http.Response {
	h := meta.Header.Clone()
	h.Set("X-Newspaper-Cache", how)
	return &http.Response{Status: http.StatusText(meta.Status), StatusCode: meta.Status, Proto: "HTTP/1.1",
		ProtoMajor: 1, ProtoMinor: 1, Header: h, Body: io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)), Request: req}
}

func (t *cacheTransport) load(key string) (cacheMeta, []byte, bool) {
	f, err := os.Open(t.path(key))
	if err != nil {
		return cacheMeta{}, nil, false
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReader(f)
	line, err := r.ReadBytes('\n')
	if err != nil {
		return cacheMeta{}, nil, false
	}
	var meta cacheMeta
	if json.Unmarshal(line, &meta) != nil || meta.URL != key {
		return cacheMeta{}, nil, false
	}
	body, err := io.ReadAll(r)
	if err != nil {
		return cacheMeta{}, nil, false
	}
	return meta, body, true
}

// store writes an entry atomically; a failure only costs the cache.
func (t *cacheTransport) store(meta cacheMeta, body []byte) {
	p := t.path(meta.URL)
	if os.MkdirAll(filepath.Dir(p), 0o755) != nil {
		return
	}
	line, err := json.Marshal(meta)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return
	}
	_, werr := tmp.Write(append(line, '\n'))
	if werr == nil {
		_, werr = tmp.Write(body)
	}
	if cerr := tmp.Close(); werr != nil || cerr != nil || os.Rename(tmp.Name(), p) != nil {
		_ = os.Remove(tmp.Name())
	}
}

// prune deletes entries not fetched or revalidated for cacheKeep, and
// leftover temporary files.
func (t *cacheTransport) prune(now time.Time) {
	cutoff := now.Add(-cacheKeep)
	_ = filepath.WalkDir(t.dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(p)
		}
		return nil
	})
}

// readCloser reads from one reader and closes another.
type readCloser struct {
	io.Reader
	io.Closer
}
