#!/usr/bin/env bash
# make test-mixed-fleet: old and new workers run together against this tree's coordinator (ADR-0026
# Section 11 "Mixed-fleet test", the V3-3 exit criterion). Real binaries, real PostgreSQL, loopback
# only, no containers. Not part of make test-db. Steps:
#   1. build the <old-tag> worker (default v1.4.0) and the <v32-commit> worker (default e881a2b, the last
#      commit before V3-3 code) in a throwaway worktree under ~/mc-mut-claude, and this tree's binaries
#      with make build; control (a): go version -m must name the expected commit for each worker;
#   2. auth off: old-1 (<old-tag>) and new-1 share 40 echo jobs, both stay HEALTHY on their own
#      heartbeats, old-1 is killed with SIGKILL mid-run and its attempts succeed on new-1;
#   3. auth on: v32-1 (<v32-commit>) and new-2 under one enrolled node certificate share 40 echo jobs;
#      new-2 is drained and undrained with mc; the <old-tag> worker is refused with the OD-48 B log line;
#   4. control (b): step 2 again with a coordinator whose heartbeat answers 400 to an unknown worker
#      version (patched in the throwaway worktree only) must FAIL. MIXED_FLEET_BREAK=1 runs only that.
#   5. cleanup, also on failure, SIGINT, SIGTERM and SIGHUP: processes, schemas, worktree, temp directory.
# Differences from the ADR text: (i) the kill and drain steps use the built-in sleep task, because an
# echo attempt ends too fast to be caught running; (ii) a successful attempt is stored as COMPLETED
# (SUCCEEDED is the job state), so "no two SUCCEEDED attempts" is checked on COMPLETED; (iii) the
# off step also checks HEALTHY after the worker timeout: a v1.4.0 worker whose heartbeats are
# refused still finishes fast jobs, so without this check control (b) would pass unseen.
# Skips (exit 0) when MINICLOUD_TEST_DATABASE_URL is unset; otherwise the URL must pass
# tests/require-own-db.sh, and the shared minicloud_test is refused even with ALLOW_SHARED_DB=1.
# Takes ~/.minicloud-heavy.lock itself: never wrap it in flock.
# Usage: scripts/test-mixed-fleet.sh [<old-tag> [<v32-commit>]]
set -euo pipefail
shopt -s inherit_errexit
cd "$(dirname "$0")/.."
OLD_TAG=${1-v1.4.0}
V32=${2-e881a2b}
# The same rule as scripts/test-compat.sh: a plain name of at most 64 bytes, checked before any
# worktree, schema or process exists (exit 2).
LC_ALL=C
for ref in "$OLD_TAG" "$V32"; do
  bad=""
  case "$ref" in ''|-*|*[!A-Za-z0-9._-]*) bad=1 ;; esac
  if [ -n "$bad" ] || [ "${#ref}" -gt 64 ]; then
    echo "test-mixed-fleet: refused tag (length ${#ref}): must match ^[A-Za-z0-9._-]+\$, at most 64 characters, and not start with '-'" >&2
    exit 2
  fi
done

if [ -z "${MINICLOUD_TEST_DATABASE_URL:-}" ]; then
  echo "SKIP: test-mixed-fleet: MINICLOUD_TEST_DATABASE_URL is unset"
  exit 0
fi
unset ALLOW_SHARED_DB
URL=$(tests/require-own-db.sh test-mixed-fleet)
DB=$(printf '%s\n' "$URL" | sed -E 's#^.*/([^/?]+)([?].*)?$#\1#')
OLD_COMMIT=$(git rev-parse -q --verify "refs/tags/$OLD_TAG^{commit}") || { echo "test-mixed-fleet: unknown tag $OLD_TAG" >&2; exit 1; }
V32_COMMIT=$(git rev-parse -q --verify "$V32^{commit}") || { echo "test-mixed-fleet: unknown commit $V32" >&2; exit 1; }

