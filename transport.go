// SPDX-License-Identifier: MIT

package newspaper

import (
	"crypto/tls"
	"net/http"
	"strings"
	"sync"
	"time"
)

// h1Hosts are the hosts that reset an HTTP/2 request: they are fetched
// over HTTP/1.1 from then on, for the life of the process.
var h1Hosts sync.Map

// fallbackTransport fetches over HTTP/2 where the server offers it, and
// retries a request over HTTP/1.1 when the server resets the HTTP/2
// stream (some CDNs do so for clients they don't recognise; curl and
// browsers get a page).
//
// A site that answers 403 to the random browser User-Agent is asked once
// more under the library's own name (see namedHosts).
//
// It also sets the User-Agent of requests the crawler makes on its own,
// such as robots.txt, to the one the page requests send: those carry the
// name robots.txt rules are looked up under, and some sites stall any
// request without a browser's User-Agent.
type fallbackTransport struct {
	h2, h1 *http.Transport
	ua     string // the Config.UserAgent setting
}

func newFallbackTransport(insecure bool, ua string) *fallbackTransport {
	pair := &sharedTransports[0]
	if insecure {
		pair = &sharedTransports[1]
	}
	pair.once.Do(func() { pair.h2, pair.h1 = buildTransports(insecure) })
	return &fallbackTransport{h2: pair.h2, h1: pair.h1, ua: ua}
}

// sharedTransports are the process's two transport pairs, one verifying
// certificates and one not. Every fetch shares them, so connections and
// TLS sessions are reused across pages and crawls; a pair per page
// reused nothing and left each connection open until the server closed
// it (about 950 at once in a crawl of 14,000 sites).
var sharedTransports [2]struct {
	once   sync.Once
	h2, h1 *http.Transport
}

func buildTransports(insecure bool) (h2, h1 *http.Transport) {
	tc := &tls.Config{ClientSessionCache: tls.NewLRUClientSessionCache(4096)}
	if insecure {
		tc.InsecureSkipVerify = true //nolint:gosec // opt-in
	}
	pool := func(t *http.Transport) *http.Transport {
		t.Proxy = http.ProxyFromEnvironment
		t.DialContext = sharedResolver.dial
		t.MaxIdleConns = 1024     // across all sites
		t.MaxIdleConnsPerHost = 2 // a site gets few requests in a row
		t.IdleConnTimeout = 30 * time.Second
		t.TLSHandshakeTimeout = 10 * time.Second
		t.ExpectContinueTimeout = time.Second
		return t
	}
	h2 = pool(&http.Transport{TLSClientConfig: tc, ForceAttemptHTTP2: true})
	h1 = pool(&http.Transport{TLSClientConfig: tc.Clone(),
		TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}})
	h1.TLSClientConfig.ClientSessionCache = tc.ClientSessionCache
	return h2, h1
}

func (t *fallbackTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if want := userAgentFor(t.ua, req.URL.Hostname()); req.Header.Get("User-Agent") != want {
		req = req.Clone(req.Context())
		req.Header.Set("User-Agent", want)
	}
	resp, err := t.send(req)
	if err != nil || resp.StatusCode != http.StatusForbidden || !retryable(req) ||
		(t.ua != "" && t.ua != UserAgentRandom && t.ua != UserAgentLegacy) {
		return resp, err
	}
	// Refused with a browser's User-Agent: try once under the library's
	// own name, and keep it for the host if that gets in.
	key := strings.TrimPrefix(strings.ToLower(req.URL.Hostname()), "www.")
	if _, tried := namedTried.LoadOrStore(key, true); tried {
		return resp, nil // the name was tried for this host already
	}
	named := req.Clone(req.Context())
	named.Header.Set("User-Agent", NamedUserAgent())
	retry, rerr := t.send(named)
	if rerr != nil || retry.StatusCode == http.StatusForbidden {
		if rerr == nil {
			_ = retry.Body.Close()
		}
		return resp, nil
	}
	_ = resp.Body.Close()
	namedHosts.Store(key, true)
	return retry, nil
}

// namedTried are the hosts the library's own name has been tried on
// after a 403, so each host is asked under it at most once.
var namedTried sync.Map

// send makes one request, over HTTP/1.1 for hosts that reset HTTP/2.
func (t *fallbackTransport) send(req *http.Request) (*http.Response, error) {
	host := req.URL.Host
	if _, ok := h1Hosts.Load(host); ok {
		return t.h1.RoundTrip(req)
	}
	resp, err := t.h2.RoundTrip(req)
	if err != nil && isHTTP2Reset(err) && retryable(req) {
		h1Hosts.Store(host, true)
		return t.h1.RoundTrip(req.Clone(req.Context()))
	}
	return resp, err
}

// retryable reports whether req can be sent again as it is.
func retryable(req *http.Request) bool {
	return req.Body == nil && (req.Method == http.MethodGet || req.Method == http.MethodHead)
}

// isHTTP2Reset reports whether err is the server ending an HTTP/2 stream
// or connection with an error.
func isHTTP2Reset(err error) bool {
	s := err.Error()
	return strings.Contains(s, "stream error") || strings.Contains(s, "http2:") ||
		strings.Contains(s, "INTERNAL_ERROR") || strings.Contains(s, "PROTOCOL_ERROR") ||
		strings.Contains(s, "REFUSED_STREAM")
}
