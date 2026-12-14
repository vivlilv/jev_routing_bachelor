#!/usr/bin/env bash
# Runs benchmark scenarios unattended. For each scenario × arm × repeat, one after
# the other (the proxy's port 9999 is fixed): a fresh fixture copy, a proxy of its
# own, Pi fed the scenario's messages, the proxy stopped, the scenario's check.
# At the end: bench/data/results/<batch>/summary.md and summary.json.
#
#   bench/run.sh --scenarios mixed,trivial --arms jev,luna,terra,sol --repeats 3 \
#                [--lease 4] [--max-cost 1.00] [--dry-run] [--yes] [--no-sandbox]
#
# See bench/README.md, "Run unattended".
set -euo pipefail

bench=$(cd "$(dirname "$0")" && pwd)
root=$(dirname "$bench")
data=$bench/data
proxydir=$root/proxy/go # the proxy loads ../../.env relative to its working folder
bin=$data/bin
port=9999

usage() {
  cat <<'EOF'
usage: bench/run.sh --scenarios A,B --arms jev,luna,terra,sol [options]

  --scenarios LIST      scenario names (bench/scenarios/<name>.md)
  --arms LIST           jev (adaptive JEV routing), luna, terra, sol (one model)
  --repeats N           runs per scenario × arm (default 1)
  --lease N             jev arm only: proxy -lease N (default: the proxy's default)
  --max-cost USD        stop the batch once this batch's logs cost more than this
  --prompt-timeout SEC  per message; the run is aborted after it (default 600)
  --max-requests N      per run; the run is aborted at N requests (default 80)
  --dry-run             print the plan and the exact commands, run nothing
  --yes                 don't ask before starting
  --no-sandbox          run Pi without bench/pi-sandbox.sh (Pi can then see your home folder)
EOF
}

die() { echo "run.sh: $*" >&2; exit 1; }

# ---------- arguments ----------
scenarios="" arms_arg="" repeats=1 lease="" max_cost="" dry=0 yes=0
prompt_timeout=600 max_requests=80 sandbox=1
while (($#)); do
  case "$1" in
    --scenarios) scenarios=${2:?}; shift 2 ;;
    --arms) arms_arg=${2:?}; shift 2 ;;
    --repeats) repeats=${2:?}; shift 2 ;;
    --lease) lease=${2:?}; shift 2 ;;
    --max-cost) max_cost=${2:?}; shift 2 ;;
    --prompt-timeout) prompt_timeout=${2:?}; shift 2 ;;
    --max-requests) max_requests=${2:?}; shift 2 ;;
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
[[ -z $lease || $lease =~ ^[0-9]+$ ]] || die "--lease must be a number"
[[ -z $max_cost || $max_cost =~ ^[0-9]+(\.[0-9]+)?$ ]] || die "--max-cost must be a number like 1.00"
[[ $prompt_timeout =~ ^[1-9][0-9]*$ ]] || die "--prompt-timeout must be seconds"
[[ $max_requests =~ ^[1-9][0-9]*$ ]] || die "--max-requests must be a positive number"
for tool in go pi timeout git; do
  command -v "$tool" >/dev/null || die "$tool not found in PATH"
done

# proxy flags for an arm
proxy_args_for() {
  case "$1" in
    jev) echo "-mode=adaptive${lease:+ -lease $lease}" ;;
    *) echo "-mode=fixed -tier $1" ;;
  esac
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
if ((!dry)) && port_open; then
  die "port $port is in use: stop the other proxy first (ss -ltnp | grep $port)"
fi

