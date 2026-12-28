# Decisions log: history, not the plan

> **This file is history.** It records what was decided, when and why, including
> decisions that were later replaced. **The current design is `PROJECT.md`.** Read this
> file only to understand *why* something is the way it is, or how it got there.
> Never act on an entry whose status is not **Current**.

Rules for this file:

- Append only, oldest first. Never delete an entry; when a decision changes, add a new
  entry and set the old one's status to `Replaced by D-xx` (or `Partly replaced`).
- Each entry: status, the decision, **why**, and the evidence (tests, runs, data).
- Test names in brackets are as they were at the time; some were renamed later.
- Author's note: these decisions show how I thought at the moment, not that they can't
  change later.

| ID | Date | Decision | Status |
|---|---|---|---|
| D-01 | 2026-12-03 | Routing modes, selected with `-mode` | Partly replaced |
| D-02 | 2026-12-03 | One model per task; tool turns reuse it | Replaced by D-15 |
| D-03 | 2026-12-03 | JEV sees only the newest user message | Replaced by D-15, D-17 |
| D-04 | 2026-12-03 | Sessions identified by `X-Session-Id` | Current |
| D-05 | 2026-12-03 | Concurrency: one lock, never held during calls | Current |
| D-06 | 2026-12-03 | Failures don't cost money or corrupt state | Partly replaced by D-15 |
| D-07 | 2026-12-03 | Dependency injection for the outside world | Current |
| D-08 | 2026-12-06 | Request log: one JSON line per forwarded request; null, never 0 | Current |
| D-09 | 2026-12-06 | Routing decisions in the request log | Partly replaced |
| D-10 | 2026-12-07 | Conversation context in the request log | Current |
| D-11 | 2026-12-07 | JEV runs on triggers (plan) | Replaced by D-15 |
| D-12 | 2026-12-07 | Cost accounting per session and per task (plan) | Partly covered; per-task sums not built |
| D-13 | 2026-12-07 | Recording request bodies for replay | Current |
| D-14 | 2026-12-08 | Final architecture and scope | Current, partly replaced |
| D-15 | 2026-12-08 | JEV question, dossier, triggers, rule table | Current, partly replaced |
| D-16 | 2026-12-08 | Choices made while coding v1 | Current, partly replaced |
| D-17 | 2026-12-08 | Two judges; tool errors never up; unsure stays; minimal harness | Current |
| D-18 | 2026-12-08 | Unattended benchmark; fixed-model mode | Current, serial-only runner replaced by D-24 |
| D-19 | 2026-12-09 | New follow / build / think wording | Current |
| D-20 | 2026-12-09 | Simple-rule arm as small future work; latency secondary | Current |

| D-23 | 2026-12-14 | Forward the Pi session header to OpenRouter in all modes | Current |
| D-24 | 2026-12-14 | Opt-in parallel benchmark jobs | Current |
| D-25 | 2026-12-14 | Shared benchmark output cap and temporary credit retries | Current |
| D-26 | 2026-12-14 | Benchmark progress and optional request cap | Current |
| D-27 | 2026-12-14 | Live terminal benchmark dashboard | Current |

---

## D-01 · 2026-12-03 · Routing modes, selected with `-mode`

**Status:** Partly replaced. Sticky and adaptive still exist; adaptive's rules are now
D-15/D-17; `fixed` was added in D-18.

`go run . -mode=sticky` or `-mode=adaptive` (default: adaptive). One binary, one flag, so
the modes are compared with everything else identical.

- **Sticky:** JEV classifies once per session, on the first request; every later request
  goes to the same model, new user tasks included.
  [`TestRouting/sticky/sticky ignores a new user task`]
  **Why:** the baseline "pick a model at the start and keep it", as people use agents today.
- **Adaptive:** JEV classifies on every new user task (last message `role: "user"`).
  [`TestRouting/adaptive/adaptive reclassifies a new user task`]
  **Why:** the thesis question: does choosing per task save money without losing quality?

