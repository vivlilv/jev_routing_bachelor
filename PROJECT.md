# PROJECT: JEV routing for Pi (the current state)

> **This file describes NOW:** the design as built and the plan as agreed. It is the
> source of truth for agents and for me. **History is in `DECISIONS.md`**: read it only to
> understand *why* something is this way, never as the plan. `D-xx` links point there.
> Terms: `GLOSSARY.md`. How to run: `README.md`, `bench/README.md`.
> Last updated 2026-12-22.

## Vision

A coding agent re-sends the whole conversation on every request, so a long task gets
expensive on a strong model. This thesis builds a router between the Pi agent and
OpenRouter that asks JEV (a cheap classifier) which model each part of a task needs.

**Thesis question:** does JEV routing save money without losing quality, and in which
workflows does it overspend?

**The key constraint is the prompt cache.** Each model has its own cache; none is shared
between models, even within one family. A switch makes the new model pay full input price
for the whole conversation it hasn't seen (≈ chat size × input price), so the router must
switch rarely and on purpose. (`research/cache-switching.html`)

## The three core parts

1. **Router proxy** (`proxy/go`). Pi sends its full request to the proxy, which replaces
   `model` and forwards the request to OpenRouter. Benchmark runs also apply a
   shared output-token cap (D-25).
2. **JEV decision layer.** On a trigger, JEV gets a compact view of the conversation and
   answers `follow` / `build` / `think` with probabilities; plain code decides.
3. **Measurement.** A per-request log, the jev-viz viewer (`~/jev-viz`), the unattended
   benchmark (`bench/`), and later a replay bench for tuning.

## Architecture now

```
Pi ──full request──► Go proxy ──same request, "model" replaced──► OpenRouter (Luna | Terra | Sol)
                       │  ▲                                              │
                       │  └───────────── usage: tokens, cached, cost ◄───┘
                       ├─ trigger?  first request · user message · tool error · lease (N tool rounds)
                       │     yes → JEV (user message: two judges in parallel) → label + probabilities
                       │     no  → keep the session's model
                       ├─ rule table (code) → tier → model
                       └─ one log line per request (+ optional request recording)
```

- **The judge and the worker are separate.** JEV sees only a compact view; the model
  gets the full conversation and tool definitions.
- **JEV answers, code decides.** Bars, gates and fallbacks are plain, tested code. (D-15)

### How a model is chosen (`-mode=adaptive`)

1. **No trigger** (a tool round inside the lease) → keep the model. `reuse_on_tool_call`
2. **Triggers:** the session's first request; a user message; a tool error (detected from
   Pi's output text); a lease of N tool rounds since the last JEV call (`-lease`, default
   8, 0 = off). *Why:* a phase change inside a long tool loop can only be caught this way,
   but every mid-loop switch is expensive. (D-15)
3. **What JEV sees:**
   - **judge B, the dossier** (every trigger): the last 3 user messages (newest first),
     the start and end of the last answer, the last 8 tool names, and after a tool error
     the tail of its output. Never the current model. *Why:* "yes, go ahead" means nothing
     alone; JEV must not copy the current model. (D-15)
   - **judge A, the message alone** (user messages only, in parallel with B). *Why:* a
     history full of "read this file" drowned out a clear design request. (D-17)
4. **Referee:** A is used if the message has ≥ 8 words and A is sure enough by the table
   below (a "stay" from A also needs ≥ 0.6); otherwise B; if neither, the unsure row. (D-17)
5. **Rule table**, on the top probability of the answer used. A session with no model yet
   is judged as if on Terra. (D-15, D-16, D-17)

   | JEV says | Condition | Result | `rule` | Why |
   |---|---|---|---|---|
   | same tier | (A: top ≥ 0.6) | stay | `stay` | nothing to change |
   | higher tier | top ≥ **0.6**, not a tool error | switch up | `switch_up` | a wrong step up only costs money |
   | lower tier | top ≥ **0.8**, not a tool error | switch down | `switch_down` | a wrong step down costs quality |
   | higher tier | tool error | stay | `no_up_after_error` | most errors are trivial (wrong path) |
   | lower tier | tool error | stay | `no_down_after_error` | don't go cheaper while something fails |
   | anything | below the bar, or JEV failed | stay; no model yet → Terra | `unsure_stay` / `unsure_default_terra` | when unsure, don't switch: a switch pays the whole chat |

   0.6, 0.8 and 8 words are **placeholders**, to be tuned. A JEV failure never blocks a
   request.

### Modes

| Mode | What it does | Used for |
|---|---|---|
| `adaptive` (default) | the routing above | the JEV arm |
| `fixed -tier luna\|terra\|sol` | always one model, never calls JEV, same log (D-18) | single-model arms |
| `sticky` | asks JEV once per session, then keeps that model (D-01, D-16) | old baseline, not in the current arms |

### Tiers and JEV's question

