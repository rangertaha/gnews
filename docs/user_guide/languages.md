# Supported languages

Extraction and NLP use a stopword list per language. 79 are built in (the
newspaper4k set):

```console
$ newspaper languages
```

| Code | Language | Code | Language | Code | Language | Code | Language |
|---|---|---|---|---|---|---|---|
| af | Afrikaans | fr | French | lv | Latvian | sl | Slovenian |
| ar | Arabic | ga | Irish | mk | Macedonian | so | Somali |
| as | Assamese | gl | Galician | mn | Mongolian | sr | Serbian |
| be | Belarusian | gu | Gujarati | mr | Marathi | st | Sesotho |
| bg | Bulgarian | ha | Hausa | ms | Malay | sv | Swedish |
| bn | Bengali | he | Hebrew | my | Burmese | sw | Swahili |
| br | Breton | hi | Hindi | nb | Norwegian Bokmål | ta | Tamil |
| ca | Catalan | hr | Croatian | ne | Nepali | te | Telugu |
| cs | Czech | hu | Hungarian | nl | Dutch | th | Thai |
| cy | Welsh | hy | Armenian | no | Norwegian | tl | Tagalog |
| da | Danish | id | Indonesian | pa | Punjabi | tr | Turkish |
| de | German | is | Icelandic | pl | Polish | tt | Tatar |
| el | Greek | it | Italian | ps | Pashto | uk | Ukrainian |
| en | English | ja | Japanese | pt | Portuguese | ur | Urdu |
| eo | Esperanto | ka | Georgian | rn | Kirundi | uz | Uzbek |
| es | Spanish | kn | Kannada | ro | Romanian | vi | Vietnamese |
| et | Estonian | ko | Korean | ru | Russian | yo | Yoruba |
| eu | Basque | ku | Kurdish | rw | Kinyarwanda | zh | Chinese |
| fa | Persian | lb | Luxembourgish | si | Sinhala | zu | Zulu |
| fi | Finnish | lt | Lithuanian | sk | Slovak |  |  |

## Choosing the language

1. `Config.Language` / `-l CODE`, if set;
2. otherwise the language the page declares (`<html lang>`, `og:locale`,
   `content-language`), if supported;
3. otherwise the language whose stopwords best cover the page's paragraphs
   (detected among all 79; newspaper4k falls back to English here, which finds
   no article on an undeclared French or Russian page);
4. otherwise English.

Setting the language explicitly helps on pages that declare the wrong one.

## Languages without spaces

Chinese, Japanese, Thai, Lao, Khmer and Burmese are written without spaces
between words. The tokenizer splits them by longest match against the stopword
list, and keyword extraction uses character pairs between stopwords. No
dictionary or extra download is needed. See [Stopwords](../internals/stopwords.md).

## Adding a language

Add `internal/stopwords/data/stopwords-<code>.txt` (one word per line) and
rebuild. See [Extending](../internals/extending.md#adding-a-language).
