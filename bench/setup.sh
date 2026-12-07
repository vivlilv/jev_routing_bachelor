#!/usr/bin/env bash
# Creates a fresh copy of a scenario's fixture project under bench/data/work/.
# Usage: bench/setup.sh plan-tools-summary|trivial|failing-loop
set -euo pipefail

bench="$(cd "$(dirname "$0")" && pwd)"
name="${1:-}"
case "$name" in
  plan-tools-summary | trivial) fixture=cart ;;
  failing-loop) fixture=slug ;;
  *) echo "usage: $0 plan-tools-summary|trivial|failing-loop" >&2; exit 2 ;;
esac

data="$bench/data"
# never mix two runs: the proxy appends to the log and numbers turns from 1 again
if [ -e "$data/$name.jsonl" ] || [ -e "$data/$name" ]; then
  echo "A recording of $name already exists. To record it again, first run:" >&2
  echo "  rm -r $data/$name $data/$name.jsonl" >&2
  exit 1
fi

work="$data/work/$name"
rm -rf "$work"
mkdir -p "$work"
chmod 700 "$data" # recordings hold your prompts
cp -r "$bench/fixture/$fixture/." "$work/"
# its own git repo, so the agent's git commands don't see the bach repo
git -C "$work" init -q
git -C "$work" add .
git -C "$work" -c commit.gpgsign=false commit -qm "fixture"
echo "Fresh $fixture fixture: $work"
