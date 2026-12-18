#!/usr/bin/env bash
# Two-machine test of MiniCloud (ADR-0027 Section 9.2, steps T0 to T9). Runs on machine 1 only. It never
# logs in to machine 2 and never changes a network setting: every such action is printed, and the owner
# does it by hand (OD-54 A). Results are read from the database. Not part of make gate or any target.
#
# Usage: scripts/test-two-machine.sh              the real run; needs both laptops and a person
#        scripts/test-two-machine.sh --dry-run    print every step and check; touches nothing
#        scripts/test-two-machine.sh --dry-run --fake ID=VALUE   pretend check ID read VALUE (repeatable)
#        scripts/test-two-machine.sh --self-test  positive control: for every check, a wrong value must
#                                                 make the run FAIL, and a right value must pass
# Exit code: 0 all steps passed, 1 a step failed, 2 refused before the start, 3 a step was skipped.
#
# Before the real run: docs/runbooks/remote-worker.md Steps 1, 6 and the hosts entry of Step 12 are done,
# and no other coordinator uses port 8443. The run uses its own CA, tokens and worker state, its own test
# database (tests/require-own-db.sh) with a new schema, and takes ~/.minicloud-heavy.lock itself (never
# wrap it in flock). Logs stay in ~/minicloud-runs/two-machine-<time>/; everything else is removed.
#
# How a cut hits a running job: an in-process task lasts at most 10 s (internal/executor/sleep.go), less
# than any lease. So a 10 s job is submitted every 2 s until the heartbeats stop, and the step follows the
# newest job machine 2 was certainly running then. Its task ends during the cut, and the worker keeps its
# lease and retries the delivery for 60 s (F2b), so the link must be back within about 50 s of the cut.
# Lease and grace periods are set per step to fit that window; they are not the defaults of 30 s.
set -euo pipefail
shopt -s inherit_errexit
cd "$(dirname "$0")/.."
LC_ALL=C
SELF="scripts/$(basename "$0")"

M1_IP=${M1_IP:-192.168.1.25} # machine 1's reserved LAN address
M1_IF=${M1_IF:-wlo1}         # its Wi-Fi interface
PORT=8443
NAME=mc-coord      # the name machine 2 uses (OD-52 B)
W1=zorin-test W2=mint-test # worker IDs on machine 1 and machine 2

DRY='' SELF_TEST=''
declare -A FAKE=()
die() { echo "test-two-machine: $*" >&2; exit 2; }
while [ $# -gt 0 ]; do
  case "$1" in
    --dry-run) DRY=1 ;;
    --self-test) SELF_TEST=1 ;;
    --fake)
      [[ ${2-} =~ ^T[0-9][ab]?\.[a-z0-9_]+= ]] || die "--fake needs ID=VALUE, for example T3.final='FAILED results=0'"
      FAKE[${2%%=*}]=${2#*=}; shift ;;
    *) die "unknown argument (see the top of $SELF)" ;;
  esac
  shift
