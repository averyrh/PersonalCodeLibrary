package retry

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestDoImmediateSuccess(t *testing.T) {
	calls := 0
	got, err := Do(context.Background(), Config{}, func(context.Context) (string, error) {
		calls++
		return "ok", nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "ok" || calls != 1 {
		t.Fatalf("got (%q, %d calls), want (%q, 1 call)", got, calls, "ok")
	}
}

func TestDoEventualSuccessWithBackoff(t *testing.T) {
	var sleeps []time.Duration
	cfg := Config{
		MaxAttempts:  4,
		InitialDelay: 10 * time.Millisecond,
		MaxDelay:     25 * time.Millisecond,
		Multiplier:   2,
		Sleep: func(_ context.Context, d time.Duration) error {
			sleeps = append(sleeps, d)
			return nil
		},
	}

	calls := 0
	got, err := Do(context.Background(), cfg, func(context.Context) (int, error) {
		calls++
		if calls < 4 {
			return 0, errors.New("transient")
		}
		return 42, nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != 42 {
		t.Fatalf("got %d, want 42", got)
	}
	wantSleeps := []time.Duration{
		10 * time.Millisecond,
		20 * time.Millisecond,
		25 * time.Millisecond,
	}
	if len(sleeps) != len(wantSleeps) {
		t.Fatalf("got %d sleeps (%v), want %v", len(sleeps), sleeps, wantSleeps)
	}
	for i, w := range wantSleeps {
		if sleeps[i] != w {
			t.Fatalf("sleep[%d] = %v, want %v", i, sleeps[i], w)
		}
	}
}

func TestDoExhaustedAttempts(t *testing.T) {
	sentinel := errors.New("boom")
	calls := 0
	cfg := Config{
		MaxAttempts: 2,
		Sleep:       func(context.Context, time.Duration) error { return nil },
	}
	_, err := Do(context.Background(), cfg, func(context.Context) (int, error) {
		calls++
		return 0, sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("got err %v, want %v", err, sentinel)
	}
	if calls != 2 {
		t.Fatalf("got %d calls, want 2", calls)
	}
}

func TestDoPermanentErrorStopsImmediately(t *testing.T) {
	if Permanent(nil) != nil {
		t.Fatal("Permanent(nil) must return nil")
	}

	root := errors.New("bad request")
	calls := 0
	cfg := Config{
		MaxAttempts: 5,
		Sleep: func(context.Context, time.Duration) error {
			t.Fatal("sleep must not be called for permanent error")
			return nil
		},
	}
	_, err := Do(context.Background(), cfg, func(context.Context) (int, error) {
		calls++
		return 0, Permanent(root)
	})
	if calls != 1 {
		t.Fatalf("got %d calls, want 1", calls)
	}
	if !IsPermanent(err) {
		t.Fatalf("expected permanent error, got %v", err)
	}
	if !errors.Is(err, root) {
		t.Fatalf("expected wrapped root error, got %v", err)
	}
}

func TestDoContextCanceled(t *testing.T) {
	t.Run("before first attempt", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := Do(ctx, Config{}, func(context.Context) (int, error) {
			t.Fatal("fn must not be called on canceled context")
			return 0, nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
	})

	t.Run("during default sleep", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cfg := Config{
			MaxAttempts:  3,
			InitialDelay: time.Second,
		}
		_, err := Do(ctx, cfg, func(context.Context) (int, error) {
			cancel()
			return 0, errors.New("retry me")
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
	})
}

func TestBackoffDelayJitterAndOverflow(t *testing.T) {
	cfg := normalizeConfig(Config{
		InitialDelay: 100 * time.Millisecond,
		MaxDelay:     time.Second,
		Multiplier:   2,
		Jitter:       true,
		RandFloat64:  func() float64 { return 0.5 },
	})
	if got := backoffDelay(cfg, 0); got != 50*time.Millisecond {
		t.Fatalf("got %v, want 50ms", got)
	}
	if got := backoffDelay(cfg, 10000); got != 500*time.Millisecond {
		t.Fatalf("got %v, want 500ms", got)
	}

	cfg.RandFloat64 = func() float64 { return -0.5 }
	if got := backoffDelay(cfg, 0); got != 0 {
		t.Fatalf("got %v, want 0", got)
	}
	cfg.RandFloat64 = func() float64 { return 2.5 }
	if got := backoffDelay(cfg, 0); got != 100*time.Millisecond {
		t.Fatalf("got %v, want 100ms", got)
	}
}

func TestDefaultSleepZeroDuration(t *testing.T) {
	if err := defaultSleep(context.Background(), 0); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	timerCfg := Config{
		MaxAttempts:  2,
		InitialDelay: time.Millisecond,
	}
	calls := 0
	_, err := Do(context.Background(), timerCfg, func(context.Context) (int, error) {
		calls++
		if calls < 2 {
			return 0, errors.New("transient")
		}
		return 1, nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("got (%d calls, %v), want (2 calls, nil)", calls, err)
	}
}

func ExampleDo() {
	calls := 0
	cfg := Config{
		MaxAttempts:  3,
		InitialDelay: time.Millisecond,
		Sleep:        func(context.Context, time.Duration) error { return nil },
	}
	val, err := Do(context.Background(), cfg, func(context.Context) (string, error) {
		calls++
		if calls < 2 {
			return "", errors.New("temporary failure")
		}
		return "done", nil
	})
	fmt.Println(val, err, calls)
	// Output: done <nil> 2
}
