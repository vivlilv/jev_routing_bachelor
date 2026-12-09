# PROJECT: JEV routing for Pi

Decided 2026-12-08. Detailed decisions (each enforced by a test) live in the root `README.md`;
terms are in `GLOSSARY.md`.

## Vision

A coding agent re-sends the whole conversation on every request, so a long task gets
expensive on a strong model. This thesis builds a router that sits between the Pi agent and
OpenRouter and asks JEV (a cheap classifier) which model each part of a task needs.

**Thesis question:** does JEV routing save money without losing quality, and in which
workflows does it overspend?

The key constraint is the prompt cache. Each model has its own cache, and no cache is shared
between models, even within one family. A switch therefore pays full price for whatever the
new model hasn't seen. The router has to switch rarely and on purpose (see
`research/cache-switching.html` and `research/jev-routing-pi-caching.md`).

## The three core parts

1. **Router proxy** (`proxy/go`). Pi sends its full request to the proxy, the proxy swaps
   `model` (and later `reasoning.effort`) and forwards the request to OpenRouter unchanged
   otherwise.
2. **JEV decision layer.** On a trigger, JEV gets a small dossier of the conversation and
   answers with a tier and a confidence. Plain code applies gates and fallbacks.
3. **Measurement.** A per-request log (`requests.jsonl`), the jev-viz ledger (`~/jev-viz`),
   a replay bench (`bench/`) and graded live runs.

## Architecture

```
Pi ──full request──► Go proxy ──full request (model + effort swapped)──► OpenRouter (Luna | Terra | Sol)
                       │  ▲                                                   │
                       │  └──────────── usage: cached tokens, cost ◄──────────┘
                       ├─ trigger? user message · tool error (read from text) · lease of N rounds used up
                       │     yes → JEV gets the dossier → follow | build | think + probabilities
                       │           (user message: a 2nd JEV call in parallel gets the message alone)
                       │     no  → keep the current route
                       ├─ rule table: up if top prob ≥ up bar, never on a tool error;
                       │         down if ≥ down bar and not after an error;
                       │         unsure or JEV error → stay; no model yet → Terra
                       └─ one log line per request → jev-viz · bench
```

- **The judge and the worker are separate.** JEV sees only the dossier. The execution model
  always gets the full, unchanged request.
- **JEV answers, code decides.** JEV returns typed answers with probabilities; thresholds,
  gates and fallbacks are plain code that can be tested.

### How a model is chosen (current, after `215f0d5`)

Older decisions below show how this got here; this table is the rule as coded now.

1. **No trigger** (a tool round inside the lease) → keep the model (`reuse_on_tool_call`).
2. **Trigger → ask JEV.** On `user_message`: two calls in parallel, judge A (message only)
   and judge B (dossier), then the referee. On `first_request`, `lease`, `tool_error`: judge B only.
3. **Referee** (user message only): A is used if the message has ≥ 8 words and A is sure
   enough by the table below (a "stay" from A also needs ≥ 0.6); otherwise B; if neither is
   sure, the unsure row.
4. **Rule table**, on the top probability of the answer used:

   | JEV says | Condition | Result | `rule` |
   |---|---|---|---|
   | same tier | B: anything; A: top ≥ 0.6 | stay | `stay` |
   | higher tier | top ≥ 0.6, not a tool error | switch up | `switch_up` |
   | higher tier | tool error | stay | `no_up_after_error` |
   | lower tier | top ≥ 0.8, not a tool error | switch down | `switch_down` |
   | lower tier | tool error | stay | `no_down_after_error` |
   | anything | below the bar, or JEV failed | stay; no model yet → Terra | `unsure_stay` / `unsure_default_terra` |

   A session with no model yet is judged as if it were on Terra.
5. **Logged:** `trigger`, `rule`, `jev_source` (`message` / `dossier`), both judges' answers.
   `jev_source: dossier` also appears when neither judge was sure or both failed; `rule`
   tells those apart.

### Tiers

| Tier | OpenRouter model | JEV label | Role |
|---|---|---|---|
| Luna | `openai/gpt-6-luna-pro` | `follow` | cheap: mechanical steps, easy requests |
| Terra | `openai/gpt-6.1-terra` | `build` | **baseline and default**: first request, fallback |
| Sol | `openai/gpt-6.2-sol-pro` | `think` | strong: planning, debugging, review |

