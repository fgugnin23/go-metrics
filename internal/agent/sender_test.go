package agent

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/fgugnin23/go-metrics/internal/handler"
	models "github.com/fgugnin23/go-metrics/internal/model"
	"github.com/fgugnin23/go-metrics/internal/repository"
	"github.com/fgugnin23/go-metrics/internal/service"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type trackedResponseBody struct {
	io.Reader
	closed bool
}

func (b *trackedResponseBody) Close() error {
	b.closed = true
	return nil
}

func TestReportRetriesDialFailure(t *testing.T) {
	for _, path := range []string{"/updates/", "/update"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			rec := &recorder{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if path == "/update" && req.URL.Path == "/updates/" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				rec.ServeHTTP(w, req)
			}))
			defer server.Close()

			client := *server.Client()
			base := client.Transport
			var attempts [][]byte
			client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != path {
					return base.RoundTrip(req)
				}
				body, err := io.ReadAll(req.Body)
				_ = req.Body.Close()
				if err != nil {
					return nil, err
				}
				attempts = append(attempts, body)
				if len(attempts) == 1 {
					return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
				}
				req.Body = io.NopCloser(bytes.NewReader(body))
				return base.RoundTrip(req)
			})

			state := agentState{pollCount: CounterMetric{name: "PollCount", value: 7}}
			require.Empty(t, state.report(client, SenderConfig{ServerBaseURL: server.URL}))
			require.Len(t, attempts, 2)
			assert.NotEmpty(t, attempts[0])
			assert.Equal(t, attempts[0], attempts[1])
			assert.Equal(t, []int64{7}, pollCountValues(rec))
			assert.Zero(t, state.pollCount.value)
		})
	}
}

func TestRetryAfterRedirect(t *testing.T) {
	t.Parallel()
	var paths []string
	var bodies [][]byte
	failedBody := &trackedResponseBody{Reader: strings.NewReader("")}
	client := http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		paths = append(paths, req.URL.Path)
		bodies = append(bodies, body)
		switch len(paths) {
		case 1:
			return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": {"/new"}}, Body: http.NoBody}, nil
		case 2:
			return &http.Response{Body: failedBody}, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
		default:
			assert.True(t, failedBody.closed, "close the failed response body before retrying")
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
		}
	})}
	delta := int64(2)
	err := sendMetric(client, "http://metrics.test", models.Metrics{ID: "PollCount", MType: models.Counter, Delta: &delta})
	require.NoError(t, err)
	require.Equal(t, []string{"/update", "/new", "/new"}, paths)
	require.NotEmpty(t, bodies[0])
	assert.Equal(t, bodies[0], bodies[1])
	assert.Equal(t, bodies[0], bodies[2])
}

func TestSendMetric_GzipJSON(t *testing.T) {
	zeroGauge, negativeGauge := 0.0, -0.125
	zeroCounter, largeCounter := int64(0), int64(math.MaxInt64)
	tests := []struct {
		name   string
		metric models.Metrics
		want   string
	}{
		{"zero gauge", models.Metrics{ID: "Alloc", MType: models.Gauge, Value: &zeroGauge}, `{"id":"Alloc","type":"gauge","value":0}`},
		{"negative gauge", models.Metrics{ID: "GCCPUFraction", MType: models.Gauge, Value: &negativeGauge}, `{"id":"GCCPUFraction","type":"gauge","value":-0.125}`},
		{"zero counter", models.Metrics{ID: "PollCount", MType: models.Counter, Delta: &zeroCounter}, `{"id":"PollCount","type":"counter","delta":0}`},
		{"large counter", models.Metrics{ID: "PollCount", MType: models.Counter, Delta: &largeCounter}, `{"id":"PollCount","type":"counter","delta":9223372036854775807}`},
		{"name with special characters", models.Metrics{ID: "метрика /?\"", MType: models.Gauge, Value: &zeroGauge}, `{"id":"метрика /?\"","type":"gauge","value":0}`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodPost, r.Method)
				assert.Equal(t, "/update", r.URL.Path)
				assert.Empty(t, r.URL.RawQuery)
				assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
				assert.Equal(t, "gzip", r.Header.Get("Content-Encoding"))
				assert.Equal(t, "gzip", r.Header.Get("Accept-Encoding"))
				reader, err := gzip.NewReader(r.Body)
				if !assert.NoError(t, err) {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				defer reader.Close()
				body, err := io.ReadAll(reader)
				if !assert.NoError(t, err) {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				assert.JSONEq(t, test.want, string(body))
				var metric models.Metrics
				assert.NoError(t, json.Unmarshal(body, &metric))
				assert.Equal(t, test.metric, metric)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Content-Encoding", "gzip")
				writer := gzip.NewWriter(w)
				_, err = writer.Write(body)
				assert.NoError(t, err)
				assert.NoError(t, writer.Close())
			}))
			defer server.Close()

			require.NoError(t, sendMetric(*server.Client(), server.URL, test.metric))
			require.NoError(t, sendMetric(*server.Client(), server.URL+"/", test.metric))
		})
	}
}

func TestSendMetric_RejectsUnencodableValue(t *testing.T) {
	value := math.NaN()
	metric := models.Metrics{ID: "Invalid", MType: models.Gauge, Value: &value}
	err := sendMetric(http.Client{}, "http://localhost:8080", metric)
	require.ErrorContains(t, err, "encode metric Invalid")
}

func TestAgentState_Report_GzipJSONRoundTrip(t *testing.T) {
	router := handler.NewRouter(service.NewMetricsService(repository.NewMemStorage()), zerolog.Nop())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/updates/" {
			assert.Equal(t, "gzip", r.Header.Get("Content-Encoding"))
		}
		router.ServeHTTP(w, r)
	}))
	defer server.Close()

	state := agentState{
		gauges:      []GaugeMetric{{name: "Alloc", value: 1.5}, {name: "Zero", value: 0}},
		pollCount:   CounterMetric{name: "PollCount", value: 2},
		randomValue: GaugeMetric{name: "RandomValue", value: -0.25},
	}
	cfg := SenderConfig{ServerBaseURL: server.URL}
	require.Empty(t, state.report(*server.Client(), cfg))
	assert.Zero(t, state.pollCount.value)

	state.gauges[0].value = 2.5
	state.pollCount.value = 3
	require.Empty(t, state.report(*server.Client(), cfg))
	assert.Zero(t, state.pollCount.value)

	for _, test := range []struct {
		request string
		want    string
	}{
		{`{"id":"Alloc","type":"gauge"}`, `{"id":"Alloc","type":"gauge","value":2.5}`},
		{`{"id":"Zero","type":"gauge"}`, `{"id":"Zero","type":"gauge","value":0}`},
		{`{"id":"RandomValue","type":"gauge"}`, `{"id":"RandomValue","type":"gauge","value":-0.25}`},
		{`{"id":"PollCount","type":"counter"}`, `{"id":"PollCount","type":"counter","delta":5}`},
	} {
		response, err := server.Client().Post(server.URL+"/value", "application/json", strings.NewReader(test.request))
		require.NoError(t, err)
		body, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, response.StatusCode)
		assert.True(t, response.Uncompressed, "the HTTP client must decompress the server's gzip response")
		assert.Equal(t, "application/json", response.Header.Get("Content-Type"))
		assert.JSONEq(t, test.want, string(body))
	}
}
