// Package delivery dispatches webhook events to tenant endpoints with
// at-least-once semantics, exponential backoff, and a dead-letter queue.
package delivery

import "time"

// Backoff returns the delay before the given attempt's retry, using
// exponential growth capped at cap with "full jitter": a uniform random value
// in [0, exp]. attempt is 1-based (the number of attempts already made). rand01
// must return a value in [0, 1); inject it for deterministic tests.
//
// Full jitter (random in [0, exp], not exp±jitter) is the AWS-recommended
// scheme: it spreads retries across the whole window, which best avoids
// thundering-herd synchronization when many deliveries fail at once.
func Backoff(attempt int, base, cap time.Duration, rand01 func() float64) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	exp := base
	// Double (attempt-1) times, stopping early once we exceed cap to avoid
	// shift overflow on large attempt counts.
	for range attempt - 1 {
		if exp >= cap {
			break
		}
		exp *= 2
	}
	if exp > cap {
		exp = cap
	}
	if exp < 0 { // overflow guard
		exp = cap
	}
	return time.Duration(rand01() * float64(exp))
}