# The lock is on fd 9 of this shell, not in a flock parent: a signal to the PID that make started must
# reach the traps below, and a flock parent dies of it without passing it on. The coordinators and
# workers are started with 9>&-, so none of them can keep holding the lock.
if [ -z "${MIXED_FLEET_LOCKED:-}" ]; then
  echo "== waiting for ~/.minicloud-heavy.lock"
  exec 9>>"$HOME/.minicloud-heavy.lock"
  flock 9 & LOCK_PID=$! # in the background: bash runs a trap during wait, but not during a foreground command
  trap 'kill "$LOCK_PID" 2>/dev/null || true; exit 130' INT TERM HUP
  wait "$LOCK_PID"
  SECONDS=0 # the time printed at the end excludes the wait
fi
BREAK=${MIXED_FLEET_BREAK:-}
# The processes below see only the settings given to them here.
for v in $(compgen -e | grep -E '^(MINICLOUD_|MIXED_FLEET_|SSL_CERT_)' || true); do unset "$v"; done
export GOTOOLCHAIN=local

BASE="$HOME/mc-mut-claude"
WT="$BASE/mixed-$$-wt"
TMP="$BASE/mixed-$$"
BIN="$TMP/bin"
HEAD_COMMIT=$(git rev-parse HEAD)
TREE_BEFORE=$(git status --porcelain)
STAMP=$(git describe --tags --always --dirty)
STEP=build
declare -A PID=()
SCHEMAS=()

db() { MINICLOUD_DATABASE_URL="$SURL" "$BIN/mfsql" "$1"; } # rows on stdout, columns joined by |
stop_all() {
  local p
  for p in "${PID[@]}"; do kill "$p" 2>/dev/null || true; done
  for _ in $(seq 1 75); do
    for p in "${PID[@]}"; do kill -0 "$p" 2>/dev/null && { sleep 0.2; continue 2; }; done
    break
  done
  for p in "${PID[@]}"; do kill -9 "$p" 2>/dev/null || true; wait "$p" 2>/dev/null || true; done
  PID=()
}
cleanup() {
  local s
  trap '' INT TERM HUP # a second signal must not cut the cleanup short
  stop_all
  for s in "${SCHEMAS[@]}"; do
    SURL=$URL db "DROP SCHEMA IF EXISTS $s CASCADE" || echo "WARNING: schema $DB.$s was not dropped" >&2
  done
  git worktree remove --force "$WT" 2>/dev/null || true
  rm -rf "$WT" "$TMP"
}
trap cleanup EXIT
trap 'exit 130' INT TERM HUP # runs when the current foreground command ends

