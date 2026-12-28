package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"runtime"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/mem"
)

func collectPeriodically(ctx context.Context, interval time.Duration, collect func(context.Context) []GaugeMetric, samples chan<- []GaugeMetric) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}

		gauges := collect(ctx)
		select {
		case <-ctx.Done():
			return
		case samples <- gauges:
		}
		timer.Reset(interval)
	}
}

func runtimeGauges(context.Context) []GaugeMetric {
	gauges := newRuntimeGauges()
	if err := collectRuntimeMetrics(gauges); err != nil {
		log.Println(err)
	}
	return gauges
}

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

type systemCollector struct {
	memory  func(context.Context) (*mem.VirtualMemoryStat, error)
	percent func(context.Context, time.Duration, bool) ([]float64, error)
}

func newSystemCollector() systemCollector {
	return systemCollector{memory: mem.VirtualMemoryWithContext, percent: cpu.PercentWithContext}
}

func (c systemCollector) collect(ctx context.Context) []GaugeMetric {
	var gauges []GaugeMetric
	memory, err := c.memory(ctx)
	if err != nil {
		log.Println("Ошибка при сборе метрик памяти:", err)
	} else {
		gauges = append(gauges,
			GaugeMetric{name: "TotalMemory", value: float64(memory.Total)},
			GaugeMetric{name: "FreeMemory", value: float64(memory.Free)},
		)
	}

	percentages, err := c.percent(ctx, 0, true)
	if err != nil {
		log.Println("Ошибка при сборе метрик CPU:", err)
	} else {
		for i, value := range percentages {
			gauges = append(gauges, GaugeMetric{name: fmt.Sprintf("CPUutilization%d", i+1), value: value})
		}
	}
	return gauges
}
