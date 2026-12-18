# Round 03

2026-12-17 00:57–01:56 UTC (59 minutes). Go [`01f7f95`](https://github.com/rangertaha/gnews/commit/01f7f95), Rust `f14d05c`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 572 | 2,176 |
| Sites with articles | 18 | 118 |
| Sites crawled | 38 | 210 |
| Crawls without error | 32 | 163 |
| Crawls that failed | 6 | 47 |
| Peak memory (MB) | 188 | 1,894 |
| CPU time (s) | 134 | 708 |

```{image} ../../_static/competition/rounds/round-03.svg
:alt: Articles saved by each tool over round 3, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 0 | 5 |
| Accuracy | 0% | 100% |
| Dead sites found dead | 0% | 1.2% |
| Live sites called dead | 0 | 0 |

Of the 14,344 domains both had decided 2 and agreed on 2. Go called 6 dead, Rust 45.

- Go's errors: blocked 3, dns 2, tls 1.
- Rust's errors: non_public 18, blocked 10, timeout 7, tls 4, server 2.

## Notes from the run

Both handicapped: Go's governor still counted other programs' load as its
own (held at 1 download at once for most of the hour), and Rust f14d05c
leaked a blocking HTTP client per site (563 threads and 2,100 file
descriptors after 17 minutes; fixed in Rust PR #66 for iteration 4).
