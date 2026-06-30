# newspaper — build & quality targets

BINARY      := newspaper
PKG         := ./cmd/newspaper
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS     := -ldflags "-X github.com/rangertaha/newspaper.version=$(VERSION)"
GOFILES     := $(shell find . -name '*.go' -not -path './vendor/*')
# Resolve golangci-lint from PATH, else the Go install dir (GOBIN or GOPATH/bin).
GOPATH_BIN  := $(if $(shell go env GOBIN),$(shell go env GOBIN),$(shell go env GOPATH)/bin)
GOLANGCI_LINT ?= $(shell command -v golangci-lint 2>/dev/null || echo $(GOPATH_BIN)/golangci-lint)
SHELL       := /usr/bin/env bash

.DEFAULT_GOAL := help

.PHONY: help all build install test cover vet fmt fmt-check lint tidy clean run version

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

## tidy: tidy go.mod/go.sum
tidy:
	go mod tidy

## clean: remove build artifacts
clean:
	rm -rf bin dist coverage.out

## run: build and run the CLI (pass args via ARGS=...)
run: build
	./bin/$(BINARY) $(ARGS)

## version: print the version that build/install would embed
version:
	@echo $(VERSION)
