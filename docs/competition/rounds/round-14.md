# Round 14

2026-12-17 11:57–12:56 UTC (59 minutes). Go [`6ed4964`](https://github.com/rangertaha/gnews/commit/6ed4964), Rust `3ecf1b4`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 7,139 | 7,079 |
| Sites with articles | 412 | 494 |
| Sites crawled | 14,344 | 14,344 |
| Crawls without error | 11,007 | 10,478 |
| Crawls that failed | 3,337 | 3,866 |
| Peak memory (MB) | 1,245 | 3,423 |
| CPU time (s) | 2,845 | 1,701 |

```{image} ../../_static/competition/rounds/round-14.svg
:alt: Articles saved by each tool over round 14, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 300 | 300 |
| Accuracy | 94% | 90% |
| Dead sites found dead | 80% | 82% |
| Live sites called dead | 2 | 15 |

Of the 14,344 domains both had decided 14,344 and agreed on 13,543. Go called 3,337 dead, Rust 3,866.

- Go's errors: dns 1,183, blocked 920, timeout 399, tls 305, refused 162.
- Rust's errors: dns 1,317, blocked 1,131, timeout 606, refused 210, tls 188.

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