## D-02 · 2026-12-03 · One model per task; tool turns reuse it

**Status:** Replaced by D-15 (a tool error and the lease can now ask JEV inside the tool loop).

A request whose last message is `role: "tool"` continues the task, so in both modes it
reuses the session's model and JEV is not called. Adaptive means one model per *user
turn*, not per request. [`TestRouting/*/tool turn reuses the stored model`]
**Why:** switching mid tool loop hands a half-done task to a model that didn't plan it,
and would pay JEV on every tool call.
Future version noted then: route cheap, mechanical tool turns to a cheaper model.

## D-03 · 2026-12-03 · JEV sees only the newest user message

**Status:** Replaced by D-15 (dossier) and D-17 (two judges).

JEV got only the text of the newest user message; OpenRouter gets the full body, only
`model` changed. [`TestClassifierGetsNewestUserMessage`, `TestPassthrough`] A session first
seen mid tool loop is classified from the last user message. [`TestUnknownSessionMidToolLoop`]

**Open problem recorded then:** short follow-ups ("build it") are under-classified because
JEV has no context, so adaptive could send the hardest work to the weakest model. Giving
JEV the whole history isn't clean either (bigger, slower, drowns the new message).
Directions considered: a little context, carrying the previous tier, or a "continuation?"
question. Resolved by the dossier (D-15) and the two judges (D-17).

## D-04 · 2026-12-03 · Sessions identified by Pi's `X-Session-Id` header

**Status:** Current.

Pi sends it when the provider in `~/.pi/agent/models.json` has
`"compat": { "sendSessionAffinityHeaders": true, "sessionAffinityFormat": "openrouter" }`.
A request without it gets **400**. [`TestRejectsBadRequests/missing session id`]
**Why:** a request routed without a session would be silently missing from the
per-session numbers; a loud failure beats corrupted thesis data.
**Known limit:** the session map lives in memory; a proxy restart forgets it (and makes a
benchmark run invalid).

## D-05 · 2026-12-03 · Concurrency

**Status:** Current.

`net/http` runs each request in its own goroutine. The session map is guarded by a
`sync.RWMutex` (`session.go`), held only for the map read/write, never during the JEV or
OpenRouter call. [`TestConcurrentSessions`, with `go test -race`]
**Accepted race:** two simultaneous *first* requests of one session may both call JEV; Pi
sends one request at a time per session, so this doesn't happen in practice.

## D-06 · 2026-12-03 · Failures don't cost money or corrupt state

**Status:** Partly replaced by D-15: a JEV failure no longer returns 502; the request is
forwarded using the "unsure" rule.

- Bad requests (wrong method, no session id, no auth, broken JSON, no user message) are
  rejected **before** JEV or OpenRouter is called. [`TestRejectsBadRequests`]
- The auth check runs before classification, so a request without auth never costs a JEV call.
- *(replaced)* JEV fails → 502, nothing stored. [`TestClassifierFailureIsNotStored`]
- OpenRouter unreachable → 502. [`TestUpstreamUnreachable`]

## D-07 · 2026-12-03 · Dependency injection for the outside world

**Status:** Current.

The `proxy` struct holds `classify` (JEV), `upstream` (OpenRouter URL) and `client`;
`main` wires the real ones, tests use a fake JEV and an `httptest` server.
**Why:** the handler can be tested without API keys, network or cost.

## D-08 · 2026-12-06 · Request log: one JSON line per forwarded request

**Status:** Current.

`-log requests.jsonl` (appended). One line per request forwarded to OpenRouter, written
after the response is relayed, also on an error status. Rejected requests are not logged.
[`TestRequestLogOneLinePerRequest`, `TestRequestLogOnlyForwardedRequests`]
Fields: `ts`, `session_id`, `turn` (per session from 1) [`TestRequestLogTurnCounter`],
`last_role`, `model` (the routed one), `status`, `generation_id`, `prompt_tokens`,
`cached_tokens`, `cache_write_tokens`, `completion_tokens`, `cost`, `latency_ms`. Every key
always present.

