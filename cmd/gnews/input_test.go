// SPDX-License-Identifier: MIT

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmptyHTMLFileIsNotDownloaded(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty.html")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// The URL does not resolve; if the CLI fell back to downloading it the
	// error would be a network one.
	r := runCLI(t, "", "-hf", empty, "-u", "https://unreachable.invalid/story")
	if r.code != 1 || !strings.Contains(r.stderr, "no article content") {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
}

func TestErrorMessagesHaveOnePrefix(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty.html")
	_ = os.WriteFile(empty, []byte("<html></html>"), 0o644)
	for _, args := range [][]string{
		{"-hf", empty, "-u", "https://x.example/a"},
		{"gnews", "--topic", "BOGUS"},
	} {
		r := runCLI(t, "", args...)
		if strings.Count(r.stderr, "newspaper:") != 1 {
			t.Errorf("%v: stderr %q", args, r.stderr)
		}
	}
}

func TestInvalidInputsAreUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"build", ""},
		{"build", "not a site"},
		{"build", "ftp://example.com"},
		{"gnews", "-k", "x", "--period", "7x"},
		{"gnews", "--period", "banana"},
	} {
		if r := runCLI(t, "", args...); r.code != exitUsage {
			t.Errorf("%v: exit %d, stderr %q", args, r.code, r.stderr)
		}
	}
}

func TestBadURLsFailClearly(t *testing.T) {
	for arg, want := range map[string]string{
		"ftp://example.com/x": "unsupported URL scheme",
		"not a url":           "invalid URL",
		"https:///nohost":     "no host",
	} {
		r := runCLI(t, "", "-u", arg)
		if r.code != 1 || !strings.Contains(r.stderr, want) {
			t.Errorf("%q: exit %d, stderr %q", arg, r.code, r.stderr)
		}
	}
}

func TestWithScheme(t *testing.T) {
	local := filepath.Join(t.TempDir(), "page.html")
	_ = os.WriteFile(local, []byte("<html></html>"), 0o644)
	for in, want := range map[string]string{
		"bbc.com":            "https://bbc.com",
		"www.bbc.com/news/x": "https://www.bbc.com/news/x",
		"http://example.com": "http://example.com",
		"not a url":          "not a url",
		"localhost":          "localhost",
		local:                "file://" + local,
		"  example.com/a  ":  "https://example.com/a",
		"user@example.com":   "user@example.com",
		"file:///tmp/x.html": "file:///tmp/x.html",
	} {
		if got := withScheme(in); got != want {
			t.Errorf("withScheme(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPrettyDateOnlyWhenTimeUnknown(t *testing.T) {
	page := filepath.Join(t.TempDir(), "p.html")
	_ = os.WriteFile(page, []byte(`<html><head><title>Dated</title></head><body><article><p>`+
		strings.Repeat("The council met on the day in question to talk about the plan. ", 8)+`</p></article></body></html>`), 0o644)
	r := runCLI(t, "", "-hf", page, "-u", "https://x.example/2026/01/02/story", "-of", "pretty", "--skip-nlp")
	mustOK(t, r)
	if !strings.Contains(r.stdout, "2026-01-02\n") || strings.Contains(r.stdout, "00:00") {
		t.Errorf("pretty output:\n%s", r.stdout)
	}
}
