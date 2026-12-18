// SPDX-License-Identifier: MIT

package service

import (
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	newspaper "github.com/rangertaha/gnews"
	"github.com/rangertaha/gnews/store"
)

// entityMetrics count the entities found in saved articles as they are
// saved, and read the entities table's totals at most once a minute when
// scraped.
type entityMetrics struct {
	found    *prometheus.CounterVec // entities found in saved articles, by type
	articles *prometheus.CounterVec // saved articles, by what they name: entities, authors, publisher
	merges   prometheus.Counter     // short names merged into full ones

	st    *store.Store
	mu    sync.Mutex
	at    time.Time
	stats store.EntityStats
}

const entityNS = "newspaper"

func newEntityMetrics(st *store.Store) *entityMetrics {
	const ns = entityNS
	return &entityMetrics{
		st: st,
		found: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: ns, Name: "entities_found_total", Help: "Named entities found in saved articles, by type.",
		}, []string{"type"}),
		articles: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: ns, Name: "entity_articles_total",
			Help: "Saved articles, by what they name (has: entities, none, authors, publisher).",
		}, []string{"has"}),
		merges: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: ns, Name: "entity_merges_total", Help: "Short names (lone surnames, acronyms) merged into a full name.",
		}),
	}
}

// saved counts what a saved article names. A publisher is counted only
// when the page names one: the domain is the fallback.
func (m *entityMetrics) saved(a *newspaper.Article, site string) {
	if len(a.Entities) == 0 {
		m.articles.WithLabelValues("none").Inc()
	} else {
		m.articles.WithLabelValues("entities").Inc()
	}
	if len(a.Authors) > 0 {
		m.articles.WithLabelValues("authors").Inc()
	}
	if a.Publisher != "" && !strings.EqualFold(a.Publisher, site) {
		m.articles.WithLabelValues("publisher").Inc()
	}
	for _, e := range a.Entities {
		m.found.WithLabelValues(e.Type).Inc()
	}
}

// current is the entities table's totals, read again once a minute.
func (m *entityMetrics) current() store.EntityStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.st != nil && time.Since(m.at) > time.Minute {
		if st, err := m.st.EntityStats(); err == nil {
			m.stats = st
		}
		m.at = time.Now()
	}
	return m.stats
}

func (m *entityMetrics) collectors() []prometheus.Collector {
	const ns = entityNS
	gauge := func(name, help string, get func(store.EntityStats) int) prometheus.Collector {
		return prometheus.NewGaugeFunc(prometheus.GaugeOpts{Namespace: ns, Name: name, Help: help},
			func() float64 { return float64(get(m.current())) })
	}
	out := []prometheus.Collector{m.found, m.articles, m.merges,
		gauge("entities_linked", "Entities with a Wikidata id.", func(s store.EntityStats) int { return s.Linked }),
		gauge("entities_cross_type", "Names stored under more than one type (duplicates).", func(s store.EntityStats) int { return s.CrossType }),
		gauge("entities_split_names", "Lone surnames beside a full person's name they may be (duplicates).", func(s store.EntityStats) int { return s.SplitNames }),
		gauge("entity_mentions", "Links between saved articles and their entities.", func(s store.EntityStats) int { return s.Mentions }),
	}
	for _, t := range entityTypes {
		out = append(out, prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Namespace: ns, Name: "entities", Help: "Entities stored, by type.", ConstLabels: prometheus.Labels{"type": t},
		}, func() float64 { return float64(m.current().ByType[t]) }))
	}
	return out
}
