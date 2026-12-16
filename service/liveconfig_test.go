// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	pb "github.com/rangertaha/newspaper/api/newspaper/v1"
)

func TestLiveConfig(t *testing.T) {
	file := filepath.Join(t.TempDir(), "service.yaml")
	text := `# defaults
run_overdue: false
politeness: {per_host: 2, delay: 1ms, timeout: 5s, adaptive: false}
load: {min_free_memory_mb: -1, max_load_per_core: -1}
notify: {desktop: false}
jobs:
  - {name: a, site: https://a.example, schedule: '@yearly', limit: 10}
`
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	s, st := newTestService(t, cfg)
	if err := s.SetConfigFile(file); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}

	got, err := s.UpdateConfig(map[string]string{
		"politeness.delay": "2s",
		"jobs.0.limit":     "5",
		"notify.enabled":   "false",
		"listen":           "127.0.0.1:9999",
		"articles":         "{ttl: 30d}",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := s.conf()
	if c.Politeness.Delay.D() != 2*time.Second || s.base.Throttle.Delay != 2*time.Second {
		t.Errorf("delay = %v, throttle %v", c.Politeness.Delay, s.base.Throttle.Delay)
	}
	if js, ok := s.job("a"); !ok || js.job.Limit != 5 {
		t.Errorf("job a not rescheduled with limit 5: %+v", js)
	}
	if *c.Notify.Enabled || s.desktopOn() {
		t.Error("notifications still on")
	}
	if c.Articles.TTL.D() != 30*24*time.Hour {
		t.Errorf("ttl = %v", c.Articles.TTL)
	}
	// listen takes effect at the next start: listed, and unchanged now.
	if !slices.Equal(got.Restart, []string{"listen"}) || c.Listen == "127.0.0.1:9999" {
		t.Errorf("restart = %v, listen now %q", got.Restart, c.Listen)
	}
	if len(got.Overrides) != 5 || !strings.Contains(got.Effective, "# defaults") || !strings.Contains(got.Effective, "2s") {
		t.Errorf("state = %+v", got)
	}
	// The file keeps the defaults.
	if b, _ := os.ReadFile(file); string(b) != text {
		t.Errorf("file rewritten:\n%s", b)
	}

	if _, err := s.UpdateConfig(map[string]string{"database": "/tmp/x.db"}, nil); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("database override: %v", err)
	}
	// A bad change is refused whole.
	if _, err := s.UpdateConfig(map[string]string{"politeness.delay": "3s", "politeness.nope": "1"}, nil); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("unknown key: %v", err)
	}
	if s.conf().Politeness.Delay.D() != 2*time.Second {
		t.Error("a refused change was applied")
	}

	// The overrides outlive a restart.
	cfg2, err := LoadEffective(file, st)
	if err != nil {
		t.Fatal(err)
	}
	s2 := New(cfg2, st, nil, nil)
	if err := s2.SetConfigFile(file); err != nil {
		t.Fatal(err)
	}
	if s2.conf().Politeness.Delay.D() != 2*time.Second || s2.conf().Listen != "127.0.0.1:9999" {
		t.Errorf("after restart: delay %v listen %q", s2.conf().Politeness.Delay, s2.conf().Listen)
	}

	// Reset brings back the file's value.
	got, err = s.UpdateConfig(nil, []string{"politeness.delay", "jobs.0.limit"})
	if err != nil {
		t.Fatal(err)
	}
	if s.conf().Politeness.Delay.D() != time.Millisecond || len(got.Overrides) != 3 {
		t.Errorf("after reset: delay %v, %d overrides", s.conf().Politeness.Delay, len(got.Overrides))
	}
	if js, _ := s.job("a"); js.job.Limit != 10 {
		t.Errorf("job a limit %d after reset", js.job.Limit)
	}
}

func TestApplyOverridesKeepsComments(t *testing.T) {
	out, err := applyOverrides("# top\npoliteness:\n  delay: 1s # slow\n", map[string]string{
		"politeness.delay": "2s", "feeds.check": "5m",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# top", "delay: 2s", "feeds:", "check: 5m"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if _, err := applyOverrides("jobs: [{name: a}]\n", map[string]string{"jobs.3.limit": "1"}); err == nil {
		t.Error("index past the list accepted")
	}
}

func TestConfigThroughAPI(t *testing.T) {
	file := filepath.Join(t.TempDir(), "service.yaml")
	if err := os.WriteFile(file, []byte("run_overdue: false\nnotify: {desktop: false}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newTestService(t, cfg)
	c := rpcClient(t, s)
	ctx := context.Background()
	// Without a file, changes are refused.
	if _, err := c.UpdateConfig(ctx, &pb.UpdateConfigRequest{Set: map[string]string{"feeds.check": "5m"}}); err == nil {
		t.Error("update accepted without a configuration file")
	}
	if err := s.SetConfigFile(file); err != nil {
		t.Fatal(err)
	}
	r, err := c.UpdateConfig(ctx, &pb.UpdateConfigRequest{Set: map[string]string{"feeds.check": "5m"}})
	if err != nil {
		t.Fatal(err)
	}
	if o := r.GetConfig().GetOverrides(); len(o) != 1 || o[0].GetPath() != "feeds.check" || o[0].GetValue() != "5m" {
		t.Errorf("overrides = %v", o)
	}
	if s.conf().Feeds.Check.D() != 5*time.Minute {
		t.Errorf("feeds.check = %v", s.conf().Feeds.Check)
	}
	if _, err := c.UpdateConfig(ctx, &pb.UpdateConfigRequest{Set: map[string]string{"feeds.check": "soon"}}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("bad value: %v", err)
	}
	g, err := c.GetConfig(ctx, &pb.GetConfigRequest{})
	if err != nil || !strings.Contains(g.GetConfig().GetEffectiveYaml(), "check: 5m") || g.GetConfig().GetFile() != file {
		t.Errorf("get = %v %v", g, err)
	}
}
