// SPDX-License-Identifier: MIT

package service

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// metrics are exported at /metrics in the Prometheus text format, from a
// registry of the service's own so that tests and embedders do not share
// global state.
type metrics struct {
	entity        *entityMetrics // set once the store is open
	reg           *prometheus.Registry
	saved         *prometheus.CounterVec
	failures      *prometheus.CounterVec
	retries       *prometheus.CounterVec
	outages       prometheus.Counter
	saveBatch     prometheus.Histogram
	expired       prometheus.Counter
	idleSkips     prometheus.Counter   // scheduled runs skipped for idleness
	loadShare     prometheus.Gauge     // share of the configured concurrency in use (0: paused)
	netShare      prometheus.Gauge     // the network share: downloads, probes, feed checks
	memStall      prometheus.Gauge     // PSI memory "full avg10", percent
	limits        *prometheus.GaugeVec // the concurrency limits in force now, by kind
	loadPauses    prometheus.Counter
	panics        *prometheus.CounterVec // panics recovered, by where
	probes        *prometheus.CounterVec // homepage probes, by result (live, dead)
	memAvailable  prometheus.Gauge
	payload       *payloadMetrics // API message sizes (see payload.go)
	runs          *prometheus.CounterVec
	overlaps      *prometheus.CounterVec
	duration      *prometheus.HistogramVec
	running       *prometheus.GaugeVec
	lastSuccess   *prometheus.GaugeVec
	matches       *prometheus.CounterVec
	notifications *prometheus.CounterVec
	linkExamples  prometheus.Gauge
	linkOutcomes  *prometheus.CounterVec
	trainingKept  *prometheus.CounterVec
	bodyF1        prometheus.Gauge
	feedChecks    *prometheus.CounterVec
	feedsFound    prometheus.Counter
	engine        *engineMetrics
}

func newMetrics() *metrics {
	const ns = "newspaper"
	m := &metrics{
		reg: prometheus.NewRegistry(),
		saved: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: ns, Name: "articles_saved_total", Help: "Articles downloaded and saved.",
		}, []string{"job"}),
		failures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: ns, Name: "article_failures_total", Help: "Articles that could not be saved, by cause.",
		}, []string{"job", "cause"}),
		limits: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "newspaper", Name: "concurrency_limit",
			Help: "Concurrency limits in force now, as the load governor scales them: requests (downloads at once, in total), sites (sites crawled at once), feeds (feed checks at once), per_host (requests to one site at once).",
		}, []string{"kind"}),
		memStall: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: ns, Name: "memory_stall_percent", Help: "Share of the last 10 s in which every task waited for memory (PSI full avg10); past 5 the network share shrinks (-1: no reading).",
		}),
		netShare: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: ns, Name: "load_net_share", Help: "Share of the configured downloads, probes, feed checks and sites at once in use: follows memory, as they wait on the network (0: paused).",
		}),
		loadShare: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: "newspaper", Name: "load_share",
			Help: "Share of the configured crawls and downloads at once the load governor allows (0 while paused).",
		}),
		panics: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "newspaper", Name: "panics_total",
			Help: "Panics recovered: the piece of work failed, the service kept running (download, site, feed, job).",
		}, []string{"where"}),
		probes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "newspaper", Name: "probes_total",
			Help: "Homepages of sites never crawled looked at once, by result: live (answered with a page) or dead.",
		}, []string{"result"}),
		loadPauses: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: "newspaper", Name: "load_pauses_total",
			Help: "Times new work was paused because memory was critically low.",
		}),
		memAvailable: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: "newspaper", Name: "memory_available_bytes",
			Help: "The machine's available memory at the governor's last reading.",
		}),
		idleSkips: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: "newspaper", Name: "idle_runs_skipped_total",
			Help: "Scheduled site runs skipped because the last ones found no new links (idle_backoff).",
		}),
		expired: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: ns, Name: "articles_expired_total", Help: "Saved articles removed after articles.ttl.",
		}),
		saveBatch: prometheus.NewHistogram(prometheus.HistogramOpts{
			Namespace: ns, Name: "save_batch_articles", Help: "Articles written per save transaction.",
			Buckets: []float64{1, 2, 4, 8, 16, 32},
		}),
		outages: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: ns, Name: "site_outages_total", Help: "Times a site was paused after failing several times in a row.",
		}),
		retries: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: ns, Name: "download_retries_total", Help: "Downloads retried after a transient failure.",
		}, []string{"job"}),
		runs: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: ns, Name: "job_runs_total", Help: "Job runs, by outcome.",
		}, []string{"job", "status"}),
		overlaps: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: ns, Name: "job_runs_skipped_total", Help: "Scheduled runs skipped because the previous run was still going.",
		}, []string{"job"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: ns, Name: "job_run_duration_seconds", Help: "How long job runs take.",
			Buckets: []float64{1, 5, 15, 30, 60, 120, 300, 600, 1200, 3600},
		}, []string{"job"}),
		running: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: ns, Name: "job_running", Help: "1 while the job is running.",
		}, []string{"job"}),
		lastSuccess: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: ns, Name: "job_last_success_timestamp_seconds", Help: "Unix time the job last finished without error.",
		}, []string{"job"}),
	}
	m.matches = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: ns, Name: "watch_matches_total", Help: "Saved articles a watch matched.",
	}, []string{"watch"})
	m.notifications = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: ns, Name: "notifications_total", Help: "Notifications of watch matches, by channel and outcome.",
	}, []string{"channel", "status"})
	m.linkExamples = prometheus.NewGauge(prometheus.GaugeOpts{
		Namespace: ns, Name: "link_model_examples", Help: "Fetch outcomes the link model has learned from.",
	})
	m.linkOutcomes = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: ns, Name: "link_outcomes_total", Help: "Fetches the link model learned from, by outcome (hit or miss).",
	}, []string{"outcome"})
	m.feedChecks = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: ns, Name: "feed_checks_total", Help: "Feed checks, by outcome: ok, not_modified, not_feed, http_<status> or error.",
	}, []string{"outcome"})
	m.feedsFound = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace: ns, Name: "feeds_found_total", Help: "Feeds and news sitemaps crawls found and saved.",
	})
	m.trainingKept = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: ns, Name: "training_pages_kept_total", Help: "Fetched pages kept for labelling, by reason.",
	}, []string{"reason"})
	m.bodyF1 = prometheus.NewGauge(prometheus.GaugeOpts{
		Namespace: ns, Name: "body_model_f1", Help: "The retrained body model's text F1 on held-out labelled pages (0 while the shipped model is used).",
	})
	m.reg.MustRegister(m.saved, m.failures, m.retries, m.outages, m.saveBatch, m.expired, m.idleSkips, m.loadShare, m.netShare, m.memStall, m.limits, m.panics, m.probes, m.loadPauses, m.memAvailable, m.runs, m.overlaps, m.duration, m.running, m.lastSuccess,
		m.matches, m.notifications, m.linkExamples, m.linkOutcomes, m.trainingKept, m.bodyF1, m.feedChecks, m.feedsFound)
	m.engine = newEngineMetrics()
	m.reg.MustRegister(m.engine.collectors()...)
	m.reg.MustRegister(dnsCollectors()...)
	m.payload = newPayloadMetrics()
	m.reg.MustRegister(m.payload.collectors()...)
	m.reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	return m
}
