# Benchmarks: newspaper vs newspaper4k

The repository contains a side-by-side harness (`e2e/compare`) that runs this
project's CLI and newspaper4k's (`python -m newspaper`) on the same inputs and
compares them on accuracy, reliability, speed, resource use and coverage.

## Running it

```console
$ make compare                         # offline fixtures; creates .venv-compare with newspaper4k
$ make compare-live URLS=urls.txt      # also real pages, one URL per line
```

`make compare-live` with no `URLS` collects fresh article links from eight news sites. The
Markdown report is written to `bin/compare-report.md`. To run it by hand:

```console
$ NEWSPAPER4K_PYTHON=.venv-compare/bin/python \
  NEWSPAPER_COMPARE_URLS=urls.txt \
  NEWSPAPER_COMPARE_REPORT=report.md \
  go test -tags compare ./e2e/compare -v
```

The fixtures are a regression test: the test fails if text F1 against the
labelled body falls below 0.95, if title, authors or date are wrong, or if the
text disagrees with newspaper4k's (F1 below 0.90). Live pages change, so they
are reported and only fail when the two tools' texts are unrelated.

## What is measured

| Metric | How |
|---|---|
| Accuracy | text precision, recall and F1 against a hand-labelled body (bag of words); exact title, author set and publish day |
| Agreement | the same per-field scores between the two tools |
| Reliability | share of pages extracted; failures grouped by cause |
| Speed | wall time per page (mean, median, p95), CPU time, a batch run over the whole URL list |
| Resources | peak resident memory (max RSS) of the process |
| Coverage | share of successful pages where each field was found |

Each tool runs as a fresh process per page, the way a script would call it,
so per-page times include start-up. Python's start-up (importing newspaper4k,
lxml and NLTK) accounts for about a second of its time.

## Results

newspaper4k 0.9.6.1 on Python 3.12 against newspaper (this version), on
Linux x86-64, December 2026. 21 offline fixtures in 12 languages (English,
Spanish, German, French, Italian, Portuguese, Dutch, Polish, Russian, Japanese,
Turkish, Swedish) covering WordPress, Arc, Hearst and Next.js layouts, JSON-LD
news, a table layout, a paywalled teaser, a live blog and a ranked list, and 32
live articles drawn from Google News across eight topics.

### Accuracy against ground truth (fixtures)

| | newspaper (Go) | newspaper4k |
|---|---|---|
| text precision / recall / F1 | 0.999 / 0.999 / **0.999** | 0.993 / 0.955 / 0.963 |
| title correct | **21/21** | 20/21 |
| authors correct | **21/21** | 20/21 |
| publish date correct | 21/21 | 21/21 |

newspaper4k's recall drops on the pages whose body is split into many items:
it kept 25% of the ranked list and 82% of the live blog. It also missed the
byline of a page whose author appears only in a `<span class="byline">`
without author metadata, and shortened the Japanese headline.

### Reliability (32 live pages)

| | newspaper (Go) | newspaper4k |
|---|---|---|
| succeeded | **24 (75%)** | 21 (66%) |
| blocked by bot protection | 6 (PerimeterX) | 6 (the same pages) |
| other failures | 2 (HTTP 403) | 5 (the same 2, HTTP 402, 2 timeouts) |
| article text found | 24/24 | 21/21 |

Neither tool gets past PerimeterX (nytimes.com, reuters.com) challenges or
the 403 responses from cnn.com and wsj.com; that needs a real browser.
newspaper4k also timed out on both washingtonpost.com pages and got an HTTP 402
from usatoday.com, all of which newspaper (Go) extracted. newspaper (Go) names the protection in its error
message.

### Speed and resources

| | newspaper (Go) | newspaper4k | |
|---|---|---|---|
| offline, per page (mean) | **10 ms** | 730 ms | 73× faster |
| offline, CPU per page | **12 ms** | 729 ms | 61× less |
| live, per page (mean / median / p95) | **241 / 206 / 436 ms** | 2134 / 1417 / 10900 ms | 9× faster |
| live, CPU per page | **79 ms** | 1024 ms | 13× less |
| peak memory per process | **37 MiB** | 85 MiB | 2.3× less |

### Batch: the 32-URL list in one invocation

| | newspaper (Go) | newspaper4k |
|---|---|---|
| articles returned | **24 of 32** | 7 of 32 |
| wall time | 1.8 s | 8.2 s |
| throughput | **13.7 articles/s** | 0.9 articles/s |

newspaper4k's CLI stops at the first URL in a list that fails to download, so
one blocked site loses the rest of the batch. newspaper (Go) downloads four
pages at a time, reports the failures on stderr, prints every article it got,
and exits with status 1.

### Agreement between the tools (live pages both extracted)

| title | text | authors | date | top image | description | language | canonical | site name | keywords | summary |
|---|---|---|---|---|---|---|---|---|---|---|
| 0.99 | 0.92 | 0.88 | 1.00 | 1.00 | 0.81 | 1.00 | 1.00 | 1.00 | 0.45 | 0.60 |

The articles average 1118 words from newspaper (Go) and 1036 from newspaper4k.
Most text differences are newspaper (Go) keeping paragraphs that newspaper4k
drops (NBC News, NPR, The Guardian, the editor's note on a Hollywood Reporter
list) and newspaper4k keeping trailing credits and "Recommended Stories" links
(Variety, Yahoo Finance). On one Verge article newspaper4k returned the
newsletter sign-up form instead of the story. Author differences are mostly
newspaper4k adding things that are not authors: the site's domain and URL slugs
(`"www.theguardian.com"`, `"robert-reich"` on Guardian and Space.com pages),
`"www.facebook.com"`, and the bylines of related stories (ten names on an ESPN
article written by one). newspaper (Go) takes authors from the article's own
metadata first, so it returns the actual byline. Keywords and summaries come
from different algorithms and are not expected to match.

The numbers depend on the network and on the pages of the day; run the harness
yourself for current figures.
