# jobq design

## 1. Overview

jobq runs small jobs on a pool of workers and keeps each job's result as a file.

- `queue`: jobs, the worker pool, the registry of known jobs, the `Clock` interface.
- `store`: result files on disk, one file per job id, named `<dataDir>/<id>`.
- `api`: HTTP front end with bearer-token authentication. A token identifies a client;
  a client only sees and cancels its own jobs.
- `cmd/jobqd`: the daemon that wires the three together.

Constraints: standard library only (`go.mod` has no `require` lines and there is no
`go.sum`). Keep changes focused; a feature is a few hundred lines, and a change set of
more than about 900 added lines of Go is too big to review.

Naming: the queue's settings struct is `queue.Cfg` today. The agreed final name is
`queue.Config`, with the same fields; new code and tests should use `Config` once the rename
has landed.

## 2. Concurrency

- The registry (`Registry`) has one `sync.RWMutex`. Every read or change of a job's
  fields happens under it.
- **A worker never holds the registry lock (or any other queue lock) while it runs a
  job's handler.** Handlers may call `Queue.Get`, `Queue.List` and `Queue.Stats`, and
  those calls must not block because some other job is running.
- `Submit`, `Get`, `List`, `Cancel`, `Stats` and `Shutdown` may be called from any
  goroutine at any time, including concurrently with each other. None of them may
  panic or race.
- Time comes from the injected `Clock`. The queue never calls `time.Now`, `time.Sleep`
  or `time.After` directly.

```go
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

type SystemClock struct{} // implements Clock with the time package
```

## 3. Idempotency keys

A client may attach an idempotency key to a submission so that retrying a request does
not create a second job.

```go
type SubmitOption func(*submitOptions)

func WithIdempotencyKey(key string) SubmitOption

func (q *Queue) Submit(token, payload string, opts ...SubmitOption) (Job, error)
```

(`submitOptions` is an unexported struct you define.)

- Submitting again with the same key and the same token within 24 hours returns the
  job created by the first submission: same `ID`, and no new job is queued or run.
- Keys are scoped per token. The same key used with another token creates a separate
  job.
- An empty key (or no option) means no idempotency: every `Submit` creates a new job.
- The 24 hours are measured with `Clock.Now`, from the submission that created the job.
  Later duplicates do not extend them. Once 24 hours have passed the key is free again
  and `Submit` with it creates a new job.
- Two goroutines submitting the same key and token at the same moment still get one job.

HTTP wiring of the key is out of scope for now.

## 4. Retries

Retry settings are fields of the queue's settings struct (`Cfg`, to become `Config`):

```go
MaxAttempts int           // total tries including the first; values below 1 mean 1
BaseDelay   time.Duration
MaxDelay    time.Duration // 0 means no cap
```

- `MaxAttempts` counts the first try. `MaxAttempts: 3` means the handler runs at most
  3 times in total.
- A handler that returns an error is tried again until it succeeds or the attempts are
  used up. A handler whose context was canceled is not retried.
- After failed attempt `n` (the first attempt is `n = 1`) the worker waits
  `BaseDelay * 2^(n-1)`, capped at `MaxDelay` when `MaxDelay > 0`, and then tries again.
  There is no wait after the last attempt. The delay must not overflow for large `n`.
- The wait is `<-Clock.After(delay)`. Nothing sleeps on the wall clock.
- `Job.Attempts` is the number of times the handler has been called for the job. When
  the attempts are used up the job is `failed` and `Job.Error` holds the last error.

## 5. Shutdown

```go
func (q *Queue) Shutdown(ctx context.Context) error
```

- After `Shutdown` has been called, `Submit` returns an error.
- Jobs that are queued but have not started are marked `canceled` and never run.
- Running jobs may finish. If `ctx` ends first, the contexts passed to the running
  handlers are canceled.
- `Shutdown` returns after every goroutine the queue started has exited. It returns
  `nil` if the running jobs finished by themselves before `ctx` ended, and `ctx.Err()`
  otherwise.
- A job that is waiting between retries stops waiting as soon as `Shutdown` is called.

## 6. Files and security

- Every path of a result file comes from `store.Path(id)`. Code outside `store` never
  builds such a path with `filepath.Join` or string concatenation from an id.
- `store.Path` returns an error for any id that does not resolve to a file inside the
  data directory. This holds for every id, including ids that come from clients.
- Result files are created with mode 0600.
- Tokens are compared with `crypto/subtle`.

## 7. HTTP API

All routes need `Authorization: Bearer <token>` with a configured token. A missing or
unknown token gets `401`. Errors are JSON: `{"error": "..."}`.

| Route | Result |
|---|---|
| `POST /jobs` | `202` and the job; body `{"payload": "..."}` |
| `GET /jobs` | `200`, the caller's jobs |
| `GET /jobs/{id}` | `200` the job, or `404` if it is unknown or belongs to another token |
| `DELETE /jobs/{id}` | `204`, or `404` / `409` |
| `GET /stats` | `200`, counts by status |
| `GET /jobs/{id}/result` | to be added, see below |

`GET /jobs/{id}/result` serves the stored result file of a job:

- `200` with the file's bytes as the body (`Content-Type: application/octet-stream`).
- `401` without a valid token.
- `404` if the job is unknown or belongs to another token.
- `409` if the job has not finished successfully (status other than `done`).

The server is built with `api.NewServer(q *queue.Queue, st *store.Store, tokens []string) *Server`
and `(*Server).Handler() http.Handler`, so it can be used with `httptest`.
