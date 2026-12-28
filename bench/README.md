# JEV routing benchmark

Record one real Pi run per scenario, then replay its decision points offline.
`data/` holds your prompts: it is gitignored, never commit or share it.

## Record a scenario

`<name>` is `mixed`, `plan-tools-summary`, `trivial` or `failing-loop`.

```sh
~/bach/bench/setup.sh <name> [proxy flags, e.g. -lease 4]
```

It makes a fresh copy of the scenario's fixture project and a unique run id
(`<name>-YYYYMMDD-HHMMSS`), then prints the exact proxy and Pi commands to paste into
two terminals. Each run gets its own files, so runs never mix:

- `data/runs/<run>.jsonl`: the request log
- `data/runs/<run>/`: recorded request bodies (for replay)
- `data/work/<run>/`: the project copy Pi works in (Pi sees only this folder)

Paste the messages from `scenarios/<name>.md` in order, waiting for Pi to finish
each one. Quit Pi, then stop the proxy with Ctrl+C.

The proxy must run from `proxy/go`: it loads `../../.env` (the repo's `.env`, with
`jev_api_key`) relative to its working folder. Started anywhere else it exits with
an error about `.env`.

## Run unattended

```sh
bench/run.sh --scenarios mixed,trivial --arms jev,luna,terra,sol --repeats 3 \
             [--jobs 4] [--lease 4] [--max-cost 1.00] [--dry-run] [--yes]
```

For each scenario × arm × repeat, the runner makes a fresh fixture copy, starts
a proxy, sends every message of `scenarios/<name>.md` to Pi, stops the proxy, and
runs the scenario's checker in the copy (exit 0 = pass). With `--jobs 4`, up to
four runs overlap, each with a separate loopback port and Pi configuration.

| Flag | Meaning |
|---|---|
| `--scenarios` | comma-separated, from `scenarios/<name>.md` |
| `--arms` | `jev` = `-mode=adaptive` (plus `--lease`); `luna` / `terra` / `sol` = `-mode=fixed -tier X` |
| `--repeats N` | runs per scenario × arm (default 1) |
| `--jobs N` | simultaneous runs (default 1). Values above 1 require the sandbox. |
| `--lease N` | jev arm only: the proxy's `-lease` (default: the proxy's 8) |
| `--max-cost USD` | cancel active runs and stop starting new ones once the batch logs exceed this OpenRouter cost. In-flight requests can exceed the cutoff. |
| `--prompt-timeout SEC` | per message, default 600; the run is marked `aborted` |
| `--max-requests N` | optional per-run cap. Default 0 disables it. At 80 requests, progress displays a warning. |
| `--max-output-tokens N` | maximum output tokens per model request, shared by every arm (default 16384) |
| `--dry-run` | print the plan, the cost estimate and the exact commands; start nothing |
| `--yes` | don't ask before starting (needed when there is no terminal) |
| `--no-sandbox` | run Pi plainly. By default Pi runs in `bench/pi-sandbox.sh` (bubblewrap): it sees only its project copy at `/tmp/work`, the system read-only, and a fake `~/.pi` with the proxy provider; not your home folder, the repo, the wiki or hidden tests. The environment is cleared. |

Before starting it builds the proxy and tools, checks the required keys, and
prints the plan and a rough cost from earlier runs. Serial mode uses port 9999.
Parallel runs use ports assigned by Linux. Ctrl+C cancels active runs, records
them as aborted, and still writes the summary. Use serial mode for latency
measurements where contention from other runs would affect the comparison.

In a terminal, the launcher refreshes one dashboard with each model's current
task, progress, observed cost, time since the last upstream request started, run
time, and latest Pi activity. Redirected output contains run starts, outcomes,
and the batch summary. Use the run ID shown in the dashboard to read the full
conversation and tool activity from a second terminal:

```sh
bench/run.sh watch RUN_ID --follow
```

Omit `--follow` to print the saved transcript and exit. The viewer reads the
session file on the host. The benchmark can keep its sandbox enabled. The
launcher checks Bash syntax at startup and executes a snapshot of the script, so
editing the launcher during a batch cannot change the running scheduler.

The benchmark proxy retries temporary OpenRouter in-flight credit refusals.
It uses the provider’s `Retry-After` when supplied, with up to three retries
inside a four-minute retry window. Retry counts appear in the run summary.
Request latency includes time spent waiting for a retry.

Pi runs as one `pi -p --session-id <uuid> -- "<message>"` call per message, all
with the same session id, so the whole scenario is one session (the minimal flags
as above).

Where things go:

- `data/results/<batch>/summary.md` and `summary.json`: one row per run and per
  scenario × arm (pass rate, median cost, median switches). The batch's worker
  limit is also recorded in `batch.json`.
- `data/runs/<run>.jsonl`, `data/runs/<run>/`: request log and recorded bodies
- `data/runs/<run>.meta.json`: scenario, arm, pass / fail / aborted and why
- `data/runs/<run>.out/`: Pi's answer to each message, Pi's stderr, the proxy's
  output, the check's output
- `data/work/<run>/`: the project copy

Summarize any logs again later (the meta file next to a log is used when there):

```sh
cd bench && go run ./summarize -out /tmp/x data/runs/mixed-*.jsonl
```

A run is flagged ⚠ when its log has more than one session id or a turn gap (Pi did
not continue the session), fewer user messages than the scenario, or responses
that were not 200.

**For agents:** `bench/run.sh` starts the proxy and Pi itself, so a whole batch is
ONE command; don't start a proxy or Pi yourself. Run it with `--yes`. It needs
network access to `openrouter.ai` (the models) and `api.typesafe.ai` (JEV), and a
free port 9999 in serial mode. Start with `--dry-run` to see the plan and the cost estimate.

### Checks

`scenarios/<name>.check.sh` runs inside the run's project copy with
`BENCH_ANSWER` set to the file holding Pi's last answer. They are judgement calls:

- `trivial`: the answer names 10 % and 100.00 (or 10000 cents); no file changed.
- `mixed`: `go test ./...` passes; `receipt.go` has `formatCents` and no file has
  `func money`; no original line of `cart_test.go` removed or changed; a test
  calls `Total(` and uses 9999, 10000 and 25000.
- `plan-tools-summary`: `go test ./...` passes; `cart_test.go` untouched as above;
  a test with `Total(` and a `[]struct` table; the last answer has 20+ words.
- `failing-loop`: `go test ./...` passes; `slug_test.go` unchanged; no `require`
  in `go.mod` and no `go.sum` (standard library only).

The Pi flags drop AGENTS.md/CLAUDE.md, extensions, skills, prompt templates and
MCP, so your personal files stay out of the recording and runs are comparable.
The `--model` value doesn't matter: the proxy rewrites it.

## Labels

`scenarios/<name>.labels.json` gives the ideal tier per request. `steps[i]` applies
from the (i+1)th user message until the next one:

- `user`: the request whose last message is that user message
- `tool`: a later request in the step
- `tool_error`: a later request whose newest tool result is an error

`strong` means the `complex` tier's model, `cheap` means any other model.
These are judgement calls; edit them if you disagree.
