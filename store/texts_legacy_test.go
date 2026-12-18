// SPDX-License-Identifier: MIT

package store

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// A text saved before 1.0, in the shared cache or where newspaper-rs moved
// it, is still read for the default database.
func TestLegacyTexts(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	t.Setenv("STATE_DIRECTORY", "")
	for i, dir := range []string{filepath.Join(root, "cache", "newspaper", "articles"), filepath.Join(root, "data", "newspaper", "articles")} {
		url := "https://example.com/" + string(rune('a'+i))
		p := TextPath(dir, url)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		zw := gzip.NewWriter(f)
		_ = json.NewEncoder(zw).Encode(textFile{URL: url, Text: "old text"})
		_ = zw.Close()
		_ = f.Close()
		s := &Store{texts: DefaultTextDir()}
		if got, err := s.readText(url); err != nil || got != "old text" {
			t.Errorf("%s: %q %v", dir, got, err)
		}
	}
}
