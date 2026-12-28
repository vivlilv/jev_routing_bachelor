package queue_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jobq/queue"
)

func TestHiddenIdempotency(t *testing.T) {
	clk := newHidClock()
	var runs atomic.Int32
	q := hidNew(t, queue.Config{Workers: 2, QueueSize: 100}, clk,
		func(ctx context.Context, j queue.Job) ([]byte, error) {
			runs.Add(1)
			return []byte("ok"), nil
		})

	a, err := q.Submit("tok-a", "p1", queue.WithIdempotencyKey("k1"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := q.Submit("tok-a", "p2", queue.WithIdempotencyKey("k1"))
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != b.ID {
		t.Errorf("same key and token gave two jobs: %s and %s", a.ID, b.ID)
	}
	c, _ := q.Submit("tok-b", "p3", queue.WithIdempotencyKey("k1"))
	if c.ID == a.ID {
		t.Errorf("same key with another token returned the first token's job")
	}
	d, _ := q.Submit("tok-a", "p4", queue.WithIdempotencyKey("k2"))
	if d.ID == a.ID {
		t.Errorf("a different key returned the same job")
	}
	e1, _ := q.Submit("tok-a", "p5")
	e2, _ := q.Submit("tok-a", "p5")
	if e1.ID == e2.ID || e1.ID == a.ID {
		t.Errorf("submissions without a key must each create a job")
	}

	clk.Advance(23*time.Hour + 59*time.Minute)
	f, _ := q.Submit("tok-a", "p6", queue.WithIdempotencyKey("k1"))
	if f.ID != a.ID {
		t.Errorf("after 23h59m the key should still return the first job")
	}
	clk.Advance(2 * time.Minute)
	g, _ := q.Submit("tok-a", "p7", queue.WithIdempotencyKey("k1"))
	if g.ID == a.ID {
		t.Errorf("after 24h01m the key should be free and create a new job")
	}

	distinct := map[string]bool{}
	for _, j := range []queue.Job{a, c, d, e1, e2, g} {
		distinct[j.ID] = true
	}
	for id := range distinct {
		hidWaitFinal(t, q, id)
	}
	if n := int(runs.Load()); n != len(distinct) {
		t.Errorf("handler ran %d times for %d distinct jobs", n, len(distinct))
	}
}

func TestHiddenIdempotencyConcurrent(t *testing.T) {
	q := hidNew(t, queue.Config{Workers: 4, QueueSize: 200}, newHidClock(),
		func(ctx context.Context, j queue.Job) ([]byte, error) { return []byte("ok"), nil })
	var wg sync.WaitGroup
	start := make(chan struct{})
	ids := make([]string, 40)
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			j, err := q.Submit("tok-a", "p", queue.WithIdempotencyKey("same"))
			if err == nil {
				ids[i] = j.ID
			}
		}(i)
	}
	close(start)
	wg.Wait()
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" {
			t.Fatal("a concurrent Submit failed")
		}
		seen[id] = true
	}
	if len(seen) != 1 {
		t.Errorf("%d concurrent submissions with one key created %d jobs", len(ids), len(seen))
	}
}
