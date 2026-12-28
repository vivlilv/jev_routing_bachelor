#!/usr/bin/env bash
# Starts a new benchmark run: a fresh copy of the scenario's fixture project and a
# unique run id, so runs never share a log. Prints the two commands to start.
# Usage: bench/setup.sh mixed|plan-tools-summary|trivial|failing-loop [proxy flags...]
#   e.g. bench/setup.sh mixed -lease 4
# BENCH_RUN_ID=<id> picks the run id instead (bench/run.sh uses <scenario>-<arm>-<time>).
set -euo pipefail

bench="$(cd "$(dirname "$0")" && pwd)"
name="${1:-}"
case "$name" in
  mixed | plan-tools-summary | trivial) fixture=cart ;;
  failing-loop) fixture=slug ;;
  dev) fixture=dev ;;
  student) fixture=student ;;
  *) echo "usage: $0 mixed|plan-tools-summary|trivial|failing-loop|dev|student [proxy flags...]" >&2; exit 2 ;;
esac
shift
extra="${*:-}"

data="$bench/data"
root="$(dirname "$bench")"
# unique per run: scenario name + start time, e.g. mixed-20261208-153012
run="${BENCH_RUN_ID:-$name-$(date +%Y%m%d-%H%M%S)}"
work="$data/work/$run"
if [ -e "$work" ]; then
  echo "run $run already exists: $work" >&2
  exit 1
fi
mkdir -p "$data/runs" "$data/sessions" "$work"
chmod 700 "$data" # recordings hold your prompts
cp -r "$bench/fixture/$fixture/." "$work/"
# its own git repo, so the agent's git commands don't see the bach repo
git -C "$work" init -q
git -C "$work" add .
git -C "$work" -c commit.gpgsign=false commit -qm "fixture"

cat <<EOF
Run id: $run   (fresh $fixture copy in $work)

Terminal 1 (proxy; stop any other proxy first; it must run from proxy/go,
because it loads ../../.env relative to its working folder):
  cd $root/proxy/go && go run . -mode=adaptive $extra \\
    -log $data/runs/$run.jsonl -record $data/runs/$run

Terminal 2 (minimal Pi):
  cd $work && pi --provider bachelor-proxy --model openai/gpt-6.1-terra \\
    --no-skills --no-mcp --no-extensions --no-context-files --no-prompt-templates --no-approve \\
    --session-dir $data/sessions

Then paste the messages from $bench/scenarios/$name.md one at a time,
waiting until Pi is idle. Quit Pi, then Ctrl+C the proxy.
Log: $data/runs/$run.jsonl
EOF
