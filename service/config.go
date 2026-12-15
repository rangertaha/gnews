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
	"strings"
	"time"

	"github.com/robfig/cron/v3"
	"go.yaml.in/yaml/v3"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/internal/paths"
)

// Config is the service's YAML configuration file.
type Config struct {
	// Listen is the HTTP address of the API, e.g. "localhost:8080". Empty
	// disables the API.
	Listen string `yaml:"listen"`
	// GRPCListen is the address of the gRPC API: a Unix socket
	// ("unix:/run/newspaper/grpc.sock") or a loopback address
	// ("localhost:9090"). It has no authentication, so other addresses are
	// refused. Empty means the default socket, paths.DefaultSocket; "off"
	// turns it off.
	GRPCListen string `yaml:"grpc_listen"`
	// Database is the SQLite file articles are saved in. The --db flag and
	// NEWSPAPER_DB override it.
	Database string `yaml:"database"`
	// APIToken, when set, must be sent as "Authorization: Bearer <token>" on
	// every API request except /healthz and /metrics.
	APIToken string `yaml:"api_token"`
	// MCP also serves the MCP endpoint at /mcp.
	MCP bool `yaml:"mcp"`
	// Timezone schedules are read in (IANA name, default the local zone).
	Timezone string `yaml:"timezone"`

	Politeness Politeness `yaml:"politeness"`
	Retry      Retry      `yaml:"retry"`
	Defaults   JobOptions `yaml:"defaults"`
	Jobs       []Job      `yaml:"jobs"`
}

// Politeness limits how hard the service hits each site.
type Politeness struct {
	PerHost     int      `yaml:"per_host"`      // concurrent requests per host (default 2)
	Delay       Duration `yaml:"delay"`         // between requests to one host (default 1s)
	Concurrency int      `yaml:"concurrency"`   // articles downloaded at once per job (default 4)
	BlockFor    Duration `yaml:"block_for"`     // skip a host this long after bot protection blocks us (default 6h)
	IgnoreRobot bool     `yaml:"ignore_robots"` // only for sites you may crawl
	UserAgent   string   `yaml:"user_agent"`
	Timeout     Duration `yaml:"timeout"` // per request (default 20s)
}

// Retry controls retries of failed downloads, within a run and across runs.
type Retry struct {
	Attempts    int      `yaml:"attempts"`     // tries per URL within one run (default 3)
	Backoff     Duration `yaml:"backoff"`      // first wait within a run, doubled each time (default 2s)
	MaxAttempts int      `yaml:"max_attempts"` // runs that may retry a URL before giving up (default 5)
	Later       Duration `yaml:"later"`        // wait before the next run retries, doubled each time (default 1h)
}

// JobOptions are the per-job settings that can also be given as defaults.
type JobOptions struct {
	Language string   `yaml:"language"`
	NLP      *bool    `yaml:"nlp"`    // keywords, summary, entities (default true)
	Limit    int      `yaml:"limit"`  // new articles per run (default 50)
	Jitter   Duration `yaml:"jitter"` // random delay before each scheduled run
}

// Job is one scheduled crawl: a site or a Google News query.
type Job struct {
	Name     string `yaml:"name"`
	Schedule string `yaml:"schedule"` // cron expression or @every/@hourly/…

	// Site is a news site to build (homepage, sections and feeds).
	Site         string `yaml:"site"`
	OnlyHomepage bool   `yaml:"only_homepage"`
	OnlyInPath   bool   `yaml:"only_in_path"`

	// GNews is a Google News query.
	GNews *GNewsQuery `yaml:"gnews"`

	JobOptions `yaml:",inline"`
}

// GNewsQuery selects Google News results, as the gnews command does.
type GNewsQuery struct {
	Keyword    string   `yaml:"keyword" json:"keyword,omitempty"`
	Topic      string   `yaml:"topic" json:"topic,omitempty"`
	Location   string   `yaml:"location" json:"location,omitempty"`
	Site       string   `yaml:"site" json:"site,omitempty"`
	Country    string   `yaml:"country" json:"country,omitempty"`
	Language   string   `yaml:"language" json:"language,omitempty"`
	Period     string   `yaml:"period" json:"period,omitempty"`
	MaxResults int      `yaml:"max_results" json:"max_results,omitempty"`
	Exclude    []string `yaml:"exclude_websites" json:"exclude_websites,omitempty"`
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

// UnmarshalYAML parses a Go duration string.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	var s string
	if err := n.Decode(&s); err != nil {
		return err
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

// GRPCOff is the grpc_listen value that turns the gRPC API off.
const GRPCOff = "off"

func (c *Config) setDefaults() {
	if c.GRPCListen == "" {
		if sock, err := paths.DefaultSocket(); err == nil {
			c.GRPCListen = "unix:" + sock
		}
	}
	p := &c.Politeness
	if p.PerHost <= 0 {
		p.PerHost = 2
	}
	if p.Delay == 0 {
		p.Delay = Duration(time.Second)
	}
	if p.Concurrency <= 0 {
		p.Concurrency = 4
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
	if c.Defaults.Limit <= 0 {
		c.Defaults.Limit = 50
	}
	if c.Defaults.NLP == nil {
		t := true
		c.Defaults.NLP = &t
	}
	for i := range c.Jobs {
		c.jobDefaults(&c.Jobs[i])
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
}

func (c *Config) validate() error {
	if len(c.Jobs) == 0 {
		return errors.New("no jobs")
	}
	if c.GRPCListen != "" && c.GRPCListen != GRPCOff {
		if err := CheckGRPCAddr(c.GRPCListen); err != nil {
			return fmt.Errorf("grpc_listen %q: %w", c.GRPCListen, err)
		}
	}
	if c.Timezone != "" {
		if _, err := time.LoadLocation(c.Timezone); err != nil {
			return fmt.Errorf("timezone %q: %w", c.Timezone, err)
		}
	}
	seen := map[string]bool{}
	for i, j := range c.Jobs {
		where := fmt.Sprintf("job %d", i+1)
		if j.Name != "" {
			where = fmt.Sprintf("job %q", j.Name)
		}
		if seen[j.Name] {
			return fmt.Errorf("%s: duplicate name", where)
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
	case (j.Site == "") == (j.GNews == nil):
		return errors.New("set exactly one of site and gnews")
	case j.Jitter < 0:
		return errors.New("jitter must not be negative")
	}
	if j.Site != "" && !strings.HasPrefix(j.Site, "http://") && !strings.HasPrefix(j.Site, "https://") {
		return fmt.Errorf("site %q must be an http(s) URL", j.Site)
	}
	if g := j.GNews; g != nil {
		if g.Topic != "" && !isTopic(g.Topic) {
			return fmt.Errorf("gnews topic %q: want one of %s", g.Topic, strings.Join(newspaper.GoogleNewsTopics, ", "))
		}
	}
	return nil
}

func isTopic(s string) bool {
	for _, t := range newspaper.GoogleNewsTopics {
		if strings.EqualFold(s, t) {
			return true
		}
	}
	return false
}