- **Null, not 0.** A field the response doesn't contain is `null`; a reported 0 stays 0.
  [`TestRequestLogMissingIsNullNotZero`]
  **Why:** otherwise "provider didn't report it" looks like "cache miss" in the thesis data.
- **Streaming:** `io.TeeReader` copies to Pi and a capture buffer at once; `id` from the
  first chunk, `usage` from the last chunk that has one. No usage → line still written,
  with nulls.
- **`cost` unit unresolved:** docs say "credits" in one place and USD in another; stored as
  received.
- **No secrets:** headers are never logged. [`TestRequestLogNoSecrets`]
- `requests.jsonl` is gitignored.

## D-09 · 2026-12-06 · Routing decisions in the request log

**Status:** Partly replaced. Still current: `jev_choice`, `jev_confidence`, `jev_latency_ms`,
`switched`, `turns_since_switch`, null when JEV wasn't called. Replaced: the rule values
(now the rule table, D-15/D-17) and the 500-character cut of `jev_state` (whole dossier, D-16).
The "JEV failure is not logged" gap is gone, because failures are now forwarded (D-15).

Logging only, no behaviour change. Fields: `jev_state` (first 500 characters) and
`jev_state_full_length` [`TestLogJevStateTruncation`]; `jev_choice`, `jev_confidence`,
`jev_latency_ms`; `rule`, then one of `tier`, `low_confidence_fallback`, `unknown_tier`,
`reuse_on_tool_call`, `reuse_sticky` [`TestLogRuleFallbacks`,
`TestLogRuleAdaptiveTierThenToolCall`, `TestLogRuleStickyReuse`]; `switched` (model differs
from the previous forwarded request) and `turns_since_switch` (null on the first request,
0 on a switch) [`TestLogSwitchTracking`].
**Why null when not called:** "JEV said 0" and "JEV wasn't asked" must not be confused.
**Privacy:** `jev_state` is the user's prompt text; the log stays local.

## D-10 · 2026-12-07 · Conversation context in the request log

**Status:** Current.

Logging only. [`TestContextLoggingDoesNotChangeRouting`] On every forwarded request:
`task_goal` (first user message of the session, 500 chars), `user_message` (latest user
message, 1000 chars), `last_response` (last assistant text before that user message; over
400 chars: first 200 + ` … ` + last 200). [`TestLogLastResponseHeadAndTail`,
`TestLogContextSelection`] Limits count characters, not bytes.
[`TestLogContextCyrillicTruncation`] Null, never "". [`TestLogContextKeysAlwaysPresent`]
**Known limit:** after Pi compacts a session, `task_goal` may be a summary.

## D-11 · 2026-12-07 · JEV runs on triggers (plan)

**Status:** Replaced by D-15 (triggers: user message, any tool error, lease).

Plan then: JEV should run on triggers, not on every tool call. Scenario: a strong model
plans, then ~5–10 tool calls implement it on a cheap model. Triggers: a tool call fails
**2 times in a row**, or a new user request after the tool loop. JEV would get the task
goal and the start and end of the last response, to tell when a plan or task is done.

## D-12 · 2026-12-07 · Cost accounting per session and per task (plan)

**Status:** Partly covered. Per-request cost and tokens are logged (D-08) and summed per
run by `bench/summarize` (D-18). A per-*task* id and per-task sums were never built.

Plan: `sessionID → taskID → generationID`; a task id increments on each user message (same
rule as adaptive routing); log one line per request and look up cost by generation id later.
**Why log and look up later:** the proxy stays a thin pass-through, and raw logs can be
re-analysed when the questions change.

## D-13 · 2026-12-07 · Recording request bodies for benchmark replay

**Status:** Current.

