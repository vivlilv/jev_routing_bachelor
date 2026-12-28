package queue_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"jobq/queue"
)

func TestHiddenRaceMixed(t *testing.T) {
	q := hidNew(t, queue.Config{Workers: 4, QueueSize: 4096}, queue.SystemClock{},
		func(ctx context.Context, j queue.Job) ([]byte, error) {
			select {
			case <-time.After(time.Millisecond):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return []byte("ok"), nil
		})
	const tok = "tok"
	ids := make(chan string, 4096)
	var submitters, others sync.WaitGroup
	stop := make(chan struct{})

	for i := 0; i < 6; i++ {
		submitters.Add(1)
		go func() {
			defer submitters.Done()
			for n := 0; n < 100; n++ {
				if j, err := q.Submit(tok, "x"); err == nil {
					select {
					case ids <- j.ID:
					default:
					}
				}
			}
		}()
	}
	for i := 0; i < 2; i++ {
		others.Add(1)
		go func() {
			defer others.Done()
			for {
				select {
				case id := <-ids:
					q.Cancel(tok, id)
				case <-stop:
					return
				}
			}
		}()
	}
	for i := 0; i < 3; i++ {
		others.Add(1)
		go func() {
			defer others.Done()
			for {
				select {
				case <-stop:
					return
				default:
					q.Stats()
					q.List(tok)
				}
			}
		}()
	}
	// these keep submitting while Shutdown runs
	for i := 0; i < 3; i++ {
		submitters.Add(1)
		go func() {
			defer submitters.Done()
			for n := 0; n < 20000; n++ {
				if _, err := q.Submit(tok, "late"); err != nil && n > 5000 {
					return
				}
			}
		}()
	}

	time.Sleep(30 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := q.Shutdown(ctx); err != nil {
		t.Errorf("Shutdown = %v, want nil (handlers are short)", err)
	}
	submitters.Wait()
	close(stop)
	others.Wait()
}

func TestHiddenStatsWhileHandlerRuns(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 4)
	var q *queue.Queue
	inHandler := make(chan queue.Stats, 4)
	q = hidNew(t, queue.Config{Workers: 2}, queue.SystemClock{},
		func(ctx context.Context, j queue.Job) ([]byte, error) {
			started <- struct{}{}
			inHandler <- q.Stats()
			q.List(j.Token)
			select {
			case <-release:
			case <-ctx.Done():
			}
			return []byte("ok"), nil
		})
	defer close(release)
	job, err := q.Submit("tok", "x")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("handler never started")
	}
	done := make(chan queue.Stats, 1)
	go func() {
		q.Get(job.ID)
		q.List("tok")
		done <- q.Stats()
	}()
	select {
	case s := <-done:
		if s.Running != 1 {
			t.Errorf("Stats().Running = %d while one handler runs, want 1", s.Running)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stats/Get/List blocked while a handler was running")
	}
	select {
	case <-inHandler:
	case <-time.After(2 * time.Second):
		t.Fatal("Stats called from inside the handler blocked")
	}
}
