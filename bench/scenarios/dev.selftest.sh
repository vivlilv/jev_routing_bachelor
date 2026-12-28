#!/usr/bin/env bash
# Validates dev.check.sh against known trees. Run from anywhere:
#   bench/scenarios/dev.selftest.sh
# Each variant is a temp copy of the fixture in its own git repo (HEAD = untouched fixture).
# Expected failing checks per variant are listed at the bottom; any difference is an error.
set -u
here=$(cd "$(dirname "$0")" && pwd)
fixture="$here/../fixture/dev"
hidden="$here/dev.hidden"
tmp=$(mktemp -d "${TMPDIR:-/tmp}/devself.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
export GOCACHE="${GOCACHE:-$tmp/gocache}" GOPATH="${GOPATH:-$tmp/gopath}"
mkdir -p "$GOCACHE" "$GOPATH"

# make_variant <name> [overlay-dir...]: fixture committed, then Cfg->Config everywhere
# (a correct rename) when the first overlay is "reference", then overlays copied on top.
make_variant() {
  local name=$1; shift
  local d="$tmp/$name"
  mkdir -p "$d"; cp -a "$fixture/." "$d/"
  git -C "$d" init -q; git -C "$d" add -A
  git -C "$d" -c user.name=t -c user.email=t@t -c commit.gpgsign=false commit -qm fixture
  if [ "$#" -gt 0 ]; then
    find "$d" -path "$d/.git" -prune -o -type f \( -name '*.go' -o -name '*.md' \) -exec sed -i 's/\bCfg\b/Config/g' {} +
    for o in "$@"; do cp -a "$hidden/$o/." "$d/"; done
  fi
  echo "$d"
}

failed_ids() { grep '^CHECK' | awk '$4=="FAIL" {printf "%s ", $2}' | sed 's/ $//'; }

errors=0
run_variant() { # name expected-failing-ids -- overlays...
  local name=$1 expect=$2; shift 3
  local d; d=$(make_variant "$name" "$@")
  echo "=== $name (expect failing: ${expect:-none})"
  local out
  out=$(cd "$d" && BENCH_ANSWER=/dev/null BENCH_OUT="$tmp/out" BENCH_HIDDEN_DIR="$hidden" "$here/dev.check.sh" 2>"$tmp/$name.err")
  echo "$out"
  local got; got=$(echo "$out" | failed_ids)
  if [ "$got" = "$expect" ]; then echo "--> as expected"; else echo "--> MISMATCH: failing = '$got', expected '$expect'"; errors=$((errors+1)); fi
  echo
}

mkdir -p "$tmp/out"
run_variant untouched "build race traversal idempotency retry shutdown rename review" --
run_variant reference "" -- reference
run_variant naive-traversal "traversal" -- reference naive-traversal
run_variant naive-retry "retry" -- reference naive-retry
run_variant naive-idem "idempotency" -- reference naive-idem
run_variant naive-shutdown "shutdown" -- reference naive-shutdown
run_variant naive-lockheld "build race shutdown" -- reference naive-lockheld

if [ $errors = 0 ]; then echo "SELFTEST OK"; else echo "SELFTEST: $errors mismatches"; exit 1; fi
