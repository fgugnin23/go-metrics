package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	models "github.com/fgugnin23/go-metrics/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSenderPool(t *testing.T) {
	for _, limit := range []int{1, 3} {
		t.Run(fmt.Sprintf("limit=%d", limit), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			var rec recorder
			var active atomic.Int32
			started := make(chan chan int)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := active.Add(1)
				defer active.Add(-1)
				assert.LessOrEqual(t, int(n), limit)
				rec.ServeHTTP(w, r)
				finish := make(chan int, 1)
				select {
				case started <- finish:
				case <-ctx.Done():
					return
				}
				select {
				case status := <-finish:
					w.WriteHeader(status)
				case <-ctx.Done():
				}
			}))
			defer server.Close()

			runtimeSamples := make(chan []GaugeMetric)
			systemSamples := make(chan []GaugeMetric)
			cfg := SenderConfig{ServerBaseURL: server.URL, RateLimit: limit, ReportInterval: 2 * time.Second}
			done := make(chan struct{})
			go func() {
				defer close(done)
				runSenderPool(ctx, time.Second, cfg, runtimeSamples, systemSamples)
			}()
			defer func() {
				cancel()
				waitForStop(t, done)
			}()

			publish := func(samples chan<- []GaugeMetric, name string, value float64) {
				t.Helper()
				select {
				case samples <- []GaugeMetric{{name: name, value: value}}:
				case <-ctx.Done():
					t.Fatal("сбор заблокирован отправкой")
				}
			}
			nextRequest := func() chan int {
				t.Helper()
				select {
				case finish := <-started:
					return finish
				case <-ctx.Done():
					t.Fatal("отчёт не получен")
					return nil
				}
			}

			publish(systemSamples, "FreeMemory", 100)
			var requests []chan int
			for range limit {
				publish(runtimeSamples, "Alloc", 1)
				publish(runtimeSamples, "Alloc", 2)
				requests = append(requests, nextRequest())
			}
			require.Equal(t, limit, int(active.Load()))

			// Все работники заняты. Два срока отправки и ещё один опрос
			// должны дать один отчёт с пятью опросами и свежими gauge.
			for i := 1; i <= 5; i++ {
				publish(runtimeSamples, "Alloc", float64(i))
			}
			publish(systemSamples, "FreeMemory", 80)
			require.Len(t, rec.snapshot(), limit)
			requests[limit-1] <- http.StatusOK
			nextRequest()
			reports := rec.snapshot()
			require.Len(t, reports, limit+1)
			values := reportedGauges(t, reports[limit])
			assert.Equal(t, 5.0, values["Alloc"])
			assert.Equal(t, 80.0, values["FreeMemory"])
			deltas := pollCountValues(&rec)
			require.Len(t, deltas, limit+1)
			for _, delta := range deltas[:limit] {
				assert.Equal(t, int64(2), delta)
			}
			assert.Equal(t, int64(5), deltas[limit])

			if limit > 1 {
				// Старый запрос завершился с ошибкой после более нового успешного.
				publish(runtimeSamples, "Alloc", 6)
				requests[0] <- http.StatusInternalServerError
				nextRequest()
				assert.Equal(t, append(deltas, 3), pollCountValues(&rec))
			}
		})
	}
}

func TestRunWithConfigCancelsInFlightReport(t *testing.T) {
	var rec recorder
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.ServeHTTP(w, r)
		close(started)
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
			t.Error("запрос не отменён")
		}
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		cfg := DefaultSenderConfig()
		cfg.ServerBaseURL = server.URL
		RunWithConfig(ctx, CollectorConfig{PollInterval: time.Hour}, cfg)
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("не получен первый отчёт")
	}
	cancel()
	waitForStop(t, done)
	assert.Equal(t, []int64{1}, pollCountValues(&rec))
	requests := rec.snapshot()
	require.Len(t, requests, 1)
	gauges := reportedGauges(t, requests[0])
	assert.Positive(t, gauges["Alloc"])
	assert.Contains(t, gauges, "RandomValue")
	assert.Positive(t, gauges["TotalMemory"])
	assert.Contains(t, gauges, "FreeMemory")
	assert.Contains(t, gauges, "CPUutilization1")
}

func reportedGauges(t *testing.T, report recordedRequest) map[string]float64 {
	t.Helper()
	gauges := make(map[string]float64)
	for _, metric := range report.metrics {
		if metric.MType == models.Gauge {
			require.NotNil(t, metric.Value)
			gauges[metric.ID] = *metric.Value
		}
	}
	return gauges
}

func waitForStop(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Error("агент не завершил работу после отмены контекста")
	}
}
