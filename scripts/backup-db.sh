#!/usr/bin/env bash
# MiniCloud database backup, Zorin side (ADR-0028 Sections 3.2 to 3.7 and 20.1; slice V3-5a).
# Runbook: docs/runbooks/backup.md. Units: deployments/systemd/minicloud-backup{,-copy}.{service,timer}.
#
#   backup-db.sh dump   pg_dump inside the container, checks, rename, then local retention
#   backup-db.sh copy   send every local dump missing from the sent list into the drop box
#
# No database URL and no password is used: pg_dump and psql run inside the container over its local
# socket as $POSTGRES_USER (AGENTS.md Hard rule 11). The script never mounts anything and never reads
# a credentials file; the drop-box mounts are owner setup (fstab, systemd automount).
#
# Settings (environment):
#   MINICLOUD_BACKUP_DB         database, default minicloud; must match ^minicloud(_[a-z0-9]+_test)?$
#   MINICLOUD_BACKUP_DIR        local directory, default $HOME/minicloud-backups
#   MINICLOUD_BACKUP_KEEP_DAYS  local retention in days, default 7 (only dumps in the sent list go)
#   MINICLOUD_BACKUP_COPY_DIRS  copy only: space-separated drop-box roots, tried in order; the first
#                               one holding the marker file .minicloud-backup-target is used
#
# Drop format for the Mint mover (Section 20.1): <name>.dump, then <name>.dump.sha256 written last
# (as .tmp, then renamed), in sha256sum format "<hex>  <name>", so `sha256sum -c` works in place.
# <name> is minicloud-<UTC yyyymmddThhmmssZ>-schema<N>. Nothing else is written into the drop box.
set -euo pipefail
umask 077

CONTAINER=minicloud-postgres
MARKER=.minicloud-backup-target
DB=${MINICLOUD_BACKUP_DB:-minicloud}
DIR=${MINICLOUD_BACKUP_DIR:-$HOME/minicloud-backups}
KEEP_DAYS=${MINICLOUD_BACKUP_KEEP_DAYS:-7}
SENT=$DIR/sent.list
HELD=$DIR/held.list

log() { printf '%s\n' "$*" >&2; }
die() { log "error: $2"; exit "$1"; }

[[ $DB =~ ^minicloud(_[a-z0-9]+_test)?$ ]] || die 2 "refused database name (allowed: minicloud or minicloud_<agent>_test)"
[[ $KEEP_DAYS =~ ^[0-9]+$ && $KEEP_DAYS -ge 1 ]] || die 2 "MINICLOUD_BACKUP_KEEP_DAYS must be a whole number of days, at least 1"

mkdir -p -- "$DIR"
chmod 700 -- "$DIR"
# dump and copy never run at the same time (retention reads the sent list that copy appends to)
exec 9>>"$DIR/.lock"
flock 9

sha_of() { sha256sum -- "$1" | cut -d' ' -f1; }
local_sha() { cut -d' ' -f1 -- "$DIR/$1.sha256"; }
# in_sent NAME [SHA]: NAME (and SHA, when given) has a line in the sent list
in_sent() { [ -r "$SENT" ] && awk -v n="$1" -v s="${2:-}" '$1 == n && (s == "" || $2 == s) { f = 1 } END { exit !f }' "$SENT"; }

local_dumps() {
	local f
	for f in "$DIR"/minicloud-*.dump; do
		[ -f "$f" ] && printf '%s\n' "${f##*/}"
	done
	return 0
}

warn_stale() {
	local last
	last=$( { [ -r "$SENT" ] && tail -n 1 -- "$SENT" | cut -d' ' -f3; } || true)
	if [ -n "$last" ] && [[ $last < $(date -u -d '24 hours ago' +%Y-%m-%dT%H:%M:%SZ) ]]; then
		log "warning: offsite copy stale since $last"
	fi
	return 0
}

# Counts the restore drill compares against (Section 4.2 step 4); schema_version also names the file.
# One query file for both scripts, so the drill always compares the same counts.
COUNTS_SQL=$(cat -- "$(dirname -- "$0")/backup-counts.sql") || die 2 "cannot read backup-counts.sql next to the script"
COUNTS_END=--minicloud-counts-end--

# One psql session inside the container: a repeatable-read transaction exports its snapshot, prints the
# counts, then runs pg_dump on that same snapshot (\!), so a job finishing meanwhile is in neither or in
# both. Output: the count lines, the COUNTS_END line, then the archive. A failed pg_dump fails psql.
SNAPSHOT_SQL="BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SELECT pg_export_snapshot() AS snap \\gset
\\setenv SNAP :snap
$COUNTS_SQL;
\\echo $COUNTS_END
\\! pg_dump -U \"\$POSTGRES_USER\" -Fc --snapshot=\"\$SNAP\"
\\if :SHELL_ERROR
SELECT 'pg_dump failed'::int;
\\endif
COMMIT;"

# split_dump: count lines to fd 3 until COUNTS_END, the rest (the archive) to stdout. bash's read takes
# one byte at a time from a pipe, so cat gets the archive whole.
split_dump() {
	local l
	while IFS= read -r l; do
		[ "$l" = "$COUNTS_END" ] && { cat; return; }
		printf '%s\n' "$l" >&3
	done
	return 1
}

