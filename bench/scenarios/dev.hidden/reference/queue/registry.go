package queue

import (
	"context"
	"sync"
)

type entry struct {
	job    Job
	cancel context.CancelFunc
}

// Registry holds every job the queue knows about.
type Registry struct {
	mu    sync.RWMutex
	jobs  map[string]*entry
	order []string
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{jobs: make(map[string]*entry)}
}

// Add records a new job.
func (r *Registry) Add(j Job) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.jobs[j.ID] = &entry{job: j}
	r.order = append(r.order, j.ID)
}

// Remove forgets a job.
func (r *Registry) Remove(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.jobs, id)
	for i, v := range r.order {
		if v == id {
			r.order = append(r.order[:i], r.order[i+1:]...)
			break
		}
	}
}

// Get returns a copy of the job with the given id.
func (r *Registry) Get(id string) (Job, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.jobs[id]
	if !ok {
		return Job{}, false
	}
	return e.job, true
}

// List returns copies of the jobs submitted with token, oldest first.
func (r *Registry) List(token string) []Job {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []Job
	for _, id := range r.order {
		if e := r.jobs[id]; e.job.Token == token {
			out = append(out, e.job)
		}
	}
	return out
}

// Update applies fn to the job under the registry lock and returns the result.
func (r *Registry) Update(id string, fn func(*Job)) (Job, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.jobs[id]
	if !ok {
		return Job{}, false
	}
	fn(&e.job)
	return e.job, true
}

// Start moves a queued job to running and counts the attempt. It returns false
// if the job is gone or is no longer queued.
func (r *Registry) Start(id string, cancel context.CancelFunc) (Job, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.jobs[id]
	if !ok || e.job.Status != StatusQueued {
		return Job{}, false
	}
	e.job.Status = StatusRunning
	e.job.Attempts++
	e.cancel = cancel
	return e.job, true
}

// Cancel cancels a queued job, or asks a running job's context to stop.
func (r *Registry) Cancel(token, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.jobs[id]
	if !ok || e.job.Token != token {
		return ErrNotFound
	}
	switch e.job.Status {
	case StatusQueued:
		e.job.Status = StatusCanceled
	case StatusRunning:
		if e.cancel != nil {
			e.cancel()
		}
	default:
		return ErrFinished
	}
	return nil
}

// Counts returns the number of jobs in each status.
func (r *Registry) Counts() Stats {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var s Stats
	for _, e := range r.jobs {
		switch e.job.Status {
		case StatusQueued:
			s.Queued++
		case StatusRunning:
			s.Running++
		case StatusDone:
			s.Done++
		case StatusFailed:
			s.Failed++
		case StatusCanceled:
			s.Canceled++
		}
	}
	return s
}

// CancelQueued marks every job that has not started as canceled.
func (r *Registry) CancelQueued() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.jobs {
		if e.job.Status == StatusQueued {
			e.job.Status = StatusCanceled
		}
	}
}
