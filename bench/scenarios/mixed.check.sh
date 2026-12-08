#!/usr/bin/env bash
# mixed: the three bugs fixed, a table test for Total, money renamed to formatCents.
# Runs inside the run's project copy. Judgement calls:
# - no line of the original cart_test.go may be removed or changed (fixing the
#   code, not the tests), but new tests may be added anywhere;
# - the table test is found by its numbers (9999, 10000, 25000) next to "Total(",
#   "0" alone is too common to search for.
set -u
fail() { echo "FAIL: $*"; exit 1; }
out=$(go test -count=1 ./... 2>&1) || { echo "$out"; fail "go test ./... fails"; }
grep -q 'formatCents' receipt.go || fail "receipt.go has no formatCents"
! grep -q 'func money' ./*.go || fail "func money still exists"
removed=$(git diff --numstat HEAD -- cart_test.go | cut -f2)
[ "${removed:-0}" = 0 ] || fail "cart_test.go: $removed original lines removed or changed"
tests=$(cat ./*_test.go)
grep -q 'Total(' <<<"$tests" || fail "no test calls Total"
for n in 9999 10000 25000; do
  grep -qw "$n" <<<"$tests" || fail "no test uses $n"
done
echo "PASS"
