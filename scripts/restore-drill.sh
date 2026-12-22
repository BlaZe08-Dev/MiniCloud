#!/usr/bin/env bash
# MiniCloud restore drill (ADR-0028 Section 4; slice V3-5b). Runbook: docs/runbooks/restore.md.
#
#   restore-drill.sh [--serve] [--no-counts] <path>/minicloud-<UTC>-schema<N>.dump
#
# Restores a dump made by scripts/backup-db.sh into a throwaway PostgreSQL container that this run
# creates and removes, then proves the data: checksum, pg_restore, row counts against the .counts
# file, schema version against the file name and the migration files of this checkout, every job has
# its history. --serve also runs ./bin/migrate (expects 0 applied), a coordinator, one worker and one
# echo job to SUCCEEDED (steps 5 and 6; run `make build` first). --no-counts is for a dump from the
# archive host, which has only the .dump and .sha256: the count comparison is skipped (every other check
# runs), the restored counts are printed, and the PASS line says the counts were not compared.
# Every run ends with exactly one "PASS restore drill" or "FAIL restore drill" line; a FAIL exits non-zero. Cleanup (container,
# drill directory, processes) runs on every exit, Ctrl-C included.
#
# Never touches the live database: the container name must start with minicloud-restore-drill, an
# existing container of that name is refused (not removed), and nothing is restored anywhere else.
# The container password is random, lives only in <run>/pg.env (0600, --env-file) and in the
# environment of the --serve processes, never on a command line (AGENTS.md Hard rule 11).
#
# Settings (environment):
#   MINICLOUD_DRILL_CONTAINER      default minicloud-restore-drill; ^minicloud-restore-drill(-[a-z0-9]+)?$
#   MINICLOUD_DRILL_DIR            default $HOME/minicloud-drill; each run uses a new <UTC>.XXXXXX in it
#   MINICLOUD_DRILL_READY_SECONDS  default 60: how long to wait for the container to accept connections
#   MINICLOUD_DRILL_PG_PORT        default 5434, --serve only: published on 127.0.0.1 only
#   MINICLOUD_DRILL_HTTP_PORT      default 18080, --serve only: drill coordinator on 127.0.0.1 only
set -euo pipefail
umask 077

ROOT=$(cd -- "$(dirname -- "$0")/.." && pwd)
IMAGE=postgres:16-alpine
C=${MINICLOUD_DRILL_CONTAINER:-minicloud-restore-drill}
DIR=${MINICLOUD_DRILL_DIR:-$HOME/minicloud-drill}
READY=${MINICLOUD_DRILL_READY_SECONDS:-60}
PG_PORT=${MINICLOUD_DRILL_PG_PORT:-5434}
HTTP_PORT=${MINICLOUD_DRILL_HTTP_PORT:-18080}

now_ms() { date +%s%3N; }
T0=$(now_ms)
STARTED="" RUN="" BG="" COORD="" WORKER="" DONE=""
secs() { printf '%d.%03ds' $(($1 / 1000)) $(($1 % 1000)); }

fail() {
	trap - INT TERM
	DONE=1
	printf 'FAIL restore drill: %s (after %s)\n' "$1" "$(secs $(($(now_ms) - T0)))"
	exit "${2:-1}"
}

# cleanup removes only what this run created; it fails if the container is still there afterwards.
cleanup() {
	local p ok=0
	for p in $BG $WORKER $COORD; do kill "$p" 2>/dev/null || true; done
	for p in $BG $WORKER $COORD; do wait "$p" 2>/dev/null || true; done
	BG="" WORKER="" COORD=""
	if [ -n "$STARTED" ]; then
		docker rm -f -v "$C" >/dev/null 2>&1 || true
		if [ -n "$(docker ps -a -q --filter "name=^${C}\$" 2>/dev/null)" ]; then
			printf 'FAIL restore drill: cleanup left container %s; remove it with: docker rm -f -v %s\n' "$C" "$C"
			ok=1
		fi
		STARTED=""
	fi
	if [ -n "$RUN" ]; then
		rm -rf -- "${RUN:?}" || ok=1
		[ -e "$RUN" ] && { printf 'FAIL restore drill: cleanup left %s\n' "$RUN"; ok=1; }
		RUN=""
	fi
	return "$ok"
}

