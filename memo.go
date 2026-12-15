// SPDX-License-Identifier: MIT

package newspaper

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Article memoization: each Source remembers the article URLs it has already
// returned, one text file per domain, so repeated builds of a site yield only
// what is new. This matches newspaper4k's memorize_articles.

var memoMu sync.Mutex

// cacheDir is Config.CacheDir, or <user cache dir>/newspaper.
func cacheDir(cfg *Config) string {
	if cfg.CacheDir != "" {
		return cfg.CacheDir
	}
	if d, err := os.UserCacheDir(); err == nil {
		return filepath.Join(d, "newspaper")
	}
	return filepath.Join(os.TempDir(), "newspaper")
}

func memoFile(cfg *Config, domain string) string {
	safe := strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || r == 0 {
			return '_'
		}
		return r
	}, domain)
	return filepath.Join(cacheDir(cfg), "memoized", safe+".txt")
}

// memoize drops the URLs already remembered for domain from list, keeps at
// most limit of the rest (all when limit <= 0), remembers those, and returns
// them. URLs beyond the limit are not remembered, so a later build can still
// return them. Memo I/O errors are not fatal.
func memoize(cfg *Config, domain string, list []string, limit int) []string {
	memoMu.Lock()
	defer memoMu.Unlock()

	file := memoFile(cfg, domain)
	var old []string
	seen := map[string]struct{}{}
	if f, err := os.Open(file); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			if u := strings.TrimSpace(sc.Text()); u != "" {
				if _, dup := seen[u]; !dup {
					seen[u] = struct{}{}
					old = append(old, u)
				}
			}
		}
		_ = f.Close()
	}

	var fresh []string
	for _, u := range list {
		if _, ok := seen[u]; !ok {
			fresh = append(fresh, u)
		}
	}
	if limit > 0 && len(fresh) > limit {
		fresh = fresh[:limit]
	}
	all := append(old, fresh...)
	if n := cfg.MaxFileMemo; n > 0 && len(all) > n {
		all = all[len(all)-n:] // keep the most recent
	}
	_ = writeFileAtomic(file, []byte(strings.Join(all, "\n")+"\n"))
	return fresh
}

// writeFileAtomic replaces file in one step (write a temporary file, then
// rename it over the old one), so a crash or a concurrent run never leaves a
// truncated memo behind, which would make every old article look new.
func writeFileAtomic(file string, data []byte) error {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".memo-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}

// clearMemo forgets every URL remembered for domain.
func clearMemo(cfg *Config, domain string) error {
	memoMu.Lock()
	defer memoMu.Unlock()
	err := os.Remove(memoFile(cfg, domain))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// ClearCache removes every memoized URL for every domain under the configured
// cache directory.
func ClearCache(cfg *Config) error {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	memoMu.Lock()
	defer memoMu.Unlock()
	return os.RemoveAll(filepath.Join(cacheDir(cfg), "memoized"))
}