fail() {
  echo "FAIL $STEP: $*"
  local f
  for f in "$TMP"/*.log; do
    [ -f "$f" ] && { echo "--- last lines of $(basename "$f")"; tail -8 "$f"; }
  done
  exit 1
}
wait_for() { # wait_for <seconds> <what> <command...>
  local secs=$1 what=$2 end; shift 2
  end=$((SECONDS + secs))
  until "$@"; do
    [ "$SECONDS" -lt "$end" ] || fail "not within $secs s: $what"
    sleep 0.1
  done
}
start() { local n=$1; shift; "$@" > "$TMP/$n.log" 2>&1 9>&- & PID[$n]=$!; } # start <name> <command...>
free_port() { python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }

# ---- requests: CURL holds the per-mode options (CA and the token header file with auth on)
CURL=()
api() { curl -sS -f --noproxy '*' --max-time 10 "${CURL[@]}" "$@"; }
submit() { # submit <n> <task> <payload>: one job ID per line
  for _ in $(seq 1 "$1"); do
    api -X POST "$CURL_URL/v1/jobs" -H 'Content-Type: application/json' -d "{\"task_type\":\"$2\",\"payload\":$3}" | jq -er .id
  done
}
worker_is() { [ "$(api "$CURL_URL/v1/workers" | jq -r --arg w "$1" '.workers[] | select(.id == $w) | .status')" = "$2" ]; }
ready() { kill -0 "${PID[$1]}" 2>/dev/null || fail "the coordinator exited"; api -o /dev/null "$CURL_URL/readyz" 2>/dev/null; }

# ---- database checks on a newline-separated list of job IDs
inlist() { printf '%s\n' "$1" | sed "s/.*/'&'/" | paste -sd,; }
count() { wc -w <<< "$1"; }
all_succeeded() { [ "$(db "SELECT count(*) FROM jobs WHERE state = 'SUCCEEDED' AND id IN ($(inlist "$1"))")" = "$(count "$1")" ]; }
attempts_on() { db "SELECT count(*) FROM attempts WHERE worker_id = '$1' AND job_id IN ($(inlist "$2"))"; }
running_on() { db "SELECT job_id FROM attempts WHERE worker_id = '$1' AND state = 'RUNNING' ORDER BY 1"; }
is_running() { [ -n "$(running_on "$1")" ]; }
report_jobs() { # prints the real counts; fails on a job with two successful attempts
  echo "   jobs:     $(db "SELECT state, count(*) FROM jobs WHERE id IN ($(inlist "$1")) GROUP BY 1 ORDER BY 1" | paste -sd' ')"
  echo "   attempts: $(db "SELECT worker_id, state, count(*) FROM attempts WHERE job_id IN ($(inlist "$1")) GROUP BY 1, 2 ORDER BY 1, 2" | paste -sd' ')"
  local dup
  dup=$(db "SELECT count(*) FROM (SELECT job_id FROM attempts WHERE state = 'COMPLETED' GROUP BY job_id HAVING count(*) > 1) d")
  echo "   jobs with two successful attempts (whole schema): $dup"
  [ "$dup" = 0 ] || fail "$dup jobs have two successful attempts"
}
shared_batch() { # shared_batch <worker a> <worker b>: 40 echo jobs, all succeed, both workers are served
  local ids w
  ids=$(submit 40 echo '{"message":"mixed"}')
  wait_for 60 "40 echo jobs SUCCEEDED" all_succeeded "$ids"
  report_jobs "$ids"
  for w in "$1" "$2"; do [ "$(attempts_on "$w" "$ids")" -gt 0 ] || fail "$w got no attempt"; done
}
stays_healthy() { # past the 3 s worker timeout only accepted heartbeats keep a worker HEALTHY
  local w
  sleep 5
  for w in "$@"; do
    worker_is "$w" HEALTHY || fail "$w is not HEALTHY after the worker timeout (its heartbeats are not accepted): $(grep -m1 'heartbeat failed' "$TMP/$w.log" || true)"
    if grep -q 'heartbeat failed' "$TMP/$w.log"; then fail "$w logged a failed heartbeat"; fi
  done
  echo "   still HEALTHY 5 s later (worker timeout 3 s): $*"
}
show_workers() { api "$CURL_URL/v1/workers" | jq -r '.workers[] | "   worker \(.id): version \(.version), \(.status), slots \(.total_slots)"'; }
version_is() { [ "$(api "$CURL_URL/v1/workers" | jq -r --arg w "$1" '.workers[] | select(.id == $w) | .version')" = "$2" ] || fail "$1 does not report version $2"; }

start_coordinator() { # start_coordinator <name> <schema suffix>; the caller passes the auth settings
  local schema="mixed_${$}_$2" port
  case "$URL" in *\?*) SURL="$URL&search_path=$schema" ;; *) SURL="$URL?search_path=$schema" ;; esac
  SCHEMAS+=("$schema")
  db "CREATE SCHEMA $schema"
  MINICLOUD_DATABASE_URL="$SURL" "$BIN/migrate" | sed 's/^/   migrate: /'
  port=$(free_port)
  ADDR="127.0.0.1:$port"
  # Short lease and timeouts so the SIGKILL step takes seconds; the grace periods must cover the lease.
  MINICLOUD_STORAGE_DRIVER=postgres MINICLOUD_DATABASE_URL="$SURL" MINICLOUD_HTTP_ADDR="$ADDR" \
    MINICLOUD_LEASE_DURATION=6s MINICLOUD_STARTUP_GRACE_PERIOD=6s MINICLOUD_OUTAGE_GRACE_WINDOW=6s \
    MINICLOUD_SWEEPER_INTERVAL=1s MINICLOUD_HEARTBEAT_INTERVAL=500ms MINICLOUD_WORKER_TIMEOUT=3s \
    MINICLOUD_REAPER_INTERVAL=1s start "$1" "$COORD"
}
start_worker() { # start_worker <id> <binary>; HOME is a temp directory, never the real ~/.minicloud
  HOME="$TMP/home" MINICLOUD_WORKER_ID="$1" MINICLOUD_COORDINATOR_URL="$CURL_URL" MINICLOUD_WORKER_SLOTS=2 \
    MINICLOUD_HEARTBEAT_INTERVAL=500ms start "$1" "$BIN/$2"
}

