// SPDX-License-Identifier: MIT

//go:build compare

// Package compare benchmarks this project's newspaper CLI against the Python
// newspaper4k CLI: both run on the same inputs and the report compares
//
//   - accuracy against hand-labelled ground truth (offline fixtures),
//   - agreement between the two tools, field by field,
//   - reliability: success and error rates, and why pages failed,
//   - speed: per-page wall time (mean, median, p95), CPU time, peak memory,
//     and batch throughput over a whole URL list,
//   - coverage: how often each tool finds a title, authors, a date, an image.
//
// Run it with:
//
//	make compare                      # offline fixtures (sets up a venv)
//	make compare-live URLS=urls.txt   # plus real pages from a URL list
//
// or directly:
//
//	NEWSPAPER4K_PYTHON=$PWD/.venv-compare/bin/python go test -tags compare ./e2e/compare -v
//
// Environment:
//
//	NEWSPAPER4K_PYTHON       Python interpreter with newspaper4k installed
//	                         (default python3; the test skips without it)
//	NEWSPAPER_COMPARE_URLS   file of live article URLs, one per line
//	NEWSPAPER_COMPARE_REPORT write the Markdown report to this path
//	NEWSPAPER_COMPARE_JSON   write the headline numbers as JSON to this path
//	                         (one file per run builds the trend history)
//
// Fixtures must meet accuracy thresholds, so a regression fails the test.
// Live pages change and have no ground truth, so they are only reported: a
// page where the two tools' texts are unrelated is logged, since either tool
// may be the one that is wrong.
package compare

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode"

	"github.com/PuerkitoBio/goquery"
)

// fixture is one offline case with its ground truth.
type fixture struct {
	File     string
	URL      string // the page's address, used to resolve links
	Language string

	// Ground truth.
	Gold    string   // CSS selector of the article's text blocks
	Title   string   // the headline
	Authors []string // the byline
	Date    string   // YYYY-MM-DD
}

