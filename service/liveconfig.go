// SPDX-License-Identifier: MIT

package service

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/rangertaha/newspaper/store"
)

// Live configuration: the configuration file holds the defaults, and
// clients change settings on the running server with UpdateConfig. A
// change is kept in the database as an override (a dotted path and a YAML
// value), applied on top of the file now and at every start, so the file
// is never rewritten and resetting an override brings back the file's
// value. Most settings take effect at once; those read only when the
// service starts (restartOnly) take effect at the next start and are
// listed as pending until then.

// restartOnly are the settings read once, when the service starts.
var restartOnly = []string{
	"socket", "listen", "database", "mcp", "pprof", "timezone", "http_cache",
	"politeness.workers", "politeness.concurrency", "politeness.timeout", "politeness.obey_robots",
	"politeness.user_agent", "tracing.file", "tracing.endpoint", "training", "ollama",
	"run_overdue", "overdue_at_once", "articles.check_head",
}

// ErrNoConfigFile is returned by UpdateConfig on a service started without
// a configuration file.
var ErrNoConfigFile = errors.New("the service was started without a configuration file")

// ConfigState is the configuration as a client sees it.
type ConfigState struct {
	File      string                 // the configuration file: the defaults
	FileYAML  string                 // its text
	Overrides []store.ConfigOverride // the changes made by clients, by path
	// Effective is the file with the overrides applied, as YAML.
	Effective string
	// Restart lists the changed settings that take effect at the next
	// start.
	Restart []string
}

// LoadEffective loads the configuration file at path with the overrides
// clients stored in st applied on top: what a service starts with.
func LoadEffective(path string, st *store.Store) (*Config, error) {
	text, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	stored, err := st.ConfigOverrides()
	if err != nil {
		return nil, err
	}
	vals := map[string]string{}
	for _, o := range stored {
		vals[o.Path] = o.Value
	}
	eff, err := applyOverrides(string(text), vals)
	if err != nil {
		return nil, fmt.Errorf("stored configuration overrides: %w", err)
	}
	cfg, err := Parse(eff)
	if err != nil {
		return nil, fmt.Errorf("stored configuration overrides: %w", err)
	}
	return cfg, nil
}

// SetConfigFile names the configuration file the service was loaded from
// (with LoadEffective), so clients can change its settings with
// UpdateConfig. Call it before Start.
func (s *Service) SetConfigFile(path string) error {
	text, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	s.configMu.Lock()
	defer s.configMu.Unlock()
	s.configFile, s.configText = path, string(text)
	cfg, _, err := s.effective(nil, nil)
	if err != nil {
		return fmt.Errorf("stored configuration overrides: %w", err)
	}
	s.bootConfig, s.asked = cfg, cfg
	return nil
}

// Config returns the configuration file, the overrides and the result.
func (s *Service) Config() (ConfigState, error) {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	return s.configState()
}

// UpdateConfig sets the settings in set (dotted path: YAML value, e.g.
// "politeness.delay": "2s") and resets those in reset to the file's value.
// The result is checked as a whole first: ErrInvalidRequest says what is
// wrong, and nothing changes.
func (s *Service) UpdateConfig(set map[string]string, reset []string) (ConfigState, error) {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	if s.configFile == "" {
		return ConfigState{}, ErrNoConfigFile
	}
	cfg, overrides, err := s.effective(set, reset)
	if err != nil {
		return ConfigState{}, fmt.Errorf("%w: %w", ErrInvalidRequest, err)
	}
	now := s.now()
	for i := range overrides {
		overrides[i].UpdatedAt = now
	}
	if err := s.store.SetConfigOverrides(overrides, reset); err != nil {
		return ConfigState{}, err
	}
	s.applyConfig(cfg)
	st, err := s.configState()
	if err == nil {
		s.log.Info("configuration changed", "set", len(set), "reset", len(reset), "restart_needed", st.Restart)
	}
	return st, err
}

// effective builds the configuration from the file, the stored overrides,
// and set and reset on top. It returns it with the overrides to store from
// set.
func (s *Service) effective(set map[string]string, reset []string) (*Config, []store.ConfigOverride, error) {
	stored, err := s.store.ConfigOverrides()
	if err != nil {
		return nil, nil, err
	}
	vals := map[string]string{}
	for _, o := range stored {
		vals[o.Path] = o.Value
	}
	for _, p := range reset {
		delete(vals, p)
	}
	var fresh []store.ConfigOverride
	for p, v := range set {
		p = strings.TrimSpace(p)
		if p == "database" {
			return nil, nil, errors.New("database: the overrides are kept in the database; change it in the file")
		}
		if p == "" || strings.TrimSpace(v) == "" {
			return nil, nil, fmt.Errorf("set %q: give a path and a value (reset brings back the file's value)", p)
		}
		vals[p] = v
		fresh = append(fresh, store.ConfigOverride{Path: p, Value: v})
	}
	text, err := applyOverrides(s.configText, vals)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := Parse(text)
	if err != nil {
		return nil, nil, err
	}
	return cfg, fresh, nil
}

func (s *Service) configState() (ConfigState, error) {
	stored, err := s.store.ConfigOverrides()
	if err != nil {
		return ConfigState{}, err
	}
	vals := map[string]string{}
	for _, o := range stored {
		vals[o.Path] = o.Value
	}
	eff, err := applyOverrides(s.configText, vals)
	if err != nil {
		return ConfigState{}, err
	}
	return ConfigState{File: s.configFile, FileYAML: s.configText, Overrides: stored, Effective: eff,
		Restart: restartPending(s.bootConfig, s.asked)}, nil
}

