# Well-Known News Websites

`newspaper popular` (or `newspaper.PopularURLs()`) lists about 200 news sites
collected by newspaper4k's maintainers; it is a convenient starting list for
crawls.

The table shows how sites behaved in the latest [benchmark](benchmarks.md) run
(December 2026, articles picked from Google News). Sites change their markup
and their bot protection often, so treat it as a snapshot.

| Site | newspaper (Go) | newspaper4k | Notes |
|---|---|---|---|
| theguardian.com | ✅ | ✅ | newspaper4k adds the domain and URL slugs to the authors |
| cnbc.com, nbcnews.com | ✅ | ✅ | body split across blocks; newspaper4k keeps only part |
| espn.com | ✅ | ✅ | serves an empty challenge page to browser-like User-Agents; newspaper4k lists related stories' bylines as authors |
| usatoday.com | ✅ | ❌ | newspaper4k gets HTTP 402 |
| cbsnews.com, pbs.org, aljazeera.com | ✅ | ✅ | |
| theverge.com, 9to5mac.com, 404media.co, theregister.com | ✅ | ✅ | |
| space.com, scitechdaily.com | ✅ | ✅ | |
| variety.com, harpersbazaar.com | ✅ | ✅ | |
| finance.yahoo.com, patch.com | ✅ | ✅ | |
| local TV (wtae.com, ksat.com) | ✅ | ✅ | several headline variants on the page |
| nytimes.com, reuters.com | ⛔ | ⛔ | PerimeterX bot protection |
| apnews.com, politico.com | ⛔ | ⛔ | Cloudflare challenge |

For blocked sites, see [Known issues](known_issues.md#bot-protection).
