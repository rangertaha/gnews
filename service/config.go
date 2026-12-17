// SPDX-License-Identifier: MIT

// Package service runs newspaper as a long-lived crawler: it builds news sites
// and runs Google News queries on cron schedules, downloads the articles it
// has not saved yet, and stores them, with per-host politeness, retries with
// backoff and an HTTP API for the results (see the serve command).
package service

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
	"go.yaml.in/yaml/v3"

	"github.com/rangertaha/newspaper/internal/paths"
)

// Config is the service's YAML configuration file.
type Config struct {
	// Socket is the Unix socket local clients (gnews tui, gnews
	// mcp) use, with gRPC: default paths.DefaultSocket, "off" for none.
	// Every user on the machine can connect to it.
	Socket string `yaml:"socket"`
	// Listen is the public HTTP address of the API, with JSON bodies:
	// default DefaultListen, "off" for none. It has no authentication: any
	// client that can reach it can read and change the articles.
	Listen string `yaml:"listen"`
	// Database is the SQLite file articles are saved in. The --db flag and
	// NEWSPAPER_DB override it.
	Database string `yaml:"database"`
	// MCP also serves the MCP endpoint at /mcp.
	MCP bool `yaml:"mcp"`
	// Pprof serves Go's profiles at /debug/pprof/ on the public listener
	// (default off): what every goroutine waits on, where CPU goes.
	Pprof bool `yaml:"pprof"`
	// Timezone schedules are read in (IANA name, default the local zone).
	Timezone string `yaml:"timezone"`

	Politeness Politeness `yaml:"politeness"`
	Retry      Retry      `yaml:"retry"`
	Defaults   JobOptions `yaml:"defaults"`
	Sources    Sources    `yaml:"sources"`
	Feeds      Feeds      `yaml:"feeds"`
	Articles   Articles   `yaml:"articles"`
	Tracing    Tracing    `yaml:"tracing"`
	HTTPCache  HTTPCache  `yaml:"http_cache"`
	Ollama     Ollama     `yaml:"ollama"`
	Watches    []Watch    `yaml:"watches"`
	Training   Training   `yaml:"training"`
	Notify     Notify     `yaml:"notify"`
	Jobs       []Job      `yaml:"jobs"`
	// RunOverdue starts, when the service starts, the jobs whose last run is
	// older than their schedule or that never ran (default true), instead of
	// waiting a whole interval.
	RunOverdue *bool `yaml:"run_overdue"`
	// OverdueAtOnce is how many of those jobs run at once (default 32): the
	// rest start as they finish, so thousands of sources don't all open
	// together.
	OverdueAtOnce int `yaml:"overdue_at_once"`
	// Load keeps the service within what the machine can take.
	Load LoadLimits `yaml:"load"`
}

// HTTPCache is the on-disk cache of fetched pages. A page is served from
// disk while fresh and revalidated (If-None-Match, If-Modified-Since) once
// stale, so an unchanged page costs a 304 instead of its body.
type HTTPCache struct {
	Enabled *bool    `yaml:"enabled"` // default true
	Dir     string   `yaml:"dir"`     // default: the user cache dir's newspaper/http
	MinTTL  Duration `yaml:"min_ttl"` // fresh at least this long (default 0: revalidate every time)
	MaxTTL  Duration `yaml:"max_ttl"` // fresh at most this long, whatever max-age says (default 1h)
}

// Ollama is a local Ollama server the service uses for offline work:
// embedding saved articles and tagging them with IPTC Media Topics. Off
// unless URL is set; it never runs on the crawl path.
type Ollama struct {
	URL        string   `yaml:"url"`         // e.g. http://localhost:11434
	EmbedModel string   `yaml:"embed_model"` // default nomic-embed-text
	Every      Duration `yaml:"every"`       // how often new articles are embedded and tagged (default 10m; "off" stops it)
	Batch      int      `yaml:"batch"`       // articles per embedding request (default 32)
	MinScore   float64  `yaml:"min_score"`   // a topic below its top-level one needs this similarity (default 0.6)
	// StoryTopics is how many topics each story is tagged with (default 5).
	StoryTopics int `yaml:"story_topics"`
}

