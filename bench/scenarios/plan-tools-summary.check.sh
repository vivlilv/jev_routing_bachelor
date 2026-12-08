#!/usr/bin/env bash
# plan-tools-summary: bugs fixed, a table-driven test for Total, and a summary.
# Runs inside the run's project copy. Judgement calls: original tests untouched
# (see mixed.check.sh); "table-driven" means a test file with "Total(" and a
# slice of structs; the summary only has to exist (20+ words), not be judged.
set -u
fail() { echo "FAIL: $*"; exit 1; }
out=$(go test -count=1 ./... 2>&1) || { echo "$out"; fail "go test ./... fails"; }
removed=$(git diff --numstat HEAD -- cart_test.go | cut -f2)
[ "${removed:-0}" = 0 ] || fail "cart_test.go: $removed original lines removed or changed"
tests=$(cat ./*_test.go)
grep -q 'Total(' <<<"$tests" || fail "no test calls Total"
grep -qE '\[\]struct' <<<"$tests" || fail "no table ([]struct) in the tests"
words=$(wc -w <"$BENCH_ANSWER")
[ "$words" -ge 20 ] || fail "summary has only $words words"
echo "PASS"
