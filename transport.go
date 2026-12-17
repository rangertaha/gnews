// SPDX-License-Identifier: MIT

package newspaper

import (
	"crypto/tls"
	"net/http"
	"strings"
	"sync"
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
	var tc *tls.Config
	if insecure {
		tc = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // opt-in
	}
	h2 := &http.Transport{Proxy: http.ProxyFromEnvironment, TLSClientConfig: tc, ForceAttemptHTTP2: true,
		DialContext: sharedResolver.dial}
	h1 := &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: sharedResolver.dial,
		// A non-nil, empty TLSNextProto turns HTTP/2 off.
		TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}}
	if tc != nil {
		h1.TLSClientConfig = tc.Clone()
	}
	return &fallbackTransport{h2: h2, h1: h1, ua: ua}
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
