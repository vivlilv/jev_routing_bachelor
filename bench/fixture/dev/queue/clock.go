package queue

import "time"

// Clock is the queue's source of time.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

// SystemClock is the Clock backed by the standard library.
type SystemClock struct{}

// Now returns the current wall-clock time.
func (SystemClock) Now() time.Time { return time.Now() }

// After waits for d and then sends the time on the returned channel.
func (SystemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }
