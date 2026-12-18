# Round 04

2026-12-17 01:57–02:56 UTC (59 minutes). Go [`9388f1f`](https://github.com/rangertaha/gnews/commit/9388f1f), Rust `eccd7c8`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 5,245 | 2,487 |
| Sites with articles | 310 | 128 |
| Sites crawled | 12,803 | 14,344 |
| Crawls without error | 9,602 | 10,281 |
| Crawls that failed | 3,201 | 4,063 |
| Peak memory (MB) | 1,223 | 3,312 |
| CPU time (s) | 1,747 | 2,403 |

```{image} ../../_static/competition/rounds/round-04.svg
:alt: Articles saved by each tool over round 4, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 218 | 300 |
| Accuracy | 93% | 91% |
| Dead sites found dead | 51% | 83% |
| Live sites called dead | 5 | 14 |

Of the 14,344 domains both had decided 12,715 and agreed on 12,033. Go called 3,168 dead, Rust 4,063.

- Go's errors: dns 1,246, blocked 743, tls 514, timeout 311, refused 142.
- Rust's errors: non_public 1,345, blocked 1,069, timeout 475, tls 416, dns 263.

## Notes from the run

First iteration with probes on both sides (Rust's shipped early, in
eccd7c8). Rust's probes decided all 14,344 sites in about 25 minutes
(10,289 up, 4,055 down); Go's batched probe loop waited out each batch's
slowest silent site (20 s timeout) and was at 3,277 after 17 minutes.
Go saved more news meanwhile: at 17 minutes 2,384 articles from 152 sites
against Rust's 844 from 50. Rust then fell to share 0.08 (2 requests):
its body model retrained every 12 labelled pages, re-parsing up to 2,000
stored pages on 4 threads (~1.4 cores, ~490 MB/min of reads), which its
own-CPU governor charged to the crawl. Go retrained twice in 20 minutes
(F1 0.901 against the shipped 0.892).

Go change for iteration 5 (ce57747): probes keep twice the allowed
downloads in flight, refilled as each ends; homepages streamed. Rust for
iteration 5: 34c7217 (half-core governor floor), retrain fix to follow.

Iteration 4 result (02:55): Go decided 12,715 sites, Rust all 14,344.
Against the neutral 300-site sample, Go 248 right / 22 wrong (91.9% of
those it decided), Rust 272 / 28 (90.7%). On 12,715 sites both decided
they agree on 12,033 (94.6%). Go saved 5,108 articles from 304 sites,
Rust 2,388 from 128; CPU 1,675 s against 2,259 s; peak memory 940 MB
against 3,109 MB. Split: Rust on liveness, Go on news.

Where they differ: most "wrong live" verdicts on both sides are 402/403
answers the neutral check (a plain urllib GET) got and a browser User-Agent
does not (desmoinesregister.com, dailycomet.com): a definition gap, not a
tool error. Go's real misses: dead on TLS errors where plain http works,
and on DNS where the router failed (40 of 43 such sites resolve now).
Fixed for iteration 6.
