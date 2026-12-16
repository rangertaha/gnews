// SPDX-License-Identifier: MIT

package newspaper

import (
	"hash/fnv"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"

	"github.com/rangertaha/newspaper/internal/uagent"
)

// Special Config.UserAgent values.
const (
	// UserAgentRandom (the default) sends a current desktop browser's
	// User-Agent, picked at random for each host and kept for that host
	// for the life of the process, so a site sees one consistent browser.
	UserAgentRandom = "random"
	// UserAgentNamed sends the library's own name, version and link:
	// NamedUserAgent().
	UserAgentNamed = "named"
	// UserAgentLegacy picks, like UserAgentRandom, one User-Agent per host,
	// from the 9,371 browser strings of github.com/rangertaha/uagent.
	// Those are browsers from about 2005 to 2014, which bot protection is
	// more likely to challenge than current ones.
	UserAgentLegacy = "legacy"
)

// BrowserUserAgents are the User-Agents UserAgentRandom picks from:
// current desktop browsers on Windows, macOS and Linux. Replace it before
// the first request to pick from a list of your own.
var BrowserUserAgents = slices.Clip(currentBrowsers)

// currentBrowsers are recent desktop browsers' User-Agents.
var currentBrowsers = []string{
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36",
	"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36 Edg/143.0.0.0",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:146.0) Gecko/20100101 Firefox/146.0",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:146.0) Gecko/20100101 Firefox/146.0",
	"Mozilla/5.0 (X11; Linux x86_64; rv:146.0) Gecko/20100101 Firefox/146.0",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.1 Safari/605.1.15",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Safari/605.1.15",
}

// namedHosts are the hosts that refused the browser User-Agent and
// accepted the library's own name: with UserAgentRandom they get
// NamedUserAgent() from then on, for the life of the process. Some bot
// protection refuses a browser's User-Agent from a client that doesn't
// otherwise look like that browser, and lets a named crawler in.
var namedHosts sync.Map

// uaSeed varies the pick between processes.
var uaSeed = rand.Uint32()

// userAgentFor returns the User-Agent to send to host under setting ua.
func userAgentFor(ua, host string) string {
	switch ua {
	case "", UserAgentRandom, UserAgentLegacy:
		key := strings.TrimPrefix(strings.ToLower(host), "www.")
		if _, ok := namedHosts.Load(key); ok {
			return NamedUserAgent()
		}
		pool := BrowserUserAgents
		if ua == UserAgentLegacy {
			pool = uagent.Browsers()
		}
		h := fnv.New32a()
		_, _ = h.Write([]byte(key))
		return pool[(h.Sum32()^uaSeed)%uint32(len(pool))]
	case UserAgentNamed:
		return NamedUserAgent()
	}
	return ua
}

// robotsAgent is the User-Agent robots.txt rules are looked up under for
// host: the one its pages are sent. With the random default that is a
// browser's, so the site's rules for browsers (in practice its * group)
// apply.
func robotsAgent(ua, host string) string {
	return userAgentFor(ua, host)
}
