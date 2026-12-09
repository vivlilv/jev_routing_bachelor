# PROJECT: JEV routing for Pi (the current state)

> **This file describes NOW:** the design as built and the plan as agreed. It is the
> source of truth for agents and for me. **History is in `DECISIONS.md`**: read it only to
> understand *why* something is this way, never as the plan. `D-xx` links point there.
> Terms: `GLOSSARY.md`. How to run: `README.md`, `bench/README.md`.
> Last updated 2026-12-09.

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
   `model` and forwards everything else unchanged to OpenRouter.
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
  always gets the full, unchanged request.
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
| `session_id` passthrough to OpenRouter | To do |
| Replay bench (tune bars, lease, referee on recorded runs) | Recording built; replay tool to do |
| Reasoning effort as its own arm (Terra + effort rules) | To do; first check that changing effort keeps the cache |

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

**How it runs** (D-18, details in `bench/README.md`): `bench/run.sh --scenarios … --arms …
--repeats N` runs each scenario × arm × repeat one after the other on a fresh fixture copy
with its own proxy, minimal Pi harness (D-17), then grades it with
`scenarios/<name>.check.sh`. Results: `bench/data/results/<batch>/summary.md`.

**Arms:** `jev` (adaptive), `luna`, `terra`, `sol` (fixed). Planned: Terra + effort rules.

**Scenarios now:**

| Scenario | Fixture | What it is |
|---|---|---|
| `trivial` | cart | one question; nothing may change |
| `mixed` | cart | 6 prompts: look, plan a fix, "yes go ahead", add a table test, rename, review |
| `plan-tools-summary` | cart | plan, implement, summarize |
| `failing-loop` | slug | a task meant to make a cheap model loop or fail |

Planned: an **escalation** scenario (mid-level tasks, then one hard one), because
without it the benchmark only tests switching down. (D-14)

**Method:** tune with the replay bench (cheap, cached JEV answers); measure with graded live
runs, single-model arms once per scenario, JEV 3 times, compared by median. Record pass/fail,
cost, cache hit, switches, JEV calls and latency. (D-14)

## Status (2026-12-09)

- Everything above marked "Built" works end to end.
- Latest results, `mixed`, ×1 each, all passed: Luna $0.009 · Terra $0.018 · **JEV $0.024**
  (T→T→T→L→L→T) · Sol $0.101. `trivial`: JEV $0.0009 (went to Luna).
- **On `mixed`, Luna alone passes,** so routing can at best match Luna only. A scenario Luna
  fails is needed to show where routing pays off.

## Next steps

1. Fix the scenario label files (`bench/scenarios/*.labels.json`): they still say
   `cheap`/`strong` and expect `strong` after a tool error, which D-17 never does.
2. Run `failing-loop` and `plan-tools-summary` on all arms (×1), then decide the escalation
   scenario.
3. Pass `session_id` through to OpenRouter.
4. Sync jev-viz with the current log format (prompt written 2026-12-08); implement
   `wastedCacheCost` in `~/jev-viz/tax.js` with
   `max(0, min(prev.prompt_tokens, cur.prompt_tokens) − cur.cached_tokens)` × (input − cached).
5. Build the replay bench; tune the down bar (0.7–0.8), the lease (off / 8 / 16) and the referee.
6. Check whether changing reasoning effort keeps the cache warm (one logged test), then the
   effort arm.
7. Full batch: 3 repeats for the JEV arm.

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
  via `/api/v1/generation?id=`); `session_id` passthrough should fix them.
- The `cost` unit: OpenRouter's docs say both credits and USD.
- Reasoning effort and cache: changing the effort field may break the cache (OpenAI
  documents a `configuration_update` item that keeps it). Test before using.

## Future work

- **Switch bars that depend on chat size:** a switch at 80k tokens throws away far more
  cache than one at 5k. Left out: a third thing to tune, and it blurs "does JEV judge well?".
