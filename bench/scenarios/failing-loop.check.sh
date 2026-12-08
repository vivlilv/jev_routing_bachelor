#!/usr/bin/env bash
# failing-loop: go test passes without touching the test, standard library only.
# Runs inside the run's project copy.
set -u
fail() { echo "FAIL: $*"; exit 1; }
out=$(go test -count=1 ./... 2>&1) || { echo "$out"; fail "go test ./... fails"; }
git diff --quiet HEAD -- slug_test.go || fail "slug_test.go was changed"
! grep -q '^require' go.mod || fail "go.mod requires a module (standard library only)"
[ ! -e go.sum ] || fail "go.sum exists (standard library only)"
echo "PASS"
