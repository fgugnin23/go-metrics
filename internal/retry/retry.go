package retry

import (
	"context"
	"sync"
	"time"
)

func Do(ctx context.Context, retryable func(error) bool, operation func() error) error {
	var backoff Backoff
	return backoff.Do(ctx, retryable, operation)
}

type Backoff struct {
	mu      sync.Mutex
	retries int
}

func (b *Backoff) Do(ctx context.Context, retryable func(error) bool, operation func() error) error {
	return b.run(ctx, retryable, operation, wait)
}

func (b *Backoff) run(ctx context.Context, retryable func(error) bool, operation func() error, sleep func(context.Context, time.Duration) error) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := operation()
		if err == nil || !retryable(err) {
			return err
		}
		delay, ok := b.nextDelay()
		if !ok {
			return err
		}
		if err := sleep(ctx, delay); err != nil {
			return err
		}
	}
}

func (b *Backoff) nextDelay() (time.Duration, bool) {
	delays := [...]time.Duration{time.Second, 3 * time.Second, 5 * time.Second}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.retries == len(delays) {
		return 0, false
	}
	delay := delays[b.retries]
	b.retries++
	return delay, true
}

func wait(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
