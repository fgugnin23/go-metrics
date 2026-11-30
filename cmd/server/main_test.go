package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	config "github.com/fgugnin23/go-metrics/internal/config/server"
)

func TestHTTPServerLoggerUsesInfo(t *testing.T) {
	var output bytes.Buffer
	logger := log.New(infoLogWriter{logger: zerolog.New(&output)}, "", 0)
	logger.Print("HTTP server diagnostic")

	var entry map[string]any
	require.NoError(t, json.Unmarshal(output.Bytes(), &entry))
	assert.Equal(t, "info", entry["level"])
	assert.Equal(t, "HTTP server diagnostic", entry["message"])
}

func TestRunRejectsInvalidDatabaseDSN(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	cfg := config.Config{
		RunAddr:     "127.0.0.1:0",
		DatabaseDSN: "postgres://user:private-password@localhost:invalid/metrics",
	}
	err := run(ctx, cfg, zerolog.Nop())
	require.ErrorContains(t, err, "DATABASE_DSN")
	assert.NotContains(t, err.Error(), "private-password")
}
