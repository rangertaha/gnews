# Installation

## Packages

Each [release](https://github.com/rangertaha/newspaper/releases) has `.deb` and
`.rpm` packages for amd64 and arm64, and archives for Linux, macOS and Windows:

```console
$ sudo apt install ./newspaper_<version>_linux_amd64.deb   # Debian, Ubuntu
$ sudo dnf install ./newspaper_<version>_linux_amd64.rpm   # Fedora, RHEL
```

The binary is installed as `/usr/bin/newspaper`.

## Go install

The command-line tool:

```console
$ go install github.com/rangertaha/newspaper/cmd/newspaper@latest
$ newspaper version
```

The library, in your module:

```console
$ go get github.com/rangertaha/newspaper
```

## Latest version from GitHub

```console
$ git clone https://github.com/rangertaha/newspaper
$ cd newspaper
$ make build          # → bin/newspaper
$ make install        # → $GOBIN/newspaper
```

`make help` lists every target.

## Requirements

- Go 1.27 or newer to build. The binary has no runtime dependencies.
- No C compiler: the SQLite driver used by [storage](storage.md) is pure Go.
- No language data to download: the stopword lists for all
  [79 languages](languages.md) are compiled in.

For the [side-by-side benchmark](benchmarks.md) against newspaper4k you also
need Python 3.10+ and either `uv` or `pip`; `make compare` sets up a virtual
environment for it.

## Usage

```console
$ newspaper --url https://example.com/some/article -of pretty
$ newspaper help
```

Continue with the [Quickstart](quickstart.md) for the library or the
[CLI reference](cli_reference.md) for the command line.
