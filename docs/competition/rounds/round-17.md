# Round 17

2026-12-17 16:57–17:56 UTC (59 minutes). Go [`1ebd7c4`](https://github.com/rangertaha/gnews/commit/1ebd7c4), Rust `5ea8bd2`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 14,167 | 13,322 |
| Sites with articles | 603 | 1,007 |
| Sites crawled | 14,344 | 14,344 |
| Crawls without error | 11,194 | 10,500 |
| Crawls that failed | 3,150 | 3,844 |
| Peak memory (MB) | 2,286 | 2,556 |
| CPU time (s) | 1,908 | 3,650 |

```{image} ../../_static/competition/rounds/round-17.svg
:alt: Articles saved by each tool over round 17, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 300 | 300 |
| Accuracy | 92% | 92% |
| Dead sites found dead | 75% | 83% |
| Live sites called dead | 3 | 11 |

Of the 14,344 domains both had decided 14,344 and agreed on 13,438. Go called 3,148 dead, Rust 3,838.

- Go's errors: dns 1,182, blocked 749, timeout 378, tls 312, refused 162.
- Rust's errors: dns 1,327, blocked 1,162, timeout 509, refused 216, tls 204.

## Notes from the run

Final: Go 14,167 articles from 603 sites, Rust 13,322 from 1,007 sites;
both decided all 14,344. Go saves in batches (mean 3 an article run);
Rust leads breadth by 400 sites.

Iteration 16 compare (compare.py): Go leads on articles (14,618 vs
12,369), feeds tracked (14,282 vs 2,954) and probe accuracy (276 vs 264);
Rust leads on sites with articles (921 vs 621) and domains won (723 vs
481). Rust's next work: its 352 extra "blocked" sites and feed discovery.
Go's: breadth, i.e. why 300 more sites yield articles to Rust.

Go for iteration 18 (2fa8184): 613 of the 644 sites only Rust got
articles from were live to Go but never crawled, and Go checked about
320 of its 14,282 feeds in the hour. Feed rounds now check up to 500 due
feeds and save up to 1,000 articles (were 20 and 100), and 64 sources
are crawled at once (was 16).
Then feda912: the governor keeps a CPU share (the stages after a
download) and a network share that follows memory only (downloads,
probes, feed checks, sites at once). At 16 minutes of iteration 17, at
machine load 15-22, the single CPU-driven share had cut Go to 17
downloads and 8 probes: 5,309 sites probed to Rust's 14,344, 3,804
articles to 5,595. Iteration 18 runs feda912.
Rust for iteration 18 (59f0c71, on 384cfd1): entity co-occurrence counted in SQL over a candidate's latest 200 articles (entity writes were 500 ms an article in iteration 17), and a full enrichment queue leaves articles unenriched (daemon_enrich_deferred_total). 384cfd1: fetchers 16 -> 128 and crawl workers
8 -> 64 by default (in iteration 16 Rust had at most 16 downloads in
flight and never crawled dailymail.com or ctvnews.ca); a 401/403/429
answer now marks a site "blocked", not an error, so compare.py's error
class for those sites is empty on both sides (487 sites were dead to
Rust but live to Go in iteration 16 for this reason).
