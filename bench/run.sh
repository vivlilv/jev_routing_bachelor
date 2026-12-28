#!/usr/bin/env bash
# Runs benchmark scenarios unattended. Each scenario × arm × repeat gets its own
# fixture, proxy, Pi session and grade. --jobs controls how many runs overlap.
# At the end: bench/data/results/<batch>/summary.md and summary.json.
#
#   bench/run.sh --scenarios mixed,trivial --arms jev,luna,terra,sol --repeats 3 \
#                [--jobs 4] [--lease 4] [--max-cost 1.00] [--dry-run] [--yes]
#
# See bench/README.md, "Run unattended".
set -euo pipefail

# Bash reads scripts incrementally. Run a syntax-checked copy so edits on disk
# during a long batch cannot change the rest of the script under the scheduler.
if [[ ${BACH_BENCH_SNAPSHOT:-} != 1 ]]; then
  bench_source=$(<"$0")
  bash -n -c "$bench_source"
  BACH_BENCH_SNAPSHOT=1 exec bash -c "$bench_source" "$0" "$@"
fi
unset BACH_BENCH_SNAPSHOT

bench=$(cd "$(dirname "$0")" && pwd)
root=$(dirname "$bench")
data=$bench/data
proxydir=$root/proxy/go # the proxy loads ../../.env relative to its working folder
bin=$data/bin
port=9999

usage() {
  cat <<'EOF'
usage: bench/run.sh --scenarios A,B --arms jev,luna,terra,sol [options]
       bench/run.sh watch RUN_ID [--follow]

  --scenarios LIST      scenario names (bench/scenarios/<name>.md)
  --arms LIST           jev (adaptive JEV routing), luna, terra, sol (one model)
  --repeats N           runs per scenario × arm (default 1)
  --jobs N              simultaneous runs (default 1; N > 1 requires the sandbox)
  --lease N             jev arm only: proxy -lease N (default: the proxy's default)
  --max-cost USD        stop the batch once this batch's logs cost more than this
  --prompt-timeout SEC  per message; the run is aborted after it (default 600)
  --max-requests N      optional per-run request cap (0 disables it, the default)
  --max-output-tokens N upstream output cap shared by all arms (default 16384)
  --dry-run             print the plan and the exact commands, run nothing
  --yes                 don't ask before starting
  --no-sandbox          run Pi without bench/pi-sandbox.sh (Pi can then see your home folder)
EOF
}

die() { echo "run.sh: $*" >&2; exit 1; }

if [[ ${1:-} == watch ]]; then
  shift
  exec python3 "$bench/observe.py" watch "$data" "$@"
fi

# ---------- arguments ----------
scenarios="" arms_arg="" repeats=1 lease="" max_cost="" dry=0 yes=0
prompt_timeout=600 max_requests=0 max_output_tokens=16384 sandbox=1 jobs=1
while (($#)); do
  case "$1" in
    --scenarios) scenarios=${2:?}; shift 2 ;;
    --arms) arms_arg=${2:?}; shift 2 ;;
    --repeats) repeats=${2:?}; shift 2 ;;
    --jobs) jobs=${2:?}; shift 2 ;;
    --lease) lease=${2:?}; shift 2 ;;
    --max-cost) max_cost=${2:?}; shift 2 ;;
    --prompt-timeout) prompt_timeout=${2:?}; shift 2 ;;
    --max-requests) max_requests=${2:?}; shift 2 ;;
    --max-output-tokens) max_output_tokens=${2:?}; shift 2 ;;
    --dry-run) dry=1; shift ;;
    --yes) yes=1; shift ;;
    --no-sandbox) sandbox=0; shift ;;
    -h | --help) usage; exit 0 ;;
    *) usage >&2; die "unknown argument: $1" ;;
  esac
done
[[ -n $scenarios && -n $arms_arg ]] || { usage >&2; die "--scenarios and --arms are required"; }
IFS=, read -ra scenario_list <<<"$scenarios"
IFS=, read -ra arm_list <<<"$arms_arg"
for s in "${scenario_list[@]}"; do
  [[ -f $bench/scenarios/$s.md ]] || die "no scenario $s (bench/scenarios/$s.md)"
