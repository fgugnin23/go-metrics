package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPingChecksEveryRequest(t *testing.T) {
	var databaseErr error
	calls := 0
	router := NewRouterWithDatabase(&mockService{}, zerolog.Nop(), func(context.Context) error {
		calls++
		return databaseErr
	})
	for _, test := range []struct {
		err    error
		status int
	}{
		{nil, http.StatusOK},
		{errors.New("database offline"), http.StatusInternalServerError},
		{nil, http.StatusOK},
	} {
		databaseErr = test.err
		response := do(t, router, http.MethodGet, "/ping")
		assert.Equal(t, test.status, response.Code)
		assert.Empty(t, response.Body.String())
	}
	assert.Equal(t, 3, calls)
}

func TestPingWithoutDatabase(t *testing.T) {
	router := NewRouter(&mockService{}, zerolog.Nop())
	response := do(t, router, http.MethodGet, "/ping")
	assert.Equal(t, http.StatusInternalServerError, response.Code)
	assert.Empty(t, response.Body.String())
}

func TestPingUsesRequestContextWithTimeout(t *testing.T) {
	var deadline time.Time
	router := NewRouterWithDatabase(&mockService{}, zerolog.Nop(), func(ctx context.Context) error {
		var ok bool
		deadline, ok = ctx.Deadline()
		require.True(t, ok)
		return ctx.Err()
	})

	start := time.Now()
	require.Equal(t, http.StatusOK, do(t, router, http.MethodGet, "/ping").Code)
	assert.False(t, deadline.Before(start.Add(2*time.Second)))
	assert.False(t, deadline.After(time.Now().Add(2*time.Second)))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, "/ping", nil))
	assert.Equal(t, http.StatusInternalServerError, response.Code)
	assert.Empty(t, response.Body.String())
}