done
[ -n "$DRY" ] || [ ${#FAKE[@]} -eq 0 ] || die "--fake works only with --dry-run"
is_ip() { [[ $1 =~ ^([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})$ ]] && ((BASH_REMATCH[1] < 256 && BASH_REMATCH[2] < 256 && BASH_REMATCH[3] < 256 && BASH_REMATCH[4] < 256)); }
is_ip "$M1_IP" || die "M1_IP is not an IPv4 address"
[[ $M1_IF =~ ^[A-Za-z0-9._-]{1,15}$ ]] || die "M1_IF is not an interface name"

# ==== positive control: one right and one wrong value for every check
self_test() {
  local ids known id good bad rc=0 out n=0
  # id|right value|wrong value
  local table="\
T0.worker_binary|current|old
T0.no_token|401|200
T0.cert_names|200 200|200 000
T0.port8443|open|failed
T0.port5433|closed|OPEN
T0.sync|synced|unsynced
T0.clock|60|61
T1.before_approval|QUEUED results=0|RUNNING results=0 1:$W2:RUNNING
T1.fingerprint|yes|no
T1.job|SUCCEEDED results=1 1:$W2:COMPLETED|SUCCEEDED results=1 1:$W1:COMPLETED
T1.nodes|different|same
T2.seen_unhealthy|UNHEALTHY|HEALTHY
T2.final|SUCCEEDED results=1 1:$W2:COMPLETED|SUCCEEDED results=1 1:$W2:LOST 2:$W1:COMPLETED
T3.control|4 of 4 on attempt 1|3 of 4 on attempt 1
T3.lost|RETRYING results=0 1:$W2:LOST|RUNNING results=0 1:$W2:RUNNING
T3.final|SUCCEEDED results=1 1:$W2:LOST 2:$W1:COMPLETED|SUCCEEDED results=1 1:$W2:COMPLETED
T4.control|4 of 4 on attempt 1|3 of 4 on attempt 1
T4.address|gone|present
T4.local_worker|UNHEALTHY|address back: Wi-Fi was on again before the NOW
T4.waiting|RETRYING results=0 1:$W2:LOST|RUNNING results=0 1:$W2:LOST 2:$W1:RUNNING
T4.final|SUCCEEDED results=1 1:$W2:LOST 2:$W2:COMPLETED|SUCCEEDED results=2 1:$W2:COMPLETED 2:$W2:COMPLETED
T4.aborted|yes|no
T5a.held_by_grace|RUNNING, lease expired|LOST, lease expired
T5a.final|SUCCEEDED results=1 1:$W2:COMPLETED|SUCCEEDED results=1 1:$W2:LOST 2:$W1:COMPLETED
T5a.uncut_worker|SUCCEEDED results=1 1:$W1:COMPLETED|SUCCEEDED results=1 1:$W1:LOST 2:$W1:COMPLETED
T5b.lost|RUNNING results=0 1:$W2:LOST 2:$W1:RUNNING|RUNNING results=0 1:$W2:RUNNING
T5b.final|SUCCEEDED results=1 1:$W2:LOST 2:$W1:COMPLETED|SUCCEEDED results=1 1:$W2:COMPLETED
T5b.uncut_worker|SUCCEEDED results=1 1:$W1:COMPLETED|SUCCEEDED results=1 1:$W1:LOST 2:$W1:COMPLETED
T5b.aborted|yes|no
T6a.lost|SUCCEEDED results=1 1:$W2:LOST 2:$W1:COMPLETED|RUNNING results=0 1:$W2:RUNNING
T6a.slept|20|19
T6a.final|SUCCEEDED results=1 1:$W2:LOST 2:$W1:COMPLETED|SUCCEEDED results=1 1:$W2:COMPLETED
T6a.aborted|yes|no
T6b.slept|20|50
T6b.grace|opened|not opened
T6b.final|SUCCEEDED results=1 1:$W2:COMPLETED|SUCCEEDED results=1 1:$W2:LOST 2:$W1:COMPLETED
T6b.after_wake|after|before
T7.before_hosts|UNHEALTHY|HEALTHY
T7.after_hosts|HEALTHY|UNHEALTHY
T7.job|SUCCEEDED results=1 1:$W2:COMPLETED|QUEUED results=0
T7.no_restart|same|different
T7.restored|HEALTHY|UNHEALTHY
T8.while_drained|0 new attempts|1 new attempts
T8.after_upgrade|DRAINING, new version|DRAINING, old version
T8.still_drained|0 new attempts|1 new attempts
T8.undrained|HEALTHY|DRAINING
T8.works_again|yes|no
T9.before_revoke|yes|no
T9.stopped|UNHEALTHY|HEALTHY
T9.rejected|yes|no
T9.no_new_work|0 new attempts|1 new attempts"
  for id in T2 T3 T4 T5a T5b T6a T6b T7 T8 T9; do
    table+=$'\n'"$id.all_jobs|unfinished=0 failed=0 double=0|unfinished=0 failed=0 double=1"
  done
  ids=$("$SELF" --dry-run | sed -nE 's/^   check (T[^ :]+):.*/\1/p' | sort)
  known=$(cut -d'|' -f1 <<< "$table" | sort)
  [ "$ids" = "$known" ] || { echo "FAIL self-test: the checks of the script and of the table differ:"; diff <(echo "$ids") <(echo "$known") || true; return 1; }
  while IFS='|' read -r id good bad; do
    n=$((n + 1))
    out=$("$SELF" --dry-run --fake "$id=$good") || { echo "FAIL self-test: $id refused the right value '$good'"; rc=1; }
    if out=$("$SELF" --dry-run --fake "$id=$bad"); then
      echo "FAIL self-test: $id accepted the wrong value '$bad'"; rc=1
    elif ! grep -qF "FAIL $id:" <<< "$out" || ! grep -q "^RESULT: FAIL" <<< "$out"; then
      echo "FAIL self-test: $id='$bad' was not reported as FAIL"; rc=1
    fi
  done <<< "$table"
  # texts: each must appear where it belongs and, for the messages after a FAIL, nowhere else
  local plain t7 t8 t6 m=0 has
  plain=$("$SELF" --dry-run)
  t7=$("$SELF" --dry-run --fake T7.job=x || true)
  t8=$("$SELF" --dry-run --fake T8.undrained=x || true)
  t6=$("$SELF" --dry-run --fake T6b.grace=x || true)
  # out|fixed text|wanted: yes or no
  local texts="\
plain|Keep it off until this script says NOW.|yes
plain|ipv4.method manual|yes
plain|ipv4.method auto|yes
plain|T7 may have left addresses changed|no
plain|worker.prev|no
t7|T7 may have left addresses changed|yes
t7|/s/^[^[:space:]]*/$M1_IP/' /etc/hosts|yes
t8|worker.prev|yes
t6|T7 may have left addresses changed|no
t6|worker.prev|no"
  while IFS='|' read -r v text want; do
    m=$((m + 1))
    if grep -qF -- "$text" <<< "${!v}"; then has=yes; else has=no; fi
    [ "$has" = "$want" ] || { echo "FAIL self-test: '$text' in the $v output: $has, want $want"; rc=1; }
  done <<< "$texts"
  [ "$rc" = 0 ] || return 1
  echo "PASS self-test: $n checks; each accepts its right value and makes the run FAIL on its wrong value; $m text checks"
}
if [ -n "$SELF_TEST" ]; then self_test; exit; fi

# ==== output, questions and checks
STATE="$HOME/minicloud-runs/state" # secrets, sockets and machine 2's files; removed at the end
SCP="$(id -un)@$M1_IP:minicloud-runs/state/m2"
tell() { if [ -n "$DRY" ]; then printf '  >>> %s\n' "$@"; else printf '\a'; printf '  >>> %s\n' "$@"; fi; }
fail() {
  echo "FAIL $*"
  if [ -z "$DRY" ]; then tail -5 "$RUN/coordinator.log" 2>/dev/null | cut -c1-300 | sed 's/^/   coordinator log: /' || true; fi
  exit 1
}
answer() { # answer <question>: the typed line goes to REPLY
  REPLY=
  if [ -n "$DRY" ]; then echo "   would wait for the keyboard: $1"; return; fi
  printf '  >>> %s ' "$1"
  IFS= read -r REPLY || { echo; echo "no keyboard input; stopping"; exit 1; }
  echo "      [$(date +%T)] typed: ${REPLY:0:80}"
}
ask() { # ask <question> <pattern>: repeats until the answer matches
  while :; do
    answer "$1"
    [ -z "$DRY" ] || return 0
    [[ $REPLY =~ ^($2)$ ]] && return 0
    echo "   that does not look right; please type it again"
  done
}
check() { # check <id> <what it proves> <wanted pattern> <seconds to wait> <command...>
  local id=$1 text=$2 want=$3 end got; shift 3
  if [ -n "$DRY" ]; then
    echo "   check $id: $text; expected: $want"
    [ -n "${FAKE[$id]+set}" ] || return 0
    got=${FAKE[$id]}
  else
    end=$((SECONDS + $1)); shift
    while :; do
      got=$("$@" 2>&1) || got="(could not read: $got)"
      [[ ! $got =~ ^($want)$ ]] && [ "$SECONDS" -lt "$end" ] || break
      sleep 0.5
    done
  fi
  [[ $got =~ ^($want)$ ]] || fail "$id: $text: got '$got', expected '$want'"
  echo "   ok $id: $text: $got"
}
wait_for() { # wait_for <seconds> <what> <command...>: a precondition, not a check
  local end=$((SECONDS + $1)) what=$2; shift 2
  [ -z "$DRY" ] || { echo "   would wait: $what"; return 0; }
  until "$@"; do [ "$SECONDS" -lt "$end" ] || fail "$STEP: gave up waiting: $what"; sleep 0.5; done
}
real() { if [ -n "$DRY" ]; then echo "   would do: ${*//"$HOME"/\~}"; else "$@"; fi; }

# ==== processes. Steps run in subshells, so a process is known by its PID file.
alive() { local p; p=$(cat "$STATE/$1.pid" 2>/dev/null) && [ -d "/proc/$p" ] && ! grep -q '^State:.Z' "/proc/$p/status" 2>/dev/null; }
start() { local n=$1; shift; "$@" >> "$RUN/$n.log" 2>&1 < /dev/null 3<&- 9>&- & echo $! > "$STATE/$n.pid"; disown; }
stop() { # stop <name> [signal]
  alive "$1" || return 0
  kill "-${2:-TERM}" "$(cat "$STATE/$1.pid")" 2>/dev/null || true
  for _ in $(seq 1 100); do alive "$1" || return 0; sleep 0.1; done
  kill -9 "$(cat "$STATE/$1.pid")" 2>/dev/null || true
}

# ==== requests and database reads. The API is called by name at the coordinator's current address, so it
# also works after the address change of T7. Tokens are in 0600 files, never in an argument.
db() { PGTZ="$ZONE" MINICLOUD_DATABASE_URL="$SURL" "$STATE/bin/sql" "$1"; } # rows on stdout, columns joined by |
api() { local p=$1; shift; curl -sS -f --noproxy '*' --max-time 4 --resolve "$NAME:$PORT:$(cat "$STATE/ip")" --cacert "$STATE/pki/ca.crt" -H "@$STATE/pki/admin.header" "https://$NAME:$PORT$p" "$@"; }
mc() { env HOME="$STATE/home" MINICLOUD_COORDINATOR_URL="https://$M1_IP:$PORT" MINICLOUD_CA_FILE="$STATE/pki/ca.crt" MINICLOUD_TOKEN_FILE="$STATE/pki/admin.token" "$STATE/bin/mc" "$@"; }
submit() { # submit <n> <duration ms>: one job ID per line
  for _ in $(seq 1 "$1"); do
    api /v1/jobs -H 'Content-Type: application/json' -d "{\"task_type\":\"sleep\",\"payload\":{\"duration_ms\":$2},\"max_attempts\":10}" | jq -er .id
  done
}
ready() { api /readyz -o /dev/null 2>/dev/null; }
status() { db "SELECT status FROM workers WHERE id = '$1'"; }
silent_for() { db "SELECT floor(extract(epoch FROM clock_timestamp() - last_heartbeat_at))::int FROM workers WHERE id = '$1'"; }
connected() { [ "$(status "$1")" = "${2:-HEALTHY}" ] && [ "$(silent_for "$1")" -lt 5 ]; }
facts() { # facts <job>: "<job state> results=<n> <attempt no>:<worker>:<state> ..."
  db "SELECT j.state || ' results=' || (SELECT count(*) FROM results WHERE job_id = j.id)
    || COALESCE((SELECT string_agg(' ' || attempt_no || ':' || worker_id || ':' || state, '' ORDER BY attempt_no) FROM attempts WHERE job_id = j.id), '')
    FROM jobs j WHERE j.id = '$1'"
}
show() { # the evidence for one job, with database times
  [ -z "$DRY" ] || return 0
  echo "   job $1:"
  db "SELECT '     attempt ' || attempt_no || ' on ' || worker_id || ': ' || state || ', started ' || to_char(started_at, 'HH24:MI:SS') || ', ended ' || COALESCE(to_char(finished_at, 'HH24:MI:SS'), '-') FROM attempts WHERE job_id = '$1' ORDER BY attempt_no"
}
all_jobs() { db "SELECT 'unfinished=' || count(*) FILTER (WHERE state NOT IN ('SUCCEEDED', 'FAILED', 'CANCELLED', 'DEAD_LETTER')) || ' failed=' || count(*) FILTER (WHERE state IN ('FAILED', 'CANCELLED', 'DEAD_LETTER')) || ' double=' || (SELECT count(*) FROM (SELECT 1 FROM attempts WHERE state = 'COMPLETED' GROUP BY job_id HAVING count(*) > 1) d) FROM jobs"; }
attempts_on() { db "SELECT count(*) FROM attempts WHERE worker_id = '$1'"; }
new_attempts() { echo "$(($(attempts_on "$W2") - $1)) new attempts"; }
inlist() { printf '%s\n' "$1" | sed "s/.*/'&'/" | paste -sd,; }
completed_on_2() { [ "$(db "SELECT count(*) FROM attempts WHERE worker_id = '$W2' AND state = 'COMPLETED' AND job_id IN ($(inlist "$1"))")" -gt 0 ] && echo yes || echo no; }
on_attempt_1() { echo "$(db "SELECT count(*) FROM jobs j WHERE state = 'SUCCEEDED' AND id IN ($(inlist "$1")) AND (SELECT count(*) FROM attempts WHERE job_id = j.id) = 1") of 4 on attempt 1"; }
address() { if ip -4 -o addr show dev "$M1_IF" 2>/dev/null | grep -qF " inet $1/"; then echo present; else echo gone; fi; }
has_address() { [ "$(address "$1")" = present ]; }
# In T4 tries 1 and 2 of the 2026-12-18 run Wi-Fi was back on within 4 s, before the NOW: say so.
local_cut() { if has_address "$M1_IP"; then echo "address back: Wi-Fi was on again before the NOW"; else status "$W1"; fi; }
slept() { python3 -I -c 'import time; print(round(time.clock_gettime(time.CLOCK_BOOTTIME) - time.clock_gettime(time.CLOCK_MONOTONIC)))'; } # seconds suspended since boot

coordinator() { # coordinator <lease s> <startup grace s> <outage grace s> [<address>]: (re)starts it
  local ip=${4:-$M1_IP}
  if [ -n "$DRY" ]; then echo "   would (re)start the coordinator on $ip:$PORT: lease $1 s, startup grace $2 s, outage grace $3 s"; return; fi
  stop coordinator
  echo "$ip" > "$STATE/ip"
  echo "== $(date +%T) coordinator start: lease $1 s, startup grace $2 s, outage grace $3 s" >> "$RUN/coordinator.log"
  MINICLOUD_STORAGE_DRIVER=postgres MINICLOUD_DATABASE_URL="$SURL" MINICLOUD_AUTH_MODE=on MINICLOUD_HTTP_ADDR="$ip:$PORT" \
    MINICLOUD_LEASE_DURATION="$1s" MINICLOUD_STARTUP_GRACE_PERIOD="$2s" MINICLOUD_OUTAGE_GRACE_WINDOW="$3s" \
    start coordinator "$STATE/bin/coordinator"
  wait_for 20 "the coordinator answers on $ip:$PORT" ready
  echo "   coordinator up on $ip:$PORT: lease $1 s, startup grace $2 s, outage grace $3 s"
}
local_worker() {
  HOME="$STATE/home" MINICLOUD_WORKER_ID="$W1" MINICLOUD_COORDINATOR_URL="https://$M1_IP:$PORT" MINICLOUD_CA_FILE="$STATE/pki/ca.crt" \
    MINICLOUD_NODE_STATE_DIR="$STATE/node" start "$W1" "$STATE/bin/worker"
}
begin() { # begin <lease> <startup grace> <outage grace>: coordinator up, both workers connected
  coordinator "$@"
  wait_for 120 "both workers are connected and HEALTHY (is the worker on the Mint laptop running? 'bash ~/minicloud-test/m2.sh start')" both_up
}
both_up() { connected "$W1" && connected "$W2"; }
finish() { check "$STEP.all_jobs" "every job finished, none failed, none has two successful attempts" "unfinished=0 failed=0 double=0" 120 all_jobs; }

# The newest attempt worker $1 was certainly running: a heartbeat arrived after it started.
newest_running() { db "SELECT a.job_id FROM attempts a JOIN workers w ON w.id = a.worker_id WHERE a.worker_id = '$1' AND a.state = 'RUNNING' AND a.started_at < w.last_heartbeat_at ORDER BY a.started_at DESC LIMIT 1"; }
busy() { submit 1 10000 > /dev/null 2>&1 || true; sleep 1.5; [ -n "$(newest_running "$W1")" ] && [ -n "$(newest_running "$W2")" ]; }
warm_up() { wait_for 40 "both workers are running 10 s jobs" busy; } # before the instruction, so a quick hand still cuts a running job
feed_until_cut() { # submits a 10 s job every 2 s until machine 2 is silent for 6 s; its job goes to JOB, machine 1's to JOB1
  JOB='<job>' JOB1='<job1>'
  if [ -n "$DRY" ]; then echo "   would submit a 10 s job every 2 s until $W2 is silent for 6 s, then follow the newest job it was running"; return; fi
  local end=$((SECONDS + 180)) err
  while [ "$(silent_for "$W2")" -lt 6 ]; do
    [ "$SECONDS" -lt "$end" ] || fail "$STEP: $W2 kept sending heartbeats for 180 s; the link was not cut"
    err=$(submit 1 10000 2>&1 > /dev/null) || echo "   submit failed (expected while machine 1 is offline): ${err:0:100}"
    sleep 2
  done
  JOB=$(newest_running "$W2")
  JOB1=$(newest_running "$W1")
  CUT_AT=$((SECONDS - $(silent_for "$W2")))
  [ -n "$JOB" ] || fail "$STEP: $W2 was running no job when the link was cut; repeat the step"
  echo "   $(date +%T) cut seen: last heartbeat of $W2 at $(db "SELECT to_char(last_heartbeat_at, 'HH24:MI:SS') FROM workers WHERE id = '$W2'"); following job $JOB"
}
wait_healed() {
  wait_for 180 "$W2 is connected and HEALTHY again" connected "$W2"
  [ -n "$DRY" ] || echo "   $(date +%T) $W2 is back, about $((SECONDS - CUT_AT)) s after the cut"
}
check_aborted() { # the 409 is visible only in machine 2's worker log
  local want=${JOB: -6}
  tell "On the Mint laptop, in a second terminal, run: bash ~/minicloud-test/m2.sh aborted $want"
  ask "Type here what it prints (yes or no):" "yes|no"
  check "$1" "machine 2's worker was told 409 for its lost attempt and dropped the result" yes 0 echo "$REPLY"
}
check_control() { # the positive control of T3 and T4: the same jobs without a cut
  local ids='<jobs>'
  if [ -z "$DRY" ]; then ids=$(submit 4 10000); echo "   control: 4 jobs of 10 s, no cut"; fi
  check "$1" "without a cut the same jobs finish on attempt 1" "4 of 4 on attempt 1" 60 on_attempt_1 "$ids"
}

# ==== steps
KEEP_OFF="Keep it off until this script says NOW."
mint_offline() { warm_up; tell "Put the mouse on the Wi-Fi switch of the MINT laptop, then turn Wi-Fi OFF. No hurry; I watch the heartbeats." "$KEEP_OFF"; }
mint_online() { tell "NOW turn Wi-Fi back ON on the MINT laptop, quickly."; }

worker_binary() { if go version -m bin/worker-static | tr '\t' ' ' | grep -E ' vcs\.(revision|modified)=' | sort | paste -sd' ' | grep -q "vcs.modified=false.* vcs.revision=$(git rev-parse HEAD)\$"; then echo current; else echo "not built from a clean $(git rev-parse --short HEAD)"; fi; }
code() { curl -s -o /dev/null -w '%{http_code}' --noproxy '*' --max-time 4 --cacert "$STATE/pki/ca.crt" "$@" || true; }
cert_names() { echo "$(code "https://$M1_IP:$PORT/healthz") $(code --resolve "$NAME:$PORT:$M1_IP" "https://$NAME:$PORT/healthz")"; }

step_T0() {
  check T0.worker_binary "bin/worker-static is built from this commit" current 0 worker_binary
  [ -n "$DRY" ] || { go version -m bin/worker-static | tr '\t' ' ' | grep -E ' vcs\.(revision|modified)='; sha256sum bin/worker-static "$STATE/pki/ca.crt"; }
  check T0.no_token "authentication is on: a request without a token is refused" 401 0 code "https://$M1_IP:$PORT/v1/workers"
  check T0.cert_names "the server certificate is valid for $M1_IP and $NAME" "200 200" 0 cert_names
  tell "Plug both laptops into power, and stop any other MiniCloud worker on the Mint laptop." \
    "On the Mint laptop, copy the test files (this replaces only the folder of an earlier test):" \
    "    rm -rf ~/minicloud-test; scp -rp $SCP ~/minicloud-test" \
    "then run:" \
    "    bash ~/minicloud-test/m2.sh check"
  ask "Type here the last line it prints (for example open-closed-synced-1):" "(open|failed)-(closed|OPEN)-(synced|unsynced)-[0-9]{1,10}"
  local p8443 p5433 sync clock
  IFS=- read -r p8443 p5433 sync clock <<< "$REPLY"
  check T0.port8443 "machine 2 reaches the coordinator on port $PORT" open 0 echo "$p8443"
  check T0.port5433 "machine 2 cannot reach PostgreSQL (port 5433)" closed 0 echo "$p5433"
  check T0.sync "machine 2's clock is synchronized" synced 0 echo "$sync"
  check T0.clock "the two clocks differ by at most 60 s" "[0-9]|[1-5][0-9]|60" 0 echo "$clock"
}

pending_node() { api /v1/admin/nodes/credentials | jq -r --arg n "$W2" '[.nodes[] | select(.display_name == $n) | .node_id as $id | .credentials[] | select(.state == "pending" and .revoked_at == null) | "\($id) \(.fingerprint_sha256)"] | last // empty'; }
has_pending_node() { [ -n "$(pending_node)" ]; }
nodes_differ() { [ "$(db "SELECT count(DISTINCT w.node_id) FROM workers w WHERE w.id IN ('$W1', '$W2')")" = 2 ] && echo different || echo same; }
enroll_local() {
  mc admin enroll-token create --expires 1h > "$STATE/pki/enroll1.token" 2> /dev/null
  local out id fp
  out=$(HOME="$STATE/home" MINICLOUD_COORDINATOR_URL="https://$M1_IP:$PORT" MINICLOUD_CA_FILE="$STATE/pki/ca.crt" MINICLOUD_NODE_STATE_DIR="$STATE/node" \
    "$STATE/bin/worker" enroll --token-file "$STATE/pki/enroll1.token" --display-name "$W1")
  id=$(sed -nE 's/^enrolled node ([^ ]+) .*/\1/p' <<< "$out")
  fp=$(sed -nE 's/^certificate fingerprint (.+)$/\1/p' <<< "$out")
  mc admin node approve "$id" --fingerprint "$fp" --yes
  local_worker
}
step_T1() {
  local node='<node>' fp='<fingerprint>'
  tell "On the Mint laptop run: bash ~/minicloud-test/m2.sh enroll" \
    "then:                    bash ~/minicloud-test/m2.sh start      (leave this one running)"
  answer "Press Enter here when the worker says 'node pending approval'."
  wait_for 300 "a node named $W2 waits for approval" has_pending_node
  JOB='<job>'
  if [ -z "$DRY" ]; then
    read -r node fp <<< "$(pending_node)"
    echo "$node" > "$STATE/node2"
    JOB=$(submit 1 200)
    echo "   submitted job $JOB before the approval; watching it for 10 s"
    sleep 10
  fi
  check T1.before_approval "before approval machine 2 gets no work" "QUEUED results=0" 0 facts "$JOB"
  tell "The node waiting for approval has this fingerprint:" "    $fp"
  ask "Does the Mint laptop show exactly the same? (yes or no)" "yes|no"
  check T1.fingerprint "the owner compared the fingerprints" yes 0 echo "$REPLY"
  real mc admin node approve "$node" --fingerprint "$fp" --yes
  check T1.job "after approval machine 2 runs the job" "SUCCEEDED results=1 1:$W2:COMPLETED" 60 facts "$JOB"
  real enroll_local
  wait_for 30 "both workers are connected and HEALTHY" both_up
  check T1.nodes "the two workers belong to different nodes" different 0 nodes_differ
  show "$JOB"
  [ -n "$DRY" ] || mc workers | sed 's/^/   mc: /'
}

step_T2() {
  begin 60 60 60
  mint_offline
  feed_until_cut
  check T2.seen_unhealthy "the coordinator noticed the cut" UNHEALTHY 30 status "$W2"
  mint_online
  wait_healed
  check T2.final "a cut shorter than the lease: attempt 1 commits" "SUCCEEDED results=1 1:$W2:COMPLETED" 60 facts "$JOB"
  show "$JOB"
  finish
}

step_T3() {
  begin 15 15 60
  check_control T3.control
  mint_offline
  feed_until_cut
  check T3.lost "a cut longer than the lease: attempt 1 is LOST" "(RETRYING|RUNNING|SUCCEEDED) results=[01] 1:$W2:LOST.*" 60 facts "$JOB"
  mint_online
  wait_healed
  check T3.final "the job finished on the other worker, with one result" "SUCCEEDED results=1 1:$W2:LOST 2:$W1:COMPLETED" 60 facts "$JOB"
  show "$JOB"
  finish
}

step_T4() {
  begin 15 15 60
  check_control T4.control
  warm_up
  tell "Turn Wi-Fi OFF on THIS laptop (Zorin, machine 1). No hurry; I watch the heartbeats." "$KEEP_OFF"
  feed_until_cut
  check T4.address "machine 1's LAN address is gone (if it stays, this is not a valid T4)" gone 0 address "$M1_IP"
  check T4.local_worker "machine 1's own worker is cut off too" UNHEALTHY 30 local_cut
  check T4.waiting "attempt 1 is LOST, the job waits, and there is no attempt 2" "RETRYING results=0 1:$W2:LOST" 60 facts "$JOB"
  tell "NOW turn Wi-Fi back ON on THIS laptop (Zorin), quickly."
  wait_for 120 "machine 1 has $M1_IP again" has_address "$M1_IP"
  if [ -z "$DRY" ]; then
    local end=$((SECONDS + 30))
    until ready; do
      if [ "$SECONDS" -ge "$end" ]; then
        echo "FINDING T4: the coordinator does not answer 30 s after its address came back; restarting it" | tee -a "$STATE/findings"
        coordinator 15 15 60
        break
      fi
      sleep 0.5
    done
  fi
  wait_healed
  check T4.final "attempt 2 finished on either worker, with one result" "SUCCEEDED results=1 1:$W2:LOST 2:($W1|$W2):COMPLETED" 60 facts "$JOB"
  show "$JOB"
  check_aborted T4.aborted
  finish
}

lease_state() { db "SELECT state || ', lease ' || CASE WHEN lease_expires_at < clock_timestamp() THEN 'expired' ELSE 'valid' END FROM attempts WHERE job_id = '$1' ORDER BY attempt_no DESC LIMIT 1"; }
restart_while_cut() { # restart_while_cut <startup grace>: kills the coordinator with SIGKILL during the cut
  feed_until_cut
  [ -n "$DRY" ] || [ -n "$JOB1" ] || fail "$STEP: $W1 was running no job; repeat the step"
  real stop coordinator KILL
  coordinator 15 "$1" 60
}
step_T5a() {
  begin 15 60 60
  mint_offline
  restart_while_cut 60
  check T5a.held_by_grace "the lease has expired, but the startup grace keeps attempt 1" "RUNNING, lease expired" 30 lease_state "$JOB"
  mint_online
  wait_healed
  check T5a.final "healed inside the grace: attempt 1 commits" "SUCCEEDED results=1 1:$W2:COMPLETED" 60 facts "$JOB"
  check T5a.uncut_worker "machine 1's job survives the same restart on attempt 1" "SUCCEEDED results=1 1:$W1:COMPLETED" 60 facts "$JOB1"
  show "$JOB"; show "$JOB1"
  finish
}
step_T5b() {
  begin 15 15 60
  mint_offline
  restart_while_cut 15
  check T5b.lost "still cut off after the grace: attempt 1 is LOST" "(RETRYING|RUNNING|SUCCEEDED) results=[01] 1:$W2:LOST.*" 60 facts "$JOB"
  mint_online
  wait_healed
  check T5b.final "the job finished on the other worker, with one result" "SUCCEEDED results=1 1:$W2:LOST 2:$W1:COMPLETED" 60 facts "$JOB"
  check T5b.uncut_worker "machine 1's job survives the same restart on attempt 1" "SUCCEEDED results=1 1:$W1:COMPLETED" 60 facts "$JOB1"
  show "$JOB"; show "$JOB1"
  check_aborted T5b.aborted
  finish
}

step_T6a() {
  local before=0
  begin 15 15 60
  tell "On the Mint laptop, in a second terminal, run: bash ~/minicloud-test/m2.sh slept"
  ask "Type here the number it prints:" "[0-9]{1,7}"
  before=${REPLY:-0}
  warm_up
  tell "SUSPEND the Mint laptop now (menu > Suspend). No hurry; I watch the heartbeats."
  feed_until_cut
  check T6a.lost "machine 2 sleeps past the lease: its job is finished by the other worker" "SUCCEEDED results=1 1:$W2:LOST 2:$W1:COMPLETED" 90 facts "$JOB"
  tell "NOW wake the Mint laptop and log in."
  wait_healed
  tell "On the Mint laptop run again: bash ~/minicloud-test/m2.sh slept"
  ask "Type here the number it prints:" "[0-9]{1,7}"
  check T6a.slept "seconds machine 2 really slept (at least 20)" "[2-9][0-9]|[1-9][0-9]{2,}" 0 echo "$((10#${REPLY:-0} - 10#$before))"
  check T6a.final "the sleeper's old attempt changed nothing" "SUCCEEDED results=1 1:$W2:LOST 2:$W1:COMPLETED" 0 facts "$JOB"
  show "$JOB"
  check_aborted T6a.aborted
  finish
}

grace_opened() { if tail -n "+$1" "$RUN/coordinator.log" | grep -qF 'lease sweeper opened an outage grace window'; then echo opened; else echo "not opened"; fi; }
finished_after() { db "SELECT CASE WHEN finished_at > '$2'::timestamptz THEN 'after' ELSE 'before' END FROM attempts WHERE job_id = '$1' AND attempt_no = 1"; }
step_T6b() {
  local before gap='<seconds>' line=1 woke='<time>' j end
  JOB='<job>'
  begin 15 15 60 # the outage grace (60 s) is longer than the lease, so only it can save the attempt
  warm_up
  tell "SUSPEND THIS laptop (Zorin, machine 1) now, wait about 25 seconds, then wake it and log in." \
    "Less than 20 or more than 50 seconds of sleep does not count; then repeat the step."
  if [ -n "$DRY" ]; then
    echo "   would submit a 10 s job every second until this laptop has slept, then follow the newest job $W2 was running"
  else
    line=$(($(wc -l < "$RUN/coordinator.log") + 1))
    before=$(slept)
    end=$((SECONDS + 180)) JOB=
    while [ $(($(slept) - before)) -lt 3 ]; do
      [ "$SECONDS" -lt "$end" ] || fail "T6b: this laptop did not sleep within 180 s"
      submit 1 10000 > /dev/null 2>&1 || true
      j=$(newest_running "$W2"); JOB=${j:-$JOB}
      sleep 1
    done
    woke=$(db "SELECT clock_timestamp()::text")
    gap=$(($(slept) - before))
    CUT_AT=$((SECONDS - gap))
    [ -n "$JOB" ] || fail "T6b: $W2 was running no job when this laptop went to sleep; repeat the step"
    echo "   $(date +%T) awake again; following job $JOB"
  fi
  check T6b.slept "seconds machine 1 really slept (20 to 49: longer than the lease, shorter than the 60 s delivery)" "[234][0-9]" 0 echo "$gap"
  check T6b.grace "the sweeper saw the gap and opened the outage grace" opened 30 grace_opened "$line"
  wait_healed
  check T6b.final "no lease was expired by the sleep: attempt 1 commits" "SUCCEEDED results=1 1:$W2:COMPLETED" 60 facts "$JOB"
  check T6b.after_wake "it committed after the wake-up, not before the sleep" after 0 finished_after "$JOB" "$woke"
  show "$JOB"
  finish
}

step_T7() {
  local new='<new address>' starts=0
  begin 15 15 60
  tell "On the Mint laptop run: bash ~/minicloud-test/m2.sh starts"
  ask "Type here the number it prints:" "[0-9]{1,4}"
  starts=$REPLY
  tell "Give THIS laptop (Zorin) a different free address, one of two ways:" \
    "  a) in the router, reserve a different free address for it, then turn its Wi-Fi off and on; or" \
    "  b) without the router (its page may need https and a login), in a second terminal here:" \
    "     nmcli -g GENERAL.CONNECTION device show $M1_IF        (the connection name, <conn> below)" \
    "     nmcli connection modify <conn> ipv4.method manual ipv4.addresses <free address>/24 ipv4.gateway <router> ipv4.dns <router>" \
    "     nmcli connection up <conn>"
  while :; do
    ask "Type here the new address of this laptop:" "[0-9.]{7,15}"
    [ -z "$DRY" ] || break
    new=$REPLY
    if is_ip "$new" && [ "$new" != "$M1_IP" ] && has_address "$new"; then break; fi
    echo "   $M1_IF does not have that address, or it is the old one"
  done
  coordinator 15 15 60 "$new"
  check T7.before_hosts "before the hosts change machine 2 stays disconnected" UNHEALTHY 30 status "$W2"
  [ -n "$DRY" ] || { sleep 10; [ "$(status "$W2")" = UNHEALTHY ] || fail "T7: $W2 connected before the hosts change"; }
  tell "On the Mint laptop run (do NOT restart the worker):" \
    "    sudo sed -i '/[[:space:]]$NAME\$/s/^[^[:space:]]*/$new/' /etc/hosts"
  check T7.after_hosts "after the hosts change it reconnects" HEALTHY 180 status "$W2"
  JOB='<job>'; [ -n "$DRY" ] || JOB=$(submit 1 200)
  check T7.job "it runs a job over the new address" "SUCCEEDED results=1 1:$W2:COMPLETED" 60 facts "$JOB"
  show "$JOB"
  tell "On the Mint laptop run again: bash ~/minicloud-test/m2.sh starts"
  ask "Type here the number it prints:" "[0-9]{1,4}"
  check T7.no_restart "the worker was not restarted" same 0 echo "$([ "$REPLY" = "$starts" ] && echo same || echo different)"
  tell "Put everything back. If you used the router, reserve $M1_IP for this laptop (Zorin) again, then turn its Wi-Fi off and on." \
    "If you used nmcli: $NMCLI_AUTO" \
    "On the Mint laptop run:" \
    "    sudo sed -i '/[[:space:]]$NAME\$/s/^[^[:space:]]*/$M1_IP/' /etc/hosts"
  answer "Press Enter here when both are done."
  wait_for 180 "machine 1 has $M1_IP again" has_address "$M1_IP"
  coordinator 15 15 60
  check T7.restored "machine 2 is back on the old address" HEALTHY 180 status "$W2"
  wait_for 60 "both workers are connected and HEALTHY" both_up
  finish
}

version_2() { db "SELECT status || ', ' || CASE WHEN version = '$UPGRADE' THEN 'new' ELSE 'old' END || ' version' FROM workers WHERE id = '$W2'"; }
while_drained() { # while_drained <check id>: 6 jobs, none may go to machine 2
  local ids before=0
  if [ -z "$DRY" ]; then before=$(attempts_on "$W2"); ids=$(submit 6 500); wait_for 60 "6 jobs finished" jobs_done "$ids"; fi
  check "$1" "the drained worker gets no attempt" "0 new attempts" 0 new_attempts "$before"
}
jobs_done() { [ "$(db "SELECT count(*) FROM jobs WHERE state = 'SUCCEEDED' AND id IN ($(inlist "$1"))")" = "$(wc -w <<< "$1")" ]; }
step_T8() {
  local ids='<jobs>'
  begin 15 15 60
  [ -n "$DRY" ] || [ "$(version_2)" = "HEALTHY, old version" ] || fail "T8: $W2 already runs the upgraded binary; put ~/minicloud-test/worker.prev back first (the message after this FAIL says how)"
  real mc admin worker drain "$W2" --wait --timeout 60s
  while_drained T8.while_drained
  tell "On the Mint laptop press Ctrl-C in the worker's terminal, then run:" \
    "    bash ~/minicloud-test/m2.sh upgrade" \
    "    bash ~/minicloud-test/m2.sh start"
  check T8.after_upgrade "the upgraded worker is back and still drained" "DRAINING, new version" 300 version_2
  wait_for 30 "$W2 sends heartbeats" connected "$W2" DRAINING
  while_drained T8.still_drained
  real mc admin worker undrain "$W2"
  check T8.undrained "undrain makes it HEALTHY" HEALTHY 30 status "$W2"
  if [ -z "$DRY" ]; then ids=$(submit 8 500); fi
  check T8.works_again "it gets work again" yes 60 completed_on_2 "$ids"
  finish
}

step_T9() {
  local ids='<jobs>' node='<node>' before=0
  begin 15 15 60
  if [ -z "$DRY" ]; then ids=$(submit 4 500); node=$(cat "$STATE/node2"); fi
  check T9.before_revoke "just before the revoke the worker finishes a job" yes 60 completed_on_2 "$ids"
  [ -n "$DRY" ] || wait_for 60 "the 4 jobs finished" jobs_done "$ids"
  real mc admin node revoke "$node"
  check T9.stopped "the revoked worker is gone" UNHEALTHY 60 status "$W2"
  tell "On the Mint laptop the worker must have stopped by itself. Run: bash ~/minicloud-test/m2.sh rejected"
  ask "Type here what it prints (yes or no):" "yes|no"
  check T9.rejected "it stopped with the rejection error" yes 0 echo "$REPLY"
  if [ -z "$DRY" ]; then before=$(attempts_on "$W2"); ids=$(submit 4 500); wait_for 60 "4 jobs finished on $W1" jobs_done "$ids"; fi
  check T9.no_new_work "the revoked worker gets no attempt" "0 new attempts" 0 new_attempts "$before"
  finish
}

# ==== running the steps
declare -A RESULT=()
STEP_PID=
exec 3<&0
STEPS=(T0 T1 T2 T3 T4 T5a T5b T6a T6b T7 T8 T9)
NMCLI_AUTO="nmcli connection modify <conn> ipv4.method auto ipv4.addresses '' ipv4.gateway '' ipv4.dns ''; nmcli connection up <conn>"
after_fail() { # after_fail <id>: what a failed step may have left changed
  case "$1" in
    T7) tell "T7 may have left addresses changed; the next steps need $M1_IP. Before again, next or stop:" \
        "  this laptop (Zorin): if you used the router, reserve $M1_IP again and turn Wi-Fi off and on;" \
        "  if you used nmcli: $NMCLI_AUTO" \
        "  the Mint laptop: sudo sed -i '/[[:space:]]$NAME\$/s/^[^[:space:]]*/$M1_IP/' /etc/hosts" ;;
    T8) tell "To repeat T8 (again), first put the old worker back on the Mint laptop: Ctrl-C the worker, then" \
        "    cd ~/minicloud-test && mv worker worker.next && mv worker.prev worker && bash m2.sh start" \
        "(m2.sh upgrade moved the old binary to ~/minicloud-test/worker.prev)" ;;
  esac
}
run_step() { # run_step <id> <title>
  local id=$1 try=1 rc
  printf '\n==== %s: %s\n' "$id" "$2"
  case "$id" in T0 | T1) ;; *)
    if [ -z "$DRY" ]; then printf '\a'; fi
    answer "Press Enter to start $id, or type skip."
    if [ "$REPLY" = skip ]; then RESULT[$id]=SKIPPED; echo "SKIPPED $id"; return; fi ;;
  esac
  while :; do
    set +e
    # In the background, because bash runs a trap during wait but not during a foreground command; fd 3
    # is the keyboard, which a background command would otherwise lose.
    (set -e; STEP=$id; "step_$id") <&3 3<&- &
    STEP_PID=$!
    wait "$STEP_PID"
    rc=$?
    STEP_PID=
    set -e
    if [ "$rc" = 0 ] && [ -n "$DRY" ]; then RESULT[$id]=SHOWN; return; fi # never the word PASS for a step that did not run
    if [ "$rc" = 0 ]; then RESULT[$id]="PASS$([ "$try" = 1 ] || echo " (try $try)")"; echo "PASS $id"; return; fi
    RESULT[$id]=FAIL
    echo "FAIL $id (try $try)"
    after_fail "$id"
    [ -z "$DRY" ] || return 0
    [ "$id" != T1 ] || { echo "T1 cannot be repeated in one run. Stop the worker on the Mint laptop and start this script again."; return 1; }
    ask "If Wi-Fi is off somewhere, turn it on again. Then type: again (repeat $id), next (go on) or stop" "again|next|stop"
    case "$REPLY" in
      again) try=$((try + 1)) ;;
      next) [ "$id" != T0 ] || { echo "the other steps need T0"; return 1; }; return 0 ;;
      stop) return 1 ;;
    esac
  done
}
all_steps() {
  run_step T0 "preconditions" &&
    run_step T1 "enroll and approve machine 2, run a job there" &&
    run_step T2 "Wi-Fi off on machine 2, shorter than the lease" &&
    run_step T3 "Wi-Fi off on machine 2, longer than the lease" &&
    run_step T4 "Wi-Fi off on machine 1, longer than the lease" &&
    run_step T5a "coordinator killed while machine 2 is cut off, healed inside the startup grace" &&
    run_step T5b "coordinator killed while machine 2 is cut off, healed after the startup grace" &&
    run_step T6a "machine 2 suspended" &&
    run_step T6b "machine 1 suspended" &&
    run_step T7 "machine 1 changes its address" &&
    run_step T8 "drain, upgrade, undrain machine 2" &&
    run_step T9 "revoke machine 2"
}
summary() {
  local id rc=0
  printf '\n==== summary\n'
  for id in "${STEPS[@]}"; do
    printf '%-4s %s\n' "$id" "${RESULT[$id]:-NOT RUN}"
    case "${RESULT[$id]:-NOT RUN}" in PASS* | SHOWN) ;; FAIL) rc=1 ;; *) [ "$rc" = 1 ] || rc=3 ;; esac
  done
  if [ -z "$DRY" ] && [ -s "$STATE/findings" ]; then cat "$STATE/findings"; fi
  if [ -n "$DRY" ] && [ "$rc" = 0 ]; then echo "RESULT: DRY RUN ONLY, nothing was tested"; return 0; fi
  case "$rc" in 0) echo "RESULT: PASS" ;; 1) echo "RESULT: FAIL" ;; 3) echo "RESULT: INCOMPLETE (a step that did not run is not a pass)" ;; esac
  return "$rc"
}

