# Contributing

Bug reports and pull requests are welcome.

## Development

You need Go 1.27 or newer. `make help` lists the targets.

The comparison with newspaper4k (`make compare`) also needs Python 3.10+; it
sets up its own virtual environment.

Run the same checks CI runs before opening a pull request:

```sh
make fmt-check vet lint test
make docs
```

## Pull requests

Keep a pull request to one change, add a test for any bug it fixes, and add a
line under `## [Unreleased]` in `CHANGELOG.md` for anything a user would notice.
