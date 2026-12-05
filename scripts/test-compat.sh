#!/usr/bin/env bash
# make test-compat COMPAT_TAG=<tag>: rollback compatibility of the current schema with a released
# coordinator (ADR-0023 Sections 9.2 and 15.1; V2-3b decision D1: the target is the latest release,
# default v1.3.0). Not part of make test-db. Steps:
#   1. build cmd/coordinator and cmd/migrate at <tag> in a throwaway worktree under ~/mc-mut-claude,
#      and cmd/migrate of this tree;
#   2. in a new schema of this worktree's own test database: the old migrate brings it to the tag's
#      schema, then the new migrate to this tree's latest (a real upgrade, not a fresh schema);
#   3. start the old coordinator on that schema, assert GET /readyz is 200;
#   4. register a worker, submit one echo job, poll until it is claimed, commit success, and assert
#      the job is SUCCEEDED;
#   5. stop the coordinator, drop the schema, remove the worktree (also on failure).
# Skips (exit 0) when MINICLOUD_TEST_DATABASE_URL is unset; otherwise the URL must pass
# tests/require-own-db.sh (own *_test database, never the shared minicloud_test).
set -euo pipefail
cd "$(dirname "$0")/.."
TAG=${1-}
# F-V2-3b-audit-1, F-V2-3c-audit-1: a tag is a plain name; anything else is refused before any
# worktree, schema or process exists (exit 2). A whole-string glob, not grep -x, which checks per line
# and let a tag with an embedded newline through. LC_ALL=C keeps the ranges to ASCII.
LC_ALL=C
# F-V2-3d1-audit-1: at most 64 characters (${#TAG} counts bytes under LC_ALL=C).
if [ "${#TAG}" -gt 64 ]; then
  echo "test-compat: refused tag (length ${#TAG}): must match ^[A-Za-z0-9._-]+\$, at most 64 characters, and not start with '-'" >&2
  exit 2
fi
case "$TAG" in
  ''|-*|*[!A-Za-z0-9._-]*)
    echo "test-compat: refused tag (length ${#TAG}): must match ^[A-Za-z0-9._-]+\$, at most 64 characters, and not start with '-'" >&2
    exit 2 ;;
esac

if [ -z "${MINICLOUD_TEST_DATABASE_URL:-}" ]; then
  echo "SKIP: test-compat $TAG: MINICLOUD_TEST_DATABASE_URL is unset"
  exit 0
fi
URL=$(tests/require-own-db.sh test-compat)
DB=$(printf '%s\n' "$URL" | sed -E 's#^.*/([^/?]+)([?].*)?$#\1#')
git rev-parse -q --verify "refs/tags/$TAG" >/dev/null || { echo "test-compat: unknown tag $TAG" >&2; exit 1; }

SAFE_TAG=$(printf '%s' "$TAG" | tr -c 'a-zA-Z0-9' '_')
SCHEMA="compat_${SAFE_TAG}_$$"
BASE="$HOME/mc-mut-claude"
WT="$BASE/compat-$SAFE_TAG-$$"
BIN="$WT-bin"
PORT=$((20000 + $$ % 10000))
ADDR="127.0.0.1:$PORT"
LOG="$BIN/coordinator.log"
case "$URL" in *\?*) SCHEMA_URL="$URL&search_path=$SCHEMA" ;; *) SCHEMA_URL="$URL?search_path=$SCHEMA" ;; esac

psql_db() { docker exec -e PGOPTIONS=-cclient_min_messages=warning minicloud-postgres sh -c 'psql -v ON_ERROR_STOP=1 -qtA -U "$POSTGRES_USER" -d "$1" -c "$2"' sh "$DB" "$1"; }
COORD_PID=""
cleanup() {
  [ -n "$COORD_PID" ] && kill "$COORD_PID" 2>/dev/null && wait "$COORD_PID" 2>/dev/null || true
  psql_db "DROP SCHEMA IF EXISTS $SCHEMA CASCADE" || true
  git worktree remove --force "$WT" 2>/dev/null || true
  rm -rf "$BIN"
}
trap cleanup EXIT

echo "== test-compat $TAG: worktree $WT, database $DB, schema $SCHEMA, coordinator $ADDR"
mkdir -p "$BASE" "$BIN"
git worktree add -q --detach "$WT" "$TAG"
(cd "$WT" && GOTOOLCHAIN=local go build -o "$BIN/coordinator-old" ./cmd/coordinator && GOTOOLCHAIN=local go build -o "$BIN/migrate-old" ./cmd/migrate)
GOTOOLCHAIN=local go build -o "$BIN/migrate-new" ./cmd/migrate

