# Round 22

2026-12-17 21:58–22:56 UTC (58 minutes). Go [`8554be6`](https://github.com/rangertaha/gnews/commit/8554be6), Rust `a7cc1d6`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 15,902 | 21,294 |
| Sites with articles | 1,182 | 1,704 |
| Sites crawled | 14,142 | 14,344 |
| Crawls without error | 10,859 | 11,624 |
| Crawls that failed | 3,283 | 2,720 |
| Peak memory (MB) | 3,202 | 3,254 |
| CPU time (s) | 1,631 | 5,880 |

```{image} ../../_static/competition/rounds/round-22.svg
:alt: Articles saved by each tool over round 22, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 294 | 300 |
| Accuracy | 92% | 89% |
| Dead sites found dead | 76% | 67% |
| Live sites called dead | 4 | 6 |

Of the 14,344 domains both had decided 14,238 and agreed on 13,166. Go called 3,279 dead, Rust 2,720.

- Go's errors: dns 1,183, blocked 836, timeout 389, tls 346, dns_fail 155.
- Rust's errors: dns 1,333, timeout 522, tls 214, refused 213, dns_fail 155.

## Extraction quality

A random sample of each tool's articles (40 per tool) checked against trafilatura on the page fetched fresh.

| | Go | Rust |
|---|---|---|
| Articles checked | 36 | 37 |
| Title matches | 100% | 97% |
| Body token F1 | 0.82 | 0.93 |
| Body starts right | 75% | 95% |
| Body ends right | 67% | 78% |
| Authors match | 89% | 89% |
| Same publish day | 89% | 86% |
| Junk lines per article | 0.03 | 0.19 |
