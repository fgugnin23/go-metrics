package agent

import (
	"context"
	"math/rand"
	"net/http"
	"sync"
	"time"

	models "github.com/fgugnin23/go-metrics/internal/model"
)

type agentState struct {
	gauges       []GaugeMetric
	systemGauges []GaugeMetric
	pollCount    CounterMetric
	totalPolls   int64
	randomValue  GaugeMetric
}

func newAgentState() agentState {
	return agentState{
		pollCount:   CounterMetric{name: "PollCount"},
		randomValue: GaugeMetric{name: "RandomValue"},
	}
}

func (s *agentState) recordPoll(gauges []GaugeMetric) {
	s.gauges = gauges
	s.pollCount.value++
	s.totalPolls++
	s.randomValue.value = rand.NormFloat64()
}

func (s *agentState) metrics() []models.Metrics {
	metrics := make([]models.Metrics, 0, len(s.gauges)+len(s.systemGauges)+2)
	for _, gauges := range [][]GaugeMetric{s.gauges, s.systemGauges} {
		for _, gauge := range gauges {
			metrics = append(metrics, models.Metrics{ID: gauge.name, MType: models.Gauge, Value: &gauge.value})
		}
	}
	if counter := s.pollCount; counter.name != "" {
		metrics = append(metrics, models.Metrics{ID: counter.name, MType: models.Counter, Delta: &counter.value})
	}
	if gauge := s.randomValue; gauge.name != "" {
		metrics = append(metrics, models.Metrics{ID: gauge.name, MType: models.Gauge, Value: &gauge.value})
	}
	return metrics
}

func (s *agentState) report(ctx context.Context, client http.Client, cfg SenderConfig) error {
	metrics := s.metrics()
	if len(metrics) == 0 {
		return nil
	}
	if err := sendBatch(ctx, client, cfg, metrics); err != nil {
		return err
	}
	s.pollCount.value = 0
	return nil
}

func shouldReport(pollCount int64, pollInterval, reportInterval time.Duration) bool {
	if pollInterval <= 0 {
		return true
	}

	pollsPerReport := int64(reportInterval / pollInterval)
	if pollsPerReport <= 0 {
		return true
	}

	return pollCount%pollsPerReport == 0
}

func RunWithConfig(ctx context.Context, collectorCfg CollectorConfig, senderCfg SenderConfig) {
	var collectors sync.WaitGroup
	startCollector := func(collect func(context.Context) []GaugeMetric) <-chan []GaugeMetric {
		samples := make(chan []GaugeMetric)
		collectors.Add(1)
		go func() {
			defer collectors.Done()
			collectPeriodically(ctx, collectorCfg.PollInterval, collect, samples)
		}()
		return samples
	}

	runtimeSamples := startCollector(runtimeGauges)
	systemSamples := startCollector(newSystemCollector().collect)
	runSenderPool(ctx, collectorCfg.PollInterval, senderCfg, runtimeSamples, systemSamples)
	collectors.Wait()
}

func runSenderPool(ctx context.Context, pollInterval time.Duration, cfg SenderConfig, runtimeSamples, systemSamples <-chan []GaugeMetric) {
	jobs := make(chan agentState)
	unsent := make(chan int64)
	var workers sync.WaitGroup
	for range cfg.RateLimit {
		workers.Add(1)
		go func() {
			defer workers.Done()
			sendReports(ctx, cfg, jobs, unsent)
		}()
	}
	defer workers.Wait()

	state := newAgentState()
	var due, systemPolled bool
	for {
		var next chan<- agentState
		if due && systemPolled {
			next = jobs
		}

		select {
		case <-ctx.Done():
			return
		case gauges := <-runtimeSamples:
			state.recordPoll(gauges)
			due = due || shouldReport(state.totalPolls, pollInterval, cfg.ReportInterval)
		case gauges := <-systemSamples:
			state.systemGauges = gauges
			systemPolled = true
		case next <- state:
			state.pollCount.value = 0
			due = false
		case delta := <-unsent:
			state.pollCount.value += delta
		}
	}
}
