// SPDX-License-Identifier: MIT

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadSourceSeeds(t *testing.T) {
	dir := t.TempDir()
	csvFile := filepath.Join(dir, "s.csv")
	_ = os.WriteFile(csvFile, []byte("domain,title,language,country,enabled,url,feeds\n"+
		"lemonde.fr,Le Monde,fr,FR,true,https://www.lemonde.fr/,\n"+
		"dw.com,DW,,DE,false,https://www.dw.com/,\n"+
		"bbc.com,,,GB,true,,\n"), 0o600)
	seeds, err := readSourceSeeds(csvFile, false, "")
	if err != nil || len(seeds) != 2 || seeds[0].URL != "https://www.lemonde.fr/" || seeds[0].Name != "Le Monde" || seeds[1].URL != "bbc.com" {
		t.Fatalf("%+v %v", seeds, err)
	}
	if all, _ := readSourceSeeds(csvFile, true, "de"); len(all) != 1 || all[0].Country != "DE" {
		t.Errorf("--all --country de: %+v", all)
	}
	txt := filepath.Join(dir, "s.txt")
	_ = os.WriteFile(txt, []byte("# sites\nlemonde.fr\n\nhttps://dw.com/\n"), 0o600)
	if plain, _ := readSourceSeeds(txt, false, ""); len(plain) != 2 || plain[1].URL != "https://dw.com/" {
		t.Errorf("plain list: %+v", plain)
	}
	if seeds, err := readSourceSeeds("../../deploy/news-sources.csv", false, ""); err != nil || len(seeds) < 14000 {
		t.Errorf("shipped list: %d sites, %v", len(seeds), err)
	}
}
