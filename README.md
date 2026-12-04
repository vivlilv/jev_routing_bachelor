# Decisions — routing proxy

Each decision below is enforced by a test in `proxy_test.go` (named in brackets),
so breaking one fails `go test`.

(authors note)
These decisions show how i thought at the moment, not that they can't be changed later on.

## 2026-12-03 — Two routing modes, selected with `-mode`

`go run . -mode=sticky` or `go run . -mode=adaptive` (default: adaptive).
One proxy binary, one flag, so the thesis compares the modes with everything else
identical.

### Sticky routing

JEV classifies **once per session**, on the first request the proxy sees for that
session. Every later request in the session goes to the same model, including new
tasks the user types.
[`TestRouting/sticky/sticky ignores a new user task`]

**Why:** this is the baseline: "pick a model at the start and keep it", the way
people use a coding agent today.

### Adaptive routing

JEV classifies **on every new user task**: a request where the last message has
`role: "user"`. A new task can be routed to a different model than the previous one.
[`TestRouting/adaptive/adaptive reclassifies a new user task`]

**Why:** the thesis question: does choosing per task save money and tokens without
losing quality?

### A task is the user's message, not a request

One user task causes several requests to OpenRouter: Pi runs tools between model
replies and sends the updated conversation back each time. A request whose last
message is `role: "tool"` is the agent continuing its task, so in **both** modes
it reuses the session's stored model and JEV is not called.
[`TestRouting/*/tool turn reuses the stored model`]

So adaptive means **one model per task**, not one model per request. The thesis
should say "per user turn", not "per request".

**Why:** switching models in the middle of a tool loop would hand a half-done
task to a model that didn't plan it, and would pay JEV on every tool call.

**Future version:** route inside the task too: send cheap, mechanical tool turns
(reading files, small edits) to a cheaper model and keep the planning model for
the user turns. Not in this version; it needs a way to tell which tool turns are
cheap.

### What JEV sees

JEV gets only the text of the newest user message, never the whole conversation.
[`TestClassifierGetsNewestUserMessage`] OpenRouter gets the full request body
unchanged except for `model`. [`TestPassthrough`]

If the proxy sees a session for the first time mid tool loop (e.g. after a proxy
restart), it walks back to the last user message and classifies that.
[`TestUnknownSessionMidToolLoop`]

## Open problem — JEV classifies without context (still thinking through it)

**This is the biggest issue right now.** It mainly affects adaptive routing.

JEV only sees the newest user message. Short follow-ups that depend on earlier
turns get under-classified:

```
task 1  user: "plan in every detail a messaging app like Telegram, but secure, ..."
        JEV sees the full plan request          → complex → strong model   ✓
task 2  user: "build it"
        JEV sees only "build it"                → easy/mid → cheap model   ✗
        (the actual work is the hardest part of the whole session)
```

So adaptive mode can send the most expensive work to the weakest model. That would
make adaptive look worse than it really is (lower quality) or better than it really
is (cheaper), and either way the thesis numbers would be skewed.

Sticky mode is less affected, because it classifies only the first message. It has
the opposite problem: a session that starts with "hi" stays on the cheap model.

**Giving JEV the whole history on every classification isn't a clean fix either.**
Long sessions make every JEV call bigger, slower and more expensive, and a long
history may drown out the new message JEV is supposed to judge.

Directions to think through (no decision yet):

- give JEV the new message plus a small amount of context, e.g. the previous user
  task, or the last N messages
- carry the previous task's tier forward and pass it to JEV as a hint
- ask JEV a second question: "is this a continuation of the previous task?" If yes,
  reuse the previous model.

## 2026-12-03 — Sessions are identified by Pi's `X-Session-Id` header

Pi sends it when `~/.pi/agent/models.json` has, on the provider:

```json
"compat": { "sendSessionAffinityHeaders": true, "sessionAffinityFormat": "openrouter" }
```

A request without it gets **400** instead of being routed anyway.
[`TestRejectsBadRequests/missing session id`]

**Why:** a request routed without a session would be silently missing from the
per-session numbers. A loud failure is better than corrupted thesis data.

**Known limitation:** the session → model map lives in memory. Restarting the
proxy forgets it, so a resumed sticky session gets classified again.

## 2026-12-03 — Concurrency

Several Pi sessions can talk to the proxy at once, and `net/http` runs each request
in its own goroutine. The session map is guarded by a `sync.RWMutex` (`session.go`).
The lock is held only for the map read/write, never during the JEV or OpenRouter
call, so one slow session doesn't block the others.
[`TestConcurrentSessions`: 2 sessions × 20 parallel requests, run with `go test -race`]

**Accepted race:** if one session sends two *first* requests at the same moment,
both may call JEV and the last write wins. Pi sends one request at a time per
session, so this doesn't happen in practice.

## 2026-12-03 — Failures don't cost money or corrupt state

- Bad requests (wrong method, no session ID, no auth, broken JSON, no user message)
  are rejected **before** JEV or OpenRouter is called. [`TestRejectsBadRequests`]
- The auth check runs before classification, so a request without auth never
  costs a JEV call.
- If JEV fails: 502, and nothing is stored, so the next request in the session
  retries classification. [`TestClassifierFailureIsNotStored`]
- If OpenRouter is unreachable: 502. [`TestUpstreamUnreachable`]

## 2026-12-03 — Dependency injection for the outside world

The `proxy` struct holds `classify` (JEV), `upstream` (the OpenRouter URL) and
`client` (the HTTP client). `main` wires the real ones; tests use a fake JEV and an
`httptest` server in place of OpenRouter.

**Why:** the handler can be tested without API keys, network or cost.

## Next — Cost accounting per session and per task (from `ideas.md`)

**Goal:** sum cost, tokens and models used per session and per task, for both
modes: the thesis's actual numbers.

**Plan:**

```
sessionID ─┬─ task 1 ─┬─ generationID (model, tokens, cost)
           │          └─ generationID ...
           └─ task 2 ─── generationID ...
```

- **sessionID:** from `X-Session-Id` (already have it).
- **taskID:** doesn't exist yet. The proxy creates one per session and increments
  it whenever the last message is `role: "user"`, which is the same rule adaptive
  routing already uses, so "task" means the same thing in routing and in costs.
- **generationID:** OpenRouter's ID for each request it answers. The handler
  already has a placeholder comment for reading it from the response.
  To verify before building: which response field or header carries it for
  streaming responses, and which OpenRouter endpoint returns cost and tokens for
  a generation ID.
- Write one line per request (e.g. JSONL or CSV:
  `time, mode, session, task, generationID, model, jevTier, jevConfidence`).
  Look up cost by generation ID afterwards and sum it per task and per session.

**Why log and look up later instead of computing cost in the proxy:** the proxy
stays a thin pass-through, and the raw log can be re-analysed when the thesis
questions change.