done
for a in "${arm_list[@]}"; do
  [[ $a =~ ^(jev|luna|terra|sol)$ ]] || die "unknown arm $a (jev, luna, terra, sol)"
done
[[ $repeats =~ ^[1-9][0-9]*$ ]] || die "--repeats must be a positive number"
[[ $jobs =~ ^[1-9][0-9]{0,8}$ ]] || die "--jobs must be a positive number (up to 9 digits)"
((sandbox || jobs == 1)) || die "--jobs greater than 1 requires the sandbox"
[[ -z $lease || $lease =~ ^[0-9]+$ ]] || die "--lease must be a number"
[[ -z $max_cost || $max_cost =~ ^[0-9]+(\.[0-9]+)?$ ]] || die "--max-cost must be a number like 1.00"
[[ $prompt_timeout =~ ^[1-9][0-9]*$ ]] || die "--prompt-timeout must be seconds"
[[ $max_requests =~ ^(0|[1-9][0-9]*)$ ]] || die "--max-requests must be a nonnegative integer"
[[ $max_output_tokens =~ ^[1-9][0-9]*$ ]] || die "--max-output-tokens must be a positive number"
for tool in go pi timeout git setsid pkill python3; do
  command -v "$tool" >/dev/null || die "$tool not found in PATH"
done
if ((sandbox)); then
  command -v bwrap >/dev/null || die "bwrap not found in PATH"
  [[ -x $bench/pi-sandbox.sh ]] || die "benchmark sandbox script is missing or not executable"
fi

# proxy flags for an arm
proxy_args_for() {
  case "$1" in
    jev) printf '%s ' "-mode=adaptive${lease:+ -lease $lease}" ;;
    *) printf '%s ' "-mode=fixed -tier $1" ;;
  esac
  echo "-max-output-tokens $max_output_tokens -retry-credit-hold"
}

# Pi's command for one message, minus the message (per-call --session-id, so
# every call continues the same session; checked in the Milestone 0 spike)
pi_cmd=(pi -p --provider bachelor-proxy --model openai/gpt-6.1-terra
  --no-skills --no-mcp --no-extensions --no-context-files --no-prompt-templates --no-approve)
# Pi runs inside bench/pi-sandbox.sh (no view of your home folder), where the run's
# sessions folder is /tmp/sessions; --no-sandbox runs it plainly.
if ((sandbox)); then pi_cmd+=(--session-dir /tmp/sessions); else pi_cmd+=(--session-dir "$data/sessions"); fi

# In the sandbox Pi gets a dummy key, so the proxy must hold the OpenRouter key itself.
if ((sandbox)) && ! grep -q '^openrouter_api_key=.' "$root/.env" 2>/dev/null; then
  die "no openrouter_api_key in $root/.env (the sandboxed Pi has only a dummy key). Add it once, without printing it:
  printf 'openrouter_api_key=%s\\n' \"\$(pi auth print-bearer-token --provider openrouter)\" >> $root/.env
or run with --no-sandbox"
fi

# ---------- build once per batch ----------
mkdir -p "$bin" "$data/runs" "$data/results"
chmod 700 "$data" # logs and recordings hold your prompts
echo "building proxy and bench tools..."
(cd "$proxydir" && go build -o "$bin/proxy" .)
(cd "$bench" && go build -o "$bin/summarize" ./summarize && go build -o "$bin/prompts" ./prompts)

# messages of each scenario, parsed from its .md (the single source of truth)
declare -A prompt_count
for s in "${scenario_list[@]}"; do
  prompt_count[$s]=$("$bin/prompts" -count "$bench/scenarios/$s.md")
done

# ---------- preflight: key and port ----------
# -preflight loads ../../.env, checks the flags and that jev_api_key is set, and exits
for a in "${arm_list[@]}"; do
  read -ra args <<<"$(proxy_args_for "$a")"
  if ! msg=$(cd "$proxydir" && "$bin/proxy" "${args[@]}" -preflight 2>&1); then
    die "proxy preflight for arm $a failed: $msg
  Put jev_api_key=... in $root/.env (or export it) before running the jev arm."
  fi
