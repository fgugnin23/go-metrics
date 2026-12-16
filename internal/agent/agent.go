package agent

import (
	"log"
	"math/rand"
	"net/http"
	"time"

	models "github.com/fgugnin23/go-metrics/internal/model"
)

type agentState struct {
	gauges      []GaugeMetric
	pollCount   CounterMetric
	totalPolls  int64
	randomValue GaugeMetric
}

func newAgentState() agentState {
	return agentState{
		gauges:      newRuntimeGauges(),
		pollCount:   CounterMetric{name: "PollCount"},
		randomValue: GaugeMetric{name: "RandomValue"},
	}
}

func (s *agentState) poll() {
	s.pollCount.value += 1
	s.totalPolls += 1
	s.randomValue.value = rand.NormFloat64()

	err := collectRuntimeMetrics(s.gauges)

	if err != nil {
		log.Println(err)
	}
}

func (s *agentState) metrics() []models.Metrics {
	metrics := make([]models.Metrics, 0, len(s.gauges)+2)
	for _, gauge := range s.gauges {
		metrics = append(metrics, models.Metrics{ID: gauge.name, MType: models.Gauge, Value: &gauge.value})
	}
	if counter := s.pollCount; counter.name != "" {
		metrics = append(metrics, models.Metrics{ID: counter.name, MType: models.Counter, Delta: &counter.value})
	}
	if gauge := s.randomValue; gauge.name != "" {
		metrics = append(metrics, models.Metrics{ID: gauge.name, MType: models.Gauge, Value: &gauge.value})
	}
	return metrics
}

func (s *agentState) report(client http.Client, cfg SenderConfig) error {
	metrics := s.metrics()
	if len(metrics) == 0 {
		return nil
	}
	if err := sendBatch(client, cfg.ServerBaseURL, metrics); err != nil {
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

func RunWithConfig(collectorCfg CollectorConfig, senderCfg SenderConfig) {
	state := newAgentState()
	client := http.Client{}

	for {
		state.poll()

		if shouldReport(state.totalPolls, collectorCfg.PollInterval, senderCfg.ReportInterval) {
			if err := state.report(client, senderCfg); err != nil {
				log.Println("Ошибка при отправке метрик: ", err)
			} else {
				log.Println("Метрики отправлены на сервер, опрос произошел: ", state.totalPolls, " раз")
			}
		}

		time.Sleep(collectorCfg.PollInterval)
	}
}
