# Text Analysis: Keywords and Summary

`Article.NLP()` adds keywords, an extractive summary and named entities to a
parsed article. Everything is computed locally with frequency statistics and
the language's stopword list: no model to download, no service to call, and it
works in every [supported language](languages.md).

## Requirements

None beyond the library. (newspaper4k needs NLTK and its tokenizer data for
this step.)

## Usage

```go
a, err := newspaper.FetchArticle(url, nil)
if err != nil {
	log.Fatal(err)
}
if err := a.NLP(); err != nil {
	log.Fatal(err)
}

fmt.Println(a.Keywords)      // [fusion merger tae media trump …]
fmt.Println(a.KeywordScores) // map[fusion:0.034 merger:0.029 …]
fmt.Println(a.Summary)
for _, e := range a.Entities {
	fmt.Println(e.Text, e.Type, e.Count) // TAE Technologies ORG 7
}
```

The CLI runs NLP unless `--skip-nlp` is given.

## Keyword Extraction

Each word that is not a stopword, a number, or shorter than three letters is
counted; words that also appear in the title count 1.5 times. The top
`Config.MaxKeywords` (default 10, `--max-nr-keywords`) are kept, with scores
normalised so that they sum to one over all candidate words.

In Chinese, Japanese and Thai, which are written without spaces, runs of
characters are split into overlapping two-character terms, since most words in
those languages are two characters long.

## Summarisation

The summary is the `Config.SummarySentences` (default 5, `--max-summary-sent`)
highest-scoring sentences, in their original order. A sentence scores for the
frequent content words it contains (Luhn's method), for sharing words with the
title, and for coming early in the article. It is capped at `Config.MaxSummary`
characters (default 5000).

## Named entities

`a.Entities` lists people (`PERSON`), organisations (`ORG`) and places
(`LOCATION`), with how often each occurs. Recognition is heuristic: runs of
capitalised words, classified by titles ("Mayor", "Dr."), organisation
suffixes ("Inc", "Coalition", "University") and place cues ("in", "near").
It works best in English. Replace it through `Config.EntityRecognizer`.

## Configuration

| Field | Default | Meaning |
|---|---|---|
| `MaxKeywords` | 10 | keywords kept |
| `SummarySentences` | 5 | sentences in the summary |
| `MaxSummary` | 5000 | character cap on the summary |
| `Keyworder`, `Summarizer`, `EntityRecognizer` | built-in | replace any step (see [Extending](../internals/extending.md)) |

## Language Support

Keywords and summaries use the stopword list of `Article.Language`: the
language you set, else the one the page declares, else English. See
[Supported languages](languages.md) and, for the algorithms in depth,
[NLP internals](../internals/nlp.md).

## Topics across articles

A single article has no topic structure, but a collection does. `Config.Topics`
runs LDA (collapsed Gibbs sampling) over several texts:

```go
topics := newspaper.DefaultConfig().Topics(texts, "en", 5)
for _, t := range topics {
	fmt.Println(t.Words[:8])
}
```

```console
$ newspaper topics -k 4 $(newspaper build https://example.com -of text -n 40)
```
