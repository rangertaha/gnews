# Round 23

2026-12-17 22:59–23:56 UTC (57 minutes). Go [`2467b59`](https://github.com/rangertaha/gnews/commit/2467b59), Rust `a7cc1d6`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 16,484 | 21,379 |
| Sites with articles | 1,255 | 1,773 |
| Sites crawled | 2,386 | 14,344 |
| Crawls without error | 1,680 | 11,625 |
| Crawls that failed | 706 | 2,719 |
| Peak memory (MB) | 2,598 | 3,332 |
| CPU time (s) | 1,381 | 5,982 |

```{image} ../../_static/competition/rounds/round-23.svg
:alt: Articles saved by each tool over round 23, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 40 | 300 |
| Accuracy | 92% | 87% |
| Dead sites found dead | 12% | 65% |
| Live sites called dead | 2 | 10 |

Of the 14,344 domains both had decided 2,774 and agreed on 2,524. Go called 703 dead, Rust 2,717.

- Go's errors: dns 226, blocked 164, tls 113, timeout 78, dns_fail 48.
- Rust's errors: dns 1,335, timeout 504, refused 213, tls 212, dns_fail 156.

## Extraction quality

A random sample of each tool's articles (40 per tool) checked against trafilatura on the page fetched fresh.

| | Go | Rust |
|---|---|---|
| Articles checked | 37 | 39 |
| Title matches | 100% | 92% |
| Body token F1 | 0.88 | 0.95 |
| Body starts right | 81% | 95% |
| Body ends right | 76% | 85% |
| Authors match | 86% | 83% |
| Same publish day | 84% | 82% |
| Junk lines per article | 0.05 | 0.05 |