JEV never sees model names, only the labels; code maps label → model. The labels used to be
`easy` / `mid` / `complex` (see the decision of 2026-12-08, design session).

All three IDs are in OpenRouter's models list (checked 2026-12-08). List prices that day, USD
per 1M tokens (input / cached / output): Luna 0.10 / 0.01 / 0.50, Terra 1.00 / 0.05 / 5.00,
Sol 2.00 / 0.10 / 10.00. A provider may charge differently.

## Scope

### In scope

| Part | What it is | Status |
|---|---|---|
| Proxy and routing | Tiers Luna / Terra / Sol, Terra as default | Done |
| JEV question | Next piece of work → `follow` / `build` / `think` with neutral descriptions | Done (not yet run against real JEV) |
| JEV dossier | Last 3 user messages, start + last ~500 chars of last answer, last 8 tool names, error tail | Done (not yet run against real JEV) |
| Re-evaluation triggers | User message, tool error (text rule), lease of N rounds (setting, 0 = off) | Done (not yet run against real JEV) |
| Rule table | Up/down bars on top probability; tool errors never up; unsure → stay (no model yet → Terra); two judges on a user message | Done (not yet run against real JEV) |
| Reasoning effort | Same model, effort set by code rules, as its own benchmark arm | To do; first verify that changing effort keeps the cache warm |
| `session_id` passthrough | Keeps requests on the provider that holds the cache | To do |
| Request log | Usage, routing decision, context fields per request | Done |
| jev-viz | Per-request ledger: rule, JEV confidence, cached vs full price, cost | Done (v1); tax column waits for `tax.js` |
| Replay bench | Replays recorded sessions against JEV configs | Recording done; replay tool to do |
| Graded live runs | Scenarios with a pass/fail check, in a sandbox | Launcher and checks done (`bench/run.sh`); full batch to do |

### Out of scope

- **Sub-agents and fresh-context workers** (the Sky approach). Benchmarks run without
  sub-agents; a sub-agent report arriving as a user message would be misread as a new task.
- **Pi's context handling:** loading skills, compaction tuning, trimming the system prompt.
- **Training or fine-tuning a classifier.** JEV is used as it is.
- **Clients other than Pi** (Codex and others).
- **Choosing providers by price.** OpenRouter picks the provider; the proxy only keeps
  requests sticky.
- **JEV deciding the lease length.** The lease is a code setting (0 = off), tuned in replay.
- **JEV seeing the current model.** It would copy it; stickiness lives in code.
- **Effort changes in the JEV arm.** Effort stays fixed there; "unsure → effort up (capped)"
  belongs to the effort arm, designed later.
- **Switch bars that depend on chat size.** Future work, see below.

## Benchmark

### Scenarios

1. **Easy related requests:** several small, related asks. Expected: drop to Luna and stay.
2. **Plan, then implement:** plan on Sol, implement on Luna.
3. **Plan, implement, review:** plan on Sol, implement on Luna, review on Sol.
4. **Escalation:** mid-level tasks, then one hard task. Expected: escalate to Sol. This tests
   the expensive direction of switching, where JEV can overspend.

Tasks include mid and hard ones, not only easy ones (TeoBench's set was mostly easy, and the
cheap model passed 120 of 150). Every task has a pass/fail check written before any run, and
runs happen in a sandbox fixture, never on my own files.

### Arms

| Arm | What it is |
|---|---|
| Terra only | baseline |
| Luna only | lower bound on cost |
| Sol only | upper bound on quality |
| JEV, current | adaptive mode: classify each new user message, keep the model through the tool loop |
| JEV, final design | dossier, triggers, gates |
| Terra + effort rules | no model switch; effort high when unsure, mid on a clear continuation, low after checks passed |

**Single-model runs (my plan):** I run each scenario once fully on Luna, once on Terra and once
on Sol, staying on that model for the whole scenario. This shows price and quality without
switching, to compare with my JEV routing.

### Method

1. **Tune** with the replay bench: record a scenario once, replay its decision points against
   several JEV configs (threshold, state builder, tool-turn question, fallback), estimate the
   cost from the real token counts. JEV answers are cached, so a sweep costs cents.
