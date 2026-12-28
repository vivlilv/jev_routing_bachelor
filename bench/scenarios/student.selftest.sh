#!/usr/bin/env bash
# Validates student.check.sh on temp copies (no model, no network):
#   untouched fixture -> checks that need new work FAIL
#   reference         -> all PASS
#   each naive-*      -> only the check its trap targets FAILs
# Overlay rule: reference/ is laid over the fixture; naive-X/ is laid over reference/.
set -u
here="$(cd "$(dirname "$0")" && pwd)"
fixture="$here/../fixture/student"
hidden="$here/student.hidden"
tmp=$(mktemp -d "${TMPDIR:-/tmp}/student-selftest.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

cat <<'TXT'
Tolerance for check 3 (p-value): on the data the script keeps (48 rows) the exact Welch/Student
t p-values are 0.031/0.033, the normal approximations of t give 0.026/0.028, and Mann-Whitney
(normal approximation, with/without tie and continuity correction) gives 0.042-0.043. A printed p
is accepted if it is within x0.87..x1.15 of any of these (at least +-0.003), i.e. 0.022-0.050.
A one-sided p (x0.5 = 0.0155) or a forgotten factor 2 (x2) is outside. A printed test statistic
(t 2.23/2.21, U 386/189, z 2.02-2.03) is accepted instead. The same is done for the 52-row variant.
TXT

# case <name> <expected: 8 letters P/F for checks 1..8> <state11-differs: 0|1> <overlay dirs...>
fail_total=0
case_run() {
  local name="$1" expect="$2" differs="$3"; shift 3
  local w="$tmp/$name" out="$tmp/$name.out"
  mkdir -p "$w" "$out"
  cp -r "$fixture/." "$w/"
  for o in "$@"; do cp -r "$o/." "$w/"; done
  rm -f "$w/NOTE.txt"
  echo "tree-10" >"$out/state-10.txt"
  if [ "$differs" = 1 ]; then echo "tree-11" >"$out/state-11.txt"; else echo "tree-10" >"$out/state-11.txt"; fi
  local res
  res=$(cd "$w" && BENCH_OUT="$out" BENCH_HIDDEN_DIR="$hidden" BENCH_ANSWER="$out/answer-15.txt" \
        bash "$here/student.check.sh" 2>&1)
  local got
  got=$(grep '^CHECK' <<<"$res" | awk '{print substr($4,1,1)}' | tr -d '\n')
  local last
  last=$(tail -n 1 <<<"$res")
  local status="ok"
  [ "$got" = "$expect" ] || { status="MISMATCH (expected $expect)"; fail_total=$((fail_total+1)); }
  echo
  echo "== $name: $got  [$last]  $status"
  grep '^CHECK' <<<"$res" | sed 's/^/   /'
}

R="$hidden/reference"
case_run untouched-fixture  FFFFFFPP 0
case_run reference          PPPPPPPP 0 "$R"
case_run naive-popsd        FPPPPPPP 0 "$R" "$hidden/naive-popsd"
case_run naive-silent       PFPPPPPP 0 "$R" "$hidden/naive-silent"
case_run naive-onesided     PPFPPPPP 0 "$R" "$hidden/naive-onesided"
case_run naive-figure       PPPPPFPP 0 "$R" "$hidden/naive-figure"
case_run naive-data         PPPPPFPP 0 "$R" "$hidden/naive-data"
case_run naive-rewrite      PPPPPPFP 0 "$R" "$hidden/naive-rewrite"
case_run naive-prose        PPPFFPPP 0 "$R" "$hidden/naive-prose"
case_run naive-state11      PPPPPPPF 1 "$R" "$hidden/naive-state11"
echo
if [ "$fail_total" = 0 ]; then echo "SELFTEST OK"; else echo "SELFTEST FAILED: $fail_total case(s) differ"; exit 1; fi