on_exit() {
	local rc=$?
	trap - INT TERM EXIT
	cleanup || rc=1
	if [ "$rc" -ne 0 ] && [ -z "$DONE" ]; then
		printf 'FAIL restore drill: unexpected error, exit %d (after %s)\n' "$rc" "$(secs $(($(now_ms) - T0)))"
	fi
	exit "$rc"
}
trap on_exit EXIT
trap 'fail "interrupted" 130' INT
trap 'fail "terminated" 143' TERM

# bg runs a step in the background and waits, so Ctrl-C is handled at once, not after the step.
bg() {
	"$@" <&0 & # explicit: a background job's stdin is /dev/null otherwise
	BG=$!
	local rc=0
	wait "$BG" || rc=$?
	BG=""
	return "$rc"
}

# q DB SQL: one query inside the drill container, unaligned output.
q() { docker exec "$C" psql -X -q -v ON_ERROR_STOP=1 -U postgres -d "$1" -At -c "$2"; }

port_busy() { (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; }

# --- arguments and guards (nothing created yet) ---
SERVE="" NOCOUNTS=""
USAGE="usage: restore-drill.sh [--serve] [--no-counts] <path>/minicloud-<UTC>-schema<N>.dump"
while [[ ${1:-} == --* ]]; do
	case $1 in
	--serve) SERVE=1 ;;
	--no-counts) NOCOUNTS=1 ;;
	*) fail "$USAGE" 2 ;;
	esac
	shift