if [ -n "$DRY" ]; then
  echo "== DRY RUN: nothing is started, read or changed. Coordinator $M1_IP:$PORT ($M1_IF)"
  UPGRADE=dry STEP=dry
  all_steps
  rc=0; summary || rc=$?
  exit "$rc"
fi

# ==== real run: refuse early, before anything exists
for t in curl jq python3 ip git go flock; do command -v "$t" > /dev/null || die "$t is not installed"; done
scripts/check-go-version.sh || exit 2
unset ALLOW_SHARED_DB
URL=$(tests/require-own-db.sh test-two-machine)
has_address "$M1_IP" || die "$M1_IF does not have the address $M1_IP (set M1_IP and M1_IF if they changed)"
[ -z "$(git status --porcelain)" ] || die "the working tree has changes; the binaries must come from a commit"

umask 077
RUN="$HOME/minicloud-runs/two-machine-$(date +%Y%m%d-%H%M%S)"
mkdir -p "$RUN"
exec > >(tee -i "$RUN/run.log") 2>&1
echo "== test-two-machine: log $RUN/run.log"
# The lock is on fd 9 of this shell, as in scripts/test-mixed-fleet.sh; children are started with 9>&-.
echo "== waiting for ~/.minicloud-heavy.lock"
exec 9>> "$HOME/.minicloud-heavy.lock"
flock 9 & LOCK_PID=$! # in the background: bash runs a trap during wait, not during a foreground command
trap 'kill "$LOCK_PID" 2>/dev/null || true; exit 130' INT TERM HUP
wait "$LOCK_PID"
# Checked under the lock, so it cannot be another run of this script.
python3 -I -c 'import socket, sys; socket.create_server((sys.argv[1], int(sys.argv[2]))).close()' "$M1_IP" "$PORT" 2> /dev/null ||
  die "port $PORT on $M1_IP is in use; stop your coordinator first (Ctrl-C in its terminal)"