psql_db "CREATE SCHEMA $SCHEMA"
echo "-- old migrate ($TAG)"
MINICLOUD_DATABASE_URL="$SCHEMA_URL" "$BIN/migrate-old"
echo "-- new migrate (this tree)"
MINICLOUD_DATABASE_URL="$SCHEMA_URL" "$BIN/migrate-new"
psql_db "SELECT 'schema version ' || max(version) FROM $SCHEMA.schema_migrations" | sed 's/^/   /'
echo "-- old migrate ($TAG) again on the new schema: verifies its checksums and applies nothing (ADR-0023 Section 9.2)"
OUT=$(MINICLOUD_DATABASE_URL="$SCHEMA_URL" "$BIN/migrate-old" 2>&1) || { echo "FAIL: $OUT"; exit 1; }
echo "   $OUT"
case "$OUT" in *"0 migrations applied."*) ;; *) echo "FAIL: expected nothing applied"; exit 1 ;; esac

echo "-- start the $TAG coordinator on the migrated schema"
MINICLOUD_STORAGE_DRIVER=postgres MINICLOUD_DATABASE_URL="$SCHEMA_URL" MINICLOUD_HTTP_ADDR="$ADDR" \
  "$BIN/coordinator-old" > "$LOG" 2>&1 &
COORD_PID=$!
for _ in $(seq 1 50); do
  code=$(curl -s -o /dev/null -w '%{http_code}' "http://$ADDR/readyz" || true)
  [ "$code" = 200 ] && break
  kill -0 "$COORD_PID" 2>/dev/null || { echo "FAIL: the $TAG coordinator exited:"; cat "$LOG"; exit 1; }
  sleep 0.2
done
[ "$code" = 200 ] || { echo "FAIL: /readyz = $code"; cat "$LOG"; exit 1; }
echo "   GET /readyz -> 200"
grep -o '"msg":"connected to postgres storage"[^}]*' "$LOG" | sed 's/^/   /' || true

api() { curl -sS -X "$1" "http://$ADDR$2" -H 'Content-Type: application/json' ${3:+-d "$3"} -w '\n%{http_code}'; }
expect() { # expect <code> <response>: the last line is the status code
  local got; got=$(printf '%s\n' "$2" | tail -1)
  [ "$got" = "$1" ] || { echo "FAIL: HTTP $got, want $1: $(printf '%s\n' "$2" | sed '$d')"; exit 1; }
  printf '%s\n' "$2" | sed '$d'
}
W=compat-worker-1
expect 200 "$(api POST /v1/workers/register "{\"id\":\"$W\",\"version\":\"compat\",\"total_slots\":1,\"supported_tasks\":[\"echo\"]}")" >/dev/null
JOB=$(expect 201 "$(api POST /v1/jobs '{"task_type":"echo","payload":{"message":"compat"}}')" | jq -r .id)
echo "   submitted $JOB"
CLAIM=""
for _ in $(seq 1 50); do
  r=$(api POST "/v1/workers/$W/poll")
  if [ "$(printf '%s\n' "$r" | tail -1)" = 200 ]; then CLAIM=$(printf '%s\n' "$r" | sed '$d'); break; fi
  sleep 0.2
done
[ -n "$CLAIM" ] || { echo "FAIL: no claim within 10 s"; exit 1; }
[ "$(echo "$CLAIM" | jq -r .assignment.job_id)" = "$JOB" ] || { echo "FAIL: claimed another job: $CLAIM"; exit 1; }
ATT=$(echo "$CLAIM" | jq -r .assignment.attempt_id)
TOKEN=$(echo "$CLAIM" | jq -r .assignment.lease_token)
echo "   claimed attempt $ATT (policy $(echo "$CLAIM" | jq -r '.assignment.policy // "-"'))"
expect 200 "$(api POST "/v1/jobs/$JOB/attempts/$ATT/result" "{\"lease_token\":\"$TOKEN\",\"worker_id\":\"$W\",\"exit_code\":0,\"output\":\"ok\"}")" >/dev/null
STATE=$(expect 200 "$(api GET "/v1/jobs/$JOB")" | jq -r .state)
[ "$STATE" = SUCCEEDED ] || { echo "FAIL: job state $STATE, want SUCCEEDED"; exit 1; }
echo "   committed; job state $STATE"
echo "PASS: test-compat $TAG (schema $DB.$SCHEMA at this tree's latest migration)"
