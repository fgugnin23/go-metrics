package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/mem"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCollectRuntimeMetrics_FillsKnownNames(t *testing.T) {
	metrics := []GaugeMetric{
		{name: "Alloc"},
		{name: "NotARuntimeField"},
		{name: "Sys"},
	}

	assert.NoError(t, collectRuntimeMetrics(metrics))

	require.Len(t, metrics, 3, "длина слайса не должна меняться")
	assert.Equal(t, "Alloc", metrics[0].name, "порядок не должен меняться")
	assert.Equal(t, "NotARuntimeField", metrics[1].name)
	assert.Equal(t, "Sys", metrics[2].name)

	assert.Positive(t, metrics[0].value, "Alloc всегда больше нуля")
	assert.Zero(t, metrics[1].value, "неизвестное поле рантайма остаётся нулевым")
	assert.Positive(t, metrics[2].value, "Sys всегда больше нуля")
}

func TestCollectRuntimeMetrics_EmptyInput(t *testing.T) {
	assert.NoError(t, collectRuntimeMetrics(nil))
	assert.NoError(t, collectRuntimeMetrics([]GaugeMetric{}))
}

func TestSystemCollector(t *testing.T) {
	var memoryErr, cpuErr error
	percentages := []float64{0, 42.5, 100}
	collector := systemCollector{
		memory: func(context.Context) (*mem.VirtualMemoryStat, error) {
			if memoryErr != nil {
				return nil, memoryErr
			}
			return &mem.VirtualMemoryStat{Total: 8192, Free: 1024, Available: 2048}, nil
		},
		percent: func(_ context.Context, interval time.Duration, perCPU bool) ([]float64, error) {
			assert.Zero(t, interval)
			assert.True(t, perCPU)
			return percentages, cpuErr
		},
	}

	first := collector.collect(t.Context())
	assert.Equal(t, []GaugeMetric{
		{name: "TotalMemory", value: 8192},
		{name: "FreeMemory", value: 1024},
		{name: "CPUutilization1", value: 0},
		{name: "CPUutilization2", value: 42.5},
		{name: "CPUutilization3", value: 100},
	}, first)

	percentages = []float64{3.75}
	memoryErr = errors.New("memory unavailable")
	assert.Equal(t, []GaugeMetric{{name: "CPUutilization1", value: 3.75}}, collector.collect(t.Context()))

	cpuErr = errors.New("CPU unavailable")
	assert.Empty(t, collector.collect(t.Context()))

	memoryErr = nil
	assert.Equal(t, []GaugeMetric{
		{name: "TotalMemory", value: 8192},
		{name: "FreeMemory", value: 1024},
	}, collector.collect(t.Context()))
}
