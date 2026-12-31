package retry

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"time"
)

const (
	defaultMaxAttempts  = 3
	defaultInitialDelay = 100 * time.Millisecond
	defaultMaxDelay     = 5 * time.Second
	defaultMultiplier   = 2.0
)

// Config controls retry attempts, backoff delays, jitter, and timing hooks.
type Config struct {
	// MaxAttempts is the total number of attempts before giving up.
	// Values <= 0 default to 3.
	MaxAttempts int
	// InitialDelay is the base delay after the first failed attempt.
	// Values <= 0 default to 100ms.
	InitialDelay time.Duration
	// MaxDelay caps the computed delay before jitter is applied.
	// Values <= 0 default to 5s.
	MaxDelay time.Duration
	// Multiplier scales the delay exponentially after each failed attempt.
	// Values <= 0 default to 2.0.
	Multiplier float64
	// Jitter multiplies the computed delay by a value from RandFloat64
	// in [0, 1] when true.
	Jitter bool
	// Sleep waits for d or returns early if ctx is canceled.
	// Defaults to a context-aware time.Timer wait.
	Sleep func(ctx context.Context, d time.Duration) error
	// RandFloat64 returns a pseudo-random float64 in [0.0, 1.0) for jitter.
	// Defaults to math/rand/v2.Float64.
	RandFloat64 func() float64
}

type permanentError struct {
	err error
}

func (e *permanentError) Error() string {
	return e.err.Error()
}

func (e *permanentError) Unwrap() error {
	return e.err
}

// Permanent marks err as non-retryable so Do stops retrying immediately.
// It returns nil if err is nil.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &permanentError{err: err}
}

// IsPermanent reports whether err or any error in its chain was wrapped
// with Permanent.
func IsPermanent(err error) bool {
	var target *permanentError
	return errors.As(err, &target)
}

// Do invokes fn up to cfg.MaxAttempts times until it succeeds, returns a
// permanent error, or ctx is canceled. It returns the last error encountered
// when all attempts fail.
func Do[T any](ctx context.Context, cfg Config, fn func(ctx context.Context) (T, error)) (T, error) {
	var zero T
	cfg = normalizeConfig(cfg)

	var lastErr error
	for attempt := 0; attempt < cfg.MaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		val, err := fn(ctx)
		if err == nil {
			return val, nil
		}
		lastErr = err
		if IsPermanent(err) || attempt == cfg.MaxAttempts-1 {
			return zero, err
		}
		delay := backoffDelay(cfg, attempt)
		if err := cfg.Sleep(ctx, delay); err != nil {
			return zero, err
		}
	}
	return zero, lastErr
}

func normalizeConfig(cfg Config) Config {
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = defaultMaxAttempts
	}
	if cfg.InitialDelay <= 0 {
		cfg.InitialDelay = defaultInitialDelay
	}
	if cfg.MaxDelay <= 0 {
		cfg.MaxDelay = defaultMaxDelay
	}
	if cfg.Multiplier <= 0 {
		cfg.Multiplier = defaultMultiplier
	}
	if cfg.Sleep == nil {
		cfg.Sleep = defaultSleep
	}
	if cfg.RandFloat64 == nil {
		cfg.RandFloat64 = rand.Float64
	}
	return cfg
}

func backoffDelay(cfg Config, attempt int) time.Duration {
	scale := math.Pow(cfg.Multiplier, float64(attempt))
	raw := float64(cfg.InitialDelay) * scale
	capDelay := float64(cfg.MaxDelay)
	if math.IsNaN(raw) || math.IsInf(raw, 0) || raw > capDelay {
		raw = capDelay
	}
	if cfg.Jitter {
		factor := cfg.RandFloat64()
		if factor < 0 {
			factor = 0
		} else if factor > 1 {
			factor = 1
		}
		raw *= factor
	}
	return time.Duration(raw)
}

func defaultSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
