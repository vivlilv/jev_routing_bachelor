package queue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"

	"jobq/store"
)

var (
	ErrNotFound = errors.New("queue: job not found")
	ErrFinished = errors.New("queue: job already finished")
	ErrFull     = errors.New("queue: queue is full")
	ErrNoToken  = errors.New("queue: token is required")
)

// Cfg configures a Queue. Zero values select the defaults: one worker and room
// for 64 waiting jobs.
type Cfg struct {
	Workers   int
	QueueSize int
}

// Queue runs submitted jobs on a fixed pool of workers.
type Queue struct {
	cfg     Cfg
	clock   Clock
	store   *store.Store
	handler Handler
	reg     *Registry
	jobs    chan string
	wg      sync.WaitGroup
}

// New starts a queue and its workers. Results of successful jobs are written to st.
func New(cfg Cfg, clock Clock, st *store.Store, h Handler) *Queue {
	if cfg.Workers < 1 {
		cfg.Workers = 1
	}
	if cfg.QueueSize < 1 {
		cfg.QueueSize = 64
	}
	q := &Queue{
		cfg:     cfg,
		clock:   clock,
		store:   st,
		handler: h,
		reg:     NewRegistry(),
		jobs:    make(chan string, cfg.QueueSize),
	}
	for i := 0; i < cfg.Workers; i++ {
		q.wg.Add(1)
		go q.worker()
	}
	return q
}

// Submit adds a job owned by token and returns it in the queued state.
func (q *Queue) Submit(token, payload string) (Job, error) {
	if token == "" {
		return Job{}, ErrNoToken
	}
	j := Job{
		ID:      newID(),
		Token:   token,
		Payload: payload,
		Status:  StatusQueued,
		Created: q.clock.Now(),
	}
	q.reg.Add(j)
	select {
	case q.jobs <- j.ID:
		return j, nil
	default:
		q.reg.Remove(j.ID)
		return Job{}, ErrFull
	}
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

func (q *Queue) worker() {
	defer q.wg.Done()
	for id := range q.jobs {
		q.run(id)
	}
}

func (q *Queue) run(id string) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	job, ok := q.reg.Start(id, cancel)
	if !ok {
		return
	}
	data, err := q.handler(ctx, job)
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

func newID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