`-record <dir>` (off by default) saves the body Pi sent, before `model` is rewritten, as
`<dir>/<session_id>/<turn>.json`. No headers; routing unchanged.
[`TestRecordRequestBodies`, `TestRecordUpstreamUnreachable`] Unsafe session ids aren't
recorded; files are never overwritten. [`TestRecorderRefusesUnsafeWrites`]
**Why:** live runs are non-deterministic, so JEV configs are compared by replaying one
recorded run. **Privacy:** recordings are the full conversation; keep them in `bench/data/`.

## D-14 · 2026-12-08 · Final architecture and scope

**Status:** Current, partly replaced: the unsure rule (D-17) and the lease unit (D-15).

- Tiers Luna, Terra, Sol; **Terra is the baseline and the default.**
  **Why:** a middle default limits the damage of a wrong first guess in both directions.
- *(replaced by D-17)* Unsure or failed JEV stays on Terra/Sol; on Luna goes to Terra at
  mid effort; no model yet → Terra.
  **Why then:** both logs showed the old fallback (`defaultModel`) causing switches that
  threw away the cache.
- JEV is asked again on a new user task, a tool error, or after 8 tool calls *(the lease
  became "N rounds" in D-15)*.
  **Why:** switching less keeps caches warm.
- Reasoning effort is set by code rules and benchmarked as its own arm, not asked of JEV.
  **Why:** keeps "change effort" vs "change model" a clean comparison.
- Sub-agents and Pi context tricks are out of scope.
  **Why:** other ways to save money; they would blur the routing question.
- An escalation scenario is part of the benchmark.
  **Why:** without it the benchmark only tests switching down, so it can only show savings.
- Quality is measured by graded live runs; the replay bench is only for tuning.
  **Why:** replay assumes every model writes the same output.
- Single-model arms run once per scenario; JEV routing runs 3 times, median.
  **Why:** saves money; the main variation is in JEV routing.
- `session_id` passthrough to OpenRouter (AI suggestion I accepted) to keep caches warm.

## D-15 · 2026-12-08 · JEV question, dossier, triggers, rule table (design session)

**Status:** Current, partly replaced: the descriptions (D-19) and the unsure / tool-error
rows of the rule table (D-17). Replaced D-11 and the "after 8 tool calls" lease of D-14.

- **JEV judges the next piece of work, not the whole task.**
  **Why:** the whole task stays "complex" start to end, so "plan strong, implement cheap"
  could never happen.
- **Labels `follow` / `build` / `think`** (were `easy` / `mid` / `complex`), with
  descriptions *(replaced by D-19)*: follow = next step decided (follow a plan, small or
  repetitive edit, run a command, read files); build = normal coding, how takes some
  thought; think = what or why unclear (plan or design, unknown cause, review, trade-offs,
  failed approach).
  **Why:** "difficulty" is fuzzy; label names that aren't model names survive a model swap.
- **Descriptions are neutral; all leaning lives in code.**
  **Why:** bias in both wording and threshold counts twice, and the thesis couldn't tell
  which one did the work.
- **Dossier** (≈2k tokens max): last 3 user messages newest first, cut; start and last
  ~500 chars of the last answer; last 8 tool names; after a tool error, tool name and the
  last 20 lines of its output. Never the current model.
  **Why:** "yes go" alone says nothing; the end of the last answer holds the helper's
  question; tool names show the kind of work without letting JEV copy the model.
- **Triggers:** every user message; a tool error; a lease of N rounds (requests). Any JEV
  call restarts the lease; 0 = off; off / 8 / 16 compared in replay.
  **Why:** the only way to catch a phase change inside a long tool loop, but a mid-loop
  switch is the most expensive, so data decides.
- **Tool error from text** (Pi sends no flag): bash `Command exited with code N`, N ≠ 0,
  except code 1 with no output; `read` → `ENOENT`; `edit` → `Could not find the exact text`.
  The word "error" is never enough; one tested function.
  **Why:** a Pi update rewording a message would otherwise silently disable the trigger.