2. **Measure** with live runs: single-model arms run once per scenario; the other arms run
   3 times, compared by median (48 runs). Record pass/fail, cost, cache hit rate, switches, JEV calls and JEV latency. Price the Sol-only
   runs before starting.

## Decisions

### 2026-12-08: Final architecture and scope

- Tiers are Luna, Terra and Sol; Terra is the baseline and the default.
  **Why:** a middle default limits the damage of a wrong first guess in both directions.
- An unsure or failed JEV stays on Terra or Sol (preferably); on Luna it goes to Terra at mid
  effort; with no model yet, Terra.
  *Changed after the smoke test: unsure always stays; only "no model yet" goes to Terra.*
  **Why:** both of my logs show the old fallback (`defaultModel`) causing switches that threw
  away the cache.
- JEV is asked again on a new user task, on a tool error, or after 8 tool calls.
  **Why:** switching less keeps caches warm; a fixed lease is one less thing to tune.
- Reasoning effort is set by code rules and benchmarked as its own arm, not asked of JEV.
  **Why:** it keeps "change effort" and "change model" as a clean comparison.
- Sub-agents and Pi context tricks are out of scope.
  **Why:** they are other ways to save money and would blur the routing question.
- Scenario 4 (escalation) is part of the benchmark.
  **Why:** without it the benchmark only tests switching down, so it can only show savings.
- Quality is measured by graded live runs; the replay bench is only for tuning.
  **Why:** the replay assumes each model writes the same output, so it can't measure quality.
- Luna-only, Terra-only and Sol-only run once per scenario; JEV routing runs 3 times and I take
  the median.
  **Why:** it saves money, and one run is enough to compare: I expect Luna to do poorly and
  Terra and Sol decently. The main variation is in JEV routing.

### 2026-12-08 (design session): JEV question, dossier, triggers, rule table