# ---------- plan ----------
batch=$(date +%Y%m%d-%H%M%S)
results=$data/results/$batch
total_runs=$((${#scenario_list[@]} * ${#arm_list[@]} * repeats))
pairs=()
for s in "${scenario_list[@]}"; do for a in "${arm_list[@]}"; do pairs+=("$s:$a"); done; done

echo
echo "Batch $batch: $total_runs runs, one after the other"
for s in "${scenario_list[@]}"; do
  for a in "${arm_list[@]}"; do
    printf '  %-20s %-6s × %d   %d messages, proxy %s\n' "$s" "$a" "$repeats" "${prompt_count[$s]}" "$(proxy_args_for "$a")"
  done
done
echo "Limits: ${prompt_timeout}s per message, $max_requests requests per run${max_cost:+, batch stops above \$$max_cost}"
echo "Rough cost, from earlier runs in $data/runs:"
"$bin/summarize" -estimate -runs "$data/runs" -repeats "$repeats" "${pairs[@]}"

if ((dry)); then
  echo
  echo "Dry run. Each run would execute (<ts> = start time, <sid> = a new uuid):"
  for s in "${scenario_list[@]}"; do
    mapfile -d '' msgs < <("$bin/prompts" "$bench/scenarios/$s.md")
    for a in "${arm_list[@]}"; do
      run="$s-$a-<ts>"
      sbx=""
      if ((sandbox)); then sbx="$bench/pi-sandbox.sh $data/work/$run $data/runs/$run.out --"; fi
      echo
      echo "# $run  (× $repeats)"
      echo "BENCH_RUN_ID=$run $bench/setup.sh $s"
      echo "(cd $proxydir && $bin/proxy $(proxy_args_for "$a") -log $data/runs/$run.jsonl -record $data/runs/$run) &"
      echo "# wait until 127.0.0.1:$port accepts connections (20 s)"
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

# ---------- process handling ----------
# The proxy runs in the background; Pi runs under `timeout`, which puts itself and
# everything Pi starts (bash tool commands too) into a new process group. Killing
# that group (kill -- -PID) stops all of them at once, so nothing is left behind.
proxy_pid="" pi_pid=""

kill_pi() {
  [[ -n $pi_pid ]] || return 0
  kill -TERM -- "-$pi_pid" 2>/dev/null || true
  for _ in 1 2 3 4 5; do
    kill -0 "$pi_pid" 2>/dev/null || break
    sleep 1
  done
  kill -KILL -- "-$pi_pid" 2>/dev/null || true
  wait "$pi_pid" 2>/dev/null || true
  pi_pid=""
}

stop_proxy() {
  [[ -n $proxy_pid ]] || return 0
  kill -TERM "$proxy_pid" 2>/dev/null || true
  wait "$proxy_pid" 2>/dev/null || true
  proxy_pid=""
}

# A trap runs a command when the script gets a signal or exits. EXIT covers
# errors (set -e) too; INT is Ctrl+C. Background jobs of a script ignore Ctrl+C,
# so without this the proxy would keep running and hold the port.
batch_logs=() run="" meta_written=1
on_exit() {
  kill_pi
  stop_proxy
}
on_interrupt() {
  trap - INT TERM
  echo
  echo "Interrupted: stopping Pi and the proxy."
  kill_pi
  stop_proxy
  ((meta_written)) || write_meta aborted "interrupted"
  summarize_batch
  exit 130
}
trap on_exit EXIT
trap on_interrupt INT TERM

json_str() { # minimal JSON string escaping for our own short texts
  local s=${1//\\/\\\\}
  s=${s//\"/\\\"}
  printf '"%s"' "${s//$'\n'/ }"
}

# fields of the current run, read by write_meta
scenario="" arm="" rep=0 sid="" status="" reason=""
write_meta() {
  status=$1 reason=$2
  cat >"$data/runs/$run.meta.json" <<EOF
{"run": $(json_str "$run"), "batch": $(json_str "$batch"), "scenario": $(json_str "$scenario"),
 "arm": $(json_str "$arm"), "repeat": $rep, "status": $(json_str "$status"), "reason": $(json_str "$reason"),
 "prompts": ${prompt_count[$scenario]}, "session_id": $(json_str "$sid"),
 "proxy_args": $(json_str "$(proxy_args_for "$arm")")}
EOF
  meta_written=1
}

summarize_batch() {
  ((${#batch_logs[@]})) || { echo "No runs, no summary."; return; }
  mkdir -p "$results"
  printf '%s\n' "${batch_logs[@]}" >"$results/logs.txt"
  "$bin/summarize" -out "$results" -title "Batch $batch" "${batch_logs[@]}" >/dev/null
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

# ---------- one run ----------
stop_batch=0
run_one() {
  local work log out ts i n
  status="" reason="" meta_written=0
  ts=$(date +%Y%m%d-%H%M%S)
  run=$scenario-$arm-$ts
  while [[ -e $data/work/$run ]]; do sleep 1; ts=$(date +%Y%m%d-%H%M%S); run=$scenario-$arm-$ts; done
  work=$data/work/$run log=$data/runs/$run.jsonl out=$data/runs/$run.out
  mkdir -p "$out"
  batch_logs+=("$log")
  sid=$(cat /proc/sys/kernel/random/uuid)

  # 1. fresh fixture copy with this run id
  BENCH_RUN_ID=$run "$bench/setup.sh" "$scenario" >"$out/setup.txt"

  # 2. proxy, from proxy/go so it finds ../../.env
  local args
  read -ra args <<<"$(proxy_args_for "$arm")"
  (cd "$proxydir" && exec "$bin/proxy" "${args[@]}" -log "$log" -record "$data/runs/$run") >"$out/proxy.log" 2>&1 &
  proxy_pid=$!
  # wait for the port: poll until a TCP connect works, or give up after 20 s
  local deadline=$((SECONDS + 20))
  until port_open; do
    if ! kill -0 "$proxy_pid" 2>/dev/null || ((SECONDS >= deadline)); then
      stop_proxy
      write_meta aborted "proxy did not start (see $out/proxy.log)"
      return
    fi
    sleep 0.2
  done

  # 3. Pi, one call per message, all in one session
  local sandbox_prefix=()
  if ((sandbox)); then sandbox_prefix=("$bench/pi-sandbox.sh" "$work" "$out" --); fi
  local msgs
  mapfile -d '' msgs < <("$bin/prompts" "$bench/scenarios/$scenario.md")
  for i in "${!msgs[@]}"; do
    n=$((i + 1))
    (cd "$work" && exec timeout --kill-after=10 "$prompt_timeout" "${sandbox_prefix[@]}" "${pi_cmd[@]}" --session-id "$sid" -- "${msgs[$i]}") \
      </dev/null >"$out/answer-$n.txt" 2>"$out/pi-$n.err" &
    pi_pid=$!
    local why="" tick=0
    while kill -0 "$pi_pid" 2>/dev/null; do
      sleep 1
      tick=$((tick + 1))
      if (($(log_lines "$log") >= max_requests)); then
        why="request cap ($max_requests requests)"
      elif ((tick % 5 == 0)) && over_budget; then
        why="batch cost passed \$$max_cost"
        stop_batch=1
      fi
      if [[ -n $why ]]; then kill_pi; break; fi
    done
    if [[ -z $why ]]; then
      local rc=0
      wait "$pi_pid" || rc=$?
      pi_pid=""
      if ((rc == 124 || rc == 137)); then
        why="timeout after ${prompt_timeout}s on message $n"
      elif ((rc != 0)); then
        why="pi exited $rc on message $n (see $out/pi-$n.err)"
      elif ! kill -0 "$proxy_pid" 2>/dev/null; then
        why="proxy died (see $out/proxy.log)"
      fi
    fi
    if [[ -n $why ]]; then
      stop_proxy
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
  elif (cd "$work" && BENCH_ANSWER=$out/answer-${#msgs[@]}.txt BENCH_OUT=$out BENCH_HIDDEN_DIR=$bench/scenarios/$scenario.hidden timeout 600 bash "$check") >"$out/check.txt" 2>&1; then
    write_meta pass ""
  else
    write_meta fail "$(grep -m1 '^FAIL' "$out/check.txt" || echo "check failed, see $out/check.txt")"
  fi
}

# ---------- the batch ----------
done_runs=0
for scenario in "${scenario_list[@]}"; do
  for arm in "${arm_list[@]}"; do
    for ((rep = 1; rep <= repeats; rep++)); do
      if over_budget 2>/dev/null; then stop_batch=1; fi
      if ((stop_batch)); then break 3; fi
      done_runs=$((done_runs + 1))
      echo "[$done_runs/$total_runs] $scenario × $arm #$rep ..."
      run_one
      printf '[%d/%d] %s: %s%s  $%s  %s requests\n' "$done_runs" "$total_runs" "$run" "$status" \
        "${reason:+ ($reason)}" "$("$bin/summarize" -cost "$data/runs/$run.jsonl")" "$(log_lines "$data/runs/$run.jsonl")"
    done
  done
done
if ((stop_batch)); then
  echo "Stopped: this batch's logs cost more than \$$max_cost after $done_runs of $total_runs runs."
fi
summarize_batch