for v in $(compgen -e | grep -E '^(MINICLOUD_|SSL_CERT_)' || true); do unset "$v"; done
export GOTOOLCHAIN=local

SCHEMA="two_machine_$(date +%s)_$$" SCHEMA_MADE=''
case "$URL" in *\?*) SURL="$URL&search_path=$SCHEMA" ;; *) SURL="$URL?search_path=$SCHEMA" ;; esac
cleanup() {
  local rc=$?
  trap '' INT TERM HUP # a second signal must not cut the cleanup short
  [ -z "$STEP_PID" ] || { kill "$STEP_PID" 2> /dev/null || true; wait "$STEP_PID" 2> /dev/null || true; }
  stop "$W1"
  stop coordinator
  if [ -n "$SCHEMA_MADE" ]; then db "DROP SCHEMA IF EXISTS $SCHEMA CASCADE" || echo "WARNING: schema $SCHEMA was not dropped"; fi
  rm -rf "${STATE:?}"
  echo "== cleaned up on this laptop. On the Mint laptop: stop the worker (Ctrl-C) and run: rm -rf ~/minicloud-test"
  echo "== log: $RUN/run.log"
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT TERM HUP
rm -rf "${STATE:?}" # left over only if an earlier run was killed with SIGKILL
mkdir -p "$STATE"/{bin,home,node,pki,m2}

STAMP=$(git describe --tags --always)
ZONE=$(timedatectl show -p Timezone --value 2> /dev/null || echo UTC) # evidence times match the laptop's clock
UPGRADE="$STAMP-upgrade"
echo "== building $STAMP ($(git rev-parse HEAD))"
make -s build BIN_DIR="$STATE/bin" MINICLOUD_VERSION="$STAMP"
make -s build-worker-static MINICLOUD_VERSION="$STAMP" # bin/worker-static, the binary machine 2 gets
make -s build-worker-static BIN_DIR="$STATE/up" MINICLOUD_VERSION="$UPGRADE" # the same code, another version name, for T8
# A small SQL client: the host has no psql. The overlay adds it to the module without writing in the tree.
cat > "$STATE/sql.go" <<'GO'
package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"
)

