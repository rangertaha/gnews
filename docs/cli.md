# CLI usage

The `newspaper` command wraps the library. It uses urfave/cli subcommands so it
can grow without breaking existing invocations.

## Install

```sh
go install github.com/rangertaha/newspaper/cmd/newspaper@latest
# or
make build      # → bin/newspaper
```

## `newspaper article <url>`

Download, parse, and (by default) run NLP on a single article.

```sh
newspaper article https://example.com/story
```

Flags:

| Flag                 | Description                                         |
|----------------------|-----------------------------------------------------|
| `--json`             | Emit a JSON object instead of human-readable text   |
| `--no-nlp`           | Skip keyword/summary computation                    |
| `--language, -l`     | Force a language (ISO-639-1), else auto-detect      |
| `--extractor`        | `density` (default) or `hmm`                        |
| `--timeout`          | Per-request timeout (e.g. `20s`)                    |
| `--user-agent`       | Override the User-Agent header                       |

Examples:

```sh
# Machine-readable, for piping into jq
newspaper article --json https://example.com/story | jq .title

# Use the HMM body extractor and force German
newspaper article --extractor hmm -l de https://example.de/artikel
```

## `newspaper build <site>`

Crawl a site to discover its sections, feeds, and article URLs.

```sh
newspaper build https://example.com
newspaper build --json https://example.com | jq '.articles[]'
```

Flags:

| Flag            | Description                                  |
|-----------------|----------------------------------------------|
| `--json`        | Emit JSON                                     |
| `--feeds`       | Only list discovered RSS/Atom feeds          |
| `--limit, -n`   | Cap the number of article URLs returned      |
| `--concurrency` | Max parallel downloads                       |

## `newspaper version`

Print the version.

## Exit codes

`0` success · `1` runtime error (network, parse) · `2` usage error.