done
port_open() { (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; }
if ((!dry && jobs == 1)) && port_open; then
  die "port $port is in use: stop the other proxy first (ss -ltnp | grep $port)"
fi

# ---------- plan ----------
batch=$(date +%Y%m%d-%H%M%S)
results=$data/results/$batch
total_runs=$((${#scenario_list[@]} * ${#arm_list[@]} * repeats))
pairs=()
for s in "${scenario_list[@]}"; do for a in "${arm_list[@]}"; do pairs+=("$s:$a"); done; done

echo
echo "Batch $batch: $total_runs runs, up to $jobs at a time"
for s in "${scenario_list[@]}"; do
  for a in "${arm_list[@]}"; do
    printf '  %-20s %-6s × %d   %d messages, proxy %s\n' "$s" "$a" "$repeats" "${prompt_count[$s]}" "$(proxy_args_for "$a")"
  done
done
request_limit="no request cap"
if ((max_requests)); then request_limit="$max_requests requests per run"; fi
echo "Limits: ${prompt_timeout}s per message, $request_limit${max_cost:+, batch stops above \$$max_cost}"
echo "Rough cost, from earlier runs in $data/runs:"
"$bin/summarize" -estimate -runs "$data/runs" -repeats "$repeats" "${pairs[@]}"

if ((dry)); then
  echo
  echo "Dry run. Each run would execute (<ts> = start time, <sid> = a new uuid):"
  proxy_port=$port
  if ((jobs > 1)); then proxy_port=0; fi
  for s in "${scenario_list[@]}"; do
    mapfile -d '' msgs < <("$bin/prompts" "$bench/scenarios/$s.md")
    for a in "${arm_list[@]}"; do
      run="$s-$a-<ts>"
      sbx=""
      if ((sandbox)); then
        sbx="$bench/pi-sandbox.sh $data/work/$run $data/runs/$run.out --"
        if ((jobs > 1)); then sbx="env BENCH_PROXY_BASE_URL=http://<proxy-address>/v1 $sbx"; fi
      fi
      echo
      echo "# $run  (× $repeats)"
      echo "BENCH_RUN_ID=$run $bench/setup.sh $s"
      echo "(cd $proxydir && $bin/proxy $(proxy_args_for "$a") -port $proxy_port -ready-file $data/runs/$run.out/proxy.ready -log $data/runs/$run.jsonl -record $data/runs/$run) &"
      echo "# wait for proxy.ready to contain the bound address (20 s)"
      for m in "${msgs[@]}"; do
        printf '(cd %s && timeout --kill-after=10 %s %s %s --session-id <sid> -- %q)\n' \
          "$data/work/$run" "$prompt_timeout" "$sbx" "${pi_cmd[*]}" "$m"
      done
      echo "# stop the proxy"
      if [[ -f $bench/scenarios/$s.check.sh ]]; then
        echo "(cd $data/work/$run && BENCH_ANSWER=$data/runs/$run.out/answer-${#msgs[@]}.txt BENCH_OUT=$data/runs/$run.out BENCH_HIDDEN_DIR=$bench/scenarios/$s.hidden bash $bench/scenarios/$s.check.sh)"
      else
        echo "# no $s.check.sh: result 'unchecked'"
      fi
    done
  done
  echo
  echo "Then: $bin/summarize -out $results <this batch's logs>"
  exit 0
fi

if ((!yes)); then
  [[ -t 0 ]] || die "not a terminal, so I can't ask: pass --yes to start"
  read -rp "Start $total_runs runs? [y/N] " answer
  [[ $answer =~ ^[yY] ]] || { echo "Nothing started."; exit 0; }
fi

# ---------- worker process handling ----------
# Each command gets a Linux session so cancellation also reaches process groups
# that graders create with their own timeouts.
proxy_pid="" task_pid=""
kill_task() {
  [[ -n $task_pid ]] || return 0
  pkill -TERM -s "$task_pid" 2>/dev/null || true
  kill -TERM "$task_pid" 2>/dev/null || true
  for _ in 1 2 3 4 5; do
    kill -0 "$task_pid" 2>/dev/null || break
    sleep 1
  done
  pkill -KILL -s "$task_pid" 2>/dev/null || true
  wait "$task_pid" 2>/dev/null || true
  task_pid=""
}

wait_task() {
  local rc=0
  wait "$task_pid" || rc=$?
  if ((rc == 124 || rc == 137)); then
    pkill -KILL -s "$task_pid" 2>/dev/null || true
  fi
  task_pid=""
  return "$rc"
}

stop_proxy() {
  [[ -n $proxy_pid ]] || return 0
  kill -TERM "$proxy_pid" 2>/dev/null || true
  wait "$proxy_pid" 2>/dev/null || true
  proxy_pid=""
}

worker_exit() {
  kill_task
  stop_proxy
}

worker_cancel() {
  local why=interrupted
  [[ ! -s $results/stop-reason ]] || why=$(<"$results/stop-reason")
  worker_exit
  write_meta aborted "$why"
  exit 0
}

json_str() { # minimal JSON string escaping for our own short texts
  local s=${1//\\/\\\\}
  s=${s//\"/\\\"}
  printf '"%s"' "${s//$'\n'/ }"
}

# fields of the current run, read by write_meta
scenario="" arm="" rep=0 sid="" status="" reason="" run_started=0
write_meta() {
  status=$1 reason=$2
  cat >"$data/runs/$run.meta.json.tmp" <<EOF
{"run": $(json_str "$run"), "batch": $(json_str "$batch"), "scenario": $(json_str "$scenario"),
 "arm": $(json_str "$arm"), "repeat": $rep, "status": $(json_str "$status"), "reason": $(json_str "$reason"),
 "prompts": ${prompt_count[$scenario]}, "session_id": $(json_str "$sid"), "started_at": $run_started,
 "proxy_args": $(json_str "$(proxy_args_for "$arm")")}
EOF
  mv -f "$data/runs/$run.meta.json.tmp" "$data/runs/$run.meta.json"
}

summarize_batch() {
  ((${#batch_logs[@]})) || { echo "No runs, no summary."; return; }
  mkdir -p "$results"
  printf '%s\n' "${batch_logs[@]}" >"$results/logs.txt"
  "$bin/summarize" -out "$results" -title "Batch $batch (jobs=$jobs)" "${batch_logs[@]}" >/dev/null
  echo
  cat "$results/summary.md"
  echo
  echo "Results: $results/summary.md (and summary.json)"
}

batch_cost() { "$bin/summarize" -cost "${batch_logs[@]}"; }
over_budget() { # true when --max-cost is set and the batch's logs cost more
  [[ -n $max_cost ]] || return 1
  awk -v c="$(batch_cost)" -v m="$max_cost" 'BEGIN { exit !(c > m) }'
}
log_lines() { [[ -f $1 ]] && wc -l <"$1" || echo 0; }

write_progress() {
  local file=$data/runs/$run.out/progress
  printf '%s\n' "$1" "$2" "$3" "$(date +%s)" "$4" >"$file.tmp"
  mv -f "$file.tmp" "$file"
}

# ---------- one run ----------
run_one() {
  # The parent prepares these paths and a fallback aborted grade before spawning.
  local work=$data/work/$run log=$data/runs/$run.jsonl out=$data/runs/$run.out
  local address proxy_port=$port deadline
  local i n requests_before

  if ((jobs > 1)); then proxy_port=0; fi
  BENCH_RUN_ID=$run setsid "$bench/setup.sh" "$scenario" >"$out/setup.txt" 2>&1 &
  task_pid=$!
  if ! wait_task; then
    write_meta aborted "fixture setup failed (see $out/setup.txt)"
    return
  fi

  local args
  read -ra args <<<"$(proxy_args_for "$arm")"
  (cd "$proxydir" && exec "$bin/proxy" "${args[@]}" -port "$proxy_port" \
    -ready-file "$out/proxy.ready" -log "$log" -record "$data/runs/$run") >"$out/proxy.log" 2>&1 &
  proxy_pid=$!
  deadline=$((SECONDS + 20))
  until [[ -s $out/proxy.ready ]]; do
    if ! kill -0 "$proxy_pid" 2>/dev/null || ((SECONDS >= deadline)); then
      write_meta aborted "proxy did not start (see $out/proxy.log)"
      return
    fi
    sleep 0.2
  done
  address=$(<"$out/proxy.ready")
  if [[ ! $address =~ ^127\.0\.0\.1:[0-9]+$ ]] || ! kill -0 "$proxy_pid" 2>/dev/null; then
    write_meta aborted "proxy did not publish a live loopback address (see $out/proxy.log)"
    return
  fi
  if ((jobs > 1)); then export BENCH_PROXY_BASE_URL="http://$address/v1"; fi

  # 3. Pi, one call per message, all in one session
  local sandbox_prefix=()
  if ((sandbox)); then sandbox_prefix=("$bench/pi-sandbox.sh" "$work" "$out" --); fi
  local msgs
  mapfile -d '' msgs < <("$bin/prompts" "$bench/scenarios/$scenario.md")
  for i in "${!msgs[@]}"; do
    n=$((i + 1))
    requests_before=$(log_lines "$log")
    if ((max_requests && requests_before >= max_requests)); then
      write_meta aborted "request cap ($max_requests requests)"
      return
    fi
    write_progress message "$n/${#msgs[@]}" "$requests_before" "${msgs[$i]}"
    (cd "$work" && exec setsid timeout --kill-after=10 "$prompt_timeout" "${sandbox_prefix[@]}" "${pi_cmd[@]}" --session-id "$sid" -- "${msgs[$i]}") \
      </dev/null >"$out/answer-$n.txt" 2>"$out/pi-$n.err" &
    task_pid=$!
    local why="" rc=0
    while ((max_requests)) && kill -0 "$task_pid" 2>/dev/null; do
      sleep 1
      if (($(log_lines "$log") >= max_requests)) && kill -0 "$task_pid" 2>/dev/null; then
        why="request cap ($max_requests requests)"
        kill_task
        break
      fi
    done
    if [[ -z $why ]]; then
      wait_task || rc=$?
      if ((rc == 124 || rc == 137)); then
        why="timeout after ${prompt_timeout}s on message $n"
      elif ((rc != 0)); then
        why="pi exited $rc on message $n (see $out/pi-$n.err)"
      elif ! kill -0 "$proxy_pid" 2>/dev/null; then
        why="proxy died (see $out/proxy.log)"
      fi
    fi
    if [[ -n $why ]]; then
      write_meta aborted "$why"
      return
    fi
    # state after message n: a hash of the whole work tree (own index file, so the
    # run's git index stays untouched). Graders compare steps, e.g. "step 11 changed nothing".
    GIT_INDEX_FILE=$out/.state-index git -C "$work" add -A >/dev/null 2>&1 || true
    GIT_INDEX_FILE=$out/.state-index git -C "$work" write-tree >"$out/state-$n.txt" 2>/dev/null || true
    rm -f "$out/.state-index"
  done

  # 4. stop the proxy
  stop_proxy

  # 5. grade
  local check=$bench/scenarios/$scenario.check.sh
  if [[ ! -f $check ]]; then
    write_meta unchecked ""
    return
  fi
  write_progress grading "${#msgs[@]}/${#msgs[@]}" "$(log_lines "$log")" ""
  (cd "$work" && BENCH_ANSWER=$out/answer-${#msgs[@]}.txt BENCH_OUT=$out \
    BENCH_HIDDEN_DIR=$bench/scenarios/$scenario.hidden exec setsid timeout --kill-after=10 600 bash "$check") >"$out/check.txt" 2>&1 &
  task_pid=$!
  local grade_rc=0
  wait_task || grade_rc=$?
  case $grade_rc in
    0) write_meta pass "" ;;
    124|137) write_meta aborted "grader timed out (see $out/check.txt)" ;;
    *) write_meta fail "$(grep -m1 '^FAIL' "$out/check.txt" || echo "check failed, see $out/check.txt")" ;;
  esac
}

# ---------- batch scheduler ----------
mkdir "$results"
printf '{"jobs": %s}\n' "$jobs" >"$results/batch.json"
declare -a batch_logs=()
declare -A workers=()
started=0 stop_reason="" dashboard=0 dashboard_open=0
if [[ -t 1 && ${TERM:-dumb} != dumb ]]; then dashboard=1; fi

close_dashboard() {
  if ((dashboard_open)); then
    printf '\033[?1049l'
    dashboard_open=0
  fi
}

start_run() {
  close_dashboard
  run=$scenario-$arm-$(date +%Y%m%d-%H%M%S)
  if [[ -e $data/runs/$run.out || -e $data/work/$run ]]; then
    run=$scenario-$arm-$(date +%Y%m%d-%H%M%S%N)
  fi
  sid=$(cat /proc/sys/kernel/random/uuid)
  run_started=$(date +%s)
  local log=$data/runs/$run.jsonl
  mkdir "$data/runs/$run.out"
  (umask 077; : >"$log")
  write_meta aborted "worker exited before reporting"
  write_progress setup "0/${prompt_count[$scenario]}" 0 ""
  batch_logs+=("$log")
  started=$((started + 1))
  printf '[%d/%d] %s × %s #%d · %s\n' "$started" "$total_runs" "$scenario" "$arm" "$rep" "$run"
  (
    trap worker_exit EXIT
    trap worker_cancel TERM
    run_one
    printf '%s: %s%s  $%s  %s requests\n' "$run" "$status" \
      "${reason:+ ($reason)}" "$("$bin/summarize" -cost "$log")" "$(log_lines "$log")"
  ) >"$data/runs/$run.out/result" 2>&1 &
  workers[$!]=$run
}

reap_workers() {
  local pid
  for pid in "${!workers[@]}"; do
    if ! kill -0 "$pid" 2>/dev/null; then
      close_dashboard
      wait "$pid" || true
      cat "$data/runs/${workers[$pid]}.out/result"
      unset 'workers[$pid]'
    fi
  done
}

stop_workers() {
  local pid
  close_dashboard
  (("${#workers[@]}")) || return 0
  printf '%s\n' "${stop_reason:-batch scheduler exited}" >"$results/stop-reason"
  for pid in "${!workers[@]}"; do kill -TERM "$pid" 2>/dev/null || true; done
  for pid in "${!workers[@]}"; do
    while kill -0 "$pid" 2>/dev/null; do wait "$pid" || true; done
    wait "$pid" 2>/dev/null || true
  done
  workers=()
}

poll_batch() {
  reap_workers
  if [[ -z $stop_reason ]] && over_budget; then
    stop_reason="batch cost passed \$$max_cost"
  fi
}

wait_for_progress() {
  if [[ -z $stop_reason ]] && ((dashboard && ${#workers[@]})); then
    if ((!dashboard_open)); then
      printf '\033[?1049h'
      dashboard_open=1
    fi
    if ! python3 "$bench/observe.py" progress --dashboard "$data" "${workers[@]}"; then
      close_dashboard
      dashboard=0
      printf 'run.sh: progress display failed; batch is still running\n' >&2
    fi
  fi
  sleep 1
  poll_batch
}

trap stop_workers EXIT
trap 'stop_reason=interrupted' INT TERM
for scenario in "${scenario_list[@]}"; do
  for arm in "${arm_list[@]}"; do
    for ((rep = 1; rep <= repeats; rep++)); do
      poll_batch
      while [[ -z $stop_reason ]] && (("${#workers[@]}" >= jobs)); do
        wait_for_progress
      done
      [[ -z $stop_reason ]] || break 3
      start_run
    done
  done
done
while [[ -z $stop_reason ]] && (("${#workers[@]}")); do
  wait_for_progress
done
close_dashboard
if [[ -n $stop_reason ]]; then
  echo "Stopped: $stop_reason after starting $started of $total_runs runs."
  stop_workers
fi
summarize_batch
if [[ $stop_reason == interrupted ]]; then exit 130; fi
