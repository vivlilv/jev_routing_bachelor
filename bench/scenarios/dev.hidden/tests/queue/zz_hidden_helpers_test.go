package queue_test

import (
	"os"
	"sync"
	"testing"
	"time"

	"jobq/queue"
	"jobq/store"
)

type hidClock struct {
	mu     sync.Mutex
	now    time.Time
	afters []time.Duration
}

func newHidClock() *hidClock {
	return &hidClock{now: time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)}
}

func (c *hidClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *hidClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (c *hidClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.afters = append(c.afters, d)
	ch := make(chan time.Time, 1)
	ch <- c.now
	return ch
}

func (c *hidClock) Delays() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.afters...)
}

func hidNew(t *testing.T, cfg queue.Config, clk queue.Clock, h queue.Handler) *queue.Queue {
	t.Helper()
	dir, err := os.MkdirTemp("", "hidden-jobq-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for i := 0; i < 20; i++ {
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
	st, err := store.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	return queue.New(cfg, clk, st, h)
}

func hidWaitFinal(t *testing.T, q *queue.Queue, id string) queue.Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if j, ok := q.Get(id); ok && j.Status.Final() {
			return j
		}
		time.Sleep(time.Millisecond)
	}
	j, _ := q.Get(id)
	t.Fatalf("job %s did not finish in 5s (status %q)", id, j.Status)
	return j
}