// applyConfig puts cfg in force: the restart-only settings stay as they
// started (and are kept as pending), the rest take effect now.
func (s *Service) applyConfig(cfg *Config) {
	old := s.conf()
	asked := *cfg
	s.asked = &asked
	keepStartup(cfg, old)
	s.config.Store(cfg)
	p := cfg.Politeness
	s.base.Throttle.Set(p.PerHost, p.Delay.D(), max(p.DelayJitter.D(), 0))
	s.base.Throttle.SetAdaptive(*p.Adaptive)
	s.frontier.setPerHost(p.PerHost)
	s.tracer.setSample(cfg.Tracing.Sample)
	if err := s.loadWatches(); err != nil {
		s.log.Error("cannot load watches", "err", err)
	}
	if err := s.syncConfigJobs(cfg); err != nil {
		s.log.Error("cannot schedule jobs", "err", err)
	}
}

// keepStartup copies the settings read only at start from old into cfg.
func keepStartup(cfg, old *Config) {
	cfg.Socket, cfg.Listen, cfg.Database, cfg.MCP, cfg.Timezone = old.Socket, old.Listen, old.Database, old.MCP, old.Timezone
	cfg.HTTPCache, cfg.Training, cfg.Ollama = old.HTTPCache, old.Training, old.Ollama
	cfg.RunOverdue, cfg.OverdueAtOnce, cfg.Pprof = old.RunOverdue, old.OverdueAtOnce, old.Pprof
	np, op := &cfg.Politeness, old.Politeness
	np.Workers, np.Concurrency, np.Timeout, np.ObeyRobots, np.UserAgent = op.Workers, op.Concurrency, op.Timeout, op.ObeyRobots, op.UserAgent
	cfg.Tracing.File, cfg.Tracing.Endpoint = old.Tracing.File, old.Tracing.Endpoint
	cfg.Articles.CheckHead = old.Articles.CheckHead
}

// restartPending lists the restart-only settings that differ between the
// configuration the service started with and the one now asked for.
func restartPending(boot, want *Config) []string {
	if boot == nil || want == nil {
		return nil
	}
	b, w := asTree(boot), asTree(want)
	var out []string
	for _, p := range restartOnly {
		if !reflect.DeepEqual(lookup(b, p), lookup(w, p)) {
			out = append(out, p)
		}
	}
	return out
}

// asTree is cfg as nested maps, by YAML key.
func asTree(cfg *Config) map[string]any {
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return nil
	}
	var m map[string]any
	_ = yaml.Unmarshal(data, &m)
	return m
}

func lookup(m map[string]any, path string) any {
	var cur any = m
	for _, k := range strings.Split(path, ".") {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[k]
	}
	return cur
}

// applyOverrides sets each dotted path in vals (a YAML value) in the YAML
// document text, keeping its comments, and returns the result. A path
// through a list takes an index ("jobs.0.limit").
func applyOverrides(text string, vals map[string]string) (string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return "", err
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return "", errors.New("the configuration file is not a YAML mapping")
	}
	paths := make([]string, 0, len(vals))
	for p := range vals {
		paths = append(paths, p)
	}
	slices.Sort(paths) // the same result whatever the map order
	for _, p := range paths {
		var v yaml.Node
		if err := yaml.Unmarshal([]byte(vals[p]), &v); err != nil || len(v.Content) == 0 {
			return "", fmt.Errorf("%s: %q is not a YAML value", p, vals[p])
		}
		if err := setPath(doc.Content[0], strings.Split(p, "."), v.Content[0]); err != nil {
			return "", fmt.Errorf("%s: %w", p, err)
		}
	}
	out, err := yaml.Marshal(&doc)
	return string(out), err
}

func setPath(n *yaml.Node, keys []string, value *yaml.Node) error {
	k := keys[0]
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == k {
				if len(keys) == 1 {
					n.Content[i+1] = value
					return nil
				}
				return setPath(n.Content[i+1], keys[1:], value)
			}
		}
		key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}
		if len(keys) == 1 {
			n.Content = append(n.Content, key, value)
			return nil
		}
		child := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		n.Content = append(n.Content, key, child)
		return setPath(child, keys[1:], value)
	case yaml.SequenceNode:
		i, err := strconv.Atoi(k)
		if err != nil || i < 0 || i >= len(n.Content) {
			return fmt.Errorf("%q is not an index of a %d-item list", k, len(n.Content))
		}
		if len(keys) == 1 {
			n.Content[i] = value
			return nil
		}
		return setPath(n.Content[i], keys[1:], value)
	}
	return fmt.Errorf("%q is inside a value that is not a mapping or list", k)
}

// syncConfigJobs makes the scheduled jobs those of cfg: the configured jobs
// and the sources job, added, rescheduled or removed. A job that is
// running finishes its run.
func (s *Service) syncConfigJobs(cfg *Config) error {
	want := map[string]Job{}
	for _, j := range cfg.Jobs {
		want[j.Name] = j
	}
	if cfg.Sources.Schedule != Off {
		sj := Job{Name: SourcesJob, Schedule: cfg.Sources.Schedule, sources: true}
		cfg.jobDefaults(&sj)
		want[SourcesJob] = sj
	}
	s.jobsMu.Lock()
	defer s.jobsMu.Unlock()
	for name, js := range s.jobs {
		if strings.HasPrefix(name, sourceJobPrefix) {
			continue
		}
		if w, ok := want[name]; ok && reflect.DeepEqual(w, js.job) {
			delete(want, name)
			continue
		}
		if s.started {
			s.cron.Remove(js.entry)
		}
		delete(s.jobs, name)
	}
	for name, j := range want {
		js := &jobState{job: j}
		if s.started {
			id, err := s.cron.AddFunc(j.Schedule, func() { s.scheduled(name) })
			if err != nil {
				return fmt.Errorf("job %s: %w", name, err)
			}
			js.entry = id
		}
		s.jobs[name] = js
	}
	return nil
}
