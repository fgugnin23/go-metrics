package agent

import (
	"encoding/json"
	"fmt"
	"runtime"
)

// collectRuntimeMetrics заполняет значения метрик текущей статистикой рантайма.
func collectRuntimeMetrics(metrics []GaugeMetric) error {
	runtimeMemStats := &runtime.MemStats{}
	runtime.ReadMemStats(runtimeMemStats)
	rawMetrics, err := json.Marshal(*runtimeMemStats)
	if err != nil {
		return fmt.Errorf("encode runtime metrics: %w", err)
	}

	metricsMap := make(map[string]any)
	if err := json.Unmarshal(rawMetrics, &metricsMap); err != nil {
		return fmt.Errorf("decode runtime metrics: %w", err)
	}

	for i := range metrics {
		if metricValue, ok := metricsMap[metrics[i].name].(float64); ok {
			metrics[i].value = metricValue
		}
	}

	return nil
}
