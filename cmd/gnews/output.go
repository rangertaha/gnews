// SPDX-License-Identifier: MIT

package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	newspaper "github.com/rangertaha/gnews"
)

func validFormat(f string) bool {
	switch f {
	case "json", "jsonl", "csv", "text", "pretty":
		return true
	}
	return false
}

// writeArticles renders articles in one of the output formats:
//
//	json    an indented JSON array of article objects (newspaper4k's format)
//	jsonl   one compact JSON object per line
//	csv     a header row of newspaper.JSONFields, then one row per article;
//	        list fields are JSON arrays
//	text    the title, a blank line, then the body
//	pretty  a readable report for the terminal
func writeArticles(w io.Writer, format string, arts []*newspaper.Article) error {
	switch format {
	case "json":
		if arts == nil {
			arts = []*newspaper.Article{}
		}
		return writeJSON(w, arts)
	case "jsonl":
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		for _, a := range arts {
			if err := enc.Encode(a); err != nil {
				return err
			}
		}
		return nil
	case "csv":
		cw := csv.NewWriter(w)
		if err := cw.Write(newspaper.JSONFields); err != nil {
			return err
		}
		for _, a := range arts {
			row := make([]string, len(newspaper.JSONFields))
			for i, f := range newspaper.JSONFields {
				row[i] = csvCell(a.Field(f))
			}
			if err := cw.Write(row); err != nil {
				return err
			}
		}
		cw.Flush()
		return cw.Error()
	case "text":
		for i, a := range arts {
			if i > 0 {
				if _, err := io.WriteString(w, "\n\n"); err != nil {
					return err
				}
			}
			if _, err := fmt.Fprintf(w, "%s\n\n%s\n", a.Title, a.Text); err != nil {
				return err
			}
		}
		return nil
	case "pretty":
		for i, a := range arts {
			if i > 0 {
				if _, err := io.WriteString(w, "\n"+strings.Repeat("═", 72)+"\n\n"); err != nil {
					return err
				}
			}
			if err := writePretty(w, a); err != nil {
				return err
			}
		}
		return nil
	}
	return fmt.Errorf("unknown output format %q", format)
}

func csvCell(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

func writePretty(w io.Writer, a *newspaper.Article) error {
	var b strings.Builder
	line := func(label, value string) {
		if value != "" {
			fmt.Fprintf(&b, "%-10s %s\n", label+":", value)
		}
	}
	fmt.Fprintf(&b, "%s\n%s\n", a.Title, strings.Repeat("─", min(72, max(len([]rune(a.Title)), 8))))
	line("URL", a.URL)
	line("Authors", strings.Join(a.Authors, ", "))
	if !a.PublishDate.IsZero() {
		line("Published", formatDate(a.PublishDate))
	}
	line("Site", a.SiteName)
	line("Language", a.Language)
	line("Image", a.TopImage)
	line("Tags", strings.Join(a.Tags, ", "))
	line("Keywords", strings.Join(a.Keywords, ", "))
	if len(a.Entities) > 0 {
		var ents []string
		for i, e := range a.Entities {
			if i == 8 {
				break
			}
			ents = append(ents, fmt.Sprintf("%s (%s)", e.Text, strings.ToLower(e.Type)))
		}
		line("Entities", strings.Join(ents, ", "))
	}
	if a.Summary != "" {
		fmt.Fprintf(&b, "\nSummary\n\n%s\n", wrap(a.Summary, 72))
	}
	if a.Text != "" {
		fmt.Fprintf(&b, "\nText\n\n")
		for i, p := range strings.Split(a.Text, "\n\n") {
			if i > 0 {
				b.WriteString("\n")
			}
			b.WriteString(wrap(p, 72) + "\n")
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// wrap folds text at width columns on word boundaries.
func wrap(text string, width int) string {
	var b strings.Builder
	col := 0
	for _, word := range strings.Fields(text) {
		n := len([]rune(word))
		if col > 0 && col+1+n > width {
			b.WriteString("\n")
			col = 0
		} else if col > 0 {
			b.WriteString(" ")
			col++
		}
		b.WriteString(word)
		col += n
	}
	return b.String()
}

// parallel runs fn over items with at most n goroutines.
func parallel[T any](n int, items []T, fn func(T)) {
	sem := make(chan struct{}, max(1, n))
	var wg sync.WaitGroup
	for _, it := range items {
		wg.Add(1)
		sem <- struct{}{}
		go func(it T) {
			defer func() { <-sem; wg.Done() }()
			fn(it)
		}(it)
	}
	wg.Wait()
}

// formatDate shows the time of day only when it is known: a date taken from a
// URL or a date-only field is midnight, and "00:00 UTC" would be invented.
func formatDate(t time.Time) string {
	if h, m, sec := t.Clock(); h == 0 && m == 0 && sec == 0 {
		return t.Format("2006-01-02")
	}
	return t.Format("2006-01-02 15:04 MST")
}