do_dump() {
	local schema name
	# Section 3.2: a temporary name in the target directory; renamed only after every check passed.
	tmp=$(mktemp "$DIR/.tmp-dump.XXXXXX")
	trap 'rm -f -- "$tmp" "$tmp.sha256" "$tmp.counts"' EXIT
	printf '%s\n' "$SNAPSHOT_SQL" |
		docker exec -i -e PGDATABASE="$DB" "$CONTAINER" sh -c 'psql -X -q -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -At' |
		split_dump 3>"$tmp.counts" >"$tmp" || die 1 "pg_dump failed; no dump written"
	schema=$(sed -n 's/^schema_version|//p' -- "$tmp.counts")
	[[ $schema =~ ^[0-9]+$ ]] || die 1 "no schema version in $DB (schema_migrations empty?)"
	name=minicloud-$(date -u +%Y%m%dT%H%M%SZ)-schema$schema.dump
	[ -s "$tmp" ] || die 1 "pg_dump wrote nothing; no dump written"
	# Section 3.7: the archive's table of contents must be readable.
	docker exec -i "$CONTAINER" pg_restore --list <"$tmp" >/dev/null || die 1 "pg_restore --list failed; no dump written"
	printf '%s  %s\n' "$(sha_of "$tmp")" "$name" >"$tmp.sha256"
	mv -- "$tmp.sha256" "$DIR/$name.sha256"
	mv -- "$tmp.counts" "$DIR/$name.counts"
	mv -- "$tmp" "$DIR/$name"
	log "dump written: $name"
}

# Section 3.4: a local dump goes only when older than KEEP_DAYS AND its name and checksum are in the
# sent list. Age comes from the UTC time in the name, so a copied or touched file keeps its age.
do_prune() {
	local cutoff n ts
	cutoff=$(date -u -d "$KEEP_DAYS days ago" +%Y%m%dT%H%M%SZ)
	while IFS= read -r n; do
		ts=${n#minicloud-}
		ts=${ts%%-schema*}
		[[ $ts < $cutoff ]] || continue
		if [ -f "$DIR/$n.sha256" ] && in_sent "$n" "$(local_sha "$n")"; then
			rm -f -- "$DIR/$n" "$DIR/$n.sha256" "$DIR/$n.counts"
			log "pruned: $n"
		else
			log "kept past $KEEP_DAYS days, not in the sent list: $n"
		fi
	done < <(local_dumps)
}

# Section 3.5 step 3, for one dump: write, read back, then (only then) the checksum, then the sent list.
send_one() {
	local n=$1 dest=$2 want
	[ -f "$DIR/$n.sha256" ] || { log "warning: $n has no local .sha256; not sent"; return 1; }
	want=$(local_sha "$n")
	cp -- "$DIR/$n" "$dest/$n" || { log "warning: writing $n failed"; return 1; }
	if [ "$(sha_of "$dest/$n")" != "$want" ]; then
		rm -f -- "$dest/$n"
		log "warning: read-back of $n does not match its checksum; removed from the drop box"
		return 1
	fi
	cp -- "$DIR/$n.sha256" "$dest/$n.sha256.tmp" && mv -f -- "$dest/$n.sha256.tmp" "$dest/$n.sha256" ||
		{ log "warning: writing the checksum of $n failed"; return 1; }
	printf '%s %s %s\n' "$n" "$want" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >>"$SENT"
	sync -- "$SENT"
	log "sent: $n"
}

do_copy() {
	local dest="" d n rc=0 todo=()
	[ -n "${MINICLOUD_BACKUP_COPY_DIRS:-}" ] || die 2 "MINICLOUD_BACKUP_COPY_DIRS is not set"
	# shellcheck disable=SC2086 # a space-separated list by design
	for d in $MINICLOUD_BACKUP_COPY_DIRS; do
		# The marker keeps an unmounted (empty, local) mount point from looking like the drop box.
		if [ -f "$d/$MARKER" ]; then dest=$d; break; fi
		log "copy destination skipped (unreachable or no marker): $d"
	done
	if [ -z "$dest" ]; then
		log "error: offsite copy failed: no reachable destination"
		warn_stale
		exit 1
	fi

	# What to send comes from the sent list only, never from the drop box (the mover empties it).
	if [ ! -f "$SENT" ] || [ ! -r "$SENT" ]; then
		[ -e "$SENT" ] && mv -f -- "$SENT" "$SENT.unreadable.$(date -u +%Y%m%dT%H%M%SZ)"
		: >"$SENT"
		# Older dumps go to the held list: never sent automatically (a burst would hit the mover's byte
		# limit) and, not being in the sent list, never pruned. The owner resolves it (runbook).
		while IFS= read -r n; do
			[ -r "$HELD" ] && grep -qxF -- "$n" "$HELD" && continue
			printf '%s\n' "$n" >>"$HELD"
		done < <(local_dumps | head -n -1)
		log "warning: sent list missing; older dumps not resent (listed in $HELD)"
		rc=1
	fi
	while IFS= read -r n; do
		in_sent "$n" || { [ -r "$HELD" ] && grep -qxF -- "$n" "$HELD"; } || todo+=("$n")
	done < <(local_dumps)
	for n in "${todo[@]}"; do
		send_one "$n" "$dest" || rc=1
	done
	warn_stale
	exit "$rc"
}

case "${1:-}" in
dump)
	do_dump
	do_prune
	warn_stale
	;;
copy) do_copy ;;
*) die 2 "usage: backup-db.sh dump|copy" ;;
esac
