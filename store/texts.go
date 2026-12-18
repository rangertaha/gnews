// SPDX-License-Identifier: MIT

package store

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rangertaha/gnews/internal/paths"
)

// The database holds an article's metadata only. Its text is kept as one
// gzipped JSON file per article, keyed by the SHA-256 of its URL:
// <cache>/articles/<2 hex>/<62 hex>.json.gz, where <cache> is the user
// cache directory's newspaper folder. Rust's newspaper-rs keeps the same
// files, so either tool's scripts read the other's.

// textFile is the JSON of an article's file.
type textFile struct {
	URL         string     `json:"url"`
	Title       string     `json:"title"`
	Text        string     `json:"text"`
	Authors     []string   `json:"authors"`
	PublishDate *time.Time `json:"publish_date"`
	Description string     `json:"description"`
	Language    string     `json:"language"`
	TopImage    string     `json:"top_image"`
	Keywords    []string   `json:"keywords"`
	SavedAt     time.Time  `json:"saved_at"`
}

// DefaultTextDir is where the default database's article texts go:
// articles in the data directory (~/.local/share/gnews/articles, or
// /var/lib/gnews/articles for the system service). They are data, not
// cache: they cannot be fetched again once a page changes.
func DefaultTextDir() string {
	d, err := paths.DataDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "gnews", "articles")
	}
	return filepath.Join(d, "articles")
}

// textDirFor is where the database at path keeps its texts: the data
// directory's articles for the default database, and a folder beside any other
// ("news.db" keeps them in "news-articles"), so two databases never
// share, and deleting from one never removes a text the other uses.
func textDirFor(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	if def, err := paths.DefaultDB(); err == nil {
		if d, err := filepath.Abs(def); err == nil && d == abs {
			return DefaultTextDir()
		}
	}
	return strings.TrimSuffix(abs, filepath.Ext(abs)) + "-articles"
}

// SetTextDir changes where the store keeps article texts.
func (s *Store) SetTextDir(dir string) { s.texts = dir }

// TextDir is where the store keeps article texts.
func (s *Store) TextDir() string { return s.texts }

// TextPath is the file of the article with this URL under dir.
func TextPath(dir, url string) string {
	h := sha256.Sum256([]byte(url))
	x := hex.EncodeToString(h[:])
	return filepath.Join(dir, x[:2], x[2:]+".json.gz")
}

// putText keeps an article's text: in its file, or in memory for an
// in-memory database.
func (s *Store) putText(r *Article, now time.Time) error {
	if s.texts == "" {
		s.memMu.Lock()
		s.memText[r.URL] = r.Text
		s.memMu.Unlock()
		return nil
	}
	return s.writeText(r, now)
}

// writeText writes an article's file, replacing any older one whole.
func (s *Store) writeText(r *Article, now time.Time) error {
	p := TextPath(s.texts, r.URL)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".text-*")
	if err != nil {
		return err
	}
	zw := gzip.NewWriter(tmp)
	err = json.NewEncoder(zw).Encode(textFile{URL: r.URL, Title: r.Title, Text: r.Text, Authors: r.Authors,
		PublishDate: r.PublishDate, Description: r.Description, Language: r.Language, TopImage: r.TopImage,
		Keywords: r.Keywords, SavedAt: now.UTC()})
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), p)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// readText is the text of the article with this URL, or "" when it has
// no file.
func (s *Store) readText(url string) (string, error) {
	if s.texts == "" {
		s.memMu.Lock()
		defer s.memMu.Unlock()
		return s.memText[url], nil
	}
	f, err := os.Open(TextPath(s.texts, url))
	if errors.Is(err, fs.ErrNotExist) && s.texts == DefaultTextDir() {
		// Saved before 1.0, when the default database's texts were cached.
		for _, old := range paths.LegacyTextDirs() {
			if f, err = os.Open(TextPath(old, url)); !errors.Is(err, fs.ErrNotExist) {
				break
			}
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer func() { _ = zr.Close() }()
	var t textFile
	if err := json.NewDecoder(zr).Decode(&t); err != nil {
		return "", err
	}
	return t.Text, nil
}

// LoadText fills each article's Text from its file. A missing or
// unreadable file leaves Text empty.
func (s *Store) LoadText(recs ...*Article) {
	for _, r := range recs {
		if r != nil && r.Text == "" {
			r.Text, _ = s.readText(r.URL)
		}
	}
}

// dropText deletes an article's text.
func (s *Store) dropText(url string) {
	if s.texts == "" {
		s.memMu.Lock()
		delete(s.memText, url)
		s.memMu.Unlock()
		return
	}
	_ = os.Remove(TextPath(s.texts, url))
}