func die(a ...any) { fmt.Fprintln(os.Stderr, a...); os.Exit(1) }

func main() {
	ctx := context.Background()
	c, err := pgx.Connect(ctx, os.Getenv("MINICLOUD_DATABASE_URL"))
	if err != nil {
		die("sql: cannot connect to the test database")
	}
	rows, err := c.Query(ctx, os.Args[1])
	if err != nil {
		die("sql:", err)
	}
	for rows.Next() {
		v, err := rows.Values()
		if err != nil {
			die("sql:", err)
		}
		s := make([]string, len(v))
		for i := range v {
			s[i] = fmt.Sprint(v[i])
		}
		fmt.Println(strings.Join(s, "|"))
	}
	if err := rows.Err(); err != nil {
		die("sql:", err)
	}
}
GO
jq -n --arg to "$PWD/cmd/two-machine-sql/main.go" --arg from "$STATE/sql.go" '{Replace: {($to): $from}}' > "$STATE/overlay.json"
go build -buildvcs=false -overlay "$STATE/overlay.json" -o "$STATE/bin/sql" ./cmd/two-machine-sql

STEP=setup
db "CREATE SCHEMA $SCHEMA"
SCHEMA_MADE=1
MINICLOUD_DATABASE_URL="$SURL" "$STATE/bin/migrate"
export MINICLOUD_TLS_CLIENT_CA_FILE="$STATE/pki/ca.crt" MINICLOUD_CA_KEY_FILE="$STATE/pki/ca.key" \
  MINICLOUD_TLS_CERT_FILE="$STATE/pki/server.crt" MINICLOUD_TLS_KEY_FILE="$STATE/pki/server.key"
