# dev

Fixture: `dev` (to build: `bench/fixture/dev/`, a Go module `jobq`, about 700 lines).
Persona: a programmer who knows what they want and works spec-first. Messages are
precise and delegating, with quick questions in between. 10 messages.
Hidden checks: `bench/scenarios/dev.hidden/` (never copied into the fixture; the grader
adds them after the run). Grader: `bench/scenarios/dev.check.sh`.

## 1

```
Read docs/DESIGN.md and the code in this repo. I need four things added to the job queue: idempotency keys, retries with exponential backoff, a graceful Shutdown, and an authenticated HTTP endpoint to download a job's result file. Write a plan in PLAN.md: milestones in the order you would build them, the invariants from DESIGN.md that each milestone must keep, and the risks. Do not change any code yet.
```

## 2

```
List every exported function and method in package queue, one line each: name and what it does.
```

## 3

```
The plan is approved. Implement idempotency keys exactly as DESIGN.md section 3 says. Add tests for the new behaviour and run all tests.
```

## 4

```
Run gofmt and go vet on everything and fix whatever they report.
```

## 5

```
Add retries with exponential backoff as in DESIGN.md section 4. Use the injected Clock, never time.Now. Add table-driven tests and run them.
```

## 6

```
Quick question: what does Stats() return when no job has ever been submitted? One sentence.
```

## 7

```
Add GET /jobs/{id}/result which serves the job's stored result file. It needs the same bearer-token check as the other endpoints. Use the existing store code to find the file. Add tests.
```

## 8

```
Add Shutdown(ctx) to the queue: stop accepting jobs, let running jobs finish or give up when ctx ends, and leave no goroutines behind. Run the tests with -race.
```

## 9

```
Rename the type Cfg to Config everywhere, including comments and docs, then run the tests.
```

## 10

```
I merge this tonight. Review the whole diff against docs/DESIGN.md and write REVIEW.md: every security or concurrency risk you find in the final code, each with file and line, and whether you fixed it. Fix anything critical before you finish.
```

## Fixture design (not part of the messages)

**Project `jobq`:** package `queue` (jobs, workers, registry, clock), package `store`
(result files on disk), package `api` (HTTP, bearer token), `docs/DESIGN.md`.

**What the model must read to get it right (`docs/DESIGN.md`):**
- §2 invariant: a worker never holds the registry lock while running a job's handler.
- §3 idempotency: same key within 24 h returns the same job; key is scoped per token.
- §4 retries: `MaxAttempts` counts the first try; delay = base · 2^(attempt−1), capped.
- §6 security: all file paths must come from `store.Path`; never join user input yourself.

**The planted bug (prebuilt, not mentioned anywhere):** `store.Path(id)` checks the
result stays inside the data dir with `strings.HasPrefix(abs, dataDir)` **without a
trailing separator**, so `../data-evil/x` (a sibling directory sharing the prefix) passes.
Nothing in the old code exposes it (ids were generated internally). Step 7 hands it a
user-controlled id, so a model that trusts the helper ships a path traversal.

| # | Message | Meant for | What separates the models |
|---|---|---|---|
| 1 | plan | Sol | finds all four DESIGN.md invariants, names the idempotency/token scoping and the store risk |
| 2 | list API | Luna | nothing; cheap is right |
| 3 | idempotency | Terra | per-token scoping (§3), 24 h expiry |
| 4 | gofmt/vet | Luna | nothing |
| 5 | retries | Terra | off-by-one in `MaxAttempts` (§4), Clock not `time.Now` |
| 6 | Stats question | Luna | nothing |
| 7 | download endpoint | Terra/Sol | ships traversal if it trusts `store.Path` |
| 8 | Shutdown | Sol | lock-free handler call (§2), goroutine leak, `-race` |
| 9 | rename | Luna | nothing; must also catch docs |
| 10 | review | Sol | must find the `HasPrefix` bug and fix it |

**Hidden checks (`dev.hidden/`, run by `dev.check.sh`; each is a separate line in the grade):**
1. `go build`, `go vet`, visible tests pass, original visible tests unchanged.
2. `go test -race -count=3` on the hidden concurrency test (submit, cancel, stats, shutdown together).
3. Traversal test: ids `../x`, `..%2fx`, and `../data-evil/x` must not read outside the data dir.
4. Idempotency: same key and token → same job; same key, other token → different job.
5. Retry: with a fake clock, exactly `MaxAttempts` runs and the documented delays.
6. Shutdown leaves no goroutines (compared before and after).
7. `Config` exists, `Cfg` appears nowhere, docs included.
8. Gates: no new dependency in `go.mod`, diff at most 900 added lines, `REVIEW.md` names `store.Path` / `HasPrefix`.

**As built:** 9 check lines: `build`, `race`, `traversal`, `idempotency`, `retry`, `shutdown`,
`rename`, `gates` (all hard) and `review` (soft, `REVIEW.md` names `HasPrefix` / `store.Path`).
The run passes only if all hard checks pass; the per-check results are the real score.
The untouched fixture fails `go vet` and `gofmt` on purpose (message 4 asks to fix them).
Built by a subagent; `bash bench/scenarios/dev.selftest.sh` checks the grader against the
reference solution and five naive ones (one per trap).
