// SPDX-License-Identifier: MIT

package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/urfave/cli/v3"

	newspaper "github.com/rangertaha/gnews"
)

// articleFlags are the root command's and `article`'s options: newspaper4k's
// CLI flags, with the same names and short forms, plus a few extras.
func articleFlags() []cli.Flag {
	flags := []cli.Flag{
		&cli.StringFlag{Name: "url", Aliases: []string{"u"}, Usage: "`URL` of the article to download and parse"},
		&cli.StringFlag{Name: "urls-from-file", Aliases: []string{"uf"}, Usage: "read URLs from `FILE`, one per line"},
		&cli.BoolFlag{Name: "urls-from-stdin", Aliases: []string{"us"}, Usage: "read URLs from stdin, one per line"},
		&cli.StringFlag{Name: "html-from-file", Aliases: []string{"hf"}, Usage: "parse HTML from `FILE` (\"-\" for stdin) instead of downloading the first URL"},
		&cli.StringFlag{Name: "language", Aliases: []string{"l"}, Usage: "ISO-639-1 language `CODE` (default: detect from the page, else en)"},
		&cli.StringFlag{Name: "output-format", Aliases: []string{"of"}, Value: "json", Usage: "json, jsonl, csv, text, or pretty"},
		&cli.StringFlag{Name: "output-file", Aliases: []string{"o"}, Usage: "write to `FILE` instead of stdout (overwritten)"},
		&cli.StringFlag{Name: "read-more-link", Usage: "`XPATH` of a \"read more\" link to follow to the full article"},
		&cli.BoolFlag{Name: "skip-fetch-images", Usage: "skip the image scan; top_image falls back to the meta image"},
		&cli.IntFlag{Name: "max-nr-keywords", Value: 10, Usage: "maximum number of keywords"},
		&cli.IntFlag{Name: "max-summary-sent", Value: 5, Usage: "maximum number of summary sentences"},
		&cli.BoolFlag{Name: "skip-nlp", Usage: "skip keywords, summary and entities"},
		&cli.StringFlag{Name: "extractor", Value: "learned", Usage: "body extractor: learned (density plus a trained body model), density or hmm"},
		&cli.IntFlag{Name: "threads", Aliases: []string{"t"}, Value: 4, Usage: "articles to download in parallel"},
		dbFlag(),
	}
	return append(flags, networkFlags()...)
}

func articleCommand() *cli.Command {
	return &cli.Command{
		Name:      "article",
		Aliases:   []string{"a"},
		Usage:     "extract one or more articles",
		ArgsUsage: "[URL...]",
		Description: "URLs come from the arguments, --url, --urls-from-file or --urls-from-stdin.\n" +
			"Running `newspaper` with those flags and no command does the same.",
		Flags:  articleFlags(),
		Action: articleAction,
	}
}

func articleAction(ctx context.Context, cmd *cli.Command) error {
	root := cmd.Root()
	urlList, err := collectURLs(cmd, root.Reader)
	if err != nil {
		return err
	}
	var html string
	htmlFile := cmd.String("html-from-file")
	if f := htmlFile; f != "" {
		if html, err = readInput(f, root.Reader); err != nil {
			return cli.Exit(err.Error(), exitRuntime)
		}
		if len(urlList) == 0 {
			// No URL: name the article after the file so links resolve.
			abs, _ := filepath.Abs(f)
			urlList = []string{"file://" + abs}
		}
	}
	if len(urlList) == 0 {
		if cmd.Args().Len() == 0 && cmd.NumFlags() == 0 && cmd == root {
			return cli.ShowRootCommandHelp(cmd)
		}
		return usagef("no URLs: pass URLs as arguments or use --url, --urls-from-file, or --urls-from-stdin")
	}

	format := cmd.String("output-format")
	if !validFormat(format) {
		return usagef("--output-format %q: want json, jsonl, csv, text, or pretty", format)
	}
	cfg, err := configFrom(cmd)
	if err != nil {
		return err
	}

	readMore := cmd.String("read-more-link")
	skipNLP := cmd.Bool("skip-nlp")
	results := make([]*newspaper.Article, len(urlList))
	errs := make([]error, len(urlList))
	idx := make([]int, len(urlList))
	for i := range idx {
		idx[i] = i
	}
	parallel(cfg.MaxConcurrency, idx, func(i int) {
		if ctx.Err() != nil {
			errs[i] = ctx.Err()
			return
		}
		a := newspaper.NewArticleWithConfig(urlList[i], cfg)
		a.ReadMoreLink = readMore
		if i == 0 && htmlFile != "" {
			a.SetHTML(html)
		} else if err := a.Download(); err != nil {
			errs[i] = err
			return
		}
		if err := a.Parse(); err != nil {
			errs[i] = err
			return
		}
		if !a.HasContent() {
			errs[i] = newspaper.ErrNoContent
			return
		}
		if !skipNLP {
			if err := a.NLP(); err != nil {
				errs[i] = err
				return
			}
		}
		results[i] = a
	})

	failed := 0
	var ok []*newspaper.Article
	for i, a := range results {
		if errs[i] != nil {
			failed++
			_, _ = fmt.Fprintf(root.ErrWriter, "newspaper: %s: %s\n", urlList[i], clean(errs[i].Error()))
			continue
		}
		ok = append(ok, a)
	}

	if err := saveArticles(cmd, ok); err != nil {
		return err
	}
	out, closeOut, err := openOutput(cmd.String("output-file"), root.Writer)
	if err != nil {
		return cli.Exit(err.Error(), exitRuntime)
	}
	werr := writeArticles(out, format, ok)
	if cerr := closeOut(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return cli.Exit(werr.Error(), exitRuntime)
	}
	if failed > 0 {
		return errSomeFailed
	}
	return nil
}

