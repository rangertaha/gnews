# Round 13

2026-12-17 10:57–11:56 UTC (59 minutes). Go [`6ed4964`](https://github.com/rangertaha/gnews/commit/6ed4964), Rust `3ecf1b4`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 7,511 | 7,046 |
| Sites with articles | 437 | 457 |
| Sites crawled | 14,344 | 14,344 |
| Crawls without error | 11,005 | 10,580 |
| Crawls that failed | 3,339 | 3,764 |
| Peak memory (MB) | 2,503 | 3,279 |
| CPU time (s) | 3,091 | 1,708 |

```{image} ../../_static/competition/rounds/round-13.svg
:alt: Articles saved by each tool over round 13, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 300 | 300 |
| Accuracy | 93% | 90% |
| Dead sites found dead | 80% | 76% |
| Live sites called dead | 4 | 11 |

Of the 14,344 domains both had decided 14,344 and agreed on 13,603. Go called 3,339 dead, Rust 3,764.

- Go's errors: dns 1,182, blocked 940, timeout 389, tls 306, refused 157.
- Rust's errors: dns 1,315, blocked 1,149, timeout 478, refused 203, tls 194.

## Notes from the run

*From the notes for iterations 6-15:*

| It | Go build | Rust build | Go articles / sites | Rust articles / sites | Go pages/min |
|---|---|---|---|---|---|
| 6 | | | 2,749 / 289 | 2,501 / 211 | 386 |
| 7 | abe3b8c | 33dd7fa | 4,515 / 381 | 4,767 / 330 | 454 |
| 8 | 6ed4964 | | 7,204 / 492 | 7,431 / 550 | 545 |
| 9 | 6ed4964 | | 7,265 / 497 | 6,613 / 460 | 531 |
| 10 | 6ed4964 | | 7,280 / 459 | 7,083 / 489 | 528 |
| 11 | 6ed4964 | | 8,014 / 502 | 6,801 / 457 | 551 |
| 12 | 6ed4964 | | 7,010 / 428 | 8,738 / 614 | 510 |
| 13 | 6ed4964 | 3ecf1b4 | 7,511 / 437 | 7,046 / 457 | 522 |
| 14 | 6ed4964 | 3ecf1b4 | 7,139 / 412 | 7,079 / 494 | 505 |

Both decide all 14,344 sites every hour; Rust probes them in about 20
minutes at ~1,440 pages/min, then both average ~500 pages/min. Go's
ceiling by Little's law (209 allowed / 1.42 s mean fetch) is ~8,800/min,
so it ran at ~6% of it. A live goroutine profile (iteration 15) showed
why: 31 downloads blocked on story assignment's lock and ~44 waiting
for the one SQLite connection, with 9 on the network; sites looked full
at 2 per host because their slots were held by post-save writes.
Go 66c6d4d (iteration 16) frees the slot before those writes and cuts
the connect timeout to 5 s; the diagnosis went to Rust.