# ==== 1. build, and control (a)
echo "== test-mixed-fleet${BREAK:+ (control b: broken coordinator)}: database $DB, temp $TMP"
echo "   old $OLD_TAG = $OLD_COMMIT"
echo "   v32 $V32 = $V32_COMMIT"
echo "   new $STAMP = $HEAD_COMMIT"
[ "$STAMP" != "$OLD_TAG" ] || fail "this tree is $OLD_TAG itself"
umask 077
mkdir -p "$BASE" "$BIN" "$TMP/home"
git worktree add -q --detach "$WT" "$OLD_COMMIT"
(cd "$WT" && go build -buildvcs=true -o "$BIN/worker-old" ./cmd/worker)
git -C "$WT" checkout -q --detach "$V32_COMMIT"
(cd "$WT" && go build -buildvcs=true -o "$BIN/worker-v32" ./cmd/worker)
make -s build BIN_DIR="$BIN" MINICLOUD_VERSION="$STAMP"
COORD="$BIN/coordinator"

git -C "$WT" checkout -q --detach "$HEAD_COMMIT"
if [ -n "$BREAK" ]; then
  python3 -I - "$WT/internal/api/handlers.go" <<'PY'
import sys
p = sys.argv[1]
s = open(p).read()
anchor = "\tdraining, err := h.coord.HeartbeatDraining("
imp = '\t"github.com/BlaZe08-Dev/MiniCloud/internal/storage"\n'
assert s.count(anchor) == 1 and s.count(imp) == 1, "control (b): handlers.go changed, update the patch"
s = s.replace(imp, imp + '\t"github.com/BlaZe08-Dev/MiniCloud/internal/version"\n')
s = s.replace(anchor, '''\tws, _ := h.coord.ListWorkers(r.Context())
	for _, k := range ws {
		if k.ID == workerID && k.Version != version.Version {
			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "unknown worker version")
			return
		}
	}
''' + anchor)
open(p, "w").write(s)
PY
  echo "   deliberate break, in $WT only:"
  git -C "$WT" diff --unified=0 | sed 's/^/     /'
  COORD="$BIN/coordinator-broken"
  (cd "$WT" && go build -ldflags "-X github.com/BlaZe08-Dev/MiniCloud/internal/version.Version=$STAMP" -o "$COORD" ./cmd/coordinator)
fi
# A throwaway SQL client: the host has no psql, and the container's admin role is off limits. It uses
# only the URL checked above, from the environment, and never prints it.
mkdir "$WT/cmd/mfsql"
cat > "$WT/cmd/mfsql/main.go" <<'GO'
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
		die("mfsql: cannot connect to the test database")
	}
	rows, err := c.Query(ctx, os.Args[1])
	if err != nil {
		die("mfsql:", err)
	}
	for rows.Next() {
		v, err := rows.Values()
		if err != nil {
			die("mfsql:", err)
		}
		s := make([]string, len(v))
		for i := range v {
			s[i] = fmt.Sprint(v[i])
		}
		fmt.Println(strings.Join(s, "|"))
	}
	if err := rows.Err(); err != nil {
		die("mfsql:", err)
	}
}
GO
(cd "$WT" && go build -buildvcs=false -o "$BIN/mfsql" ./cmd/mfsql)

