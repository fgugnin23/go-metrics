package handler

import (
	"errors"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	models "github.com/fgugnin23/go-metrics/internal/model"
	"github.com/fgugnin23/go-metrics/internal/repository"
	"github.com/fgugnin23/go-metrics/internal/service"
)

type countingSnapshot struct {
	*repository.FileStorage
	saves int
}

func (s *countingSnapshot) Save(metrics []models.Metrics) error {
	s.saves++
	return s.FileStorage.Save(metrics)
}

func TestBatchUpdatesShareStorageAndSaveOnce(t *testing.T) {
	file := &countingSnapshot{FileStorage: repository.NewFileStorage(filepath.Join(t.TempDir(), "metrics.json"))}
	router := NewRouter(service.NewPersistentMetricsService(repository.NewMemStorage(), file, true), zerolog.Nop())
	require.Equal(t, http.StatusOK, do(t, router, http.MethodPost, "/update/counter/shared/5").Code)
	require.Equal(t, 1, file.saves)

	response := postJSONRequest(router, "/updates/", `[
		{"id":"shared","type":"gauge","value":1.5},
		{"id":"shared","type":"counter","delta":2,"value":99},
		{"id":"shared","type":"gauge","value":0,"delta":99},
		{"id":"shared","type":"counter","delta":-3}
	]`)
	require.Equal(t, http.StatusOK, response.Code)
	assert.Empty(t, response.Body.String())
	require.Equal(t, 2, file.saves)
	saved, err := file.Load()
	require.NoError(t, err)
	assert.ElementsMatch(t, []models.Metrics{testGauge("shared", 0), testCounter("shared", 4)}, saved)
	assert.Equal(t, "4", do(t, router, http.MethodGet, "/value/counter/shared").Body.String())
	response = postJSON(t, router, "/value/", `{"type":"gauge","id":"shared"}`)
	assert.JSONEq(t, `{"id":"shared","type":"gauge","value":0}`, response.Body.String())

	response = postJSONRequest(router, "/updates", "[]")
	assert.Equal(t, http.StatusOK, response.Code)
	assert.Empty(t, response.Body.String())
	assert.Equal(t, 2, file.saves)
}

func TestBatchUpdatesRejectInvalidInputBeforeWriting(t *testing.T) {
	storage := repository.NewMemStorage()
	want := testCounter("known", 3)
	_, err := storage.Update(t.Context(), want)
	require.NoError(t, err)
	router := NewRouter(service.NewMetricsService(storage), zerolog.Nop())
	for _, body := range []string{
		"", "null", "{}", "[", "[] []", "[] trailing",
		`[{"id":"known","type":"counter","delta":2},null]`,
		`[{"id":"known","type":"counter","delta":2},{"type":"gauge","value":0}]`,
		`[{"id":"known","type":"counter","delta":2},{"id":"x","type":"counter"}]`,
		`[{"id":"known","type":"counter","delta":2},{"id":"x","type":"unknown"}]`,
	} {
		response := postJSONRequest(router, "/updates/", body)
		assert.Equal(t, http.StatusBadRequest, response.Code, "body %q", body)
		assertStoredMetrics(t, storage, want)
	}
}

func TestBatchUpdatesErrors(t *testing.T) {
	router := NewRouter(&mockService{updateErr: errors.New("storage unavailable")}, zerolog.Nop())
	response := postJSONRequest(router, "/updates", `[{"type":"counter","id":"count","delta":1}]`)
	assert.Equal(t, http.StatusInternalServerError, response.Code)
	assert.Equal(t, http.StatusMethodNotAllowed, do(t, router, http.MethodGet, "/updates/").Code)
}