// Politeness limits how hard the service hits each site.
type Politeness struct {
	PerHost     int      `yaml:"per_host"`     // concurrent requests per host (default 2)
	Delay       Duration `yaml:"delay"`        // between requests to one host (default 1s)
	DelayJitter Duration `yaml:"delay_jitter"` // random extra wait, up to this, added to each delay (default delay/2; off: none)
	Workers     int      `yaml:"workers"`      // article downloads at once, across every site (default 32)
	// Adaptive spaces a site's requests further apart while it answers
	// slowly, with 429/503 or not at all, and back to delay once it
	// recovers (default true).
	Adaptive    *bool    `yaml:"adaptive"`
	Concurrency int      `yaml:"concurrency"`   // pages fetched at once while finding a site's links (default 4)
	BlockFor    Duration `yaml:"block_for"`     // skip a host this long after bot protection blocks us (default 6h)
	IgnoreRobot bool     `yaml:"ignore_robots"` // deprecated: robots.txt rules are ignored unless obey_robots
	ObeyRobots  bool     `yaml:"obey_robots"`   // obey robots.txt rules (default: read it only for sitemaps)
	UserAgent   string   `yaml:"user_agent"`
	Timeout     Duration `yaml:"timeout"` // per request (default 20s)
	// DryStreak stops a site's links in a crawl run after this many of
	// them in a row saved nothing (failed, blocked, or not an article): a
	// site that yields nothing gets no more requests until its next run,
	// and in a run of many sites (the feeds) the others go on (default 12;
	// -1 never stops).
	DryStreak int `yaml:"dry_streak"`
}

// Retry controls retries of failed downloads, within a run and across runs.
type Retry struct {
	Attempts    int      `yaml:"attempts"`     // tries per URL within one run (default 3)
	Backoff     Duration `yaml:"backoff"`      // first wait within a run, doubled each time (default 2s)
	MaxAttempts int      `yaml:"max_attempts"` // runs that may retry a URL before giving up (default 5)
	Later       Duration `yaml:"later"`        // wait before the next run retries, doubled each time (default 1h)
	// GiveUpAfter is how long a page or feed may stay unreachable (timeouts,
	// connection errors, 5xx, 429: a site that is down) before it is given
	// up on; until then it is checked at least daily (default 30d, off:
	// never). Other errors still give up after MaxAttempts.
	GiveUpAfter Duration `yaml:"give_up_after"`
}

// JobOptions are the per-job settings that can also be given as defaults.
type JobOptions struct {
	Language string   `yaml:"language"`
	NLP      *bool    `yaml:"nlp"`    // keywords, summary, entities (default true)
	Limit    int      `yaml:"limit"`  // new articles per run (default 50)
	Jitter   Duration `yaml:"jitter"` // random delay before each scheduled run
	// MaxAge skips links whose feed item or URL is dated longer ago
	// (default 7d; "off" keeps them all). Undated links are kept.
	MaxAge Duration `yaml:"max_age"`
	// MaxCategories caps the section pages a crawl visits, the homepage's
	// most prominent first (default 15; -1 for all).
	MaxCategories int `yaml:"max_categories"`
	// IdleBackoff lets a job skip scheduled runs while its runs find no new
	// links: after 1 idle run it skips the next, after 2 the next 3, and so
	// on, doubling up to this many times the schedule's interval (default 8;
	// 1 runs on every tick). A run that finds something resets it.
	IdleBackoff int `yaml:"idle_backoff"`
}

// LoadLimits is how the service backs off when the machine runs short of memory
// or CPU: it runs fewer crawls and downloads at once (see load.go).
type LoadLimits struct {
	// MinFreeMemoryMB is the available memory under which it backs off,
	// and under half of which it pauses new work (default 0: the larger of
	// 1536 MB and a tenth of RAM; -1 never backs off for memory).
	MinFreeMemoryMB int `yaml:"min_free_memory_mb"`
	// MaxLoadPerCore is the 1-minute load average per core above which it
	// backs off (default 1.5; -1 never backs off for load).
	MaxLoadPerCore float64 `yaml:"max_load_per_core"`
	// MaxScale is how far past the configured workers, at_once and
	// overdue_at_once it may grow while work waits and the machine has room
	// to spare (default 4; 1 never goes past them).
	MaxScale float64 `yaml:"max_scale"`
}

