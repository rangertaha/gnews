# Round 01

2026-12-16 23:19–00:00 UTC (41 minutes). Go [`1211503`](https://github.com/rangertaha/gnews/commit/1211503), Rust `64b8b55`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 1,715 | 3,480 |
| Sites with articles | 146 | 261 |
| Sites crawled | 230 | 501 |
| Crawls without error | 115 | 384 |
| Crawls that failed | 115 | 117 |
| Peak memory (MB) | 659 | 3,134 |
| CPU time (s) | – | 1,507 |

```{image} ../../_static/competition/rounds/round-01.svg
:alt: Articles saved by each tool over round 1, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 5 | 4 |
| Accuracy | 100% | 100% |
| Dead sites found dead | 1.2% | 0% |
| Live sites called dead | 0 | 0 |

Of the 14,344 domains both had decided 61 and agreed on 58. Go called 115 dead, Rust 107.

- Go's errors: dns 36, blocked 32, tls 18, other 10, timeout 10.
- Rust's errors: blocked 37, non_public 34, refused 29, server 4, not_found 3.

## Notes from the run

| | Go | Rust |
|---|---|---|
| Ran for | 5 min: crashed 23:24 (panic in the head check) | 36 min |
| Sites decided (live / dead) | 190 / 115 | 340 / 107 |
| Articles | 1,572 | 3,062 |
| Sites with articles | 113 | 220 |
| Verdicts both made | 61, agree on 58 | |
| Concurrency at peak | 10.4x: 332 requests, 166 sites at once | 4x: 64 requests, 8 sites |
| CPU in the first 4 min | 230 s | ~30 s |

Winner: Rust (Go stopped). Before it crashed Go was decided on 230 sites in 5
minutes, Rust on 447 in 36.

Go fixes for iteration 2:
- the head check's `</head>` offset ran past the buffer on bytes that grow
  when lower-cased (the crash);
- a panic in one download, site, feed or job now fails only that piece;
- 24heures.ca/.ch were called dead on colly's "already visited" for a
  redirect chain back to www (a live site taken for dead).