| Tier | OpenRouter model | JEV label | Price per 1M tokens (in / cached / out) |
|---|---|---|---|
| Luna | `openai/gpt-6-luna-pro` | `follow` | $0.10 / $0.01 / $0.50 |
| Terra | `openai/gpt-6.1-terra` | `build` | $1.00 / $0.05 / $5.00 (**baseline and default**) |
| Sol | `openai/gpt-6.2-sol-pro` | `think` | $2.00 / $0.10 / $10.00 |

List prices checked on OpenRouter 2026-12-08; a provider may charge differently. JEV never
sees model names, only the labels. Current wording (D-19), the same for both judges,
neutral: no "prefer cheaper" (leaning lives in code):

> *"Classify how much judgement the next piece of work needs."*
> - **follow:** The next step is already clear and needs little judgement: carry out a plan
>   or instruction that was already agreed, make a small or repetitive change, look
>   something up, read or list things, run a command, report what was found.
> - **build:** The goal is clear and the work needs real thought, but it stays contained:
>   create or change something of small to medium size, find and fix a problem in a limited
>   area, make a short plan or compare a few options, review or summarize a limited piece
>   of work.
> - **think:** The work is open-ended, large or risky: the goal or the cause is still
>   unclear after looking, the work spans many parts or sets the direction for later work,
>   a wrong answer would be costly or hard to undo, or earlier attempts failed in a way that
>   shows the approach is wrong.

### What is logged

One JSON line per forwarded request (`-log`): tokens (prompt, cached, completion), cost,
latency, model, `rule`, `trigger`, `switched`, both judges' answers and probabilities,
`jev_source`, the whole dossier, and conversation context. Unreported values are **null,
never 0**. Never headers or keys. (D-08, D-09, D-10) `-record` also saves request bodies
for replay (D-13). Logs and recordings hold prompts: local and gitignored only.

## Scope

### In scope

| Part | Status |
|---|---|
| Proxy, tiers, adaptive routing (triggers, dossier, two judges, rule table) | Built; tested on real JEV in benchmark runs |
| Fixed-model mode | Built |
| Request log and recording | Built |
| Unattended benchmark (`bench/run.sh`, checks, summary) | Built; first ×1 batches done |
| Wording check (`bench/jevcheck`) | Built |
| jev-viz | v1 built; needs the sync commit for the current log format; switch-tax column waits for `tax.js` |
| Session affinity to OpenRouter | Built and tested with local mocks (D-23) |
| Replay bench (tune bars, lease, referee on recorded runs), `bench/replay/` | Recording built; replay tool deferred under D-21 |
| Reasoning effort as its own arm (Terra + effort rules) | Cut for now (D-21); first check that changing effort keeps the cache |

### Out of scope (D-14, D-17)

- Sub-agents and fresh-context workers.
- Pi's context handling (skills, compaction, system prompt); the benchmark holds the
  harness fixed and minimal instead.
- Training or fine-tuning a classifier; JEV is used as it is.
- Clients other than Pi.
- Choosing providers by price.
- JEV deciding the lease length, or seeing the current model.
- Effort changes in the JEV arm.
- Switch bars that depend on chat size (future work).

## Benchmark

**How it runs** (D-18, D-24, details in `bench/README.md`): each scenario × arm × repeat
gets a fresh fixture copy, its own proxy and a Pi session (D-17), then is graded by
`scenarios/<name>.check.sh`. The default is serial. `--jobs N` opts into N simultaneous
sandboxed runs with separate loopback ports. Results and the worker limit are saved
under `bench/data/results/<batch>/`.

All arms use a **16,384 output-token cap** by default. The proxy retries only
OpenRouter’s temporary in-flight credit refusal and records the retry count.
See D-25.

The terminal dashboard shows each model's current task, observed cost, time
since its last upstream request started, total run time and latest Pi activity.
`bench/run.sh watch RUN_ID --follow` reads the saved Pi session from the host.
The per-run request cap is opt-in. See D-26 and D-27.

**Arms:** `jev` (adaptive), `luna`, `terra`, `sol` (fixed).

**Scenarios (D-21): two multi-step workflows**, graded by hidden tests:

| Scenario | Who talks | Shape |
|---|---|---|
| `dev` | a programmer who knows what they want (spec-driven) | hard plan first, then clear small delegated tasks, one mid-to-high build, quick questions, a final write-up where a mistake is costly |
| `student` | someone preparing for an exam or thesis | jumps between easy and hard, vague asks, uncertainty, back to easy questions |