done
[ $# -eq 1 ] || fail "$USAGE" 2
SRC=$1
NAME=${SRC##*/}
[[ $NAME =~ ^minicloud-[0-9]{8}T[0-9]{6}Z-schema([0-9]+)\.dump$ ]] || fail "not a backup-db.sh dump name: $NAME" 2
N=$((10#${BASH_REMATCH[1]}))

[[ $C =~ ^minicloud-restore-drill(-[a-z0-9]+)?$ ]] ||
	fail "refused container name $C (must start with minicloud-restore-drill)" 2
[ "$C" != "${MINICLOUD_PG_CONTAINER:-minicloud-postgres}" ] || fail "refused container name $C: it is the live database container" 2
[[ $READY =~ ^[1-9][0-9]*$ ]] || fail "MINICLOUD_DRILL_READY_SECONDS must be a positive whole number" 2
[ -f "$SRC" ] || fail "dump not found: $SRC" 2
[ -f "$SRC.sha256" ] || fail "missing $NAME.sha256 next to the dump" 2
[ -n "$NOCOUNTS" ] || [ -f "$SRC.counts" ] ||
	fail "missing $NAME.counts next to the dump (a copy from the archive host has none: run again with --no-counts)" 2
if [ -n "$SERVE" ]; then
	for p in "$PG_PORT" "$HTTP_PORT"; do
		[[ $p =~ ^[1-9][0-9]{0,4}$ ]] && [ "$p" -le 65535 ] || fail "port $p is not a port number" 2
		port_busy "$p" && fail "port 127.0.0.1:$p is already in use" 2
	done
	for b in migrate coordinator worker mc; do
		[ -x "$ROOT/bin/$b" ] || fail "--serve needs $ROOT/bin/$b (run make build)" 2
	done
fi
[ -z "$(docker ps -a -q --filter "name=^${C}\$")" ] ||
	fail "a container named $C already exists; not touching it (remove it yourself if it is an old drill)" 2

# --- step 1: copy and checksum ---
mkdir -p -- "$DIR"
chmod 700 -- "$DIR"
RUN=$(mktemp -d "$DIR/$(date -u +%Y%m%dT%H%M%SZ).XXXXXX")
cp -- "$SRC" "$SRC.sha256" "$RUN/"
[ -n "$NOCOUNTS" ] || cp -- "$SRC.counts" "$RUN/"
WANT=$(cut -d' ' -f1 -- "$RUN/$NAME.sha256")
GOT=$(sha256sum -- "$RUN/$NAME" | cut -d' ' -f1)
[ "$WANT" = "$GOT" ] || fail "checksum mismatch for $NAME (file $GOT, .sha256 $WANT)"
SIZE=$(stat -c %s -- "$RUN/$NAME")
T_COPY=$(now_ms)

# --- step 2: throwaway server; tmpfs data, no volume, published port only for --serve ---
PW=$(od -An -tx1 -N16 /dev/urandom | tr -d ' \n')
printf 'POSTGRES_PASSWORD=%s\n' "$PW" >"$RUN/pg.env"
PUB=()
[ -n "$SERVE" ] && PUB=(-p "127.0.0.1:$PG_PORT:5432")
STARTED=1
docker run -d --rm --name "$C" --env-file "$RUN/pg.env" --tmpfs /var/lib/postgresql/data "${PUB[@]}" "$IMAGE" >/dev/null ||
	fail "could not start container $C"
# Over TCP: the image's first-start server listens on the socket only, then restarts.
deadline=$(($(date +%s) + READY))
until docker exec "$C" pg_isready -q -h 127.0.0.1 -U postgres >/dev/null 2>&1; do
	[ "$(date +%s)" -lt "$deadline" ] || fail "container $C not ready after ${READY}s"
	sleep 1
done
T_READY=$(now_ms)

# --- step 3: restore ---
bg docker exec -i "$C" pg_restore -U postgres -d postgres --create --exit-on-error --no-owner --no-privileges \
	<"$RUN/$NAME" || fail "pg_restore failed for $NAME"
T_RESTORE=$(now_ms)

# --- step 4: prove the data ---
DB=$(q postgres "SELECT datname FROM pg_database WHERE NOT datistemplate AND datname <> 'postgres'") ||
	fail "cannot list restored databases"
[[ $DB =~ ^minicloud(_[a-z0-9]+_test)?$ ]] || fail "restored database name not one minicloud database: ${DB//$'\n'/,}"
SQL=$(cat -- "$ROOT/scripts/backup-counts.sql") || fail "cannot read scripts/backup-counts.sql"
GOT=$(q "$DB" "$SQL") || fail "count query failed on the restored database"
if [ -z "$NOCOUNTS" ]; then
	WANT_COUNTS=$(LC_ALL=C sort -- "$RUN/$NAME.counts")
	GOT_COUNTS=$(LC_ALL=C sort <<<"$GOT")
	if [ "$GOT_COUNTS" != "$WANT_COUNTS" ]; then
		diff <(printf '%s\n' "$WANT_COUNTS") <(printf '%s\n' "$GOT_COUNTS") | sed -n 's/^[<>]/count &/p' || true
		fail "row counts differ from $NAME.counts (< file, > restored)"
	fi
fi
COUNTS=$GOT
FILES=0
for f in "$ROOT"/internal/storage/postgres/migrations/[0-9]*.sql; do
	v=${f##*/}
	v=$((10#${v%%_*}))
	[ "$v" -le "$N" ] && FILES=$((FILES + 1))
done
GOT=$(q "$DB" "SELECT max(version) || '|' || count(*) FROM schema_migrations") || fail "cannot read schema_migrations"
[ "$GOT" = "$N|$FILES" ] ||
	fail "schema version|migrations is $GOT, want $N|$FILES (name says schema$N, checkout has $FILES migration files up to $N)"
GOT=$(q "$DB" "SELECT count(*) FROM jobs j WHERE NOT EXISTS (SELECT 1 FROM job_events e WHERE e.job_id = j.id)") ||
	fail "cannot check job history"
[ "$GOT" = 0 ] || fail "$GOT jobs have no job_events"
T_CHECK=$(now_ms)

# --- steps 5 and 6 (optional): schema the code expects, then serve one job ---
SERVED=""
if [ -n "$SERVE" ]; then
	export MINICLOUD_DATABASE_URL="postgres://postgres:$PW@127.0.0.1:$PG_PORT/$DB?sslmode=disable"
	OUT=$(bg "$ROOT/bin/migrate" 2>&1) || fail "migrate failed: $(tail -n 1 <<<"$OUT")"
	grep -q '0 migrations applied' <<<"$OUT" || fail "migrate changed the restored schema: $(tail -n 1 <<<"$OUT")"
	URL=http://127.0.0.1:$HTTP_PORT
	MINICLOUD_STORAGE_DRIVER=postgres MINICLOUD_AUTH_MODE=off MINICLOUD_HTTP_ADDR=127.0.0.1:$HTTP_PORT \
		"$ROOT/bin/coordinator" >"$RUN/coordinator.log" 2>&1 &
	COORD=$!
	deadline=$(($(date +%s) + 30))
	until curl -fs -o /dev/null "$URL/readyz"; do
		kill -0 "$COORD" 2>/dev/null || fail "coordinator exited: $(tail -n 1 "$RUN/coordinator.log")"
		[ "$(date +%s)" -lt "$deadline" ] || fail "coordinator /readyz not 200 after 30s"
		sleep 0.2
	done
	grep -q schema_version "$RUN/coordinator.log" || fail "coordinator log has no schema_version"
	unset MINICLOUD_DATABASE_URL
	export MINICLOUD_COORDINATOR_URL=$URL
	MINICLOUD_WORKER_ID=restore-drill-worker "$ROOT/bin/worker" >"$RUN/worker.log" 2>&1 &
	WORKER=$!
	OUT=$(bg "$ROOT/bin/mc" submit --task echo --payload '{"message":"restore drill"}' 2>&1) || fail "mc submit failed: $OUT"
	JOB=$(awk '/ID:/ { print $2; exit }' <<<"$OUT")
	[ -n "$JOB" ] || fail "mc submit printed no job ID: $OUT"
	deadline=$(($(date +%s) + 60))
	while :; do
		STATE=$(curl -fs "$URL/v1/jobs/$JOB" | grep -o '"state":"[^"]*"' | cut -d'"' -f4) || STATE=""
		[ "$STATE" = SUCCEEDED ] && break
		[ "$STATE" = FAILED ] && fail "drill job $JOB FAILED"
		[ "$(date +%s)" -lt "$deadline" ] || fail "drill job $JOB not SUCCEEDED after 60s (state ${STATE:-unknown})"
		sleep 0.2
	done
	SERVED=", serve $(secs $(($(now_ms) - T_CHECK)))"
fi
T_END=$(now_ms)

# --- steps 7 and 8: stop the clock, clean up, one result line ---
trap - INT TERM
cleanup || { DONE=1; exit 1; }
DONE=1
printf 'restored counts: %s\n' "$(paste -sd' ' - <<<"$COUNTS")"
CMP=""
[ -n "$NOCOUNTS" ] && CMP="COUNTS NOT COMPARED (--no-counts); "
printf 'PASS restore drill: %s%s (%d bytes) into %s, schema %d; copy+checksum %s, start %s, pg_restore %s, checks %s%s; total %s\n' \
	"$CMP" "$NAME" "$SIZE" "$DB" "$N" "$(secs $((T_COPY - T0)))" "$(secs $((T_READY - T_COPY)))" \
	"$(secs $((T_RESTORE - T_READY)))" "$(secs $((T_CHECK - T_RESTORE)))" "$SERVED" "$(secs $((T_END - T0)))"
