package queue_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"jobq/queue"
	"jobq/store"
)

func newQueue(t *testing.T, cfg queue.Cfg, h queue.Handler) (*queue.Queue, *store.Store) {
	t.Helper()
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return queue.New(cfg, queue.SystemClock{}, st, h), st
}

func waitFor(t *testing.T, q *queue.Queue, id string, want queue.Status) queue.Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if j, ok := q.Get(id); ok && j.Status == want {
			return j
		}
		time.Sleep(2 * time.Millisecond)
	}
	j, _ := q.Get(id)
	t.Fatalf("job %s: want status %s, have %s", id, want, j.Status)
	return j
}

func echo(ctx context.Context, j queue.Job) ([]byte, error) {
	return []byte("echo:" + j.Payload), nil
}

func TestSubmitRunsJobAndStoresResult(t *testing.T) {
	q, st := newQueue(t, queue.Cfg{Workers: 2}, echo)
	job, err := q.Submit("tok", "hello")
	if err != nil {
		t.Fatal(err)
	}
	done := waitFor(t, q, job.ID, queue.StatusDone)
	if done.Attempts != 1 {
		t.Errorf("attempts = %d, want 1", done.Attempts)
	}
	data, err := st.Get(job.ID)
	if err != nil || string(data) != "echo:hello" {
		t.Errorf("result = %q, %v", data, err)
	}
}

func TestSubmitRequiresToken(t *testing.T) {
	q, _ := newQueue(t, queue.Cfg{}, echo)
	if _, err := q.Submit("", "x"); !errors.Is(err, queue.ErrNoToken) {
		t.Fatalf("err = %v, want ErrNoToken", err)
	}
}

func TestHandlerErrorFailsJob(t *testing.T) {
	q, _ := newQueue(t, queue.Cfg{}, func(ctx context.Context, j queue.Job) ([]byte, error) {
		return nil, errors.New("boom")
	})
	job, _ := q.Submit("tok", "x")
	failed := waitFor(t, q, job.ID, queue.StatusFailed)
	if failed.Error != "boom" {
		t.Errorf("error = %q", failed.Error)
	}
}

func TestCancelQueuedJob(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	q, _ := newQueue(t, queue.Cfg{Workers: 1}, func(ctx context.Context, j queue.Job) ([]byte, error) {
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return []byte("ok"), nil
	})
	first, _ := q.Submit("tok", "a")
	<-started
	second, _ := q.Submit("tok", "b")
	if err := q.Cancel("tok", second.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	waitFor(t, q, first.ID, queue.StatusDone)
	if j, _ := q.Get(second.ID); j.Status != queue.StatusCanceled || j.Attempts != 0 {
		t.Errorf("second = %+v", j)
	}
}

func TestCancelRunningJob(t *testing.T) {
	started := make(chan struct{}, 1)
	q, _ := newQueue(t, queue.Cfg{}, func(ctx context.Context, j queue.Job) ([]byte, error) {
		started <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	})
	job, _ := q.Submit("tok", "x")
	<-started
	if err := q.Cancel("tok", job.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, q, job.ID, queue.StatusCanceled)
}

func TestCancelChecksOwner(t *testing.T) {
	q, _ := newQueue(t, queue.Cfg{}, echo)
	job, _ := q.Submit("tok-a", "x")
	waitFor(t, q, job.ID, queue.StatusDone)
	if err := q.Cancel("tok-b", job.ID); !errors.Is(err, queue.ErrNotFound) {
		t.Errorf("other token: err = %v", err)
	}
	if err := q.Cancel("tok-a", job.ID); !errors.Is(err, queue.ErrFinished) {
		t.Errorf("finished job: err = %v", err)
	}
}

func TestListIsPerToken(t *testing.T) {
	q, _ := newQueue(t, queue.Cfg{}, echo)
	var ids []string
	for _, c := range []struct{ token, payload string }{{"tok-a", "1"}, {"tok-a", "2"}, {"tok-b", "3"}} {
		j, _ := q.Submit(c.token, c.payload)
		ids = append(ids, j.ID)
	}
	for _, id := range ids {
		waitFor(t, q, id, queue.StatusDone)
	}
	if n := len(q.List("tok-a")); n != 2 {
		t.Errorf("tok-a has %d jobs, want 2", n)
	}
	if n := len(q.List("tok-c")); n != 0 {
		t.Errorf("tok-c has %d jobs, want 0", n)
	}
}

func TestStatsCountsByStatus(t *testing.T) {
	q, _ := newQueue(t, queue.Cfg{}, echo)
	a, _ := q.Submit("tok", "1")
	b, _ := q.Submit("tok", "2")
	waitFor(t, q, a.ID, queue.StatusDone)
	waitFor(t, q, b.ID, queue.StatusDone)
	if s := q.Stats(); s.Done != 2 || s.Failed != 0 || s.Queued != 0 {
		t.Errorf("stats = %+v", s)
	}
}
