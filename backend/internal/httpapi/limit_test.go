package httpapi

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRateWindow(t *testing.T) {
	limiter := rateWindow{limit: 2}
	now := time.Now()

	if limiter.take(now) != 0 {
		t.Fatal("first operation should be allowed")
	}

	if limiter.take(now) != 0 {
		t.Fatal("second operation should be allowed")
	}

	if got := limiter.take(now); got != 60 {
		t.Fatalf("expected 60-second wait, got %d", got)
	}

	if got := limiter.take(
		now.Add(30 * time.Second),
	); got != 30 {
		t.Fatalf("expected 30-second wait, got %d", got)
	}

	if limiter.take(now.Add(time.Minute)) != 0 {
		t.Fatal("expired reservation should be removed")
	}
}

func TestConcurrentRateWindow(t *testing.T) {
	limiter := rateWindow{limit: 5}
	now := time.Now()

	var allowed atomic.Int32
	var group sync.WaitGroup

	for i := 0; i < 30; i++ {
		group.Add(1)

		go func() {
			defer group.Done()

			if limiter.take(now) == 0 {
				allowed.Add(1)
			}
		}()
	}

	group.Wait()

	if allowed.Load() != 5 {
		t.Fatalf(
			"expected exactly five reservations, got %d",
			allowed.Load(),
		)
	}
}
