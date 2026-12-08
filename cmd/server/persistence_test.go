package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	config "github.com/fgugnin23/go-metrics/internal/config/server"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStartupRestore(t *testing.T) {
	const snapshot = `[{"id":"g","type":"gauge","value":0},{"id":"c","type":"counter","delta":9223372036854775807}]`
	for _, tt := range []struct {
		name, data       string
		restore, invalid bool
	}{
		{name: "restores absolute values", data: snapshot, restore: true},
		{name: "missing file", restore: true},
		{name: "corrupt file", data: "broken", restore: true, invalid: true},
		{name: "duplicate metrics", data: `[{"id":"c","type":"counter","delta":1},{"id":"c","type":"counter","delta":2}]`, restore: true, invalid: true},
		{name: "restore disabled skips corrupt file", data: "broken"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "metrics.json")
			if tt.data != "" {
				require.NoError(t, os.WriteFile(path, []byte(tt.data), 0600))
			}
			server, err := newServer(t.Context(), config.Config{RunAddr: "localhost:8080", FileStoragePath: path, Restore: tt.restore}, zerolog.Nop(), nil)
			if tt.invalid {
				require.Error(t, err)
				assert.Nil(t, server)
			} else {
				require.NoError(t, err)
				for _, metric := range []struct{ path, value string }{
					{"/value/gauge/g", "0"},
					{"/value/counter/c", "9223372036854775807"},
				} {
					response := httptest.NewRecorder()
					server.Handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, metric.path, nil))
					if tt.data == snapshot {
						assert.Equal(t, http.StatusOK, response.Code)
						assert.Equal(t, metric.value, response.Body.String())
					} else {
						assert.Equal(t, http.StatusNotFound, response.Code)
					}
				}
			}
			// Startup only reads the file; saving happens after an update.
			data, err := os.ReadFile(path)
			if tt.data == "" {
				require.ErrorIs(t, err, os.ErrNotExist)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.data, string(data))
			}
		})
	}
	t.Run("unreadable file prevents startup", func(t *testing.T) {
		server, err := newServer(t.Context(), config.Config{FileStoragePath: t.TempDir(), Restore: true}, zerolog.Nop(), nil)
		require.Error(t, err)
		assert.Nil(t, server)
	})
}

func TestServerSavesAfterUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metrics.json")
	server, err := newServer(t.Context(), config.Config{FileStoragePath: path, Restore: true}, zerolog.Nop(), nil)
	require.NoError(t, err)
	response := httptest.NewRecorder()
	server.Handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/update/counter/count/42", nil))
	require.Equal(t, http.StatusOK, response.Code)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"id":"count","type":"counter","delta":42}]`, string(data))
}

func TestPeriodicPersistence(t *testing.T) {
	if os.Getenv("METRICS_PERIODIC_TEST") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestPeriodicPersistence$", "-test.timeout=5s")
		cmd.Env = append(os.Environ(), "METRICS_PERIODIC_TEST=1")
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", output)
		return
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "metrics.json")
	// Force the first save to fail, then make the destination writable.
	require.NoError(t, os.Mkdir(path, 0700))
	logPath := filepath.Join(dir, "server.log")
	logFile, err := os.Create(logPath)
	require.NoError(t, err)
	defer logFile.Close()
	_, err = newServer(t.Context(), config.Config{FileStoragePath: path, StoreInterval: 20 * time.Millisecond}, zerolog.New(logFile), nil)
	require.NoError(t, err)
	waitFor := func(check func() bool) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			if check() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("timed out waiting for periodic save")
	}
	waitFor(func() bool {
		data, _ := os.ReadFile(logPath)
		return strings.Contains(string(data), "failed to save metrics")
	})
	require.NoError(t, os.Remove(path))
	waitFor(func() bool {
		data, err := os.ReadFile(path)
		return err == nil && string(data) == "[]"
	})

	require.NoError(t, os.Remove(path))
	waitFor(func() bool {
		data, err := os.ReadFile(path)
		return err == nil && string(data) == "[]"
	})
}

func TestMemoryModeIgnoresOldSnapshot(t *testing.T) {
	t.Chdir(t.TempDir())
	const snapshot = `[{"type":"counter","id":"count","delta":41}]`
	require.NoError(t, os.WriteFile("metrics.json", []byte(snapshot), 0600))
	cfg, err := config.Parse([]string{"-i", "0"}, func(string) (string, bool) { return "", false })
	require.NoError(t, err)

	server, err := newServer(t.Context(), cfg, zerolog.Nop(), nil)
	require.NoError(t, err)
	response := httptest.NewRecorder()
	server.Handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/update/counter/count/1", nil))
	require.Equal(t, http.StatusOK, response.Code)
	response = httptest.NewRecorder()
	server.Handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/value/counter/count", nil))
	require.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, "1", response.Body.String())
	data, err := os.ReadFile("metrics.json")
	require.NoError(t, err)
	assert.Equal(t, snapshot, string(data))
}