// Job is one scheduled crawl of a news site.
type Job struct {
	Name     string `yaml:"name"`
	Schedule string `yaml:"schedule"` // cron expression or @every/@hourly/…

	// Site is a news site to build (homepage, sections and feeds).
	Site         string `yaml:"site"`
	OnlyHomepage bool   `yaml:"only_homepage"`
	OnlyInPath   bool   `yaml:"only_in_path"`

	JobOptions `yaml:",inline"`

	// Set for the service's own runs, never in the file.
	urls    []string // save these article URLs (search results)
	sources bool     // crawl the active news sources
	source  string   // crawl this news source, on its own schedule
}

// Feeds configures the feeds (RSS, Atom, JSON Feed) the service saves
// from crawls or is given, each checked on its own schedule.
// Articles sets how long saved articles are kept.
type Articles struct {
	// TTL removes an article this long after it was first saved, with its
	// story links, topics, vectors and entity mentions (default 90d, about
	// three months; "off" keeps them all).
	TTL Duration `yaml:"ttl"`
	// KeepStarred keeps starred articles past the TTL (default true).
	KeepStarred *bool `yaml:"keep_starred"`
	// KeepMatched keeps articles a watch matched past the TTL (default
	// true).
	KeepMatched *bool `yaml:"keep_matched"`
	// Sweep is how often expired articles are looked for (default 1h).
	Sweep Duration `yaml:"sweep"`
	// CheckHead stops a link's download after the page's <head> when its
	// og:type says it is not an article (default true): about a third of
	// the non-article pages a crawl opens, for 0.2% of the articles.
	CheckHead *bool `yaml:"check_head"`
}

type Feeds struct {
	// Check is how often the due feeds are looked for (default 1m; "off"
	// stops checking feeds).
	Check Duration `yaml:"check"`
	// URLs are feeds to check besides those found while crawling, added
	// at start on the adaptive schedule. A feed already known keeps its
	// state (one given up on stays given up on).
	URLs []string `yaml:"urls"`
	// MinInterval and MaxInterval bound the adaptive schedule: a feed is
	// checked about twice as often as it publishes, within these (default
	// 5m and 6h).
	MinInterval Duration `yaml:"min_interval"`
	MaxInterval Duration `yaml:"max_interval"`
	// Batch caps the due feeds checked in one round (default 500); how many
	// are fetched at the same time follows the load governor.
	Batch int `yaml:"batch"`
	// Limit caps the new articles saved per check round (default 1000).
	Limit int `yaml:"limit"`
	// MaxAge skips feed items dated more than this ago (default 48h).
	MaxAge Duration `yaml:"max_age"`
	// GiveUpAfter stops checking a feed after this many errors in a row
	// (default 8).
	GiveUpAfter int `yaml:"give_up_after"`
}

// FeedsJob is the job feed checks save their new articles under.
const FeedsJob = "feeds"

// SourcesJob is the job that crawls the active news sources, on the
// sources schedule.
const SourcesJob = "sources"

// Sources configures the news sources: the sites of the articles clients
// send, and those added by hand.
type Sources struct {
	// Schedule is how often the sources job looks for sources that are due
	// (default "@every 5m"; "off" for never). Each source is due on its own
	// time, set after each crawl from its ranking: between MinInterval and
	// MaxInterval, sooner the higher it ranks.
	Schedule    string   `yaml:"schedule"`
	MinInterval Duration `yaml:"min_interval"` // default 15m
	MaxInterval Duration `yaml:"max_interval"` // default 24h
	// Limit is the new articles saved per source per crawl (default 20).
	Limit int `yaml:"limit"`
	// OnlyHomepage takes links from each source's homepage only (faster).
	OnlyHomepage bool `yaml:"only_homepage"`
	// AtOnce is how many sources are crawled at the same time (default 64):
	// downloads are capped by the frontier, so more sites at once widens the
	// queue it picks from rather than adding load.
	// Their links share the service's download workers, best first, at
	// most politeness.per_host requests to any one site.
	AtOnce int `yaml:"at_once"`
	// ActivateAfter makes a source active, so crawled, once clients have
	// sent this many distinct articles from it (default 1: at once; 0 to
	// approve every source by hand).
	ActivateAfter *int `yaml:"activate_after"`
	// Exclude lists domains never made sources.
	Exclude []string `yaml:"exclude"`
}

