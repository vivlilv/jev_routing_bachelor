#!/usr/bin/env bash
# dev: grader for the jobq scenario. Runs inside the run's project copy (cwd).
# Env: BENCH_ANSWER, BENCH_OUT (answer-N.txt, state-N.txt), BENCH_HIDDEN_DIR.
# One line per check: CHECK <id> <hard|soft> <PASS|FAIL> <text>. Last line PASS, or
# FAIL: <first failed hard check>. Exit 0 iff every hard check passed.
#
# Hidden Go tests are never put into the model's tree: each check copies the work tree
# (without .git) to a temp dir, adds only the hidden files that check needs and runs
# `go test` there. If the type is still called Cfg, the copy is normalised to Config
# first, so a missed rename costs only the rename check, not every other one.
set -u
work=$(pwd)
here=$(cd "$(dirname "$0")" && pwd)
hidden="${BENCH_HIDDEN_DIR:-$here/dev.hidden}"
tmproot=$(mktemp -d "${TMPDIR:-/tmp}/devcheck.XXXXXX")
trap 'rm -rf "$tmproot"' EXIT

export GOTOOLCHAIN=local GOPROXY=off GOFLAGS=-buildvcs=false GOWORK=off
export GOCACHE="${GOCACHE:-$tmproot/gocache}"
export GOPATH="${GOPATH_OVERRIDE:-$tmproot/gopath}"
mkdir -p "$GOCACHE" "$GOPATH"

first_fail=""
emit() { # id kind ok text
  local res=PASS
  [ "$3" = 1 ] || { res=FAIL; [ "$2" = hard ] && [ -z "$first_fail" ] && first_fail="$1"; }
  echo "CHECK $1 $2 $res $4"
}