- *(partly replaced by D-17)* After a tool error JEV is asked with the error in the
  dossier, and code forbids going down.
- **Rule table on JEV's top probability, not `confidence`:** up needs ≥ up bar (~0.6), down
  needs ≥ down bar (~0.8) and not right after an error, same tier stays; *(replaced by D-17)*
  below the bar or broken: stay on Terra/Sol, Luna → Terra, no model → Terra.
  **Why:** a wrong step down costs quality, a wrong step up only money; the old 0.85
  confidence bar (top ≈ 0.90) passed only 2 of 11 answers.
- **Memory in RAM** per session: model, lease counter (effort was dropped later).
- `capture.go` deleted: it waited for an `isError` field that never arrives.

Findings checked before coding: Pi 1.8.0 sends no `isError` on tool results; JEV
`confidence` matched `(top − 1/3) / (2/3)` on 11 answers (observed, not documented).
Data: `bench/data/jev-probs.jsonl`.

## D-16 · 2026-12-08 · Choices made while coding v1

**Status:** Current, except `effort_intent` (always null since D-17).

- Tool-error text matches Pi's source: `edit` also `Could not find edits[N] in`; `read`
  only when output *starts with* `ENOENT:`; bash timeouts and other edit failures don't
  count. (I agreed without being sure.)
- **First request: treated as already on Terra**, so `think` needs the up bar, `follow` the
  down bar, `build` stays.
- **Sticky mode uses the same first-request rule,** so the modes differ only in when they ask.
- **The log keeps the whole dossier** in `jev_state` (no 500-char cut).
- **The new design replaces adaptive mode's old behaviour.** The old JEV arm, if ever
  needed, runs from commit `d83f0eb`.
- Smaller: the 8th tool round after a JEV call asks again; a JEV failure on the first
  request stores Terra; each user message in the dossier keeps its first 600 chars; the
  error tail is capped at 4,000 chars.

## D-17 · 2026-12-08 · Two judges; tool errors never up; unsure stays; minimal harness

**Status:** Current. Spec with pictures: `research/jev-classification-spec.pdf`.

- **On a user message JEV is asked twice in parallel:** judge A gets only the new message
  (cut to 4,000 chars), judge B the dossier. A wins if the message has ≥ 8 words and A
  clears the bar (a "stay" from A also needs ≥ the up bar); else B if B clears it; else the
  unsure row. Other triggers make one dossier call. The log keeps both answers
  (`jev_source`, `jev_message_*`; `jev_choice` etc. stay judge B).
  [`TestTwoJudges`, `TestJudgesRunInParallel`, `TestMessageJudgeIsCapped`,
  `TestTwoJudgesLog`, `TestTwoJudgesFailureIsNull`, `TestOtherTriggersAskOnce`]
  **Why:** in the smoke test (`logs/v1-test.jsonl`, turn 11) a dossier full of "read this
  file" made JEV call a design task `follow` (0.60); the message alone came out `think`
  (1.00). Short replies still need the history. A weak "stay" from A must not beat a sure B.
- **A tool error never switches up** (`no_up_after_error`), and still can't switch down.
  [`TestDecide`]
  **Why:** a `read` of a wrong path sent Luna to Sol and back two requests later: $0.064 of
  a $0.12 session, to fix a folder name.
- **Unsure always stays,** Luna included; only a session with no model yet goes to Terra.
  No rule sets an effort, so `effort_intent` is null. [`TestDecide`, `TestEffortIntentIsNull`]
  **Why:** moving to Terra paid for the whole uncached chat exactly when JEV wasn't sure it
  was needed. One principle: when unsure, don't switch.
- **The 8-word cut-off and the bars are placeholders,** to tune in replay.
- **Benchmarks use a minimal Pi harness:** `--no-skills --no-mcp --no-extensions
  --no-context-files --no-prompt-templates --no-approve`, in a fresh fixture copy.
  **Why:** everyday Pi sends ~31k tokens before the first word, which every switch pays
  again; `jev-router.ts` could be a second router; sub-agent reports look like user messages.

