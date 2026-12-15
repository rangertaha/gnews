# Stopwords: the secret engine

**Stopwords** are the ultra-common, low-information words of a language:
*the, is, a, and, of, to* in English; *el, la, de, que, y* in Spanish. Search
engines historically ignored them. We use them as a signal, and they turn out
to power *both* halves of this library.

## Why they matter for extraction

The key empirical fact:

> Real prose is **dense** with stopwords. Boilerplate (menus, link lists,
> buttons, ad copy) is **sparse** in stopwords.

| Chunk                | Example text                                            | Stopwords |
|----------------------|---------------------------------------------------------|-----------|
| Navigation menu      | `Home Politics Sports Weather Login`                    | ~0        |
| Footer links         | `Privacy Terms Contact Subscribe`                       | ~0        |
| **Article sentence** | `The senator said that he would not support the bill.`  | many      |

So to find the article, walk the DOM and **count stopwords per node**. The body
lights up; the chrome stays dark. No training data, no model, just a word list.

Because the signal is "how many words from *this language's* common-word list
appear", switching languages is just switching the list. One algorithm, dozens
of languages.

## Why they matter for NLP

Keywords are the *opposite* of stopwords: they are the rare, content-bearing
words. So before ranking term frequency for keywords, we **remove** stopwords;
otherwise "the" would be every document's top "keyword". Same list, inverse use.

## How it is implemented

Each language is a plain text file under `internal/stopwords/data/`:

```
stopwords-en.txt
stopwords-es.txt
stopwords-fr.txt
...
```

Format: one word per line; `#` comments and blank lines ignored; matching is
case-insensitive. The files are compiled into the binary with `//go:embed`, so
there is nothing to install or ship alongside the executable.

At runtime:

```go
set := stopwords.For("en")          // cached; falls back to English if unknown
stats := set.Stats("The cat sat.")  // → {WordCount:3, StopwordCount:1, ...}
```

`Stats` tokenizes the text (lowercase, split on non-letters) and counts how many
tokens are in the set. That `WordStats` is exactly what the content algorithm
scores against and what NLP uses to filter.

## Adding a language

1. Create `internal/stopwords/data/stopwords-XX.txt` (XX = ISO-639-1 code).
2. That's it. `//go:embed` picks it up on the next build, and
   `Config.Language = "XX"` activates it.

See [extending.md](./extending.md).

## Languages without spaces

Tokenizing by whitespace assumes words are space-separated. Chinese, Japanese,
Thai, Lao, Khmer and Burmese are not, so `Set.Tokenize` segments runs of those
scripts itself: at each position it takes the longest stopword that matches
(up to the longest entry in the list), and otherwise emits a single character.

That is enough for extraction, because the density score only needs to count
stopwords: a paragraph of real Chinese prose is dense in 的, 了, 是, 在 and the
like, while a navigation bar is not. For keywords, the runs of single
characters left between stopwords are turned into overlapping two-character
terms (most Chinese and Japanese words are two characters long), which is a
dictionary-free approximation of word frequency. See [nlp.md](./nlp.md).

The 79 lists come from newspaper4k (stopwords-iso), one file per language.