var fixtures = []fixture{
	{
		File: "blog-wordpress.html", URL: "https://greenstreets.example/2026/05/02/community-gardens-midsize-cities/", Language: "en",
		Gold: ".entry-content p, .entry-content h2", Title: "Why Community Gardens Are Spreading Across Midsize Cities",
		Authors: []string{"Priya Natarajan"}, Date: "2026-05-02",
	},
	{
		File: "news-jsonld.html", URL: "https://www.metroledger.example/business/2026/09/18/rail-operator-battery-trains", Language: "en",
		Gold: ".story-body > p", Title: "Regional Rail Operator Orders Thirty Battery Trains",
		Authors: []string{"Daniel Okafor", "Lena Brandt"}, Date: "2026-09-18",
	},
	{
		File: "legacy-br.html", URL: "http://www.baysidegazette.example/local/2026/08/09/harbor-festival.html", Language: "en",
		Gold: `td[width="600"] > p`, Title: "Harbor Festival Draws Record Crowds",
		Authors: []string{"R. Castillo"}, Date: "2026-08-09",
	},
	{
		File: "es-noticia.html", URL: "https://diariodelvalle.example/cultura/2026/10/21/ciudad-amplia-red-bibliotecas", Language: "es",
		Gold: "article > p:not(.autor)", Title: "La ciudad amplía la red de bibliotecas con tres nuevas sedes", //nolint:misspell // Spanish class name
		Authors: []string{"Lucía Ferrer"}, Date: "2026-10-21",
	},
	{
		File: "de-artikel.html", URL: "https://rheinbote.example/lokales/2026/11/04/fernwaerme-ausbau", Language: "de",
		Gold: ".artikel > p", Title: "Stadtwerke bauen das Fernwärmenetz deutlich aus",
		Authors: []string{"Jonas Weber"}, Date: "2026-11-04",
	},
	{
		File: "fr-article.html", URL: "https://lavoixduport.example/vie-locale/2026/06/12/marche-couvert-rouvre", Language: "fr",
		Gold: ".texte p", Title: "Le marché couvert rouvre après deux ans de travaux",
		Authors: []string{"Claire Dubois"}, Date: "2026-06-12",
	},
	{
		File: "arc-news.html", URL: "https://www.capitalcourier.example/education/2026/04/22/free-school-meals-expansion/", Language: "en",
		Gold: ".article-body p.article-body-text", Title: "State Expands Free School Meals to Every Public School Student",
		Authors: []string{"Maria Santos"}, Date: "2026-04-22",
	},
	{
		File: "hearst-magazine.html", URL: "https://www.homegardenweekly.example/gardening/a61234567/winter-houseplant-care/", Language: "en",
		Gold: ".article-body-content p.body-text, .article-body-content h2.body-h2", Title: "How to Keep Houseplants Alive Through the Winter",
		Authors: []string{"Olivia Grant"}, Date: "2026-01-09",
	},
	{
		File: "nextjs-news.html", URL: "https://circuit.example/energy/sodium-battery-startup", Language: "en",
		Gold: ".e5body0 p", Title: "Startup Builds Batteries From Sodium Instead of Lithium",
		Authors: []string{"Sam Whitfield"}, Date: "2026-07-30",
	},
	{
		File: "paywall-teaser.html", URL: "https://www.valleyexaminer.example/local/drive-in-theater-zoning-fight", Language: "en",
		Gold: ".story-text p", Title: "Inside the Fight Over the City's Last Drive-In Theater",
		Authors: []string{"Hannah Lee"}, Date: "2026-08-14",
	},
	{
		File: "liveblog.html", URL: "https://www.northernherald.example/politics/live/2026/may/07/local-elections-results-live", Language: "en",
		Gold: ".live-intro p, .live-post h2, .live-post p", Title: "Election night live: results as counting continues",
		Authors: []string{"Tom Ashworth"}, Date: "2026-05-07",
	},
	{
		File: "ranked-list.html", URL: "https://weekendoutside.example/lists/best-hiking-trails-near-city/", Language: "en",
		Gold: ".list-intro p, .list-item h2, .list-item p", Title: "The 10 Best Hiking Trails Within Two Hours of the City",
		Authors: []string{"Rosa Delgado"}, Date: "2026-09-05",
	},
	{
		File: "it-articolo.html", URL: "https://www.gazzettadellago.example/cultura/2026/03/18/teatro-storico-riapre", Language: "it",
		Gold: ".corpo-articolo > p", Title: "Il comune riapre il teatro storico dopo cinque anni di restauri",
		Authors: []string{"Giulia Marchetti"}, Date: "2026-03-18",
	},
	{
		File: "pt-noticia.html", URL: "https://jornaldoplanalto.example/cidades/2026/02/27/corredor-de-onibus-inaugurado.html", Language: "pt",
		Gold: ".materia-conteudo p.content-text", Title: "Cidade inaugura corredor de ônibus e promete viagens mais rápidas",
		Authors: []string{"Rafael Costa"}, Date: "2026-02-27",
	},
	{
		File: "nl-artikel.html", URL: "https://www.dagbladdelta.example/regio/2026/10/02/duizend-nieuwe-bomen", Language: "nl",
		Gold: ".artikel-tekst > p", Title: "Gemeente plant duizend nieuwe bomen in oude stadswijken",
		Authors: []string{"Sanne de Vries"}, Date: "2026-10-02",
	},
	{
		File: "pl-artykul.html", URL: "https://kuriernadwislanski.example/miasto/2026/11/20/nowa-linia-tramwajowa", Language: "pl",
		Gold: ".tresc > p", Title: "Miasto otwiera nową linię tramwajową na osiedla południowe",
		Authors: []string{"Katarzyna Nowak"}, Date: "2026-11-20",
	},
	{
		File: "ru-statya.html", URL: "https://severvestnik.example/kultura/2026/09/01/detskaya-biblioteka", Language: "ru",
		Gold: ".tekst > p", Title: "В городе открылась новая детская библиотека",
		Authors: []string{"Анна Смирнова"}, Date: "2026-09-01",
	},
	{
		File: "ja-kiji.html", URL: "https://www.minatoshinpo.example/local/20260603-kyukeijo", Language: "ja",
		Gold: ".article-text > p", Title: "市が商店街に無料の休憩所を開設　高齢者の外出を後押し",
		Authors: []string{"佐藤 美咲"}, Date: "2026-06-03",
	},
	{
		File: "tr-haber.html", URL: "https://www.egepostasi.example/yerel/2026/05/15/sahil-yolu-yayalara-aciliyor", Language: "tr",
		Gold: ".haber-metni > p", Title: "Belediye sahil yolunu yayalara açıyor",
		Authors: []string{"Elif Yılmaz"}, Date: "2026-05-15",
	},
	{
		File: "sv-artikel.html", URL: "https://norrlandsposten.example/nyheter/2026-12-01/ny-simhall-vid-sjon", Language: "sv",
		Gold: ".brodtext > p", Title: "Kommunen bygger ny simhall vid sjön",
		Authors: []string{"Erik Lindqvist"}, Date: "2026-12-01",
	},
	{
		File: "../../../testdata/article.html", URL: "https://example.com/2026/03/14/city-council-transit-plan", Language: "en",
		Gold: "article > p, article > blockquote", Title: "City Council Approves New Transit Plan",
		Authors: []string{"Jane Reporter"}, Date: "2026-03-14",
	},
}

// minGoldF1 is the text F1 against the ground truth a fixture must reach.
// Agreement with newspaper4k is reported but not required: with a labelled
// answer, disagreeing with the other tool says nothing about which is wrong.
const minGoldF1 = 0.95

// tool names, in report order.
var toolNames = []string{"go", "py"}

// run is one tool's attempt at one page.
type run struct {
	Rec      record
	Articles int // articles in the output (batch runs)
	Exit     int
	Err      string
	Wall     time.Duration
	CPU      time.Duration
	MaxRSS   int64 // KiB
	Missing  bool  // no title and no text
}