// Training configures how the service collects pages to label and
// retrains the body model from them.
type Training struct {
	// Sample is the share of fetched pages kept for labelling (default
	// 0.02; 0 keeps none).
	Sample *float64 `yaml:"sample"`
	// Keep caps the unlabelled pages kept at once (default 200).
	Keep int `yaml:"keep"`
	// Auto caps the pages labelled automatically from their JSON-LD
	// articleBody (default 1000; -1 for none).
	Auto int `yaml:"auto"`
	// RetrainEvery retrains the body model as soon as this many pages were
	// labelled since the last time (default 20; -1 waits for the schedule).
	RetrainEvery int `yaml:"retrain_every"`
	// Retrain retrains the body model on this schedule when pages were
	// labelled since the last time (default "@daily"; "off" for never).
	Retrain string `yaml:"retrain"`
}

// Defaults returns a configuration with every default set and no jobs, for
// running one-off collections (Service.Collect) without a configuration file.
func Defaults() *Config {
	c := &Config{}
	c.setDefaults()
	return c
}

// Duration is a time.Duration written like "30s" or "2h" in YAML.
type Duration time.Duration

// DurationOff is a Duration turned off, written "off".
const DurationOff Duration = -1

// UnmarshalYAML parses a Go duration string, or a number of days such as
// "7d", or "off".
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	var s string
	if err := n.Decode(&s); err != nil {
		return err
	}
	if s == "off" {
		*d = DurationOff
		return nil
	}
	if days, ok := strings.CutSuffix(s, "d"); ok {
		if v, err := strconv.ParseFloat(days, 64); err == nil && v >= 0 {
			*d = Duration(v * float64(24*time.Hour))
			return nil
		}
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("line %d: duration %q: %w", n.Line, s, err)
	}
	*d = Duration(v)
	return nil
}

// D returns the time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

// cronParser accepts standard five-field expressions and descriptors such as
// @hourly and @every 30m.
var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

var jobNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Load reads and checks a configuration file. ${VAR} references are replaced
// by environment variables, so secrets such as the API token can stay out of
// the file.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(os.ExpandEnv(string(data)))
}

// Parse reads a configuration from YAML text and fills in defaults.
func Parse(text string) (*Config, error) {
	var c Config
	dec := yaml.NewDecoder(strings.NewReader(text))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	c.setDefaults()
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return &c, nil
}

// DefaultListen is the API address when the configuration gives none:
// every user on this machine can reach it, and no one else.
const DefaultListen = "localhost:8080"

// Off is the socket or listen value that turns it off.
const Off = "off"

