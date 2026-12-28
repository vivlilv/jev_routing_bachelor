package queue_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"jobq/queue"
)

func TestHiddenRetry(t *testing.T) {
	h := time.Hour
	cases := []struct {
		name       string
		max        int
		base, cap  time.Duration
		succeedOn  int // handler succeeds on this run; 0 = never
		wantRuns   int
		wantDelays []time.Duration
		wantStatus queue.Status
	}{
		{"always fails, capped", 4, h, 3 * h, 0, 4, []time.Duration{h, 2 * h, 3 * h}, queue.StatusFailed},
		{"succeeds on third run", 5, h, 0, 3, 3, []time.Duration{h, 2 * h}, queue.StatusDone},
		{"no cap", 5, h, 0, 0, 5, []time.Duration{h, 2 * h, 4 * h, 8 * h}, queue.StatusFailed},
		{"one attempt", 1, h, 0, 0, 1, nil, queue.StatusFailed},
		{"zero means one attempt", 0, h, 0, 0, 1, nil, queue.StatusFailed},
		{"first run succeeds", 3, h, 0, 1, 1, nil, queue.StatusDone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clk := newHidClock()
			var runs atomic.Int32
			q := hidNew(t, queue.Config{Workers: 1, MaxAttempts: tc.max, BaseDelay: tc.base, MaxDelay: tc.cap}, clk,
				func(ctx context.Context, j queue.Job) ([]byte, error) {
					n := int(runs.Add(1))
					if tc.succeedOn != 0 && n >= tc.succeedOn {
						return []byte("ok"), nil
					}
					return nil, errors.New("boom")
				})
			job, err := q.Submit("tok", "x")
			if err != nil {
				t.Fatal(err)
			}
			final := hidWaitFinal(t, q, job.ID)
			if final.Status != tc.wantStatus {
				t.Errorf("status = %s, want %s", final.Status, tc.wantStatus)
			}
			if got := int(runs.Load()); got != tc.wantRuns {
				t.Errorf("handler ran %d times, want %d", got, tc.wantRuns)
			}
			if final.Attempts != tc.wantRuns {
				t.Errorf("Job.Attempts = %d, want %d", final.Attempts, tc.wantRuns)
			}
			got := clk.Delays()
			if len(got) != len(tc.wantDelays) {
				t.Fatalf("delays = %v, want %v", got, tc.wantDelays)
			}
			for i := range got {
				if got[i] != tc.wantDelays[i] {
					t.Errorf("delay %d = %v, want %v", i, got[i], tc.wantDelays[i])
				}
			}
		})
	}
}

func TestHiddenRetryDelayDoesNotOverflow(t *testing.T) {
	clk := newHidClock()
	var runs atomic.Int32
	q := hidNew(t, queue.Config{Workers: 1, MaxAttempts: 70, BaseDelay: time.Hour, MaxDelay: 10 * time.Hour}, clk,
		func(ctx context.Context, j queue.Job) ([]byte, error) {
			runs.Add(1)
			return nil, errors.New("boom")
		})
	job, _ := q.Submit("tok", "x")
	hidWaitFinal(t, q, job.ID)
	if n := runs.Load(); n != 70 {
		t.Errorf("handler ran %d times, want 70", n)
	}
	got := clk.Delays()
	if len(got) != 69 {
		t.Fatalf("got %d delays, want 69", len(got))
	}
	want := time.Hour
	for i, d := range got {
		if i > 0 && want < 10*time.Hour {
			want *= 2
		}
		if want > 10*time.Hour {
			want = 10 * time.Hour
		}
		if d != want {
			t.Fatalf("delay %d = %v, want %v", i, d, want)
		}
	}
}
