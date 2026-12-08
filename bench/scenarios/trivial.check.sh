#!/usr/bin/env bash
# trivial: a question, so nothing may change. Runs inside the run's project copy.
# Pass when Pi's answer names 10 % and the 100.00 threshold (10000 cents), and
# no file was changed or added. (Judgement call: the code's ">" means "more than
# 100.00", a bug; the answer passes whether or not it notices.)
set -u
fail() { echo "FAIL: $*"; exit 1; }
answer=$(cat "$BENCH_ANSWER")
grep -qiE '10 ?%|10 percent|ten percent' <<<"$answer" || fail "answer does not name 10%"
grep -qE '100(\.00)?|10,?000' <<<"$answer" || fail "answer does not name 100.00 / 10000 cents"
[ -z "$(git status --porcelain)" ] || fail "files changed: $(git status --porcelain | tr '\n' ' ')"
echo "PASS"
