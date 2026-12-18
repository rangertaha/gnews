// SPDX-License-Identifier: MIT

// Command learnnames adds to internal/nlp/givennames.txt the given names
// it finds in bylines: the first word of every author entity seen on at
// least -sites sites, read from one or more databases (gnews's or
// newspaper-rs's; both keep entities and mentions), with at least two
// different surnames ("Bloomberg News" on many sites is not a name). The
// databases are opened read only. The list names no site.
//
//	go run ./tools/learnnames -out internal/nlp/givennames.txt news.db other.db
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	_ "github.com/glebarez/go-sqlite"

	"github.com/rangertaha/newspaper/internal/stopwords"
)

// notNames are first words of bylines that are not given names.
var notNames = map[string]bool{
	"by": true, "por": true, "von": true, "par": true, "di": true, "de": true, "van": true, "the": true,
	"staff": true, "team": true, "news": true, "redacción": true, "redaccion": true, "redação": true,
	"redaktion": true, "rédaction": true, "redazione": true, "editorial": true, "equipo": true,
	"agencia": true, "agency": true, "press": true, "reporter": true, "correspondent": true, "and": true,
	"redakcja": true, "servicios": true, "compiled": true, "contact": true, "written": true, "posted": true,
	"comparative": true, "local": true, "reach": true, "editor": true, "guest": true, "special": true,
	"associated": true, "daily": true, "national": true, "sports": true,
}

// orgWords in the rest of a byline make it a desk or a publication, not a
// person: "Bloomberg News", "Local Staff", "Capital Desk".
var orgWords = map[string]bool{
	"news": true, "staff": true, "media": true, "press": true, "team": true, "desk": true, "editorial": true,
	"editors": true, "opinion": true, "wire": true, "reports": true, "sports": true, "times": true, "post": true,
	"journal": true, "daily": true, "online": true, "radio": true, "tv": true, "digital": true, "services": true,
	"contributor": true, "contributors": true, "writer": true, "writers": true, "us": true, "report": true,
	"newsroom": true, "agency": true, "group": true, "kong": true, "york": true, "review": true, "magazine": true,
	"by": true, "information": true, "noticias": true, "redacción": true, "nachrichten": true, "actualités": true,
}

var word = regexp.MustCompile(`^\p{Lu}[\p{Ll}'’-]+$`)

func main() {
	out := flag.String("out", "internal/nlp/givennames.txt", "the list to add to")
	minSites := flag.Int("sites", 2, "keep a name seen on at least this many sites")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: learnnames [-out FILE] [-sites N] DB...")
		os.Exit(2)
	}
	sites := map[string]map[string]bool{} // name -> sites
	rests := map[string]map[string]bool{} // name -> the rest of the names it starts
	for _, path := range flag.Args() {
		if err := read(path, sites, rests); err != nil {
			fmt.Fprintf(os.Stderr, "learnnames: %s: %v\n", path, err)
			os.Exit(1)
		}
	}
	b, err := os.ReadFile(*out)
	if err != nil && !os.IsNotExist(err) {
		fmt.Fprintln(os.Stderr, "learnnames:", err)
		os.Exit(1)
	}
	var header []string
	names := map[string]bool{}
	for line := range strings.Lines(string(b)) {
		line = strings.TrimRight(line, "\n")
		switch {
		case strings.HasPrefix(line, "#"):
			header = append(header, line)
		case strings.TrimSpace(line) != "":
			names[strings.TrimSpace(line)] = true
		}
	}
	before := len(names)
	for n, s := range sites {
		if len(s) >= *minSites && len(rests[n]) >= 2 && !stop(n) && !orgRests(rests[n]) {
			names[n] = true
		}
	}
	list := make([]string, 0, len(names))
	for n := range names {
		list = append(list, n)
	}
	slices.Sort(list)
	text := strings.Join(header, "\n")
	if text != "" {
		text += "\n"
	}
	text += strings.Join(list, "\n") + "\n"
	if err := os.WriteFile(*out, []byte(text), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "learnnames:", err)
		os.Exit(1)
	}
	fmt.Printf("%d names (%d new)\n", len(list), len(list)-before)
}

// stop reports whether w is a common word in a language sites write in
// ("el", "la", "new").
func stop(w string) bool {
	for _, lang := range []string{"en", "es", "fr", "de", "it", "pt", "nl", "pl"} {
		if stopwords.For(lang).Has(w) {
			return true
		}
	}
	return false
}

// orgRests reports whether a name starts the name of a desk or a
// publication.
func orgRests(rests map[string]bool) bool {
	for r := range rests {
		for _, w := range strings.Fields(r) {
			if orgWords[w] {
				return true
			}
		}
	}
	return false
}

// read adds each author's first word and the sites it was seen on.
func read(path string, sites, rests map[string]map[string]bool) error {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	rows, err := db.Query(`SELECT e.name, a.site FROM mentions m
		JOIN entities e ON e.id = m.entity JOIN articles a ON a.id = m.article
		WHERE m.role = 'author'`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name, site string
		if err := rows.Scan(&name, &site); err != nil {
			return err
		}
		w := strings.Fields(name)
		if len(w) < 2 || len(w) > 4 || !word.MatchString(w[0]) {
			continue
		}
		k := strings.ToLower(w[0])
		if notNames[k] {
			continue
		}
		if sites[k] == nil {
			sites[k], rests[k] = map[string]bool{}, map[string]bool{}
		}
		sites[k][site] = true
		rests[k][strings.ToLower(strings.Join(w[1:], " "))] = true
	}
	return rows.Err()
}
