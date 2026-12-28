package queue

import (
	"context"
	"time"
)

// Status is the lifecycle state of a job.
type Status string

const (
	StatusQueued   Status = "queued"
	StatusRunning  Status = "running"
	StatusDone     Status = "done"
	StatusFailed   Status = "failed"
	StatusCanceled Status = "canceled"
)

// Final reports whether a job in this status will not change any more.
func (s Status) Final() bool {
	return s == StatusDone || s == StatusFailed || s == StatusCanceled
}

// Job is one unit of work. Token identifies the client that submitted it.
type Job struct {
	ID       string    `json:"id"`
	Token    string    `json:"-"`
	Payload  string    `json:"payload"`
	Status   Status    `json:"status"`
	Attempts int       `json:"attempts"`
	Error    string    `json:"error,omitempty"`
	Created  time.Time `json:"created"`
}

// Handler runs a job. The returned bytes are stored as the job's result.
type Handler func(ctx context.Context, j Job) ([]byte, error)

// Stats counts jobs by status.
type Stats struct {
	Queued   int `json:"queued"`
	Running  int `json:"running"`
	Done     int `json:"done"`
	Failed   int `json:"failed"`
	Canceled int `json:"canceled"`
}
