# Known issues

## Bot protection

Sites behind Cloudflare, PerimeterX, DataDome or Akamai bot management answer
automated clients with a challenge page. Requests fail with a `*HTTPError`
whose `Protection` field names the service (or, for challenges served with
status 200, with "no article content"). Headers and User-Agents don't get past
these; a real browser can, through a custom `Downloader`
([example](examples.md#3-scraping-sites-built-with-javascript)), where the
site's terms allow it.

## Paywalls

Pages behind a paywall usually contain the first paragraphs only. With a
subscription, pass your session cookie (`--cookies`).

## JavaScript-only sites

Single-page applications send an empty HTML shell. The CLI reports "no article
content"; use a browser `Downloader`.

## Language detection

Pages that don't declare a language are matched against every stopword list.
This is reliable for most languages, but agglutinative languages with few
stopwords per sentence (Finnish, Hungarian, Turkish on short texts) can be
mistaken for a neighbour. Pass `-l` when you know the language.

## Publish dates

When a page has no date metadata, the date is taken from the URL (day
precision, no time) or from text near the headline. Pages that show only
relative dates ("3 hours ago") yield no date.

## Authors

Authors come from JSON-LD and author meta tags first. Without either, only a
byline element whose text looks like one to four capitalised names is used,
so unusual bylines ("By the Editorial Board", single names) may be missed.
This favours precision: no bios or photo credits as names.

## Several headlines

Some sites carry different headlines in `<title>`, `og:title` and the `<h1>`.
The title is chosen in newspaper's order (meta, then `<h1>` when it overlaps
the `<title>`), which can differ from the one you see first on the page.

## Languages without word spacing

Chinese, Japanese, Thai, Lao, Khmer and Burmese are segmented with the
stopword list and character bigrams, not a dictionary. Body extraction and
summaries work well; keywords are two-character terms, which are often but
not always words.

## Named entities

Entity recognition is a heuristic tuned for English capitalisation. In
languages that capitalise all nouns (German) it finds many false entities, and
in scripts without case it finds none.
