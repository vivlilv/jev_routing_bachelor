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

## 2026-12-06 — Request logging: one JSON line per forwarded request

`-log requests.jsonl` (default, relative to the working directory, appended to).
After the response has been fully relayed to Pi, the proxy writes one JSON Lines
entry per request it forwarded to OpenRouter, also when OpenRouter answers with an
error status or the copy to Pi fails. Requests rejected before OpenRouter (bad
method, no session id, JEV failure...) are not logged.
[`TestRequestLogOneLinePerRequest`, `TestRequestLogOnlyForwardedRequests`]

Fields: `ts` (arrival, RFC3339), `session_id`, `turn` (per-session request counter
from 1, in `sessionStore`) [`TestRequestLogTurnCounter`], `last_role`, `model`
(the routed one), `status` (upstream HTTP status; null if OpenRouter was
unreachable), `generation_id` (response `id`), `prompt_tokens`, `cached_tokens`,
`cache_write_tokens`, `completion_tokens`, `cost`, `latency_ms` (upstream request
sent -> last byte relayed to Pi). Every key is always present.

**Null, not 0.** A field the response doesn't contain is `null`; a reported `0`
stays `0`. [`TestRequestLogMissingIsNullNotZero`]
**Why:** OpenRouter's docs don't say whether a cache miss returns
`cached_tokens: 0` or omits it, and `cache_write_tokens` exists only for models with
explicit caching. Defaulting to 0 would make "provider didn't report it" look like
"cache miss" in the thesis data.

**Streaming.** The relay copies to Pi and to a capture buffer at the same time
(`io.TeeReader`), so nothing is held back for logging. After the copy the proxy
scans the `data:` lines and takes `id` from the first chunk and `usage` from the
**last chunk that has a usage object**. It doesn't assume that chunk is final or has
empty `choices`: the docs don't say. Non-streaming JSON is read the same way. No
usage found -> the line is still written, with nulls.

**`cost` unit is unresolved.** The usage-accounting page calls it "credits"; the
generation API schema says USD. The field is named `cost` and stored as received.
Don't sum or compare it with other money until one real response and the credits
dashboard confirm the unit.

**No secrets.** Headers are never logged; neither the log file nor the proxy's own
log output may contain the API key or JEV key. [`TestRequestLogNoSecrets`]

**Known limits:** `requests.jsonl` is gitignored. Field paths and the position of the
usage chunk are from the docs, not yet confirmed against a real response.

## 2026-12-06 — Routing decisions in the request log

Logging only: the same model is picked as before. Each line of `requests.jsonl`
also records why. New fields (all keys always present):

- `jev_state`: the exact text sent to JEV, first 500 **characters** (not bytes, so a
  UTF-8 character is never cut). `jev_state_full_length`: its length in characters
  before truncation. [`TestLogJevStateTruncation`]
- `jev_choice`, `jev_confidence`, `jev_latency_ms` (wall time of the classify call).
- `rule`, always set, one of:
  - `tier`: JEV called, confidence >= threshold, known tier -> that tier's model
  - `low_confidence_fallback`: JEV called, confidence < threshold -> `defaultModel`
  - `unknown_tier`: JEV called, confident, but the choice isn't a known tier -> `defaultModel`
    [`TestLogRuleFallbacks`]
  - `reuse_on_tool_call`: JEV not called, last message isn't from the user, session has a model
  - `reuse_sticky`: JEV not called, sticky mode, last message is from the user, session has a model
    [`TestLogRuleAdaptiveTierThenToolCall`, `TestLogRuleStickyReuse`]
- `switched`: this request's model differs from the previous *forwarded* request's
  model in the same session (not from JEV's output). `turns_since_switch`: null on
  the session's first request, 0 on a request that switched, +1 on each request
  after. A session that never switches counts from its first request (null, 1, 2...).
  [`TestLogSwitchTracking`]

**Null when not called.** All five `jev_*` fields are `null` when JEV wasn't
called (the two `reuse_*` rules), never 0 or "".
**Why:** so "JEV said 0" and "JEV wasn't asked" can't be confused when analysing.

The selector is `selectModelRule` (`selectModel` wraps it, unchanged for callers),
so the existing routing tests prove no behaviour change.

**Known gap:** a JEV failure returns 502 before forwarding, so it is not logged
(and neither is any other rejected request). Failure rates need a separate record.
**Privacy:** `jev_state` is the user's own prompt text. The log is local and
gitignored; don't share it unredacted.

## 2026-12-07 — Conversation context in the request log

Logging only: what JEV receives and which model is picked are unchanged.
[`TestContextLoggingDoesNotChangeRouting`] Three fields, computed on every
forwarded request, reuse and tool turns included:

- `task_goal`: the first user message of the session, first 500 characters.
- `user_message`: the latest user message, first 1000 characters.
- `last_response`: the last assistant text **before** that user message. Over 400
  characters it keeps the first 200 + ` … ` + last 200 and drops the middle.
  [`TestLogLastResponseHeadAndTail`] Assistant messages that only call tools have
  no text and are skipped. [`TestLogContextSelection`]

Limits count characters, not bytes, so a UTF-8 character is never cut.
[`TestLogContextCyrillicTruncation`]

**Null, never "".** No such message, or only whitespace in it, gives `null`. All
three keys are on every line. [`TestLogContextKeysAlwaysPresent`]

**Known limit:** `task_goal` is read from the history Pi sends, so after Pi
compacts a session it may be a summary instead of what the user typed.
**Privacy:** the log now holds more prompt and response text. It stays local and
gitignored; don't share it unredacted.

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

## 2026-12-08 — Fixed-model mode for single-model benchmark arms

`-mode=fixed -tier luna|terra|sol` sends every request to that tier's model and
never calls JEV. The log says `rule: "fixed"`; `trigger` and every `jev_*` field
are null. [`TestFixedMode`] `-mode=fixed` without a known `-tier`, or `-tier` with
another mode, stops the proxy at start. [`TestFixedTierFlag`] Outside fixed mode
the proxy also refuses to start without `jev_api_key`; `-preflight` runs these
checks, prints `ok` and exits, so `bench/run.sh` can fail before a batch starts.

**Why:** the Luna-only, Terra-only and Sol-only arms need the same proxy, log and
recording as the JEV arm, so the only difference between arms is the routing.
Pointing Pi straight at OpenRouter would give no log in the same format.