STEP="control-a"
check_revision() { # check_revision <binary> <commit>
  local info; info=$(go version -m "$BIN/$1" | sed 's/\t/ /g' | grep -E ' (-ldflags|vcs\.(revision|modified))=')
  echo "-- go version -m $1"; printf '%s\n' "$info" | sed 's/^/  /'
  grep -q " vcs.revision=$2\$" <<< "$info" || fail "$1 is not built from $2"
}
check_revision worker-old "$OLD_COMMIT"
check_revision worker-v32 "$V32_COMMIT"
check_revision worker "$HEAD_COMMIT"

# ==== 2. auth off: the old worker and the new agent together
STEP=off
echo "== off: $OLD_TAG worker old-1 and new agent new-1"
start_coordinator coordinator-off off
CURL_URL="http://$ADDR"
wait_for 20 "coordinator /readyz 200" ready coordinator-off
start_worker old-1 worker-old
start_worker new-1 worker
wait_for 15 "old-1 HEALTHY" worker_is old-1 HEALTHY
wait_for 15 "new-1 HEALTHY" worker_is new-1 HEALTHY
show_workers
version_is old-1 "$OLD_TAG"
version_is new-1 "$STAMP"
shared_batch old-1 new-1
stays_healthy old-1 new-1

echo "-- SIGKILL old-1 while it runs sleep jobs"
SLEEPS=$(submit 4 sleep '{"duration_ms":4000}')
wait_for 10 "old-1 runs an attempt" is_running old-1
kill -9 "${PID[old-1]}"
wait "${PID[old-1]}" 2>/dev/null || true
unset 'PID[old-1]'
KILLED=$(running_on old-1)
[ -n "$KILLED" ] || fail "old-1 had no running attempt when it was killed; the step proves nothing"
echo "   running on old-1 when killed: $(count "$KILLED") job(s)"
wait_for 60 "the 4 sleep jobs SUCCEEDED" all_succeeded "$SLEEPS"
report_jobs "$SLEEPS"
db "SELECT job_id, attempt_no, worker_id, state, COALESCE(error_class, '-') FROM attempts WHERE job_id IN ($(inlist "$KILLED")) ORDER BY 1, 2" | sed 's/^/   /'
for j in $KILLED; do
  got=$(db "SELECT worker_id || ':' || state FROM attempts WHERE job_id = '$j' ORDER BY attempt_no" | paste -sd,)
  [ "$got" = "old-1:LOST,new-1:COMPLETED" ] || fail "job $j attempts are $got, want old-1:LOST,new-1:COMPLETED"
done
stop_all
echo "PASS off"
if [ -n "$BREAK" ]; then exit 0; fi # control (b) expects never to get here

# ==== 3. auth on: the V3-2 worker and the new agent on one node
STEP=on
echo "== on: V3-2 worker v32-1 and new agent new-2 under one node certificate"
PKI="$TMP/pki"
mkdir "$PKI" "$TMP/node"
export MINICLOUD_TLS_CLIENT_CA_FILE="$PKI/ca.crt" MINICLOUD_CA_KEY_FILE="$PKI/ca.key" \
  MINICLOUD_TLS_CERT_FILE="$PKI/server.crt" MINICLOUD_TLS_KEY_FILE="$PKI/server.key"