## D-18 · 2026-12-08 · Unattended benchmark; fixed-model mode

**Status:** Current, except the serial-only runner, which was Replaced by D-24.

- **`-mode=fixed -tier luna|terra|sol`** sends every request to that tier and never calls
  JEV; `rule: "fixed"`, `trigger` and `jev_*` null. [`TestFixedMode`, `TestFixedTierFlag`]
  Outside fixed mode the proxy refuses to start without `jev_api_key`; `-preflight` checks
  and exits.
  **Why:** single-model arms need the same proxy, log and recording as the JEV arm, so the
  only difference between arms is the routing.
- **`bench/run.sh`** runs scenario × arm × repeat one after the other (port 9999 is fixed):
  fresh fixture copy, own proxy, one `pi -p --session-id <uuid>` call per message, stop,
  then `scenarios/<name>.check.sh`. Per-message timeout, request cap, `--max-cost`,
  `--dry-run`, clean Ctrl+C.
  **Why one Pi call per message:** checked in a spike; Pi continues the session, and each
  message gets its own timeout.
- **Pass/fail checks are scripts next to each scenario;** original test lines may not change.
- **A run whose log has two session ids or a turn gap is flagged** in the summary.
- `bench/summarize` writes `summary.md`/`summary.json` per batch (pass rate, median cost,
  switches, cache hit, tiers per message).

## D-19 · 2026-12-09 · New follow / build / think wording

**Status:** Current. Replaces the descriptions in D-15.

- The question is now **"how much judgement does the next piece of work need?"**, in
  general words (not only coding), so the labels also work for writing and research.
  Exact text: `PROJECT.md` → Tiers.
  **Why:** the old `think` covered *any* planning, design or review, so small planning went
  to Sol and Terra was never used (run `mixed-20261208-161327`: L → S → L → S). Sol should be
  for serious scope or costly mistakes; Terra is strong enough for small and mid-size
  planning, debugging and review.
- **Checked before coding** with `bench/jevcheck` (12 messages, both wordings): new 10/12,
  old 8/12 (bar: 10/12). Misses: "Outline the evaluation chapter of my thesis" → `build`
  (expected `think`); a short email → `follow` with both. Data:
  `bench/data/jevcheck-20261209-113756.json`.
- **Benchmark, mixed, jev arm, ×1, all pass:** old wording $0.068 (L→S→S→L→L→S, Sol 8 of
  19 requests); new wording **$0.024** (T→T→T→L→L→T, no Sol). Same day single-model: Luna
  $0.009, Terra $0.018, Sol $0.101. `trivial` jev: $0.0036 → $0.0009. Batches
  `20261209-114502`, `20261209-125441`. Commit `7003ef2`.
- Both judges use the same wording. **Why:** otherwise A/B disagreements could come from
  the wording instead of the input.
- The wording stays neutral; leaning stays in code (as in D-15).

## D-20 · 2026-12-09 · Simple-rule arm as small future work; latency secondary

**Status:** Current.

- **A simple-rule arm is future work, not the main focus.** Code rules pick the model
  without JEV, e.g. first user message → Sol, everything after → Luna.
  **Why:** the current arms only compare JEV with one model all the way; a free rule shows
  whether JEV itself adds anything (the midterm aims name "simple-rule baselines"). Not
  now: on `mixed` Luna alone passes, so every arm ties until a scenario Luna fails exists.