// collectURLs gathers URLs from the arguments and the --url, --urls-from-file
// and --urls-from-stdin flags. Blank lines and #comments are skipped.
func collectURLs(cmd *cli.Command, stdin io.Reader) ([]string, error) {
	var list []string
	add := func(r io.Reader) error {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			if u := strings.TrimSpace(sc.Text()); u != "" && !strings.HasPrefix(u, "#") {
				list = append(list, u)
			}
		}
		return sc.Err()
	}
	sources := 0
	if u := cmd.String("url"); u != "" {
		list = append(list, u)
		sources++
	}
	if f := cmd.String("urls-from-file"); f != "" {
		sources++
		fh, err := os.Open(f)
		if err != nil {
			return nil, cli.Exit(err.Error(), exitRuntime)
		}
		defer func() { _ = fh.Close() }()
		if err := add(fh); err != nil {
			return nil, cli.Exit(err.Error(), exitRuntime)
		}
	}
	if cmd.Bool("urls-from-stdin") {
		sources++
		if cmd.String("html-from-file") == "-" {
			return nil, usagef("--urls-from-stdin and --html-from-file - both want stdin")
		}
		if err := add(stdin); err != nil {
			return nil, cli.Exit(err.Error(), exitRuntime)
		}
	}
	if sources > 1 {
		return nil, usagef("use only one of --url, --urls-from-file, --urls-from-stdin")
	}
	list = append(list, cmd.Args().Slice()...)
	for i, u := range list {
		list[i] = withScheme(u)
	}
	return list, nil
}

// withScheme lets users type a bare address: "bbc.com/news" means
// "https://bbc.com/news", and the path of an existing local file means that
// file. Anything else is left for the downloader to judge.
func withScheme(u string) string {
	u = strings.TrimSpace(u)
	if u == "" || strings.Contains(u, "://") {
		return u
	}
	if fi, err := os.Stat(u); err == nil && fi.Mode().IsRegular() {
		if abs, err := filepath.Abs(u); err == nil {
			return "file://" + abs
		}
	}
	if strings.HasPrefix(u, "/") || strings.HasPrefix(u, ".") {
		return u
	}
	host, _, _ := strings.Cut(u, "/")
	if strings.Contains(host, ".") && !strings.ContainsAny(host, " \t:@") {
		return "https://" + u
	}
	return u
}

// readInput reads a file, or stdin for "-".
func readInput(name string, stdin io.Reader) (string, error) {
	if name == "-" {
		b, err := io.ReadAll(stdin)
		return string(b), err
	}
	b, err := os.ReadFile(name)
	return string(b), err
}

// openOutput returns the destination for results and a function to close it.
func openOutput(file string, stdout io.Writer) (io.Writer, func() error, error) {
	if file == "" || file == "-" {
		return stdout, func() error { return nil }, nil
	}
	f, err := os.Create(file)
	if err != nil {
		return nil, nil, err
	}
	bw := bufio.NewWriter(f)
	return bw, func() error {
		if err := bw.Flush(); err != nil {
			_ = f.Close()
			return err
		}
		return f.Close()
	}, nil
}
