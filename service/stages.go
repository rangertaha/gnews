// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"runtime"
	"sync"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/rangertaha/gnews/internal/pipe"
)

// stages are the article path after a download, as a graph of stages a
// controller resizes from what each measures: extract (parse and
// enrich, CPU) feeds save (one database writer), which fans out to the
// story stage in the background. A download's slot is released before
// extract, so the network never waits on the CPU or the database.
type stages struct {
	extract, save, story *pipe.Stage
	ctl                  *pipe.Controller
}

func newStages() stages {
	cpus := runtime.NumCPU()
	st := stages{
		extract: pipe.NewStage("extract", 1, 2*cpus),
		save:    pipe.NewStage("save", 1, 1),   // SQLite has one writer
		story:   pipe.NewStage("story", 1, 16), // assignments at the same time share one write
	}
	// Saves and story assignments wait on the database's one writer, not
	// the CPU: the load budget does not hold them back.
	st.save.Waits, st.story.Waits = true, true
	st.ctl = &pipe.Controller{Stages: []*pipe.Stage{st.extract, st.save, st.story}}
	return st
}

// start resizes the stages until ctx is done; budget is how many replicas
// the load governor allows them together.
func (st stages) start(ctx context.Context, wg *sync.WaitGroup, budget func() int) {
	st.ctl.Budget = budget
	wg.Go(func() { st.ctl.Run(ctx) })
}

// collectors export each stage's state and counters.
func (st stages) collectors() []prometheus.Collector {
	return []prometheus.Collector{stageCollector{st.ctl.Stages}}
}

var (
	stageReplicas = prometheus.NewDesc("newspaper_stage_replicas", "Replicas a stage of the article path may run at once.", []string{"stage"}, nil)
	stageBusy     = prometheus.NewDesc("newspaper_stage_busy", "Replicas of a stage running now.", []string{"stage"}, nil)
	stageWaiting  = prometheus.NewDesc("newspaper_stage_waiting", "Items waiting in a stage's queue.", []string{"stage"}, nil)
	stageDone     = prometheus.NewDesc("newspaper_stage_done_total", "Items a stage has finished.", []string{"stage"}, nil)
	stageSeconds  = prometheus.NewDesc("newspaper_stage_busy_seconds_total", "Time a stage's replicas have spent working.", []string{"stage"}, nil)
	stageWait     = prometheus.NewDesc("newspaper_stage_wait_seconds_total", "Time items have spent waiting in a stage's queue.", []string{"stage"}, nil)
	stageArrived  = prometheus.NewDesc("newspaper_stage_arrivals_total", "Items that have reached a stage.", []string{"stage"}, nil)
)

type stageCollector struct{ stages []*pipe.Stage }

func (c stageCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{stageReplicas, stageBusy, stageWaiting, stageDone, stageSeconds, stageWait, stageArrived} {
		ch <- d
	}
}

func (c stageCollector) Collect(ch chan<- prometheus.Metric) {
	for _, s := range c.stages {
		st := s.Stats()
		ch <- prometheus.MustNewConstMetric(stageReplicas, prometheus.GaugeValue, float64(st.Replicas), st.Name)
		ch <- prometheus.MustNewConstMetric(stageBusy, prometheus.GaugeValue, float64(st.Busy), st.Name)
		ch <- prometheus.MustNewConstMetric(stageWaiting, prometheus.GaugeValue, float64(st.Waiting), st.Name)
		ch <- prometheus.MustNewConstMetric(stageDone, prometheus.CounterValue, float64(st.Done), st.Name)
		ch <- prometheus.MustNewConstMetric(stageSeconds, prometheus.CounterValue, st.BusyTime.Seconds(), st.Name)
		ch <- prometheus.MustNewConstMetric(stageWait, prometheus.CounterValue, st.WaitTime.Seconds(), st.Name)
		ch <- prometheus.MustNewConstMetric(stageArrived, prometheus.CounterValue, float64(st.Arrivals), st.Name)
	}
}