func (c *Config) setDefaults() {
	if c.Ollama.URL != "" {
		if c.Ollama.EmbedModel == "" {
			c.Ollama.EmbedModel = "nomic-embed-text"
		}
		if c.Ollama.Every == 0 {
			c.Ollama.Every = Duration(10 * time.Minute)
		}
		if c.Ollama.Batch <= 0 {
			c.Ollama.Batch = 32
		}
		if c.Ollama.MinScore == 0 {
			c.Ollama.MinScore = 0.6
		}
		if c.Ollama.StoryTopics <= 0 {
			c.Ollama.StoryTopics = DefaultStoryTopics
		}
	}
	if c.Listen == "" {
		c.Listen = DefaultListen
	}
	if c.Socket == "" {
		if sock, err := paths.DefaultSocket(); err == nil {
			c.Socket = sock
		}
	}
	p := &c.Politeness
	if p.PerHost <= 0 {
		p.PerHost = 2
	}
	if p.Adaptive == nil {
		on := true
		p.Adaptive = &on
	}
	if p.Delay == 0 {
		p.Delay = Duration(time.Second)
	}
	if p.DelayJitter == 0 {
		p.DelayJitter = p.Delay / 2
	}
	if p.Concurrency <= 0 {
		p.Concurrency = 4
	}
	if p.Workers <= 0 {
		p.Workers = 32
	}
	if p.DryStreak == 0 {
		p.DryStreak = 12
	}
	if p.BlockFor == 0 {
		p.BlockFor = Duration(6 * time.Hour)
	}
	if p.Timeout == 0 {
		p.Timeout = Duration(20 * time.Second)
	}
	r := &c.Retry
	if r.Attempts <= 0 {
		r.Attempts = 3
	}
	if r.Backoff == 0 {
		r.Backoff = Duration(2 * time.Second)
	}
	if r.MaxAttempts <= 0 {
		r.MaxAttempts = 5
	}
	if r.Later == 0 {
		r.Later = Duration(time.Hour)
	}
	if r.GiveUpAfter == 0 {
		r.GiveUpAfter = Duration(30 * 24 * time.Hour)
	}
	if c.Defaults.MaxAge == 0 {
		c.Defaults.MaxAge = Duration(7 * 24 * time.Hour)
	}
	if c.Defaults.Limit <= 0 {
		c.Defaults.Limit = 50
	}
	if c.Defaults.MaxCategories == 0 {
		c.Defaults.MaxCategories = 15
	}
	if c.Defaults.IdleBackoff <= 0 {
		c.Defaults.IdleBackoff = 8
	}
	if c.Defaults.NLP == nil {
		t := true
		c.Defaults.NLP = &t
	}
	for i := range c.Jobs {
		c.jobDefaults(&c.Jobs[i])
	}
	if c.Training.Sample == nil {
		v := 0.02
		c.Training.Sample = &v
	}
	if c.Training.Keep == 0 {
		c.Training.Keep = 200
	}
	if c.Training.Auto == 0 {
		c.Training.Auto = 1000
	}
	if c.Training.RetrainEvery == 0 {
		c.Training.RetrainEvery = 20
	}
	if c.Training.Retrain == "" {
		c.Training.Retrain = "@daily"
	}
	if c.RunOverdue == nil {
		t := true
		c.RunOverdue = &t
	}
	if c.Load.MaxLoadPerCore == 0 {
		c.Load.MaxLoadPerCore = 1.5
	}
	if c.Load.MaxScale <= 0 {
		c.Load.MaxScale = 16
	}
	if c.OverdueAtOnce == 0 {
		c.OverdueAtOnce = 32
	}
	if c.Notify.Enabled == nil { // off unless asked for
		f := false
		c.Notify.Enabled = &f
	}
	if c.Notify.MaxPerHour == 0 {
		c.Notify.MaxPerHour = 30
	}
	if c.Tracing.Sample == 0 {
		c.Tracing.Sample = 0.01
	}
	ar := &c.Articles
	if ar.TTL == 0 {
		ar.TTL = Duration(90 * 24 * time.Hour)
	}
	if ar.KeepStarred == nil {
		t := true
		ar.KeepStarred = &t
	}
	if ar.KeepMatched == nil {
		t := true
		ar.KeepMatched = &t
	}
	if ar.Sweep <= 0 {
		ar.Sweep = Duration(time.Hour)
	}
	if ar.CheckHead == nil {
		t := true
		ar.CheckHead = &t
	}
	f := &c.Feeds
	if f.Check == 0 {
		f.Check = Duration(time.Minute)
	}
	if f.MinInterval <= 0 {
		f.MinInterval = Duration(5 * time.Minute)
	}
	if f.MaxInterval <= 0 {
		f.MaxInterval = Duration(6 * time.Hour)
	}
	if f.Batch <= 0 {
		f.Batch = 500
	}
	if f.Limit <= 0 {
		f.Limit = 1000
	}
	if f.MaxAge == 0 {
		f.MaxAge = Duration(48 * time.Hour)
	}
	if f.GiveUpAfter <= 0 {
		f.GiveUpAfter = 8
	}
	st := &c.Sources
	if st.Schedule == "" {
		st.Schedule = "@every 5m"
	}
	if st.MinInterval <= 0 {
		st.MinInterval = Duration(15 * time.Minute)
	}
	if st.MaxInterval <= 0 {
		st.MaxInterval = Duration(24 * time.Hour)
	}
	if st.MaxInterval < st.MinInterval {
		st.MaxInterval = st.MinInterval
	}
	if st.Limit <= 0 {
		st.Limit = 20
	}
	if st.AtOnce <= 0 {
		st.AtOnce = 64
	}
	if st.ActivateAfter == nil {
		n := 1
		st.ActivateAfter = &n
	}
}