- **Focus: does JEV routing save money without losing quality; latency is secondary.**
  It is argued, not benchmarked: a meaningful request takes 15–20 s, JEV < 500 ms (the
  author's numbers; to back with logged `latency_ms` / `jev_latency_ms`).
  `PROJECT.md` stays about the proxy architecture.

## D-21 · 2026-12-10 · Final benchmark: two scenarios, hidden-test grading, code freeze 12 Dec

**Status:** Current, except the code-freeze deadline and December 13 handoff, which were
Replaced by D-22. (Replaces the scenario list and "escalation scenario" plan of D-14;
the other parts of D-14 stand.)

- **Deadline:** code frozen at the end of 2026-12-12 (18:00 target); the morning of
  2026-12-13 starts the report. Budget for live runs: about **$15**. Overnight unattended
  batches count as build time.
- **Two scenarios, about 10 user messages each**, replacing the four now in `bench/`:
  1. **`dev` (spec-driven programmer):** the user knows what they want. Hard planning
     first, then a chain of clear, small, delegated tasks, one mid-to-high build, a few
     quick questions, a final write-up where a mistake is costly.
  2. **`student` (casual exam/thesis preparation):** jumps between easy and hard, vague
     asks, uncertainty ("is this right?"), going back to easy questions.
  **Why two:** the thesis claim needs realistic workflows (hard planning, many small
  tasks between, a mid-to-high build, back to easy, a risky write-up), not four synthetic
  ones. `mixed` and `trivial` stay in the repo as smoke tests but are not headline results.
- **Grading = hidden tests, main focus.** The grader adds test files the model never saw
  only after the run: edge cases, `go test -race`, an invariant documented only in a file
  of the fixture, plus `go vet` and a diff-size cap. Report-style answers are graded
  against facts planted in the fixture (a grep list), not by length.
  **Why:** `mixed` passes on Luna with a green `go test` and a few greps, so it shows
  nothing about quality; cheap models must be able to *fail* some tasks, or there is
  nothing for routing to save.
- **Calibration before use:** run Luna and Sol once on each scenario; a task is kept only
  if it separates them (Luna fails a hidden check, Sol passes). If a whole scenario can't
  be separated, redesign its hard steps.
- **Artifacts saved per run:** final workspace, diff, log, grade, so results can be shown
  (and rated by the author; the human 1–5 rating is optional, hidden tests come first).
- **Replay bench stays in scope** as a parallel track by a subagent in `bench/replay/`,
  lower priority than the scenarios; if it doesn't work by 2026-12-12 14:00 it becomes
  future work. Needs recorded runs, so calibration and dry runs use `-record`.
  Check it must pass: replay with the original settings reproduces the original decisions.
- **Cut for now:** effort arm, jev-viz sync (tax column), simple-rule arm (first to add
  back if time remains). `session_id` passthrough stays (it affects the cache numbers).
- Thresholds 0.6 / 0.8 / 8 words stay placeholders until replay can tune them.
- **Pi runs in a sandbox (added 2026-12-10):** each Pi call goes through
  `bench/pi-sandbox.sh` (bubblewrap): home folder hidden, workspace shown as `/tmp/work`,
  system read-only, fake `~/.pi` with only the `bachelor-proxy` provider (never
  `auth.json`) with a dummy API key, per-run session folder, cleared environment;
  `--no-sandbox` turns it off. **The proxy holds the OpenRouter key** (`openrouter_api_key`
  in `.env`, optional; replaces the `Authorization` Pi sends), so the real key never enters
  the sandbox where the model could read and leak it.
  **Why:** Pi can browse parent folders; reading `PROJECT.md`, the wiki or the scenario
  files would reveal the traps and send the author's private files to the model provider.
  Hidden tests therefore stay in the main repo (`bench/scenarios/<name>.hidden/`).
- **Reporting and check design (added 2026-12-10 after a short literature search; the
  papers were seen only as search excerpts, not verified):** results are scored **per
  check** (about 8 per scenario), headline metric **cost per passed check**; checks are
  split into **hard** (executable) and **soft** (keywords), headline claims use hard ones
  only; each hidden check must trace to the spec or a universal property; each trap gets
  a reference solution (must pass) and a naive one (must fail); calibration classifies
  every check as control, discriminating or broken. No LLM judge as main grader, no IRT.
  **Why:** one run per arm is noisy and two scenarios are two samples; weak tests inflate
  pass rates; keyword checks are gameable. Details: `wiki/topics/benchmark.md`.

## D-22 · 2026-12-14 · Move the code freeze to 15 December

**Status:** Current.

- Viv moved the coding deadline to the end of 2026-12-15. The remaining development
  should leave the project ready to run benchmarks and document their results after
  the freeze.

## D-23 · 2026-12-14 · Forward Pi’s session header to OpenRouter

**Status:** Current. Extends D-04 and implements the planned passthrough in D-21.

- Every routing mode forwards Pi’s required `X-Session-Id` to OpenRouter. The request
  body keeps any existing `session_id`, which takes precedence at OpenRouter.
- The header lets OpenRouter reuse the provider serving a model in that session.
  Local mock tests verified the header and body behavior. The effect on live cache
  hits is still to be measured. See [OpenRouter Chat Completions](https://openrouter.ai/docs/api/api-reference/chat/create-a-chat-completion).

## D-24 · 2026-12-14 · Opt-in parallel benchmark jobs

**Status:** Current. Replaces the serial-only launcher in D-18.

- `--jobs N` runs up to N sandboxed runs simultaneously. The default is one job.
  Pi messages inside a run are sequential and use one session ID.
- Each parallel proxy binds to a free loopback port and publishes its address after
  binding. The worker passes that address to its own sandbox configuration.
- The scheduler owns the batch cost cutoff and summary. On interrupt or cost cutoff
  it stops launching work and cancels active workers. The cutoff is best effort
  because in-flight requests can still be billed. Started runs remain in the summary.
- The batch records the configured number of jobs. Use serial batches when measuring
  latency without contention from other runs on the same machine.

## D-25 · 2026-12-14 · Shared output cap and temporary credit retries

**Status:** Current. Extends the benchmark runner in D-18 and D-24.

- The unattended benchmark defaults to a 16,384-token output cap in all arms.
  `--max-output-tokens` sets the cap for the entire batch. The proxy preserves
  lower request limits and leaves the conversation intact.
- The proxy retries only OpenRouter HTTP 402 with reason
  `in_flight_budget_exhausted`, using `Retry-After` when supplied. It allows up to
  three retries within a four-minute retry window. Each retry reuses the already
  chosen model, request body and session ID. The log counts retries on one Pi turn.
- **Why:** recorded opening requests asked for up to 128,000 completion tokens.
  OpenRouter declined requests in a four-worker batch and in an earlier serial
  JEV run when its temporary credit holds filled up. The largest observed
  completion in the inspected `dev` runs was 9,865 tokens. The new cap gives that
  workload headroom and asks for a smaller hold. Live verification is pending.

## D-26 · 2026-12-14 · Benchmark progress and optional request cap

**Status:** Current. Extends D-18 and D-24.

- Show each active run's prompt, elapsed time, request count, cost and recent Pi
  action. Read Pi's saved session from the host with `bench/run.sh watch`.
- Warn at 80 requests. Only abort on request count when `--max-requests N` is set
  to a positive number. Keep the per-message timeout and optional batch cost cutoff.
- Syntax-check and execute a snapshot of the launcher. An edit during an earlier
  batch coincided with a Bash parse error before summary generation.
- Both Luna and Terra reached the final review in batch `20261214-133219` before
  the old cap stopped them. The viewer makes it possible to inspect that work
  while the run is still in progress.

## D-27 · 2026-12-14 · Live terminal benchmark dashboard

**Status:** Current. Refines the progress display from D-26.

- Refresh a single dashboard in terminals. Show the current task, completed-task
  progress, cost, last upstream request age, total run time and latest Pi activity.
  Keep run outcomes and the batch summary in the terminal scrollback.
- Record a request-start timestamp in the proxy diagnostic log before dispatch,
  so the dashboard can show an in-flight request before usage is recorded.
- Redirected output contains run starts, outcomes and the summary. Use
  `bench/run.sh watch` for the conversation and tool history.
