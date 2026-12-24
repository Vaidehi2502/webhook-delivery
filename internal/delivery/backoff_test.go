package delivery

import (
	"testing"
	"time"
)

func TestBackoffFullJitterBounds(t *testing.T) {
	base := time.Second
	cap := time.Minute

	// rand01 = 1 yields the upper bound (the exponential value, capped).
	upper := func() float64 { return 1 }
	cases := []struct {
		attempt int
		wantMax time.Duration
	}{
		{1, 1 * time.Second},
		{2, 2 * time.Second},
		{3, 4 * time.Second},
		{4, 8 * time.Second},
		{10, time.Minute},  // capped
		{100, time.Minute}, // capped, no overflow
	}
	for _, c := range cases {
		got := Backoff(c.attempt, base, cap, upper)
		if got != c.wantMax {
			t.Errorf("Backoff(attempt=%d) upper = %v, want %v", c.attempt, got, c.wantMax)
		}
	}
}

func TestBackoffZeroJitter(t *testing.T) {
	zero := func() float64 { return 0 }
	if got := Backoff(5, time.Second, time.Minute, zero); got != 0 {
		t.Fatalf("Backoff with rand01=0 = %v, want 0", got)
	}
}

func TestBackoffNeverExceedsCap(t *testing.T) {
	base := time.Second
	cap := 30 * time.Second
	upper := func() float64 { return 1 }
	for attempt := 1; attempt <= 50; attempt++ {
		if got := Backoff(attempt, base, cap, upper); got > cap {
			t.Fatalf("Backoff(attempt=%d) = %v exceeds cap %v", attempt, got, cap)
		}
	}
}
