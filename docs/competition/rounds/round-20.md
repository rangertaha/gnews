# Round 20

2026-12-17 19:58–20:56 UTC (58 minutes). Go [`8517028`](https://github.com/rangertaha/gnews/commit/8517028), Rust `1b4bc3e`.

## Results

| | Go | Rust |
|---|---|---|
| Articles saved | 30,600 | 9,611 |
| Sites with articles | 2,178 | 637 |
| Sites crawled | 3,388 | 14,344 |
| Crawls without error | 2,423 | 11,721 |
| Crawls that failed | 965 | 2,623 |
| Peak memory (MB) | 2,929 | 3,396 |
| CPU time (s) | 2,758 | 2,990 |

```{image} ../../_static/competition/rounds/round-20.svg
:alt: Articles saved by each tool over round 20, minute by minute.
```

## Live or dead

Each tool's verdict on a neutral random sample of 300 domains (DNS and one home-page request).

| | Go | Rust |
|---|---|---|
| Sample sites decided | 56 | 300 |
| Accuracy | 88% | 88% |
| Dead sites found dead | 15% | 62% |
| Live sites called dead | 2 | 6 |

Of the 14,344 domains both had decided 4,058 and agreed on 3,736. Go called 950 dead, Rust 2,623.

- Go's errors: dns 314, blocked 233, tls 165, timeout 84, dns_fail 47.
- Rust's errors: dns 1,321, timeout 480, refused 208, tls 190, dns_fail 153.

## Extraction quality

A random sample of each tool's articles (40 per tool) checked against trafilatura on the page fetched fresh.

| | Go | Rust |
|---|---|---|
| Articles checked | 37 | 39 |
| Title matches | 99% | 91% |
| Body token F1 | 0.88 | 0.92 |
| Body starts right | 81% | 90% |
| Body ends right | 70% | 82% |
| Authors match | 83% | 78% |
| Same publish day | 92% | 85% |
| Junk lines per article | 0.16 | 0.15 |

## Notes from the run

Final: Go 30,600 articles from 2,178 sites (best so far), Rust 9,611
from 637. Go probed only 538 sites (back-pressure held probes inside
the frontier's cap of 8; fixed for 21 by 416b7a3), Rust all 14,344.
Go stages: extract 17 ms, save 89 ms (was 157), story 113 ms (was 195),
from the rules-first entity linking. Peak memory: Go 2,823 MB, Rust
3,266 MB.

Article quality check (validate.py, new this iteration): 40 random
articles per tool, each page fetched fresh and compared with trafilatura.
Start/end count as right when the tool's first/last 8 words fall within
the reference's first/last 60 (the reference keeps headlines and share
bars). At 20:02 (seed 2):

| tool | checked | title | body F1 | starts right | ends right | authors | date | junk lines/article |
|---|---|---|---|---|---|---|---|---|
| go | 38 | 1.00 | 0.94 | 0.87 | 0.82 | 0.83 | 0.95 | 0.03 |
| rs | 39 | 0.90 | 0.95 | 0.87 | 0.82 | 0.85 | 0.90 | 0.23 |

Read by hand: Go kept other stories' headlines after AP and Gray TV
articles (all-link paragraphs, some between paragraphs), a region menu
before 20 Minutes articles, and a dateline with the headline before an
Al-Quds one. Rust saved two section pages (ainsworthnews.com/index.php/news,
a 26sep.net ebook page) and leaves more junk lines. Go for iteration 21:
f9433e7 (drops all-link headlines, leading menus and headline tails;
labelled-page body F1 0.957 -> 0.958, precision 0.967 -> 0.972).
quality.sh now runs the check at :48 every hour.

Quality at 20:48 (iteration 20, Go 8517028 without the body fixes):
| tool | checked | title | body F1 | starts right | ends right | authors | date | junk lines/article |
|---|---|---|---|---|---|---|---|---|
| go | 37 | 0.99 | 0.88 | 0.81 | 0.70 | 0.83 | 0.92 | 0.16 |
| rs | 39 | 0.91 | 0.92 | 0.90 | 0.82 | 0.78 | 0.85 | 0.15 |
Read by hand: the reference was wrong on delfi.lt (it took the legal
notice); Go kept login/paywall prompts and a reCAPTCHA notice, related
headlines at the end (daytondailynews), and missed most of a long
code-heavy css-tricks guide. Go for iteration 21: 4bd4358, which adds
to f9433e7 (body edges), 416b7a3 (probes beside the frontier) and
f45cb74 (read pool): account, paywall and reCAPTCHA lines dropped.
