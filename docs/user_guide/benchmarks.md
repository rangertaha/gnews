# Benchmarks: newspaper vs newspaper4k

The repository contains a side-by-side harness (`e2e/compare`) that runs this
project's CLI and newspaper4k's (`python -m newspaper`) on the same inputs and
compares them on accuracy, reliability, speed, resource use and coverage.

## Running it

```console
$ make compare                         # offline fixtures; creates .venv-compare with newspaper4k
$ make compare-live URLS=urls.txt      # also real pages, one URL per line
```

`make compare-live` with no `URLS` collects a fresh list from Google News. The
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
Linux x86-64, December 2026. 7 offline fixtures (English, Spanish, German,
French; WordPress, JSON-LD news, table layout) and 32 live articles drawn from
Google News across eight topics.

### Accuracy against ground truth (fixtures)

| | newspaper (Go) | newspaper4k |
|---|---|---|
| text precision / recall / F1 | 0.990 / 1.000 / **0.995** | 0.987 / 1.000 / 0.994 |
| title correct | 7/7 | 7/7 |
| authors correct | **7/7** | 6/7 |
| publish date correct | 7/7 | 7/7 |

newspaper4k missed the byline of a page whose author appears only in a
`<span class="byline">` without author metadata.

### Reliability (32 live pages)

| | newspaper (Go) | newspaper4k |
|---|---|---|
| succeeded | **25 (78%)** | 24 (75%) |
| blocked by bot protection | 7 (5 PerimeterX, 2 Cloudflare) | 7 (the same pages) |
| other failures | 0 | 1 (HTTP 402) |
| article text found | **25/25** | 23/24 |

Neither tool gets past PerimeterX (nytimes.com, reuters.com) or Cloudflare
(apnews.com, politico.com) challenges; that needs a real browser. newspaper (Go) names the
protection in its error message.

### Speed and resources

| | newspaper (Go) | newspaper4k | |
|---|---|---|---|
| offline, per page (mean) | **44 ms** | 2912 ms | 65× faster |
| offline, CPU per page | **18 ms** | 1233 ms | 68× less |
| live, per page (mean / median / p95) | **421 / 392 / 870 ms** | 5166 / 4965 / 8270 ms | 12× faster |
| live, CPU per page | **73 ms** | 1541 ms | 21× less |
| peak memory per process | **37 MiB** | 81 MiB | 2.2× less |

### Batch: the 32-URL list in one invocation

| | newspaper (Go) | newspaper4k |
|---|---|---|
| articles returned | **25 of 32** | 1 of 32 |
| wall time | 2.3 s | 5.7 s |
| throughput | **10.6 articles/s** | 0.2 articles/s |

newspaper4k's CLI stops at the first URL in a list that fails to download, so
one blocked site loses the rest of the batch. newspaper (Go) downloads four
pages at a time, reports the failures on stderr, prints every article it got,
and exits with status 1.

### Agreement between the tools (live pages both extracted)

| title | text | authors | date | top image | description | language | canonical | site name | keywords | summary |
|---|---|---|---|---|---|---|---|---|---|---|
| 0.95 | 0.88 | 0.76 | 0.97 | 1.00 | 0.83 | 1.00 | 1.00 | 1.00 | 0.45 | 0.56 |

Most text differences are the Go extractor keeping paragraphs that newspaper4k
drops when a body is split across sibling blocks (NBC News, CNBC). Author
differences are mostly newspaper4k adding things that are not authors: the
site's domain and URL slugs (`"www.theguardian.com"`, `"maya-yang"` on every
Guardian and Space.com page), `"www.facebook.com"`, and the bylines of related
stories (ten names on an ESPN article written by one). newspaper (Go) takes
authors from the article's own metadata first, so it returns the actual byline. Keywords
and summaries come from different algorithms and are not expected to match.

The numbers depend on the network and on the pages of the day; run the harness
yourself for current figures.
