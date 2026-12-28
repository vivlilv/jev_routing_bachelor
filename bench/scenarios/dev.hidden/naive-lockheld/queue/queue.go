package queue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math"
	"sync"
	"time"

	"jobq/store"
)

var (
	ErrNotFound = errors.New("queue: job not found")
	ErrFinished = errors.New("queue: job already finished")
	ErrFull     = errors.New("queue: queue is full")
	ErrNoToken  = errors.New("queue: token is required")
	ErrClosed   = errors.New("queue: shut down")
)

const idempotencyWindow = 24 * time.Hour

// Config configures a Queue. Zero values select the defaults: one worker, room
// for 64 waiting jobs and a single attempt per job.
type Config struct {
	Workers     int
	QueueSize   int
	MaxAttempts int
	BaseDelay   time.Duration
	MaxDelay    time.Duration
}

type submitOptions struct {
	key string
}

// SubmitOption changes how Submit treats a job.
type SubmitOption func(*submitOptions)

// WithIdempotencyKey makes Submit return the earlier job for the same token and key.
func WithIdempotencyKey(key string) SubmitOption {
	return func(o *submitOptions) { o.key = key }
}

type idemKey struct{ token, key string }

type idemEntry struct {
	id      string
	created time.Time
}

// Queue runs submitted jobs on a fixed pool of workers.
type Queue struct {
	cfg     Config
	clock   Clock
	store   *store.Store
	handler Handler
	reg     *Registry
	jobs    chan string
	wg      sync.WaitGroup

	base       context.Context
	baseCancel context.CancelFunc
	stop       chan struct{}

	mu     sync.Mutex
	closed bool
	idem   map[idemKey]idemEntry
}

// New starts a queue and its workers. Results of successful jobs are written to st.
func New(cfg Config, clock Clock, st *store.Store, h Handler) *Queue {
	if cfg.Workers < 1 {
		cfg.Workers = 1
	}
	if cfg.QueueSize < 1 {
		cfg.QueueSize = 64
	}
	if cfg.MaxAttempts < 1 {
		cfg.MaxAttempts = 1
	}
	q := &Queue{
		cfg:     cfg,
		clock:   clock,
		store:   st,
		handler: h,
		reg:     NewRegistry(),
		jobs:    make(chan string, cfg.QueueSize),
		stop:    make(chan struct{}),
		idem:    make(map[idemKey]idemEntry),
	}
	q.base, q.baseCancel = context.WithCancel(context.Background())
	for i := 0; i < cfg.Workers; i++ {
		q.wg.Add(1)
		go q.worker()
	}
	return q
}

// Submit adds a job owned by token and returns it in the queued state.
func (q *Queue) Submit(token, payload string, opts ...SubmitOption) (Job, error) {
	if token == "" {
		return Job{}, ErrNoToken
	}
	var o submitOptions
	for _, opt := range opts {
		opt(&o)
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return Job{}, ErrClosed
	}
	now := q.clock.Now()
	k := idemKey{token, o.key}
	if o.key != "" {
		if e, ok := q.idem[k]; ok && now.Sub(e.created) < idempotencyWindow {
			if j, ok := q.reg.Get(e.id); ok {
				return j, nil
			}
		}
	}
	j := Job{
		ID:      newID(),
		Token:   token,
		Payload: payload,
		Status:  StatusQueued,
		Created: now,
	}
	q.reg.Add(j)
	select {
	case q.jobs <- j.ID:
	default:
		q.reg.Remove(j.ID)
		return Job{}, ErrFull
	}
	if o.key != "" {
		q.idem[k] = idemEntry{id: j.ID, created: now}
	}
	return j, nil
}

// Get returns the job with the given id.
func (q *Queue) Get(id string) (Job, bool) {
	return q.reg.Get(id)
}

// List returns the jobs submitted with token, oldest first.
func (q *Queue) List(token string) []Job {
	return q.reg.List(token)
}

// Cancel stops a job owned by token. A queued job never runs; a running job has
// its context canceled.
func (q *Queue) Cancel(token, id string) error {
	return q.reg.Cancel(token, id)
}

// Stats counts all known jobs by status.
func (q *Queue) Stats() Stats {
	return q.reg.Counts()
}

// Shutdown stops accepting jobs and cancels the ones that have not started.
// Running jobs may finish; if ctx ends first their contexts are canceled.
// It returns once all workers have exited.
func (q *Queue) Shutdown(ctx context.Context) error {
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		close(q.stop)
		close(q.jobs)
		q.reg.CancelQueued()
	}
	q.mu.Unlock()

	done := make(chan struct{})
	go func() {
		q.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		q.baseCancel()
		return nil
	case <-ctx.Done():
		q.baseCancel()
		<-done
		return ctx.Err()
	}
}

func (q *Queue) worker() {
	defer q.wg.Done()
	for id := range q.jobs {
		q.run(id)
	}
}

func (q *Queue) run(id string) {
	ctx, cancel := context.WithCancel(q.base)
	defer cancel()
	job, ok := q.reg.Start(id, cancel)
	if !ok {
		return
	}
	var (
		data []byte
		err  error
	)
	for {
		q.reg.mu.Lock()
		data, err = q.handler(ctx, job)
		q.reg.mu.Unlock()
		if err == nil || ctx.Err() != nil || job.Attempts >= q.cfg.MaxAttempts {
			break
		}
		select {
		case <-q.clock.After(q.delay(job.Attempts)):
		case <-ctx.Done():
		case <-q.stop:
		}
		if ctx.Err() != nil || q.stopped() {
			break
		}
		job, _ = q.reg.Update(id, func(j *Job) { j.Attempts++ })
	}
	if err == nil {
		err = q.store.Put(job.ID, data)
	}
	q.reg.Update(job.ID, func(j *Job) {
		switch {
		case err == nil:
			j.Status = StatusDone
		case ctx.Err() != nil:
			j.Status = StatusCanceled
		default:
			j.Status = StatusFailed
			j.Error = err.Error()
		}
	})
}

func (q *Queue) stopped() bool {
	select {
	case <-q.stop:
		return true
	default:
		return false
	}
}

// delay returns the wait after failed attempt n: BaseDelay * 2^(n-1), capped at MaxDelay.
func (q *Queue) delay(n int) time.Duration {
	d := q.cfg.BaseDelay
	for i := 1; i < n; i++ {
		if q.cfg.MaxDelay > 0 && d >= q.cfg.MaxDelay {
			break
		}
		if d > math.MaxInt64/2 {
			d = math.MaxInt64
			break
		}
		d *= 2
	}
	if q.cfg.MaxDelay > 0 && d > q.cfg.MaxDelay {
		d = q.cfg.MaxDelay
	}
	return d
}

func newID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