// jobDefaults fills in the job options j leaves unset.
func (c *Config) jobDefaults(j *Job) {
	if j.Language == "" {
		j.Language = c.Defaults.Language
	}
	if j.NLP == nil {
		j.NLP = c.Defaults.NLP
	}
	if j.Limit <= 0 {
		j.Limit = c.Defaults.Limit
	}
	if j.Jitter == 0 {
		j.Jitter = c.Defaults.Jitter
	}
	if j.MaxAge == 0 {
		j.MaxAge = c.Defaults.MaxAge
	}
	if j.MaxCategories == 0 {
		j.MaxCategories = c.Defaults.MaxCategories
	}
	if j.IdleBackoff <= 0 {
		j.IdleBackoff = c.Defaults.IdleBackoff
	}
}

func (c *Config) validate() error {
	for _, u := range c.Feeds.URLs {
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			return fmt.Errorf("feeds.urls: %q is not an http(s) URL", u)
		}
	}
	if c.Tracing.Sample < 0 || c.Tracing.Sample > 1 {
		return fmt.Errorf("tracing.sample: %v is not between 0 and 1", c.Tracing.Sample)
	}
	if ttl := c.Articles.TTL; ttl != DurationOff && ttl < Duration(time.Hour) {
		return fmt.Errorf("articles.ttl: %s is under an hour; use \"off\" to keep articles", time.Duration(ttl))
	}
	if c.OverdueAtOnce < 0 {
		return errors.New("overdue_at_once must not be negative")
	}
	if c.Timezone != "" {
		if _, err := time.LoadLocation(c.Timezone); err != nil {
			return fmt.Errorf("timezone %q: %w", c.Timezone, err)
		}
	}
	if s := c.Sources.Schedule; s != Off {
		if _, err := cronParser.Parse(s); err != nil {
			return fmt.Errorf("sources: schedule %q: %w", s, err)
		}
	}
	if *c.Sources.ActivateAfter < 0 {
		return errors.New("sources: activate_after must not be negative")
	}
	watchNames := map[string]bool{}
	for i := range c.Watches {
		w := &c.Watches[i]
		where := fmt.Sprintf("watch %d", i+1)
		if w.Name != "" {
			where = fmt.Sprintf("watch %q", w.Name)
		}
		if err := w.compile(); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		if watchNames[w.Name] {
			return fmt.Errorf("%s: duplicate name", where)
		}
		watchNames[w.Name] = true
	}
	if s := *c.Training.Sample; s < 0 || s > 1 {
		return errors.New("training: sample must be 0 to 1")
	}
	if c.Training.Keep < 0 {
		return errors.New("training: keep must not be negative")
	}
	if r := c.Training.Retrain; r != Off {
		if _, err := cronParser.Parse(r); err != nil {
			return fmt.Errorf("training: retrain %q: %w", r, err)
		}
	}
	if c.Notify.MaxPerHour < 0 {
		return errors.New("notify: max_per_hour must not be negative")
	}
	seen := map[string]bool{SourcesJob: true, CollectJob: true, ClientJob: true} // the service's own
	for i, j := range c.Jobs {
		where := fmt.Sprintf("job %d", i+1)
		if j.Name != "" {
			where = fmt.Sprintf("job %q", j.Name)
		}
		if seen[j.Name] {
			return fmt.Errorf("%s: duplicate or reserved name", where)
		}
		seen[j.Name] = true
		if err := validateJob(j); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		if _, err := cronParser.Parse(j.Schedule); err != nil {
			return fmt.Errorf("%s: schedule %q: %w", where, j.Schedule, err)
		}
	}
	return nil
}

// validateJob checks a job's name and target; the schedule is checked by
// the caller, since one-off collections have none.
func validateJob(j Job) error {
	switch {
	case !jobNameRe.MatchString(j.Name):
		return errors.New("name must be letters, digits, '.', '_' or '-'")
	case j.Site == "" && len(j.urls) == 0 && !j.sources && j.source == "":
		return errors.New("set site")
	case j.Jitter < 0:
		return errors.New("jitter must not be negative")
	}
	if j.Site != "" && !strings.HasPrefix(j.Site, "http://") && !strings.HasPrefix(j.Site, "https://") {
		return fmt.Errorf("site %q must be an http(s) URL", j.Site)
	}
	return nil
}