Replaces the "after 8 tool calls" lease above and the 7 Dec dossier idea ("task goal,
current message, start and end of last answer").

- **JEV judges the next piece of work, not the whole task.**
  **Why:** the whole task stays "complex" from start to end, so "plan on Sol, implement on
  Luna" (scenarios 2 and 3) could never happen.
- **Labels describe the kind of work: `follow` / `build` / `think`** (were `easy` / `mid` /
  `complex`). Descriptions:
  - `follow` (Luna): the next step is already decided: follow a plan, a small or repetitive
    edit, run a command, read files.
  - `build` (Terra): normal coding; we know *what* to do, *how* takes some thought: write a
    function, fix a bug whose cause is visible.
  - `think` (Sol): the *what* or *why* is unclear: plan or design, debug an unknown cause,
    review, weigh trade-offs, or the last step failed in a way that shows the approach is wrong.

  *Replaced on 2026-12-09 by the "judgement" wording (see the decision of that date).*

  **Why:** "difficulty" is fuzzy (renaming 40 files is big but brainless); label names that
  are not model names survive a model swap and keep replays comparable.
- **Descriptions are neutral; all leaning (stickiness, Terra default) lives in code.**
  **Why:** bias in both the wording and the threshold counts it twice, and the thesis could
  not tell which one did the work.
- **JEV's dossier** (about 2k tokens at most): my last 3 messages, newest first, each cut
  short; the start and the last ~500 characters of the helper's last answer; the names of the
  last 8 tools; after a tool error only, the tool name and the last 20 lines of its output.
  Never the current model.
  **Why:** "yes go" alone says nothing, so the dossier carries the plan it answers; the end of
  the last answer holds the helper's question ("should I implement ticket 1123?"); tool names
  show what kind of work is happening without letting JEV copy the previous model.
- **Triggers:** every user message; a tool error; a lease of N rounds (requests, not single
  tool calls). Any JEV call restarts the lease. The lease is a setting with 0 = off; off / 8 /
  16 are compared in replay.
  **Why:** the lease is the only way to catch a phase change or quiet looping inside a long
  tool loop, but a mid-loop switch is the most expensive one, so data decides.
- **Tool error rule (from text; Pi sends no error flag):** bash ends with `Command exited
  with code N`, N ≠ 0, *except code 1 with no output* (grep with no match, `test -f`); `read`
  fails with `ENOENT`; `edit` fails with `Could not find the exact text`. The word "error" in
  output is never enough. Patterns live in one function, tested with the real samples.
  **Why:** a Pi update that rewords a message would otherwise silently disable the trigger.
- **After a tool error, JEV is asked with the error in the dossier, and code forbids going
  down.** JEV tells a small hiccup (stay) from real trouble (go up).
  **Why:** many errors are normal; auto-escalating on each one would overspend.
- **Rule table, on JEV's top probability (not `confidence`):**

  | JEV says | Sure enough? | Result |
  |---|---|---|
  | higher tier | top prob ≥ up bar (~0.6) | switch up |
  | lower tier | top prob ≥ down bar (~0.8), not right after an error | switch down |
  | same tier | anything | stay |
  | anything | below the bar, or JEV broken | stay on Terra/Sol; Luna → Terra (mid effort); no model → Terra |

  The bars are placeholders, picked only after the new descriptions are in code and the test
  messages are re-run.
  *Changed after the smoke test (see the decision "after the smoke test" below): a tool error
  never switches up, and an unsure answer on Luna stays on Luna.*
  **Why:** a wrong step down costs quality, a wrong step up only money, and the thesis is
  "save money *without losing quality*"; the 0.85 confidence bar (top prob ≈ 0.90) passed
  only 2 of 11 answers.
- **Memory:** in RAM, per session: current model, effort, lease counter, last 8 tool names.
  A proxy restart during a run makes the run invalid; rerun it.
- **`capture.go` deleted:** it waited for an `isError` field that never arrives and dropped
  the session header; its job is done by the findings below.

Confirmed by me the same day: Luna / Terra / Sol; the three triggers (this replaces "fails 2
times in a row" from 7 Dec); the out-of-scope list; reasoning effort (not the main point yet);
`session_id` passthrough (AI suggestion I accept, to keep the cache warm). The benchmark plan
was suggested to me; I mainly agree and may adjust it.

### 2026-12-08 (build): choices made before coding v1

- **Tool-error text matches Pi's source, not the brief's wording.** `edit` also matches
  `Could not find edits[N] in` (a call with several edits); `read` counts only when the output
  *starts with* `ENOENT:`. Bash timeouts and other edit failures (missing file, text found
  twice) do not count. `#user-believed-AI`: I agreed because I don't really know.
- **First request: treated as already on Terra**, so `think` needs the up bar, `follow` the down
  bar, and `build` stays.
- **Sticky mode uses the same first-request rule** (unsure or failed JEV gives Terra), so the two
  modes differ only in when they ask.
- **The log keeps the whole dossier** in `jev_state`, not the first 500 characters.
- **The new design replaces adaptive mode.** The "JEV, current" benchmark arm, if needed, runs
  from commit `d83f0eb` (old labels and models).
- Smaller: with `-lease 8` the 8th tool round after a JEV call asks again; a JEV failure on the
  first request stores Terra and JEV is tried again at the next trigger; `effort_intent` stays
  until the tier changes; each user message in the dossier keeps its first 600 characters, and
  the error tail is also capped at 4,000 characters.

### 2026-12-08 (after the smoke test): two judges, tool errors never up, unsure stays

Spec with pictures: `research/jev-classification-spec.pdf`.

- **On a user message, JEV is asked twice in parallel:** judge A gets only the new message,
  judge B the dossier. A wins if the message has at least 8 words and A clears the bar; else
  B, if B clears the bar; else the unsure row. `first_request`, `lease` and `tool_error` keep
  one dossier call.
  **Why:** in the smoke test (`logs/v1-test.jsonl`, turn 11) the dossier, full of "read this
  file", made JEV call a design task `follow` (0.60); the same message alone, in a new session,
  came out `think` (1.00). Short replies ("yes, do it") still need the dossier. Both calls run
  at once (~0.2 s) and cost almost nothing, and logging both answers lets the replay bench
  tune the referee without calling JEV again.
- **A tool error never switches up;** it can only block a switch down. Up-switches happen on a
  user message or a lease.
  **Why:** in the smoke test a `read` of a wrong path (ENOENT) sent Luna to Sol and back two
  requests later; the detour was $0.064 of the $0.12 session to fix a folder name.
- **Unsure always stays.** The `unsure_luna_to_terra` row and its medium effort are removed;
  only a session with no model yet goes to Terra.
  **Why:** the move to Terra paid the whole uncached chat (~$0.05 at 50k) exactly when JEV was
  *not* sure it was needed. One principle everywhere: when unsure, don't switch. The
  "lean-aware" variant (unsure but leaning up → Terra) can be compared later in replay,
  because both answers are logged.
- **Judge A's "stay" needs the up bar (0.6).** Staying needs no bar in the rule table, so
  without this a shrug from A (follow 0.34 on Luna) would beat B saying think 0.99. Found by
  the builder before coding; I approved.
- **The 8-word cut-off and the bars are placeholders,** tuned in the replay bench.
- **Benchmarks use a minimal Pi harness:** `--no-skills --no-mcp --no-extensions
  --no-context-files --no-prompt-templates --no-approve`, run in a fresh `bench/setup.sh`
  folder. The harness is held fixed, not optimized (out of scope).
  **Why:** my everyday Pi sends ~31k tokens before the first word (50 skill descriptions,
  extension and MCP tools), which every switch pays again; `jev-router.ts` could be a second
  router and sub-agent reports look like user messages.

### 2026-12-08 (launcher): graded runs run unattended

- **Pi gets one `pi -p --session-id <uuid>` call per message,** all with the same id.
  **Why:** checked in a spike: the proxy sees one session and turns 1..n, and a separate
  process per message gives a real per-message timeout. (`pi -p "m1" "m2"` also works, but
  only with one timeout for the whole scenario.)
- **Single-model arms run through the proxy in `-mode=fixed`,** not straight to OpenRouter.
  **Why:** every arm then has the same log, recording and Pi setup; only routing differs.
- **Pass/fail checks are scripts next to each scenario** (`scenarios/<name>.check.sh`),
  judgement calls listed in `bench/README.md`. Original test lines may not be changed.
- **A run whose log has two session ids or a turn gap is flagged** in the summary: Pi did not
  continue the session, so it can't be compared.

### 2026-12-09: new follow / build / think wording (Terra takes small planning and review)

- **The question is now "how much judgement does the next piece of work need?"**, and the
  descriptions use general words (create, change, problem, plan, summarize), not only coding
  ones, so the same labels work for writing and research too:
  - `follow` (Luna): the next step is already clear and needs little judgement: carry out a
    plan or instruction that was already agreed, make a small or repetitive change, look
    something up, read or list things, run a command, report what was found.
  - `build` (Terra): the goal is clear and the work needs real thought, but it stays
    contained: create or change something of small to medium size, find and fix a problem in
    a limited area, make a short plan or compare a few options, review or summarize a limited
    piece of work.
  - `think` (Sol): the work is open-ended, large or risky: the goal or the cause is still
    unclear after looking, the work spans many parts or sets the direction for later work, a
    wrong answer would be costly or hard to undo, or earlier attempts failed in a way that
    shows the approach is wrong.

  **Why:** the old `think` covered *any* planning, design or review, so small planning went
  to Sol and Terra was never used (run `mixed-20261208-161327`: L → S → L → S). Sol should be
  for serious scope or costly mistakes; Terra is strong enough for small and mid-size
  planning, debugging and review.
- **Checked before coding** with `bench/jevcheck` (12 test messages, both wordings, one
  request each): new 10/12, old 8/12; the agreed bar was 10/12. Misses: "Outline the
  evaluation chapter of my thesis" now goes to `build` (expected `think`); a short email goes
  to `follow` with both wordings. Data: `bench/data/jevcheck-20261209-113756.json`.
- **Benchmark, mixed, jev arm, 1 repeat each** (all passed): old wording $0.068
  (L→S→S→L→L→S, Sol 8 of 19 requests), new wording **$0.024** (T→T→T→L→L→T, no Sol).
  Single-model arms on the same day: Luna $0.009, Terra $0.018, Sol $0.101, all passed.
  `trivial` jev: $0.0036 → $0.0009. Batches `20261209-114502` and `20261209-125441`.
- **Both judges use the same wording.** **Why:** otherwise A/B disagreements could come from
  the wording instead of the input.
- **The wording stays neutral** (no "prefer the cheaper model"); leaning stays in code, as
  decided on 2026-12-08.

### Earlier decisions

See the root `README.md`: sticky and adaptive modes, one model per task through the tool loop,
request logging (null, never 0, for unreported values), routing decisions in the log,
conversation context in the log, request recording for replay.

## Progress

Branch `dev`:

- `5f71aed` per-request usage log (JSON Lines)
- `3d38908` routing decisions in the log (JEV state, rule, switches)
- `083165f` `capture.go` excluded from the package build
- `ee6d801` task goal, user message and last response in the log
- `d83f0eb` request recording for benchmark replay; scenarios in `bench/scenarios/`
- `ab0cf72` design session written down; `capture.go` deleted
- `4dcc8c3` JEV routing v1, milestone 1: `follow` / `build` / `think` question, Luna / Terra / Sol tier map,
  JEV probabilities in the log (`jev_probabilities`)
- `94f6a1f` JEV routing v1, milestone 2: tool-error detector (`proxy/go/toolerror.go`), strings from Pi 1.8.0
- `7b9e11d` JEV routing v1, milestone 3: rule table (`proxy/go/rules.go`), up bar 0.6 / down bar 0.8
  (placeholders), a JEV failure forwards instead of returning 502, `effort_intent` in the log
- `3224219` JEV routing v1, milestone 4: triggers (first request, user message, tool error, lease via
  `-lease`, default 8), the dossier (`proxy/go/dossier.go`), `trigger` in the log, `jev_state`
  holds the whole dossier. The last tool names are read from each request, not stored.
- `84078b6` smoke-test fixes, part 1: tool errors never switch up (`no_up_after_error`), unsure
  always stays (the Luna → Terra row and its medium effort are removed)
- `215f0d5` smoke-test fixes, part 2: two judges on a user message and a referee; `jev_source` and
  `jev_message_*` in the log. A "stay" from the message-only judge counts only at the up bar.
- `91d83c0` fixed-model mode: `-mode=fixed -tier luna|terra|sol` for the single-model arms (never
  calls JEV, `rule: "fixed"`); `-preflight`; non-fixed modes refuse to start without `jev_api_key`
- `d1eb222` `bench/summarize` (summary.md/json per batch, any list of logs; cost estimate) and
  `bench/prompts` (messages parsed from the scenario .md)
- `32e0dd1` `bench/run.sh`: unattended launcher (scenario × arm × repeat, per-message timeout,
  request cap, `--max-cost`, `--dry-run`), check scripts for all four scenarios.
  First batch 2026-12-08 (`trivial`, jev + luna, ×1): both pass, $0.0036 and $0.0009.
- 2026-12-09 batches (×1, all pass): `20261209-114502` (mixed + trivial, all four arms, old
  wording) and `20261209-125441` (jev arm only, new wording). See the decision of 2026-12-09.
- (to commit) new follow / build / think wording in `proxy/go/jev_routing.go`;
  `bench/jevcheck` (wording check, 12 cases).

Elsewhere:

- `~/jev-viz` `f5d1b0e`: jev-viz v1 request ledger.
- `research/`: routing and caching research, JEV inputs, cache-switching simulation,
  TeoBench, Sky and jev-codex-harness reviews.
- `research/where-i-am.pdf` (2026-12-08): status, current vs designed architecture, what to plan
  first.
- 2026-12-08 design session: JEV question, dossier, triggers and rule table agreed (see
  Decisions); `proxy/go/capture.go` deleted.
- 2026-12-08 v1 smoke test (`logs/v1-test.jsonl`, 13 requests, $0.12, `-lease 2`): all four
  triggers fire, every request 200, only the three tier models used, staying on Luna is
  97–99% cached. Found: a trivial tool error escalated to Sol, Luna → Sol → Luna flapping,
  and a design task classified `follow` because of the dossier. Fixes agreed (see Decisions).
  Not explained yet: cached tokens above what the model had seen in the session (turns 3–4),
  and the prompt dropping from 55k to 21k tokens at turn 12.

- 2026-12-08: audited the Pi setup (`research/pi-setup-audit.pdf`), nothing changed yet. The
  cleanup shrinks every request by an estimated 6k tokens, so do it before or after graded
  benchmark runs, not in between.

## Next steps

1. Implement `wastedCacheCost` in `~/jev-viz/tax.js`. The formula in its comment is
   outdated; use `max(0, min(prev.prompt_tokens, cur.prompt_tokens) − cur.cached_tokens)`
   wasted tokens × (input − cached input) of the current model.
2. **Done.** Add Terra to the tier map and check all three IDs and prices on OpenRouter.
3. Pass `session_id` through to OpenRouter.
4. **Done.** Put the `follow` / `build` / `think` question and descriptions into `jev_routing.go`.
5. Re-run the 11 test messages (`bench/data/jev-probs.jsonl`) with the new wording; check
   that "Plan how to fix it…" now comes out `think`. Look at the probabilities before
   picking the up/down bars.
6. **Done.** Tool-error detector: one function with the text rule, tested with the real Pi samples.
7. **Done.** Rule table in code (replaces the old fallback), with tests.
8. Check whether changing reasoning effort keeps the cache warm (one logged test).
9. Add scenario 4 (escalation) to `bench/scenarios/`; record all four scenarios.
10. Build the replay bench; tune the bars and the lease (off / 8 / 16).
11. Implement the dossier and the lease (**done**), then the graded live runs (to do).
12. **Done.** Implement the smoke-test fixes: two judges on a user message, tool errors never up,
    unsure always stays (`research/jev-classification-spec.pdf`).

## Open questions

- **"Yes, go ahead" sits right at the down bar.** With a plan in the dossier, judge B scored
  `follow` at 0.82, 0.72 and 0.75 across three runs and 0.80 in jevcheck; below 0.8 the session
  stays on the expensive model for the whole implementation. Test a down bar of 0.7–0.75 in
  replay.
- **Routing can't beat Luna only on `mixed`:** Luna alone passes it ($0.009). JEV (new
  wording, $0.024) still costs more than Terra only ($0.018), because each switch makes the
  new model pay for the whole chat. A scenario Luna fails (e.g. `failing-loop`) is needed to
  show where routing pays off.

- **Judge A can overrule a surer judge B.** With 8+ words, A saying "go down" at 0.80 beats B
  saying "go up" at 0.99 (follows the spec). Check how often A and B point in opposite
  directions in replay; if it costs quality, let a clear disagreement fall to the unsure row.

- **Images from tools look like a user message.** When a tool result holds an image (e.g.
  `read` of a screenshot), Pi 1.8.0 adds a `user` message "Attached image(s) from tool
  result:" after it (read from Pi's source). The proxy then logs `trigger: user_message` in the
  middle of a tool loop, and that text shows up in the dossier. Not handled yet.
- Whether turn-to-turn cache misses on the same model come from provider hops (check
  `provider_name` via `/api/v1/generation?id=`).
- The cost unit: OpenRouter's docs say both credits and USD.
- Reasoning effort and cache (docs checked 2026-12-08, not tested): changing the request's
  effort field can break the cache. OpenAI documents a `configuration_update` item that keeps
  it (Responses API); OpenRouter reportedly has a Chat Completions form. Test before using.

### Findings 2026-12-08 (checked before any code)

- **Tool failures have no flag.** Pi 1.8.0 sends only `role`, `content`, `tool_call_id` (no
  `isError`). Bash failures end with `Command exited with code N` (also `grep` with no match);
  failed `read`/`edit` are plain error text. Tested with a scripted fake model.
- **JEV `confidence`** matched `(top probability − 1/3) / (2/3)` on 11 answers with 3 options
  (observed, not documented): 0 is an even guess, and the 0.85 threshold means a top
  probability of about 0.90. Only 2 of the 11 passed it. Data: `bench/data/jev-probs.jsonl`.
  This answered the old open question about what `confidence` means.

## Future work

- **Switch bars that depend on chat size.** A switch at 80k tokens throws away far more cache
  than one at 5k, so the bar to switch could rise with the size of the chat. Left out of v1:
  a third thing to tune, and it blurs "does JEV judge well?".
