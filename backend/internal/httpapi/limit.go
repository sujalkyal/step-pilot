package httpapi

import (
	"sync"
	"time"
)

type rateWindow struct {
	mu     sync.Mutex
	limit  int
	recent []time.Time
}

// take returns zero when an operation is allowed.
// Otherwise it returns a Retry-After value in seconds.
func (w *rateWindow) take(now time.Time) int {
	w.mu.Lock()
	defer w.mu.Unlock()

	cutoff := now.Add(-time.Minute)

	first := 0

	for first < len(w.recent) &&
		!w.recent[first].After(cutoff) {
		first++
	}

	if first > 0 {
		w.recent = append(
			w.recent[:0],
			w.recent[first:]...,
		)
	}

	if len(w.recent) >= w.limit {
		wait := w.recent[0].
			Add(time.Minute).
			Sub(now)

		seconds := int(
			(wait + time.Second - 1) / time.Second,
		)

		if seconds < 1 {
			return 1
		}

		return seconds
	}

	w.recent = append(w.recent, now)

	return 0
}