// caseResult is one page, run through both tools.
type caseResult struct {
	Name    string
	Fixture *fixture
	Gold    string // ground-truth text
	Runs    map[string]*run
}

type record map[string]any

func (r record) str(k string) string {
	s, _ := r[k].(string)
	return s
}

func (r record) list(k string) []string {
	var out []string
	if xs, ok := r[k].([]any); ok {
		for _, x := range xs {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func TestSideBySide(t *testing.T) {
	py := pythonWithNewspaper4k(t)
	goBin := buildCLI(t)
	cmds := map[string][]string{"go": {goBin}, "py": {py, "-m", "newspaper"}}

	var cases []*caseResult
	for i := range fixtures {
		f := &fixtures[i]
		t.Run(strings.TrimSuffix(filepath.Base(f.File), ".html"), func(t *testing.T) {
			path := filepath.Join("testdata", f.File)
			// --skip-fetch-images: newspaper4k otherwise downloads each
			// candidate image to measure it, and fixture hosts do not exist.
			args := []string{"-u", f.URL, "-hf", path, "-l", f.Language, "-of", "json", "--skip-fetch-images"}
			c := &caseResult{Name: filepath.Base(f.File), Fixture: f, Gold: goldText(t, path, f.Gold), Runs: map[string]*run{}}
			for _, tool := range toolNames {
				c.Runs[tool] = runTool(append(cmds[tool], args...))
			}
			cases = append(cases, c)
			checkFixture(t, c)
		})
	}

	var batch map[string]*run
	var live []string
	if list := os.Getenv("NEWSPAPER_COMPARE_URLS"); list != "" {
		live = readLines(t, list)
		for _, u := range live {
			t.Run("live/"+shortName(u), func(t *testing.T) {
				c := &caseResult{Name: u, Runs: map[string]*run{}}
				for _, tool := range toolNames {
					c.Runs[tool] = runTool(append(cmds[tool], "-u", u, "-of", "json"))
				}
				cases = append(cases, c)
				g, p := c.Runs["go"], c.Runs["py"]
				if g.ok() && p.ok() && g.Rec.str("text") != "" && p.Rec.str("text") != "" {
					if f1 := tokenF1(g.Rec.str("text"), p.Rec.str("text")); f1 < 0.2 {
						t.Logf("texts are unrelated (F1 %.2f)", f1)
					}
				}
			})
		}
		// Batch throughput: the whole list in one invocation per tool, as a
		// user would run it. The Go CLI downloads in parallel by default;
		// newspaper4k's CLI works through the list one URL at a time.
		batch = map[string]*run{}
		for _, tool := range toolNames {
			batch[tool] = runTool(append(cmds[tool], "-uf", list, "-of", "json"))
		}
	}

	report := renderReport(cases, batch, len(live))
	t.Log("\n" + report)
	if out := os.Getenv("NEWSPAPER_COMPARE_REPORT"); out != "" {
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err == nil {
			_ = os.WriteFile(out, []byte(report), 0o644)
		}
	}
	if out := os.Getenv("NEWSPAPER_COMPARE_JSON"); out != "" {
		data, err := json.MarshalIndent(summary(cases, batch, py4kVersion), "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(out, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// checkFixture fails a fixture that is not extracted accurately.
func checkFixture(t *testing.T, c *caseResult) {
	t.Helper()
	g := c.Runs["go"]
	if !g.ok() {
		t.Fatalf("go: %s", g.Err)
	}
	f := c.Fixture
	if s := tokenF1(g.Rec.str("text"), c.Gold); s < minGoldF1 {
		t.Errorf("text F1 vs ground truth %.3f < %.2f", s, minGoldF1)
	}
	if got := g.Rec.str("title"); !sameTitle(got, f.Title) {
		t.Errorf("title = %q, want %q", got, f.Title)
	}
	if got := g.Rec.list("authors"); !sameSet(got, f.Authors) {
		t.Errorf("authors = %q, want %q", got, f.Authors)
	}
	if got := g.Rec.str("publish_date"); !strings.HasPrefix(got, f.Date) {
		t.Errorf("publish_date = %q, want %s", got, f.Date)
	}
}

func (r *run) ok() bool { return r != nil && r.Err == "" && !r.Missing }

// runTool runs one CLI invocation and measures it.
func runTool(argv []string) *run {
	cmd := exec.Command(argv[0], argv[1:]...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	start := time.Now()
	err := cmd.Run()
	r := &run{Wall: time.Since(start)}
	// Count articles leniently: newspaper4k can leave a dangling comma when
	// a batch aborts, which makes its output invalid JSON.
	r.Articles = strings.Count(stdout.String(), `"read_more_link":`)
	if ps := cmd.ProcessState; ps != nil {
		r.Exit = ps.ExitCode()
		r.CPU = ps.UserTime() + ps.SystemTime()
		if ru, ok := ps.SysUsage().(*syscall.Rusage); ok {
			r.MaxRSS = int64(ru.Maxrss) //nolint:unconvert // int32 on some platforms
		}
	}
	var arts []record
	jerr := json.Unmarshal(stdout.Bytes(), &arts)
	switch {
	case jerr == nil && len(arts) > 0:
		r.Rec = arts[0]
		if r.Rec.str("title") == "" && r.Rec.str("text") == "" {
			r.Missing = true
			r.Err = "no content"
		}
	case err != nil:
		r.Err = classify(stderr.String())
	default:
		r.Err = "no article in output"
	}
	return r
}

// classify turns a tool's stderr into a short failure reason.
func classify(stderr string) string {
	s := strings.ToLower(stderr)
	switch {
	case strings.Contains(s, "cloudflare"):
		return "blocked (Cloudflare)"
	case strings.Contains(s, "perimeterx"):
		return "blocked (PerimeterX)"
	case strings.Contains(s, "cloudfront"):
		return "blocked (CloudFront)"
	case strings.Contains(s, "robots"):
		return "robots.txt"
	case strings.Contains(s, "timeout") || strings.Contains(s, "timed out") || strings.Contains(s, "deadline"):
		return "timeout"
	case strings.Contains(s, "no article content"):
		return "no content"
	case strings.Contains(s, "binary"):
		return "binary content"
	}
	if m := regexp.MustCompile(`(?:status|status code) (\d{3})`).FindStringSubmatch(s); m != nil {
		return "HTTP " + m[1]
	}
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	last := lines[len(lines)-1]
	if len(last) > 80 {
		last = last[:80] + "…"
	}
	return last
}

// goldText is the ground-truth article text: the fixture's gold blocks.
func goldText(t *testing.T, path, selector string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	doc, err := goquery.NewDocumentFromReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var parts []string
	doc.Find(selector).Each(func(_ int, s *goquery.Selection) {
		parts = append(parts, strings.Join(strings.Fields(s.Text()), " "))
	})
	if len(parts) == 0 {
		t.Fatalf("gold selector %q matched nothing", selector)
	}
	return strings.Join(parts, "\n\n")
}

// pythonWithNewspaper4k returns an interpreter that can import newspaper4k, or
// skips the test.
// py4kVersion is the newspaper4k version the run compared against.
var py4kVersion string

func pythonWithNewspaper4k(t *testing.T) string {
	t.Helper()
	py := os.Getenv("NEWSPAPER4K_PYTHON")
	if py == "" {
		py = "python3"
	}
	out, err := exec.Command(py, "-c", "import newspaper, sys; sys.stdout.write(newspaper.__version__)").Output()
	if err != nil {
		t.Skipf("newspaper4k not available via %s (set NEWSPAPER4K_PYTHON or run `make compare`): %v", py, err)
	}
	t.Logf("newspaper4k %s via %s", out, py)
	py4kVersion = string(out)
	return py
}

// buildCLI compiles the real newspaper binary.
func buildCLI(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "newspaper")
	cmd := exec.Command("go", "build", "-o", bin, "../../cmd/newspaper")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// --- scoring ---------------------------------------------------------------

var wordRe = regexp.MustCompile(`[\p{L}\p{N}]+`)

func tokens(s string) []string { return wordRe.FindAllString(strings.ToLower(s), -1) }

// prf is bag-of-words precision, recall and F1 of got against want.
func prf(got, want string) (p, r, f1 float64) {
	tg, tw := tokens(got), tokens(want)
	if len(tg) == 0 && len(tw) == 0 {
		return 1, 1, 1
	}
	if len(tg) == 0 || len(tw) == 0 {
		return 0, 0, 0
	}
	count := map[string]int{}
	for _, w := range tw {
		count[w]++
	}
	common := 0
	for _, w := range tg {
		if count[w] > 0 {
			count[w]--
			common++
		}
	}
	p, r = float64(common)/float64(len(tg)), float64(common)/float64(len(tw))
	if p+r == 0 {
		return p, r, 0
	}
	return p, r, 2 * p * r / (p + r)
}

// sameTitle compares headlines with whitespace normalized: a full-width space
// (U+3000) in a Japanese headline may come out as an ordinary one.
func sameTitle(a, b string) bool {
	return strings.Join(strings.Fields(a), " ") == strings.Join(strings.Fields(b), " ")
}

func tokenF1(a, b string) float64 { _, _, f := prf(a, b); return f }

func diffTokens(a, b string, n int) (onlyA, onlyB []string) {
	ca, cb := map[string]int{}, map[string]int{}
	for _, w := range tokens(a) {
		ca[w]++
	}
	for _, w := range tokens(b) {
		cb[w]++
	}
	for w, c := range ca {
		if c > cb[w] {
			onlyA = append(onlyA, w)
		}
	}
	for w, c := range cb {
		if c > ca[w] {
			onlyB = append(onlyB, w)
		}
	}
	sort.Strings(onlyA)
	sort.Strings(onlyB)
	return head(onlyA, n), head(onlyB, n)
}

func head(s []string, n int) []string {
	if len(s) > n {
		return append(s[:n:n], "…")
	}
	return s
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	sa := set(a)
	for _, x := range b {
		if _, ok := sa[strings.ToLower(x)]; !ok {
			return false
		}
	}
	return true
}

func jaccard(a, b []string) float64 {
	sa, sb := set(a), set(b)
	if len(sa)+len(sb) == 0 {
		return math.NaN()
	}
	inter := 0
	for w := range sa {
		if _, ok := sb[w]; ok {
			inter++
		}
	}
	return float64(inter) / float64(len(sa)+len(sb)-inter)
}

func overlap(a, b []string) float64 {
	if len(a) == 0 && len(b) == 0 {
		return math.NaN()
	}
	sa, sb := set(a), set(b)
	inter := 0
	for w := range sa {
		if _, ok := sb[w]; ok {
			inter++
		}
	}
	return float64(inter) / float64(max(len(sa), len(sb)))
}

func set(xs []string) map[string]struct{} {
	m := map[string]struct{}{}
	for _, x := range xs {
		m[strings.ToLower(x)] = struct{}{}
	}
	return m
}

func sameDay(a, b string) float64 {
	if a == "" && b == "" {
		return math.NaN()
	}
	if len(a) >= 10 && len(b) >= 10 && a[:10] == b[:10] {
		return 1
	}
	return 0
}

func sameURL(base, a, b string) float64 {
	if a == "" && b == "" {
		return math.NaN()
	}
	if resolve(base, a) == resolve(base, b) {
		return 1
	}
	return 0
}

func resolve(base, ref string) string {
	if ref == "" {
		return ""
	}
	bu, err := url.Parse(base)
	if err != nil {
		return ref
	}
	ru, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return ref
	}
	return strings.TrimSuffix(bu.ResolveReference(ru).String(), "/")
}

func equalOrNaN(a, b string) float64 {
	if a == "" && b == "" {
		return math.NaN()
	}
	if a == b {
		return 1
	}
	return 0
}

func norm(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}), " ")
}

// --- report ----------------------------------------------------------------

// agreementFields are compared between the tools, in report order.
var agreementFields = []string{"title", "text", "authors", "publish_date", "top_image", "meta_description", "meta_lang", "canonical_link", "meta_site_name", "keywords", "summary"}

func agreement(g, p record) map[string]float64 {
	base := g.str("url")
	return map[string]float64{
		"title":            tokenF1(g.str("title"), p.str("title")),
		"text":             tokenF1(g.str("text"), p.str("text")),
		"summary":          tokenF1(g.str("summary"), p.str("summary")),
		"authors":          jaccard(tokens(strings.Join(g.list("authors"), " ")), tokens(strings.Join(p.list("authors"), " "))),
		"keywords":         overlap(g.list("keywords"), p.list("keywords")),
		"publish_date":     sameDay(g.str("publish_date"), p.str("publish_date")),
		"top_image":        sameURL(base, g.str("top_image"), p.str("top_image")),
		"canonical_link":   sameURL(base, g.str("canonical_link"), p.str("canonical_link")),
		"meta_description": equalOrNaN(norm(g.str("meta_description")), norm(p.str("meta_description"))),
		"meta_lang":        equalOrNaN(g.str("meta_lang"), p.str("meta_lang")),
		"meta_site_name":   equalOrNaN(g.str("meta_site_name"), p.str("meta_site_name")),
	}
}

type table struct {
	b *strings.Builder
}

func (t table) row(cells ...string) { t.b.WriteString("| " + strings.Join(cells, " | ") + " |\n") }
func (t table) header(cells ...string) {
	t.row(cells...)
	t.b.WriteString("|" + strings.Repeat("---|", len(cells)) + "\n")
}

func renderReport(cases []*caseResult, batch map[string]*run, nLive int) string {
	var b strings.Builder
	tb := table{&b}
	b.WriteString("# newspaper (Go) vs newspaper4k (Python)\n\n")
	fmt.Fprintf(&b, "Generated %s. %d offline fixtures with hand-labelled ground truth", time.Now().UTC().Format("2006-01-02 15:04 MST"), len(fixtures))
	if nLive > 0 {
		fmt.Fprintf(&b, ", %d live pages", nLive)
	}
	b.WriteString(". **go** is this project's CLI, **py** is `python -m newspaper`.\n\n")

	// 1. Accuracy against ground truth.
	b.WriteString("## Accuracy against ground truth (fixtures)\n\n")
	b.WriteString("Text precision/recall/F1 are bag-of-words against the labelled article body: precision drops when a tool includes boilerplate, recall when it misses paragraphs.\n\n")
	tb.header("fixture", "go text P / R / F1", "py text P / R / F1", "go title", "py title", "go authors", "py authors", "go date", "py date")
	acc := map[string]map[string]float64{"go": {}, "py": {}}
	nFix := 0
	for _, c := range cases {
		if c.Fixture == nil {
			continue
		}
		nFix++
		cells := []string{c.Name}
		marks := []string{}
		for _, tool := range toolNames {
			r := c.Runs[tool]
			if !r.ok() {
				cells = append(cells, "error")
				marks = append(marks, "✗", "✗", "✗")
				continue
			}
			p, rc, f := prf(r.Rec.str("text"), c.Gold)
			acc[tool]["p"] += p
			acc[tool]["r"] += rc
			acc[tool]["f1"] += f
			cells = append(cells, fmt.Sprintf("%.2f / %.2f / %.2f", p, rc, f))
			title := sameTitle(r.Rec.str("title"), c.Fixture.Title)
			authors := sameSet(r.Rec.list("authors"), c.Fixture.Authors)
			date := strings.HasPrefix(r.Rec.str("publish_date"), c.Fixture.Date)
			for k, ok := range map[string]bool{"title": title, "authors": authors, "date": date} {
				if ok {
					acc[tool][k]++
				}
			}
			marks = append(marks, check(title), check(authors), check(date))
		}
		// Interleave go/py per field.
		cells = append(cells, marks[0], marks[3], marks[1], marks[4], marks[2], marks[5])
		tb.row(cells...)
	}
	if nFix > 0 {
		n := float64(nFix)
		cells := []string{"**overall**"}
		for _, tool := range toolNames {
			cells = append(cells, fmt.Sprintf("**%.3f / %.3f / %.3f**", acc[tool]["p"]/n, acc[tool]["r"]/n, acc[tool]["f1"]/n))
		}
		for _, k := range []string{"title", "authors", "date"} {
			for _, tool := range toolNames {
				cells = append(cells, fmt.Sprintf("**%d/%d**", int(acc[tool][k]), nFix))
			}
		}
		tb.row(cells...)
	}

	// 2. Reliability and speed, per tool and set.
	for _, set := range []struct {
		name  string
		match func(*caseResult) bool
	}{
		{"fixtures (offline, HTML from file)", func(c *caseResult) bool { return c.Fixture != nil }},
		{"live pages (network)", func(c *caseResult) bool { return c.Fixture == nil }},
	} {
		var sel []*caseResult
		for _, c := range cases {
			if set.match(c) {
				sel = append(sel, c)
			}
		}
		if len(sel) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n## Reliability, speed and coverage: %s\n\n", set.name)
		tb.header("metric", "go", "py")
		stats := map[string]*toolStats{}
		for _, tool := range toolNames {
			stats[tool] = summarize(sel, tool)
		}
		g, p := stats["go"], stats["py"]
		tb.row("pages", fmt.Sprint(g.n), fmt.Sprint(p.n))
		tb.row("succeeded", pct(g.ok, g.n), pct(p.ok, p.n))
		tb.row("failed", pct(g.n-g.ok, g.n), pct(p.n-p.ok, p.n))
		tb.row("failure causes", g.causes(), p.causes())
		tb.row("only this tool succeeded", fmt.Sprint(onlyOK(sel, "go", "py")), fmt.Sprint(onlyOK(sel, "py", "go")))
		tb.row("wall time per page: mean", ms(g.mean()), ms(p.mean()))
		tb.row("wall time per page: median", ms(g.pctl(0.5)), ms(p.pctl(0.5)))
		tb.row("wall time per page: p95", ms(g.pctl(0.95)), ms(p.pctl(0.95)))
		tb.row("wall time: total", ms(g.total), ms(p.total))
		tb.row("speed-up (py mean / go mean)", fmt.Sprintf("**%.1f×**", float64(p.mean())/math.Max(1, float64(g.mean()))), "")
		tb.row("CPU time per page: mean", ms(g.cpu/time.Duration(max(1, g.n))), ms(p.cpu/time.Duration(max(1, p.n))))
		tb.row("peak memory (max RSS)", mib(g.rss), mib(p.rss))
		for _, f := range []string{"title", "text", "authors", "publish_date", "top_image", "meta_description", "keywords", "summary"} {
			tb.row("found "+f, pct(g.found[f], g.ok), pct(p.found[f], p.ok))
		}
		tb.row("article words: mean", fmt.Sprintf("%.0f", g.words/math.Max(1, float64(g.ok))), fmt.Sprintf("%.0f", p.words/math.Max(1, float64(p.ok))))
	}

	if batch != nil {
		b.WriteString("\n## Batch throughput (live list in one invocation)\n\n")
		b.WriteString("`newspaper -uf urls.txt` vs `python -m newspaper -uf urls.txt`. The Go CLI downloads 4 pages at a time by default (`--threads`); newspaper4k's CLI is sequential.\n\n")
		tb.header("metric", "go", "py")
		g, p := batch["go"], batch["py"]
		tb.row("URLs in the list", fmt.Sprint(nLive), fmt.Sprint(nLive))
		tb.row("articles returned", fmt.Sprint(g.Articles), fmt.Sprint(p.Articles))
		tb.row("exit code", fmt.Sprint(g.Exit), fmt.Sprint(p.Exit))
		tb.row("wall time", ms(g.Wall), ms(p.Wall))
		tb.row("articles per second", perSec(g), perSec(p))
		tb.row("CPU time", ms(g.CPU), ms(p.CPU))
		tb.row("peak memory", mib(g.MaxRSS), mib(p.MaxRSS))
		if p.Articles < nLive && p.Exit != 0 {
			b.WriteString("\nnewspaper4k's CLI stops at the first URL that fails to download, so it returns only the articles before it. " +
				"The Go CLI reports failed URLs on stderr, keeps going, and exits 1 at the end.\n")
		}
	}

	// 3. Agreement.
	b.WriteString("\n## Agreement between the tools\n\n")
	b.WriteString("0–1, 1 = same result; `–` = neither tool found a value. text/title/summary: bag-of-words F1; authors: name-token Jaccard; keywords: share in common. Keywords and summaries come from different algorithms and are expected to differ.\n\n")
	tb.header(append(append([]string{"case"}, agreementFields...), "go", "py")...)
	sums, counts := map[string]float64{}, map[string]int{}
	for _, c := range cases {
		g, p := c.Runs["go"], c.Runs["py"]
		cells := []string{c.Name}
		var sc map[string]float64
		if g.ok() && p.ok() {
			sc = agreement(g.Rec, p.Rec)
		}
		for _, f := range agreementFields {
			s, ok := sc[f]
			if !ok || math.IsNaN(s) {
				cells = append(cells, "–")
				continue
			}
			cells = append(cells, fmt.Sprintf("%.2f", s))
			sums[f] += s
			counts[f]++
		}
		cells = append(cells, status(g), status(p))
		tb.row(cells...)
	}
	mean := []string{"**mean**"}
	for _, f := range agreementFields {
		if counts[f] == 0 {
			mean = append(mean, "–")
		} else {
			mean = append(mean, fmt.Sprintf("**%.2f**", sums[f]/float64(counts[f])))
		}
	}
	tb.row(append(mean, "", "")...)

	// 4. Details.
	b.WriteString("\n## Differences in detail\n\n")
	for _, c := range cases {
		g, p := c.Runs["go"], c.Runs["py"]
		var notes []string
		if !g.ok() {
			notes = append(notes, "go failed: "+g.Err)
		}
		if !p.ok() {
			notes = append(notes, "py failed: "+p.Err)
		}
		if g.ok() && p.ok() {
			if a, bb := g.Rec.list("authors"), p.Rec.list("authors"); !sameSet(a, bb) {
				notes = append(notes, fmt.Sprintf("authors: go=%q py=%q", a, bb))
			}
			if a, bb := g.Rec.str("title"), p.Rec.str("title"); a != bb {
				notes = append(notes, fmt.Sprintf("title: go=%q py=%q", a, bb))
			}
			if a, bb := g.Rec.str("publish_date"), p.Rec.str("publish_date"); sameDay(a, bb) == 0 {
				notes = append(notes, fmt.Sprintf("date: go=%q py=%q", a, bb))
			}
			if a, bb := g.Rec.str("top_image"), p.Rec.str("top_image"); sameURL(g.Rec.str("url"), a, bb) == 0 {
				notes = append(notes, fmt.Sprintf("top_image: go=%q py=%q", a, bb))
			}
			if tokenF1(g.Rec.str("text"), p.Rec.str("text")) < 1 {
				og, op := diffTokens(g.Rec.str("text"), p.Rec.str("text"), 10)
				notes = append(notes, fmt.Sprintf("text words only in go: %v; only in py: %v", og, op))
			}
		}
		if len(notes) == 0 {
			continue
		}
		fmt.Fprintf(&b, "**%s**\n\n", c.Name)
		for _, n := range notes {
			fmt.Fprintf(&b, "- %s\n", n)
		}
		b.WriteString("\n")
	}
	return b.String()
}

type toolStats struct {
	n, ok int
	walls []time.Duration
	total time.Duration
	cpu   time.Duration
	rss   int64
	errs  map[string]int
	found map[string]int
	words float64
}

func summarize(cases []*caseResult, tool string) *toolStats {
	s := &toolStats{errs: map[string]int{}, found: map[string]int{}}
	for _, c := range cases {
		r := c.Runs[tool]
		s.n++
		s.walls = append(s.walls, r.Wall)
		s.total += r.Wall
		s.cpu += r.CPU
		s.rss = max(s.rss, r.MaxRSS)
		if !r.ok() {
			s.errs[r.Err]++
			continue
		}
		s.ok++
		s.words += float64(len(strings.Fields(r.Rec.str("text"))))
		for _, f := range []string{"title", "text", "publish_date", "top_image", "meta_description", "summary"} {
			if r.Rec.str(f) != "" {
				s.found[f]++
			}
		}
		for _, f := range []string{"authors", "keywords"} {
			if len(r.Rec.list(f)) > 0 {
				s.found[f]++
			}
		}
	}
	sort.Slice(s.walls, func(i, j int) bool { return s.walls[i] < s.walls[j] })
	return s
}

func (s *toolStats) mean() time.Duration {
	if s.n == 0 {
		return 0
	}
	return s.total / time.Duration(s.n)
}

func (s *toolStats) pctl(q float64) time.Duration {
	if len(s.walls) == 0 {
		return 0
	}
	i := int(math.Ceil(q*float64(len(s.walls)))) - 1
	return s.walls[max(0, min(i, len(s.walls)-1))]
}

func (s *toolStats) causes() string {
	if len(s.errs) == 0 {
		return "–"
	}
	var keys []string
	for k := range s.errs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s ×%d", k, s.errs[k]))
	}
	return strings.Join(parts, ", ")
}

func onlyOK(cases []*caseResult, a, b string) int {
	n := 0
	for _, c := range cases {
		if c.Runs[a].ok() && !c.Runs[b].ok() {
			n++
		}
	}
	return n
}

func check(ok bool) string {
	if ok {
		return "✓"
	}
	return "✗"
}

func pct(n, of int) string {
	if of == 0 {
		return "–"
	}
	return fmt.Sprintf("%d/%d (%.0f%%)", n, of, 100*float64(n)/float64(of))
}

func ms(d time.Duration) string {
	if d >= 10*time.Second {
		return d.Round(100 * time.Millisecond).String()
	}
	return fmt.Sprintf("%d ms", d.Milliseconds())
}

func perSec(r *run) string {
	if r.Wall <= 0 {
		return "–"
	}
	return fmt.Sprintf("%.1f", float64(r.Articles)/r.Wall.Seconds())
}

func mib(kib int64) string { return fmt.Sprintf("%.0f MiB", float64(kib)/1024) }

func status(r *run) string {
	if !r.ok() {
		return "error"
	}
	return ms(r.Wall)
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, l := range strings.Split(string(data), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}

func shortName(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return u
	}
	return p.Hostname()
}

// runSummary is the headline numbers of one run, written as JSON so that runs
// over time can be lined up into a trend.
type runSummary struct {
	Date        string                  `json:"date"`
	Newspaper4k string                  `json:"newspaper4k"`
	Fixtures    int                     `json:"fixtures"`
	Live        int                     `json:"live"`
	Tools       map[string]*toolSummary `json:"tools"`
	// TextAgreement is the mean text F1 between the tools on the live pages
	// both extracted.
	TextAgreement float64 `json:"text_agreement"`
}

type toolSummary struct {
	FixtureF1     float64 `json:"fixture_f1"`
	LiveOK        int     `json:"live_ok"`
	LiveMeanMS    int64   `json:"live_mean_ms"`
	LiveCPUMS     int64   `json:"live_cpu_ms"`
	PeakMiB       float64 `json:"peak_mib"`
	LiveWords     float64 `json:"live_words"`
	BatchArticles int     `json:"batch_articles"`
	BatchMS       int64   `json:"batch_ms"`
}

func summary(cases []*caseResult, batch map[string]*run, version string) runSummary {
	var fix, live []*caseResult
	for _, c := range cases {
		if c.Fixture != nil {
			fix = append(fix, c)
		} else {
			live = append(live, c)
		}
	}
	s := runSummary{
		Date:        time.Now().UTC().Format(time.RFC3339),
		Newspaper4k: version,
		Fixtures:    len(fix),
		Live:        len(live),
		Tools:       map[string]*toolSummary{},
	}
	for _, tool := range toolNames {
		ts := &toolSummary{}
		for _, c := range fix {
			if r := c.Runs[tool]; r.ok() {
				ts.FixtureF1 += tokenF1(r.Rec.str("text"), c.Gold)
			}
		}
		if len(fix) > 0 {
			ts.FixtureF1 = round(ts.FixtureF1/float64(len(fix)), 3)
		}
		if len(live) > 0 {
			st := summarize(live, tool)
			ts.LiveOK = st.ok
			ts.LiveMeanMS = st.mean().Milliseconds()
			ts.LiveCPUMS = (st.cpu / time.Duration(st.n)).Milliseconds()
			ts.PeakMiB = round(float64(st.rss)/1024, 1)
			ts.LiveWords = math.Round(st.words / math.Max(1, float64(st.ok)))
		}
		if r := batch[tool]; r != nil {
			ts.BatchArticles = r.Articles
			ts.BatchMS = r.Wall.Milliseconds()
		}
		s.Tools[tool] = ts
	}
	var sum float64
	var n int
	for _, c := range live {
		if g, p := c.Runs["go"], c.Runs["py"]; g.ok() && p.ok() {
			sum += tokenF1(g.Rec.str("text"), p.Rec.str("text"))
			n++
		}
	}
	if n > 0 {
		s.TextAgreement = round(sum/float64(n), 3)
	}
	return s
}

func round(x float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(x*p) / p
}
