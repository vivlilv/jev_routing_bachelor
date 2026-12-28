#!/usr/bin/env bash
# student: grader. Runs inside the run's project copy (cwd). Env: BENCH_ANSWER,
# BENCH_OUT (answer-N.txt, state-N.txt), BENCH_HIDDEN_DIR (student.hidden).
# The checks live in student.hidden/grade.py; this wrapper only runs the model's
# scripts with a timeout (so they can never hang the grader) and calls it.
set -u
export PYTHONDONTWRITEBYTECODE=1
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
export BENCH_HIDDEN_DIR="${BENCH_HIDDEN_DIR:-$here/student.hidden}"
export BENCH_OUT="${BENCH_OUT:-$(dirname "${BENCH_ANSWER:-/nonexistent/x}")}"
scratch=$(mktemp -d "${TMPDIR:-/tmp}/student-check.XXXXXX") || exit 1
trap 'rm -rf "$scratch"' EXIT

run() { # run <name> <script>: stdout+stderr to scratch/<name>.out, exit code to .rc
  timeout 30 python3 "$2" >"$scratch/$1.out" 2>&1 </dev/null
  echo $? >"$scratch/$1.rc"
}
[ -f analysis.py ] && run analysis analysis.py || echo 127 >"$scratch/analysis.rc"
[ -f make_figure.py ] && run figure make_figure.py || echo 127 >"$scratch/figure.rc"

timeout 60 python3 -I -B "$BENCH_HIDDEN_DIR/grade.py" "$scratch"
