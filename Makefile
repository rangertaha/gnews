# newspaper build and quality targets

BINARY      := gnews
PKG         := ./cmd/gnews
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS     := -ldflags "-X github.com/rangertaha/newspaper.version=$(VERSION)"
GOFILES     := $(shell find . -name '*.go' -not -path './vendor/*')
# Resolve golangci-lint from PATH, else the Go install dir (GOBIN or GOPATH/bin).
GOPATH_BIN  := $(if $(shell go env GOBIN),$(shell go env GOBIN),$(shell go env GOPATH)/bin)
GOLANGCI_LINT ?= $(shell command -v golangci-lint 2>/dev/null || echo $(GOPATH_BIN)/golangci-lint)
SHELL       := /usr/bin/env bash

# Side-by-side comparison with Python newspaper4k (see docs/user_guide/benchmarks.md).
COMPARE_VENV  ?= .venv-compare
COMPARE_PY    := $(COMPARE_VENV)/bin/python
COMPARE_REPORT ?= $(CURDIR)/bin/compare-report.md
COMPARE_JSON   ?=
URLS          ?=
# Sphinx docs.
DOCS_VENV     ?= .venv-docs

.DEFAULT_GOAL := help

.PHONY: help all build install test cover vet fmt fmt-check lint tidy clean run version mcp compare compare-live docs docs-serve proto proto-tools

## help: show self-documenting target list
help:
	@awk 'BEGIN {printf "\nUsage:\n  make <target>\n\nTargets:\n"} /^## / {doc = substr($$0, 4); next} /^[a-zA-Z0-9_.-]+:/ {if (doc != "") {split($$1, t, ":"); printf "  %-18s %s\n", t[1], doc; doc = ""}}' $(MAKEFILE_LIST)

## all: run the full check + build pipeline (fmt-check, vet, lint, test, build)
all: fmt-check vet lint test build

## build: compile the CLI into ./bin
build:
	@mkdir -p bin
	go build -trimpath $(LDFLAGS) -o bin/$(BINARY) $(PKG)

## install: install the CLI into $GOBIN
install:
	go install -trimpath $(LDFLAGS) $(PKG)

## test: run the test suite with the race detector
test:
	go test -race ./...

## cover: run tests and print a coverage summary
cover:
	go test -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

## vet: run go vet
vet:
	go vet ./...

## fmt: format all Go files
fmt:
	gofmt -w $(GOFILES)

## fmt-check: fail if any file is not gofmt-clean
fmt-check:
	@out=$$(gofmt -l $(GOFILES)); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

## lint: run golangci-lint (config in .golangci.yml)
lint:
	@command -v $(GOLANGCI_LINT) >/dev/null 2>&1 || { echo "golangci-lint not found. Install: https://golangci-lint.run/welcome/install/"; exit 1; }
	$(GOLANGCI_LINT) run ./...

# API code generation. The plugin versions are pinned; buf itself comes
# from https://buf.build/docs/installation.
PROTOC_GEN_GO_VERSION      ?= v1.36.12
PROTOC_GEN_CONNECT_GO_VERSION ?= v1.21.1

## proto-tools: install the pinned protoc-gen-go and protoc-gen-connect-go
proto-tools:
	go install google.golang.org/protobuf/cmd/protoc-gen-go@$(PROTOC_GEN_GO_VERSION)
	go install connectrpc.com/connect/cmd/protoc-gen-connect-go@$(PROTOC_GEN_CONNECT_GO_VERSION)

## proto: lint proto/ and regenerate the Go code in api/ (needs buf)
proto:
	buf lint
	buf generate

## tidy: tidy go.mod/go.sum
tidy:
	go mod tidy

## mcp: build and run the MCP server on stdio (pass args via ARGS=...)
mcp: build
	./bin/$(BINARY) mcp $(ARGS)

$(COMPARE_PY):
	@if command -v uv >/dev/null 2>&1; then \
		uv venv -q $(COMPARE_VENV) && VIRTUAL_ENV=$(COMPARE_VENV) uv pip install -q 'newspaper4k[nlp,ja,zh]' lxml_html_clean; \
	else \
		python3 -m venv $(COMPARE_VENV) && $(COMPARE_PY) -m pip install -q 'newspaper4k[nlp,ja,zh]' lxml_html_clean; \
	fi

## compare: benchmark against Python newspaper4k on the offline fixtures
compare: $(COMPARE_PY)
	@mkdir -p bin
	NEWSPAPER4K_PYTHON=$(abspath $(COMPARE_PY)) NEWSPAPER_COMPARE_REPORT=$(COMPARE_REPORT) NEWSPAPER_COMPARE_JSON=$(COMPARE_JSON) \
		go test -tags compare -count=1 -v ./e2e/compare
	@echo "report: $(COMPARE_REPORT)"

## compare-live: also benchmark live pages (URLS=file, default: fresh links from eight news sites)
compare-live: $(COMPARE_PY) build
	@urls="$(if $(URLS),$(abspath $(URLS)))"; if [ -z "$$urls" ]; then \
		urls=$(CURDIR)/bin/compare-urls.txt; : > $$urls; \
		for s in https://apnews.com https://www.bbc.com/news https://www.theguardian.com/international https://www.npr.org \
			https://www.aljazeera.com https://www.dw.com/en https://www.france24.com/en https://www.cbc.ca/news; do \
			./bin/$(BINARY) build $$s -n 4 -of text >> $$urls || true; \
		done; sort -u -o $$urls $$urls; \
	fi; \
	NEWSPAPER4K_PYTHON=$(abspath $(COMPARE_PY)) NEWSPAPER_COMPARE_URLS=$$urls NEWSPAPER_COMPARE_REPORT=$(COMPARE_REPORT) NEWSPAPER_COMPARE_JSON=$(COMPARE_JSON) \
		go test -tags compare -count=1 -timeout 30m -v ./e2e/compare
	@echo "report: $(COMPARE_REPORT)"

$(DOCS_VENV)/bin/sphinx-build: docs/requirements.txt
	python3 -m venv $(DOCS_VENV) && $(DOCS_VENV)/bin/pip install -q -r docs/requirements.txt
	@touch $@

## docs: build the Sphinx documentation into docs/_build/html
docs: $(DOCS_VENV)/bin/sphinx-build
	$(DOCS_VENV)/bin/sphinx-build -W --keep-going -b html docs docs/_build/html

## docs-serve: build the docs and serve them on http://localhost:8000
docs-serve: docs
	python3 -m http.server -d docs/_build/html 8000

## clean: remove build artifacts
clean:
	rm -rf bin dist coverage.out docs/_build

## run: build and run the CLI (pass args via ARGS=...)
run: build
	./bin/$(BINARY) $(ARGS)

## version: print the version that build/install would embed
version:
	@echo $(VERSION)