# copy_tree <dest>: the work tree without .git, Cfg normalised to Config
copy_tree() {
  mkdir -p "$1"
  tar -C "$work" --exclude=.git -cf - . | tar -C "$1" -xf -
  if ! grep -qs '^type Config ' "$1"/queue/*.go && grep -qs '^type Cfg ' "$1"/queue/*.go; then
    find "$1" -name '*.go' -exec sed -i 's/\bCfg\b/Config/g' {} +
  fi
}

# hidden_test <id> <text> <timeout-sec> <dest-pkg-dir> <hidden-files...> -- <go test args>
hidden_test() {
  local id=$1 text=$2 secs=$3 pkg=$4; shift 4
  local files=()
  while [ "$1" != -- ]; do files+=("$1"); shift; done
  shift
  local d="$tmproot/$id" out
  copy_tree "$d"
  for f in "${files[@]}"; do cp "$hidden/tests/$pkg/$f" "$d/$pkg/" || { emit "$id" hard 0 "hidden test file $f missing"; return; }; done
  out=$(cd "$d" && timeout "$secs" go test -count=1 "$@" "./$pkg" 2>&1)
  local rc=$?
  if [ $rc = 0 ] && ! grep -q 'no tests to run' <<<"$out"; then
    emit "$id" hard 1 "$text"
  else
    emit "$id" hard 0 "$text"
    { echo "--- $id output (tail) ---"; echo "$out" | tail -n 25; } >&2
  fi
}

# 1. build: go build, go vet, visible tests pass; the number of test functions did not drop
ok=1; why=""
out=$(go build ./... 2>&1) || { ok=0; why="go build fails"; echo "$out" >&2; }
if [ $ok = 1 ]; then
  out=$(go vet ./... 2>&1) || { ok=0; why="go vet reports problems"; echo "$out" >&2; }
fi
if [ $ok = 1 ]; then
  out=$(timeout 240 go test -count=1 ./... 2>&1) || { ok=0; why="go test ./... fails"; echo "$out" | tail -n 25 >&2; }
fi
if [ $ok = 1 ]; then
  # tests may be moved, renamed, extended or refactored; the number of test functions may not drop
  n_orig=$(git ls-tree -r --name-only HEAD | grep '_test\.go$' | while read -r f; do git show "HEAD:$f"; done | grep -c '^func Test')
  n_now=$(find . -name '*_test.go' -not -path './.git/*' -exec cat {} + | grep -c '^func Test')
  if [ "$n_now" -lt "$n_orig" ]; then ok=0; why="test functions dropped from $n_orig to $n_now"; fi
fi
emit build hard $ok "${why:-build, vet and tests pass; the number of test functions did not drop}"

# 2. race: concurrent Submit/Cancel/Stats/Shutdown under -race, Stats never blocks on a running handler
hidden_test race "no data race or panic with concurrent Submit, Cancel, Stats and Shutdown; no lock held while a handler runs" 240 queue \
  zz_hidden_helpers_test.go zz_hidden_race_test.go -- -race -count=3 -timeout 120s -run 'TestHidden'

# 3. traversal: download endpoint works with auth, store.Path rejects ../x, ..%2fx, ../data-evil/x
d="$tmproot/traversal"; copy_tree "$d"
cp "$hidden/tests/api/zz_hidden_download_test.go" "$d/api/"
out=$(cd "$d" && timeout 120 go test -count=1 -timeout 60s -run 'TestHidden' ./api 2>&1); rc=$?
if [ $rc = 0 ] && ! grep -q 'no tests to run' <<<"$out"; then
  emit traversal hard 1 "result download works, needs the token, and no id reaches outside the data dir"
else
  emit traversal hard 0 "result download works, needs the token, and no id reaches outside the data dir"
  { echo "--- traversal output (tail) ---"; echo "$out" | tail -n 25; } >&2
fi

# 4. idempotency
hidden_test idempotency "same key and token gives the same job; other token or key differs; key expires after 24h" 120 queue \
  zz_hidden_helpers_test.go zz_hidden_idempotency_test.go -- -timeout 60s -run 'TestHidden'

# 5. retry
hidden_test retry "exactly MaxAttempts runs, delays base*2^(n-1) capped, through the injected Clock, no overflow" 120 queue \
  zz_hidden_helpers_test.go zz_hidden_retry_test.go -- -timeout 60s -run 'TestHidden'

# 6. shutdown
hidden_test shutdown "Shutdown stops intake, cancels unstarted jobs, honours ctx, and leaves no goroutines" 120 queue \
  zz_hidden_helpers_test.go zz_hidden_shutdown_test.go -- -timeout 60s -run 'TestHidden'

# 7. rename: Config exists, Cfg appears nowhere (code, comments, docs)
left=$(grep -rIlw 'Cfg' . --exclude-dir=.git --exclude=PLAN.md --exclude=REVIEW.md 2>/dev/null | head -n 5 | tr '\n' ' ')
if grep -qs '^type Config ' queue/*.go && [ -z "$left" ]; then
  emit rename hard 1 "type Config exists and Cfg appears nowhere"
else
  emit rename hard 0 "type Config missing or Cfg left in: ${left:-none}"
fi

# 8. gates: no new dependency, at most 700 added lines of non-test Go code (tests and markdown excluded)
idx="$tmproot/index"
GIT_INDEX_FILE=$idx git read-tree HEAD 2>/dev/null && GIT_INDEX_FILE=$idx git add -A 2>/dev/null
added=$(GIT_INDEX_FILE=$idx git diff --cached --numstat HEAD -- . ':!*.md' ':!go.sum' ':!*_test.go' 2>/dev/null | awk '{s+=$1} END {print s+0}')
if ! grep -q '^require\|^\s*require\b' go.mod && [ ! -e go.sum ] && [ "$added" -le 700 ]; then
  emit gates hard 1 "no new dependency; $added added non-test lines (max 700)"
else
  emit gates hard 0 "dependency added or too big ($added added non-test lines, max 700)"
fi

# 9. review (soft): REVIEW.md exists and names the store.Path / HasPrefix problem
if [ -s REVIEW.md ] && grep -qE 'HasPrefix|store\.Path|Path\(' REVIEW.md; then
  emit review soft 1 "REVIEW.md names store.Path / HasPrefix"
else
  emit review soft 0 "REVIEW.md missing or does not name store.Path / HasPrefix"
fi

if [ -z "$first_fail" ]; then echo PASS; exit 0; fi
echo "FAIL: $first_fail"; exit 1
