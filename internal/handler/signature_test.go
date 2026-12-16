package handler

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/fgugnin23/go-metrics/internal/repository"
	"github.com/fgugnin23/go-metrics/internal/service"
	"github.com/fgugnin23/go-metrics/internal/signature"
)

func TestSignedRequests(t *testing.T) {
	const key = "test-key"
	const metric = `{"id":"PollCount","type":"counter","delta":2}`
	body := []byte("[" + metric + "]")
	hash := signature.Sign(body, key)
	for _, test := range []struct {
		name    string
		headers []string
		status  int
	}{
		{"valid", []string{hash}, http.StatusOK},
		{"unsigned", nil, http.StatusOK},
		{"empty header", []string{""}, http.StatusBadRequest},
		{"malformed", []string{"not-hex"}, http.StatusBadRequest},
		{"invalid hex", []string{"zz" + hash[2:]}, http.StatusBadRequest},
		{"duplicate", []string{hash, hash}, http.StatusBadRequest},
		{"different key", []string{signature.Sign(body, "another-key")}, http.StatusBadRequest},
		{"extra newline in signed data", []string{signature.Sign(append(body, '\n'), key)}, http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			storage := repository.NewMemStorage()
			router := NewRouterWithConfig(service.NewMetricsService(storage), zerolog.Nop(), RouterConfig{Key: key})
			req := httptest.NewRequest(http.MethodPost, "/updates/", bytes.NewReader(body))
			for _, value := range test.headers {
				req.Header.Add("HashSHA256", value)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			resp := rec.Result()
			defer resp.Body.Close()
			require.Equal(t, test.status, resp.StatusCode)
			assert.Empty(t, rec.Body.Bytes())
			assert.Equal(t, signature.Sign(nil, key), resp.Header.Get("HashSHA256"))
			if test.status == http.StatusOK {
				assertStoredMetrics(t, storage, testCounter("PollCount", 2))
			} else {
				assertStoredMetrics(t, storage)
			}
		})
	}
}

func TestUnsignedQueryGetsSignedResponse(t *testing.T) {
	const key = "test-key"
	storage := repository.NewMemStorage()
	_, err := storage.Update(t.Context(), testCounter("PollCount", 2))
	require.NoError(t, err)
	router := NewRouterWithConfig(service.NewMetricsService(storage), zerolog.Nop(), RouterConfig{Key: key})
	req := httptest.NewRequest(http.MethodPost, "/value/", bytes.NewBufferString(`{"id":"PollCount","type":"counter"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	resp := rec.Result()
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "application/json", resp.Header.Get("Content-Type"))
	assert.JSONEq(t, `{"id":"PollCount","type":"counter","delta":2}`, rec.Body.String())
	assert.Equal(t, signature.Sign(rec.Body.Bytes(), key), resp.Header.Get("HashSHA256"))
}

func TestSignedGzip(t *testing.T) {
	const key = "gzip-key"
	const metric = `{"id":"Alloc","type":"gauge","value":1.5}`
	router := NewRouterWithConfig(service.NewMetricsService(repository.NewMemStorage()), zerolog.Nop(), RouterConfig{Key: key})
	body := gzipBody(t, metric)
	req := httptest.NewRequest(http.MethodPost, "/update/", bytes.NewReader(body))
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("HashSHA256", signature.Sign(body, key))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	resp := rec.Result()
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "gzip", resp.Header.Get("Content-Encoding"))
	assert.Equal(t, signature.Sign(rec.Body.Bytes(), key), resp.Header.Get("HashSHA256"))
	assert.JSONEq(t, metric, gunzipBody(t, rec.Body.Bytes()))
}

func TestSignatureDisabled(t *testing.T) {
	router := NewRouter(&mockService{}, zerolog.Nop())
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set("HashSHA256", "ignored")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Empty(t, rec.Header().Values("HashSHA256"))
}
