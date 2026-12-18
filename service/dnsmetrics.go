// SPDX-License-Identifier: MIT

package service

import (
	"github.com/prometheus/client_golang/prometheus"

	newspaper "github.com/rangertaha/gnews"
)

// dnsCollectors export the shared resolver's counts, named as newspaper-rs
// names them so the two can be compared.
func dnsCollectors() []prometheus.Collector {
	counter := func(name, help string, get func(newspaper.DNSStats) uint64) prometheus.Collector {
		return prometheus.NewCounterFunc(prometheus.CounterOpts{Name: name, Help: help},
			func() float64 { return float64(get(newspaper.ResolverStats())) })
	}
	return []prometheus.Collector{
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "newspaper_dns_window",
			Help: "DNS lookups the shared resolver may have in flight: halved when the resolver fails, grown while it answers."},
			func() float64 { return newspaper.ResolverStats().Window }),
		counter("newspaper_dns_answers_total", "DNS lookups the resolver answered with addresses.",
			func(s newspaper.DNSStats) uint64 { return s.Answers }),
		counter("newspaper_dns_no_name_total", "DNS lookups for a name that does not exist.",
			func(s newspaper.DNSStats) uint64 { return s.NoName }),
		counter("newspaper_dns_resolver_failures_total", "DNS lookups the resolver failed (timeout, SERVFAIL).",
			func(s newspaper.DNSStats) uint64 { return s.ResolverFailures }),
		counter("newspaper_dns_cached_total", "DNS lookups served from the cache.",
			func(s newspaper.DNSStats) uint64 { return s.Cached }),
	}
}