Prompts are written: `bench/scenarios/dev.md` (10 messages) and `bench/scenarios/student.md`
(15, longer on purpose). Fixtures (`bench/fixture/dev|student/`), hidden checks
(`bench/scenarios/<name>.hidden/`) and graders (`<name>.check.sh`) are **built**, each with a
selftest (reference solution passes, naive ones fail the intended check). The first
Luna/Sol calibration has been run and regraded. Both tied on all hard checks in both
scenarios (one run each). The batch summary still reflects the old graders. Per-check
reporting in the summary is pending. See [wiki results](wiki/results.md#calibration-batch-20261210-131132-new-scenarios-luna-vs-sol-1-each).
`trivial`, `mixed`, `plan-tools-summary`, and `failing-loop` serve as smoke tests.

**Grading:** hidden tests added only after the run (edge cases, `go test -race`, an
invariant documented only in a fixture file), `go vet`, a diff-size cap; write-ups are
checked against facts planted in the fixture. **Calibration:** run Luna and Sol once per
scenario first and classify every check as control (both pass), discriminating (only Sol
passes) or broken (a reference solution fails it). **Scoring:** per check, about 8 per
scenario; headline = cost per passed check; hard (executable) checks count for claims,
soft (keyword) checks are reported apart. Each trap has a reference and a naive solution
the check must tell apart (D-21). **Saved per run:**
workspace, proxy log, recorded bodies, and grader output. A standalone diff against the
untouched fixture is pending. Optional: the author's blind 1–5 rating.

**Method:** measure with graded live runs, single-model arms once per scenario,
JEV 3 times, compared by median. Record pass/fail,
cost, cache hit, switches, JEV calls and latency. (D-14)

## Status (2026-12-22)

- Approved title: *Evaluating Jev-Assisted Model Routing for the Pi Coding Agent*
  (topic formalization, p. 1). The wiki thesis page still uses the longer working title.
- Latest four-arm batch [20261216-130314](wiki/results.md#four-arm-dev-batch-20261216-130314-2026-12-16):
  one parallel run per arm on `dev`. Luna ($0.3843, one unpriced request), JEV ($0.5818)
  and Sol ($1.9044) each passed 8/8 hard checks. Terra timed out on message 10
  ($0.7663, two unpriced requests). Its snapshot passed 8/8 separately. These are logged
  worker charges only. JEV made four switches and 27 classifier calls (4.0 s blocking).
- All three completed runs scored 7/8 on message-9 regrades, missing traversal.
  The final tie limits quality comparisons. It still permits descriptive cost and time
  comparisons. No four-arm student batch is recorded.
- The proxy forwards Pi's session header in all modes (D-23). The batch summary
  includes switches, cache hits, classifier calls and time. Per-check reporting and
  standalone diffs are still pending.

## Next steps

1. Resolve the scope gap before final runs. Task 6 of the topic formalization requires
   a simple-rule comparison. The current plan cuts it and the launcher lacks that arm.
2. Review the earlier proposal to recalibrate hard checks in light of the observed
   ceiling. Confirm the final protocol before changing scenarios or pooling runs.
3. Check grading isolation, record timeouts and missing charges, and distinguish
   classifier overhead from wall time. Verify repeat counts and remaining budget.
   The 15 December freeze was a target (D-22).

The replay tool is absent. D-21 moved it to future work if its original cutoff was
missed. The runner already saves the request bodies needed for replay.

**Cut:** effort arm, jev-viz sync, simple-rule arm.

## Open questions

- **"Yes, go ahead" sits right at the down bar.** With a plan in the dossier, judge B scored
  `follow` at 0.82, 0.72 and 0.75 across three runs and 0.80 in jevcheck; below 0.8 the
  session stays on the more expensive model for the whole implementation.
- **Switches can cost more than they save on short runs:** JEV ($0.024) still cost more than
  Terra only ($0.018) on `mixed`.
- **Judge A can overrule a surer judge B** (A "down" at 0.80 beats B "up" at 0.99). In the
  two cases seen so far, A was right.
- **"Outline the evaluation chapter of my thesis" goes to `build`** with the new wording;
  maybe `think` should name "structuring a larger piece of work".
- **Images from tools look like a user message:** Pi adds a `user` message "Attached
  image(s) from tool result:", which triggers `user_message` mid tool loop. Not handled.
- **Failing `go test` counts as a tool error** (exit code 1 with output), also when failing
  tests are expected while debugging.
- Turn-to-turn cache misses on the same model may be provider hops (check `provider_name`
  via `/api/v1/generation?id=`). Measure cache hits now that the session header is forwarded.
- The `cost` unit: OpenRouter's docs say both credits and USD.
- Reasoning effort and cache: changing the effort field may break the cache (OpenAI
  documents a `configuration_update` item that keeps it). Test before using.

## Future work

- **Switch bars that depend on chat size:** a switch at 80k tokens throws away far more
  cache than one at 5k. Left out: a third thing to tune, and it blurs "does JEV judge well?".
- **A simple-rule arm (no JEV):** the same proxy, but code rules pick the model, e.g. first
  user message → Sol, everything after → Luna. Shows whether JEV beats a free rule, not
  only one model all the way. Small; after a scenario Luna fails exists. (D-20)
