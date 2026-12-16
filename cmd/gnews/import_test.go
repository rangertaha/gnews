// SPDX-License-Identifier: MIT

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A plain list whose comment lines hold commas is still a plain list; a
// CSV is told by its first real line.
func TestReadSourceSeedsPlainListWithComments(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "sites.txt")
	if err := os.WriteFile(plain, []byte("# 3 sites, one per line\n\nexample.com\n# more, later\nexample.org\nhttps://news.example.net/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	seeds, err := readSourceSeeds(plain, false, "")
	if err != nil || len(seeds) != 3 || seeds[0].URL != "example.com" || seeds[2].URL != "https://news.example.net/" {
		t.Fatalf("plain: %v %+v", err, seeds)
	}
	csvFile := filepath.Join(dir, "sites.csv")
	if err := os.WriteFile(csvFile, []byte("# GNS export\ndomain,enabled\nexample.com,true\nexample.org,false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	seeds, err = readSourceSeeds(csvFile, false, "")
	if err != nil || len(seeds) != 1 {
		t.Fatalf("csv: %v %+v", err, seeds)
	}
}