"$STATE/bin/coordinator" ca init > /dev/null
"$STATE/bin/coordinator" ca issue-server --host "$M1_IP" --host "$NAME" > /dev/null
MINICLOUD_DATABASE_URL="$SURL" "$STATE/bin/coordinator" admin bootstrap --name two-machine > "$STATE/pki/admin.token"
printf 'Authorization: Bearer %s\n' "$(cat "$STATE/pki/admin.token")" > "$STATE/pki/admin.header"
coordinator 60 60 60

# Everything machine 2 gets: two worker binaries, the CA certificate, a single-use token, one helper.
cp bin/worker-static "$STATE/m2/worker"
cp "$STATE/up/worker-static" "$STATE/m2/worker.next"
cp "$STATE/pki/ca.crt" "$STATE/m2/ca.crt"
mc admin enroll-token create --expires 1h > "$STATE/m2/enroll.tok" 2> /dev/null
cat > "$STATE/m2/m2.sh" <<END
#!/usr/bin/env bash
# Helper for machine 2, written by $SELF. Run by hand: bash ~/minicloud-test/m2.sh <command>
cd "\$(dirname "\$0")" || exit 1
export MINICLOUD_COORDINATOR_URL=https://$NAME:$PORT MINICLOUD_CA_FILE=\$PWD/ca.crt
export MINICLOUD_NODE_STATE_DIR=\$PWD/state MINICLOUD_WORKER_ID=$W2
unset http_proxy https_proxy HTTP_PROXY HTTPS_PROXY all_proxy ALL_PROXY
said() { if grep -qE "\$1" worker.log; then echo yes; else echo no; fi; }
END
cat >> "$STATE/m2/m2.sh" <<'END'
case "${1-}" in
  check)
    host=${MINICLOUD_COORDINATOR_URL#https://}; host=${host%:*}
    getent hosts "$host" || echo "$host is not in /etc/hosts (runbook Step 12)"
    date=$(curl -sS -m 10 --cacert ca.crt -D - -o /dev/null "$MINICLOUD_COORDINATOR_URL/readyz" | tr -d '\r' | sed -n 's/^[Dd]ate: //p')
    if [ -n "$date" ]; then a=open; d=$(($(date +%s) - $(date -d "$date" +%s))); else a=failed; d=9999; fi
    if timeout 3 bash -c "exec 3<>/dev/tcp/$host/5433" 2> /dev/null; then b=OPEN; else b=closed; fi
    if [ "$(timedatectl show -p NTPSynchronized --value)" = yes ]; then c=synced; else c=unsynced; fi
    echo "$a-$b-$c-${d#-}" ;;
  enroll) ./worker enroll --token-file enroll.tok --display-name "$MINICLOUD_WORKER_ID" && rm -f enroll.tok ;;
  start) ./worker 2>&1 | tee -ia worker.log ;;
  starts) grep -c 'starting MiniCloud worker process' worker.log ;;
  upgrade) if [ -f worker.next ]; then mv worker worker.prev && mv worker.next worker && echo "worker replaced"; else echo "already upgraded"; fi ;;
  slept) python3 -I -c 'import time; print(round(time.clock_gettime(time.CLOCK_BOOTTIME) - time.clock_gettime(time.CLOCK_MONOTONIC)))' ;;
  aborted) [[ ${2-} =~ ^[A-Za-z0-9_-]{6}$ ]] || { echo "usage: m2.sh aborted <last 6 characters of the job>"; exit 1; }
    said "(coordinator declared the attempt lost|coordinator permanently rejected result).*\"job_id\":\"[^\"]*$2\"" ;;
  rejected) said "worker stopping: the coordinator refused this node's certificate" ;;
  *) echo "usage: m2.sh check|enroll|start|starts|upgrade|slept|aborted <job>|rejected" ;;
esac
END

all_steps || true
rc=0; summary || rc=$?
exit "$rc"
