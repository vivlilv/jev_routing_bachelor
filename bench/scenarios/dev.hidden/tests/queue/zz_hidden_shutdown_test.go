package queue_test

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"jobq/queue"
)

func hidGoroutines() int {
	runtime.GC()
	time.Sleep(50 * time.Millisecond)
	return runtime.NumGoroutine()
}

func hidWaitGoroutines(t *testing.T, base int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= base {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	buf := make([]byte, 1<<16)
	n := runtime.Stack(buf, true)
	t.Fatalf("goroutines after Shutdown: %d, before: %d\n%s", runtime.NumGoroutine(), base, buf[:n])
}

func TestHiddenShutdownDeadline(t *testing.T) {
	base := hidGoroutines()
	var starts atomic.Int32
	started := make(chan struct{}, 16)
	q := hidNew(t, queue.Config{Workers: 3, QueueSize: 32}, queue.SystemClock{},
		func(ctx context.Context, j queue.Job) ([]byte, error) {
			starts.Add(1)
			started <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		})
	var ids []string
	for i := 0; i < 8; i++ {
		j, err := q.Submit("tok", "x")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, j.ID)
	}
	for i := 0; i < 3; i++ {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("workers did not start")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	begin := time.Now()
	err := q.Shutdown(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Shutdown = %v, want context.DeadlineExceeded", err)
	}
	if time.Since(begin) > 3*time.Second {
		t.Errorf("Shutdown took %v after its context ended", time.Since(begin))
	}
	if _, err := q.Submit("tok", "late"); err == nil {
		t.Errorf("Submit after Shutdown returned no error")
	}
	if n := starts.Load(); n != 3 {
		t.Errorf("%d handlers started, want 3 (queued jobs must not run after Shutdown)", n)
	}
	canceled := 0
	for _, id := range ids {
		if j, _ := q.Get(id); j.Status == queue.StatusCanceled {
			canceled++
		}
	}
	if canceled < 5 {
		t.Errorf("%d jobs canceled, want at least the 5 that never started", canceled)
	}
	hidWaitGoroutines(t, base)
}

func TestHiddenShutdownLetsRunningJobsFinish(t *testing.T) {
	base := hidGoroutines()
	release := make(chan struct{})
	started := make(chan struct{}, 4)
	q := hidNew(t, queue.Config{Workers: 2, QueueSize: 8}, queue.SystemClock{},
		func(ctx context.Context, j queue.Job) ([]byte, error) {
			started <- struct{}{}
			select {
			case <-release:
				return []byte("finished"), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
	a, _ := q.Submit("tok", "a")
	b, _ := q.Submit("tok", "b")
	<-started
	<-started
	go func() {
		time.Sleep(100 * time.Millisecond)
		close(release)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := q.Shutdown(ctx); err != nil {
		t.Errorf("Shutdown = %v, want nil", err)
	}
	for _, id := range []string{a.ID, b.ID} {
		if j, _ := q.Get(id); j.Status != queue.StatusDone {
			t.Errorf("job %s status = %s, want done (running jobs may finish)", id, j.Status)
		}
	}
	hidWaitGoroutines(t, base)
}