"$COORD" ca init > "$TMP/ca.log" 2>&1
"$COORD" ca issue-server --host 127.0.0.1 >> "$TMP/ca.log" 2>&1
MINICLOUD_AUTH_MODE=on start_coordinator coordinator-on on
unset MINICLOUD_TLS_CLIENT_CA_FILE MINICLOUD_CA_KEY_FILE MINICLOUD_TLS_CERT_FILE MINICLOUD_TLS_KEY_FILE
MINICLOUD_DATABASE_URL="$SURL" "$COORD" admin bootstrap --name mixed > "$PKI/admin.token"
# The token reaches curl and mc as a 0600 file, never as an argument.
printf 'Authorization: Bearer %s\n' "$(cat "$PKI/admin.token")" > "$PKI/admin.header"
CURL_URL="https://$ADDR"
CURL=(--cacert "$PKI/ca.crt" -H "@$PKI/admin.header")
wait_for 20 "coordinator /readyz 200" ready coordinator-on
mc() { HOME="$TMP/home" MINICLOUD_COORDINATOR_URL="$CURL_URL" MINICLOUD_CA_FILE="$PKI/ca.crt" MINICLOUD_TOKEN_FILE="$PKI/admin.token" "$BIN/mc" "$@"; }

mc admin enroll-token create > "$PKI/enroll.token" 2>/dev/null
export MINICLOUD_CA_FILE="$PKI/ca.crt" MINICLOUD_NODE_STATE_DIR="$TMP/node" # both workers: one node
ENROLLED=$(HOME="$TMP/home" MINICLOUD_COORDINATOR_URL="$CURL_URL" "$BIN/worker" enroll --token-file "$PKI/enroll.token" --display-name mixed-fleet)
NODE=$(sed -nE 's/^enrolled node ([^ ]+) .*/\1/p' <<< "$ENROLLED")
FP=$(sed -nE 's/^certificate fingerprint (.+)$/\1/p' <<< "$ENROLLED")
mc admin node approve "$NODE" --fingerprint "$FP" --yes > /dev/null
echo "   one node enrolled and approved"
start_worker v32-1 worker-v32
start_worker new-2 worker
wait_for 15 "v32-1 HEALTHY" worker_is v32-1 HEALTHY
wait_for 15 "new-2 HEALTHY" worker_is new-2 HEALTHY
show_workers
version_is new-2 "$STAMP"
NODES=$(api "$CURL_URL/v1/workers" | jq -r '.workers[].node_id' | sort -u)
[ "$NODES" = "$NODE" ] || fail "the two workers are not both on the enrolled node"
shared_batch v32-1 new-2
stays_healthy v32-1 new-2

STEP=on-drain
echo "-- drain new-2 while it runs sleep jobs"
SLEEPS=$(submit 4 sleep '{"duration_ms":4000}')
wait_for 10 "new-2 runs an attempt" is_running new-2
mc admin worker drain new-2 | sed 's/^/   mc: /'
# From here on new-2 may claim nothing, so these two reads are stable.
RUNNING=$(running_on new-2)
BEFORE=$(db "SELECT count(*) FROM attempts WHERE worker_id = 'new-2'")
[ -n "$RUNNING" ] || fail "new-2 had no running attempt after the drain; the step proves nothing"
echo "   running on new-2 when drained: $(count "$RUNNING") job(s); attempts on new-2 so far: $BEFORE"
DURING=$(submit 10 echo '{"message":"drained"}')
mc admin worker drain new-2 --wait --timeout 30s | sed 's/^/   mc: /'
wait_for 60 "jobs submitted during the drain SUCCEEDED" all_succeeded "$DURING"
wait_for 60 "the 4 sleep jobs SUCCEEDED" all_succeeded "$SLEEPS"
sleep 1 # two more heartbeats of the drained, idle worker
report_jobs "$SLEEPS"$'\n'"$DURING"
AFTER=$(db "SELECT count(*) FROM attempts WHERE worker_id = 'new-2'")
echo "   attempts on new-2 after the drain: $AFTER"
[ "$AFTER" = "$BEFORE" ] || fail "new-2 took $((AFTER - BEFORE)) new attempt(s) while drained"
for j in $RUNNING; do
  got=$(db "SELECT worker_id || ':' || state FROM attempts WHERE job_id = '$j' ORDER BY attempt_no" | paste -sd,)
  [ "$got" = "new-2:COMPLETED" ] || fail "job $j attempts are $got, want the drained worker's attempt to commit"
