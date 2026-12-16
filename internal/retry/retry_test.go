package retry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRetrySchedule(t *testing.T) {
	transient := errors.New("transient")
	permanent := errors.New("permanent")
	last := fmt.Errorf("last attempt: %w", transient)
	delays := []time.Duration{time.Second, 3 * time.Second, 5 * time.Second}
	for _, tt := range []struct {
		name    string
		results []error
		waits   []time.Duration
	}{
		{"immediate success", []error{nil}, nil},
		{"permanent failure", []error{permanent}, nil},
		{"transient then permanent", []error{transient, permanent}, delays[:1]},
		{"recover on fourth attempt", []error{transient, transient, transient, nil}, delays},
		{"exhausted", []error{transient, transient, transient, last}, delays},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var waits []time.Duration
			var backoff Backoff
			calls := 0
			err := backoff.run(t.Context(), func(err error) bool { return errors.Is(err, transient) }, func() error {
				require.Less(t, calls, len(tt.results))
				calls++
				return tt.results[calls-1]
			}, func(_ context.Context, d time.Duration) error {
				waits = append(waits, d)
				return nil
			})
			assert.Equal(t, len(tt.results), calls)
			assert.Equal(t, tt.waits, waits)
			assert.Equal(t, tt.results[len(tt.results)-1], err)
		})
	}
}

func TestRetriesSharedAcrossRedirects(t *testing.T) {
	var backoff Backoff
	var delays []time.Duration
	sleep := func(_ context.Context, d time.Duration) error {
		delays = append(delays, d)
		return nil
	}
	transient := func(error) bool { return true }
	firstCalls := 0
	err := backoff.run(t.Context(), transient, func() error {
		firstCalls++
		if firstCalls == 1 {
			return io.EOF
		}
		return nil
	}, sleep)
	require.NoError(t, err)
	secondCalls := 0
	err = backoff.run(t.Context(), transient, func() error {
		secondCalls++
		return io.EOF
	}, sleep)
	assert.ErrorIs(t, err, io.EOF)
	assert.Equal(t, 3, secondCalls)
	assert.Equal(t, []time.Duration{time.Second, 3 * time.Second, 5 * time.Second}, delays)
}

func TestCancelDuringRetryDelay(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	waiting := make(chan struct{})
	go func() {
		<-waiting
		cancel()
	}()
	var backoff Backoff
	calls := 0
	err := backoff.run(ctx, func(error) bool { return true }, func() error {
		calls++
		return io.EOF
	}, func(ctx context.Context, delay time.Duration) error {
		close(waiting)
		return wait(ctx, delay)
	})
	assert.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, calls)

	err = Do(ctx, func(error) bool { return true }, func() error {
		t.Fatal("operation started with an already canceled context")
		return nil
	})
	assert.ErrorIs(t, err, context.Canceled)
}

func TestTransientErrorClassification(t *testing.T) {
	for _, tt := range []struct {
		name     string
		cause    error
		dial     bool
		postgres bool
	}{
		{"refused", &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, true, true},
		{"proxy connection refused", &net.OpError{Op: "proxyconnect", Err: &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}}, true, true},
		{"dial timeout", &net.OpError{Op: "dial", Err: syscall.ETIMEDOUT}, true, true},
		{"unreachable", &net.OpError{Op: "dial", Err: syscall.ENETUNREACH}, true, true},
		{"missing Unix socket", &net.OpError{Op: "dial", Net: "unix", Err: syscall.ENOENT}, true, true},
		{"temporary DNS", &net.DNSError{IsTemporary: true}, true, true},
		{"unknown host", &net.OpError{Op: "dial", Err: &net.DNSError{IsNotFound: true}}, false, false},
		{"connection reset during read", &net.OpError{Op: "read", Err: syscall.ECONNRESET}, false, false},
		{"lost reply", io.EOF, false, false},
		{"context deadline", context.DeadlineExceeded, false, false},
		{"connection failure", &pgconn.PgError{Code: pgerrcode.ConnectionFailure}, false, true},
		{"protocol violation", &pgconn.PgError{Code: pgerrcode.ProtocolViolation}, false, true},
		{"serialization failure", &pgconn.PgError{Code: pgerrcode.SerializationFailure}, false, true},
		{"deadlock detected", &pgconn.PgError{Code: pgerrcode.DeadlockDetected}, false, true},
		{"statement completion unknown", &pgconn.PgError{Code: pgerrcode.StatementCompletionUnknown}, false, false},
		{"unique violation", &pgconn.PgError{Code: pgerrcode.UniqueViolation}, false, false},
		{"authentication failure", &pgconn.PgError{Code: pgerrcode.InvalidPassword}, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := fmt.Errorf("wrapped: %w", tt.cause)
			assert.Equal(t, tt.dial, IsTransientDialError(err))
			assert.Equal(t, tt.postgres, IsTransientPostgresError(err))
		})
	}
}