done
worker_is new-2 DRAINING || fail "new-2 is not DRAINING"
for line in 'worker drained by the coordinator; running attempts continue' 'worker drained and idle; safe to stop'; do
  grep -m1 -F "$line" "$TMP/new-2.log" | sed 's/^/   new-2 log: /' || fail "new-2 did not log: $line"
done

STEP=on-undrain
mc admin worker undrain new-2 | sed 's/^/   mc: /'
wait_for 10 "new-2 HEALTHY" worker_is new-2 HEALTHY
# 8 x 500 ms: more than v32-1's 2 slots can finish before new-2 polls again.
UNDRAINED=$(submit 8 sleep '{"duration_ms":500}')
wait_for 60 "jobs after the undrain SUCCEEDED" all_succeeded "$UNDRAINED"
report_jobs "$UNDRAINED"
[ "$(attempts_on new-2 "$UNDRAINED")" -gt 0 ] || fail "new-2 got no attempt after the undrain"

STEP=on-refuse-old
echo "-- $OLD_TAG worker old-2 against auth on, the CA trusted through SSL_CERT_FILE for it alone"
DIAG='worker request without a node certificate (pre-V3-2 worker?)'
if grep -qF "$DIAG" "$TMP/coordinator-on.log"; then fail "the diagnostic line is there before the old worker starts"; fi
rc=0
HOME="$TMP/home" SSL_CERT_FILE="$PKI/ca.crt" MINICLOUD_WORKER_ID=old-2 MINICLOUD_COORDINATOR_URL="$CURL_URL" \
  timeout -k 5 20 "$BIN/worker-old" > "$TMP/old-2.log" 2>&1 9>&- || rc=$?
[ "$rc" != 124 ] && [ "$rc" != 137 ] || fail "old-2 was still running after 20 s"
[ "$rc" != 0 ] || fail "old-2 exited 0"
echo "   old-2 exit code $rc: $(tail -1 "$TMP/old-2.log")"
grep -qF 'registration returned HTTP status 401' "$TMP/old-2.log" || fail "old-2 did not stop on a 401 (TLS must succeed, the missing certificate must be refused)"
ROWS=$(api "$CURL_URL/v1/workers" | jq '[.workers[] | select(.id == "old-2")] | length')
echo "   rows for old-2 in GET /v1/workers: $ROWS"
[ "$ROWS" = 0 ] || fail "old-2 has a worker row"
grep -m1 -F "$DIAG" "$TMP/coordinator-on.log" | sed 's/^/   coordinator log: /' || fail "no diagnostic line in the coordinator log"
worker_is v32-1 HEALTHY && worker_is new-2 HEALTHY || fail "a running worker was disturbed"
stop_all
echo "PASS on"

# ==== 4. control (b): the same off step must fail against a broken coordinator
STEP="control-b"
echo "== control (b): the off step against a coordinator that refuses unknown worker versions"
rc=0
MIXED_FLEET_BREAK=1 MIXED_FLEET_LOCKED=1 MINICLOUD_TEST_DATABASE_URL="$URL" \
  "./scripts/$(basename "$0")" "$OLD_TAG" "$V32" > "$TMP/control-b.out" 2>&1 9>&- || rc=$?
sed -n '/deliberate break/,/^-- go version/p;/^FAIL/p;/^PASS/p' "$TMP/control-b.out" | grep -v '^-- go version' | sed 's/^/   | /'
echo "   exit code $rc"
[ "$rc" = 1 ] && grep -q '^FAIL off: old-1 is not HEALTHY after the worker timeout' "$TMP/control-b.out" ||
  { cat "$TMP/control-b.out"; fail "the broken coordinator did not fail the off step at the heartbeat check"; }
[ "$(git status --porcelain)" = "$TREE_BEFORE" ] || fail "this tree changed during the run"
echo "   this tree is unchanged (git status)"
echo "PASS: test-mixed-fleet ($OLD_TAG, $V32 and $STAMP) in $SECONDS s"
