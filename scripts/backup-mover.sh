#!/usr/bin/env bash
# MiniCloud database backup mover, archive host side (ADR-0028 Section 20.1, OD-65; slice V3-5a2).
# Runbook: docs/runbooks/backup.md. Units: deployments/systemd/minicloud-backup-mover.{service,timer}.
#
# Moves verified dumps from a drop box (incoming/) into archive/, quarantines bad or colliding
# inputs, enforces a daily byte limit (flood guard), and applies archive retention (--keep-days,
# --keep-weekly, --keep-min). Generic: knows nothing about Samba, Tailscale, or owner paths.
#
# Usage:
#   backup-mover.sh [--incoming DIR] [--archive DIR] [--quarantine DIR] \
#                   [--keep-days D] [--keep-weekly W] [--keep-min N] \
#                   [--max-bytes-per-day B] [--orphan-hours H]
#
# Settings may also be passed via environment variables:
#   MINICLOUD_MOVER_INCOMING          drop-box directory (default: $HOME/minicloud-mover/incoming)
#   MINICLOUD_MOVER_ARCHIVE           archive directory (default: $HOME/minicloud-mover/archive)
#   MINICLOUD_MOVER_QUARANTINE        quarantine directory (default: <archive>/../quarantine)
#   MINICLOUD_MOVER_KEEP_DAYS         keep every dump younger than D days (default: 7)
#   MINICLOUD_MOVER_KEEP_WEEKLY       keep oldest dump of last W ISO weeks older than D days (default: 4)
#   MINICLOUD_MOVER_KEEP_MIN          never delete the newest N dumps (default: 28)
#   MINICLOUD_MOVER_MAX_BYTES_PER_DAY daily byte limit from incoming/ (default: 1073741824)
#   MINICLOUD_MOVER_ORPHAN_HOURS      quarantine .dump without .sha256 older than H hours (default: 24)
set -euo pipefail
umask 077

INCOMING=${MINICLOUD_MOVER_INCOMING:-$HOME/minicloud-mover/incoming}
ARCHIVE=${MINICLOUD_MOVER_ARCHIVE:-$HOME/minicloud-mover/archive}
QUARANTINE=${MINICLOUD_MOVER_QUARANTINE:-}
KEEP_DAYS=${MINICLOUD_MOVER_KEEP_DAYS:-7}
KEEP_WEEKLY=${MINICLOUD_MOVER_KEEP_WEEKLY:-4}
KEEP_MIN=${MINICLOUD_MOVER_KEEP_MIN:-28}
MAX_BYTES_PER_DAY=${MINICLOUD_MOVER_MAX_BYTES_PER_DAY:-1073741824}
ORPHAN_HOURS=${MINICLOUD_MOVER_ORPHAN_HOURS:-24}

log() { printf '%s\n' "$*" >&2; }
die() { log "error: $2"; exit "$1"; }

while [ $# -gt 0 ]; do
	case "$1" in
	--incoming)
		[ $# -ge 2 ] || die 2 "missing value for --incoming"
		INCOMING=$2; shift 2 ;;
	--archive)
		[ $# -ge 2 ] || die 2 "missing value for --archive"
		ARCHIVE=$2; shift 2 ;;
	--quarantine)
		[ $# -ge 2 ] || die 2 "missing value for --quarantine"
		QUARANTINE=$2; shift 2 ;;
	--keep-days)
		[ $# -ge 2 ] || die 2 "missing value for --keep-days"
		KEEP_DAYS=$2; shift 2 ;;
	--keep-weekly)
		[ $# -ge 2 ] || die 2 "missing value for --keep-weekly"
		KEEP_WEEKLY=$2; shift 2 ;;
	--keep-min)
		[ $# -ge 2 ] || die 2 "missing value for --keep-min"
		KEEP_MIN=$2; shift 2 ;;
	--max-bytes-per-day)
		[ $# -ge 2 ] || die 2 "missing value for --max-bytes-per-day"
		MAX_BYTES_PER_DAY=$2; shift 2 ;;
	--orphan-hours)
		[ $# -ge 2 ] || die 2 "missing value for --orphan-hours"
		ORPHAN_HOURS=$2; shift 2 ;;
	-h|--help)
		sed -n '2,23p' "$0" | sed 's/^# \{0,1\}//'
		exit 0 ;;
	*)
		die 2 "unknown option: $1" ;;
	esac
done

[ -n "$INCOMING" ] || die 2 "--incoming must not be empty"
[ -n "$ARCHIVE" ] || die 2 "--archive must not be empty"
if [ -z "$QUARANTINE" ]; then
	QUARANTINE=$(dirname -- "$ARCHIVE")/quarantine
fi

[[ $KEEP_DAYS =~ ^[0-9]+$ ]] || die 2 "--keep-days must be a non-negative integer"
[[ $KEEP_WEEKLY =~ ^[0-9]+$ ]] || die 2 "--keep-weekly must be a non-negative integer"
[[ $KEEP_MIN =~ ^[0-9]+$ ]] || die 2 "--keep-min must be a non-negative integer"
if [ "$KEEP_DAYS" -eq 0 ] && [ "$KEEP_MIN" -eq 0 ]; then
	die 2 "refused: --keep-days 0 with --keep-min 0 would delete every dump"
fi
[[ $MAX_BYTES_PER_DAY =~ ^[0-9]+$ && $MAX_BYTES_PER_DAY -ge 1 ]] ||
	die 2 "--max-bytes-per-day must be a positive integer"
[[ $ORPHAN_HOURS =~ ^[0-9]+$ && $ORPHAN_HOURS -ge 1 ]] ||
	die 2 "--orphan-hours must be a positive integer"

[ -d "$INCOMING" ] || die 2 "incoming directory does not exist: $INCOMING"
mkdir -p -- "$ARCHIVE" "$QUARANTINE"
chmod 700 -- "$ARCHIVE" "$QUARANTINE"

# Serialize mover runs so incoming moves, daily byte accounting, and retention never race.
exec 9>>"$ARCHIVE/.lock"
flock 9

DUMP_RE='^minicloud-[0-9]{8}T[0-9]{6}Z-schema[0-9]+\.dump$'
SHA_LINE_RE='^([0-9a-f]{64})  ([^/]+)$'
DAILY_STATE="$ARCHIVE/.daily-bytes"

sha_of() { sha256sum -- "$1" | cut -d' ' -f1; }
file_size() { stat -c '%s' -- "$1"; }

quarantine_file() {
	local src=$1 base dst
	[ -e "$src" ] || return 0
	base=${src##*/}
	dst="$QUARANTINE/$base"
	if [ -e "$dst" ]; then
		dst="$QUARANTINE/$base.$(date -u +%Y%m%dT%H%M%SZ).$$"
	fi
	mv -n -- "$src" "$dst"
	chmod 0600 -- "$dst" 2>/dev/null || true
}

quarantine_pair() {
	local name=$1 reason=$2
	quarantine_file "$INCOMING/$name"
	quarantine_file "$INCOMING/$name.sha256"
	log "quarantined: $name ($reason)"
}

today_utc=$(date -u +%Y-%m-%d)
bytes_today=0
over_limit=0
if [ -r "$DAILY_STATE" ]; then
	read -r st_date st_bytes st_over <"$DAILY_STATE" || true
	if [ "${st_date:-}" = "$today_utc" ] && [[ ${st_bytes:-} =~ ^[0-9]+$ ]]; then
		bytes_today=$st_bytes
		if [ "${st_over:-0}" = "1" ]; then
			over_limit=1
		fi
	fi
fi

save_daily_state() {
	local tmp
	tmp=$(mktemp "$ARCHIVE/.daily-bytes.XXXXXX")
	printf '%s %s %s\n' "$today_utc" "$bytes_today" "$over_limit" >"$tmp"
	chmod 0600 -- "$tmp"
	mv -f -- "$tmp" "$DAILY_STATE"
}

rc=0

process_incoming() {
	local sha_file name want_line want_sha want_name got_sha sz arc_sha

	if [ "$over_limit" -eq 1 ]; then
		log "alert: incoming over limit (already tripped today=$today_utc, bytes=$bytes_today, limit=$MAX_BYTES_PER_DAY); leaving incoming untouched"
		rc=1
		return 0
	fi

	# 1. Act only on dumps whose final .sha256 exists.
	for sha_file in "$INCOMING"/*.sha256; do
		[ -e "$sha_file" ] || continue
		name=${sha_file##*/}
		name=${name%.sha256}

		if [ ! -f "$INCOMING/$name" ]; then
			quarantine_file "$sha_file"
			log "quarantined: ${sha_file##*/} (missing dump file)"
			rc=1
			continue
		fi

		if ! [[ $name =~ $DUMP_RE ]]; then
			quarantine_pair "$name" "invalid dump name"
			rc=1
			continue
		fi

		want_line=$(head -n 1 -- "$sha_file" 2>/dev/null || true)
		if [ "$(wc -l <"$sha_file")" -ne 1 ] || ! [[ $want_line =~ $SHA_LINE_RE ]]; then
			quarantine_pair "$name" "malformed sha256 file"
			rc=1
			continue
		fi
		want_sha=${BASH_REMATCH[1]}
		want_name=${BASH_REMATCH[2]}
		if [ "$want_name" != "$name" ]; then
			quarantine_pair "$name" "sha256 filename mismatch"
			rc=1
			continue
		fi

		got_sha=$(sha_of "$INCOMING/$name")
		if [ "$got_sha" != "$want_sha" ]; then
			quarantine_pair "$name" "checksum mismatch"
			rc=1
			continue
		fi

		# Same name already in archive?
		if [ -e "$ARCHIVE/$name" ]; then
			arc_sha=$(sha_of "$ARCHIVE/$name")
			if [ "$arc_sha" = "$want_sha" ]; then
				rm -f -- "$INCOMING/$name" "$INCOMING/$name.sha256"
				log "already archived: $name"
			else
				quarantine_pair "$name" "duplicate name refused (checksum mismatch with archive)"
				log "alert: duplicate name refused: $name"
				rc=1
			fi
			continue
		fi

		# Flood guard: daily byte limit on new dumps accepted from incoming/.
		sz=$(file_size "$INCOMING/$name")
		if [ $((bytes_today + sz)) -gt "$MAX_BYTES_PER_DAY" ]; then
			over_limit=1
			save_daily_state
			log "alert: incoming over limit (today=$bytes_today, file=$sz, limit=$MAX_BYTES_PER_DAY); leaving $name and remaining files"
			rc=1
			return 0
		fi

		# Move with no overwrite, then verify arrival and permissions.
		mv -n -- "$INCOMING/$name" "$ARCHIVE/$name"
		mv -n -- "$INCOMING/$name.sha256" "$ARCHIVE/$name.sha256"
		if [ ! -f "$ARCHIVE/$name" ] || [ ! -f "$ARCHIVE/$name.sha256" ] || [ -e "$INCOMING/$name" ]; then
			log "alert: move to archive did not complete for $name (no overwrite)"
			rc=1
			continue
		fi
		if [ "$(sha_of "$ARCHIVE/$name")" != "$want_sha" ]; then
			log "alert: archived checksum mismatch after move for $name"
			rc=1
			continue
		fi
		chmod 0600 -- "$ARCHIVE/$name" "$ARCHIVE/$name.sha256"

		bytes_today=$((bytes_today + sz))
		save_daily_state
		log "archived: $name ($sz bytes)"
	done

	# 2. Quarantine orphan .dump files (no .sha256) older than ORPHAN_HOURS.
	local now_epoch mtime_epoch orphan_secs dump_file dname
	now_epoch=$(date -u +%s)
	orphan_secs=$((ORPHAN_HOURS * 3600))
	for dump_file in "$INCOMING"/*.dump; do
		[ -e "$dump_file" ] || continue
		dname=${dump_file##*/}
		[ -e "$INCOMING/$dname.sha256" ] && continue
		mtime_epoch=$(stat -c '%Y' -- "$dump_file")
		if [ $((now_epoch - mtime_epoch)) -ge "$orphan_secs" ]; then
			quarantine_file "$dump_file"
			log "quarantined: $dname (orphan dump older than ${ORPHAN_HOURS}h without .sha256)"
			rc=1
		fi
	done
}

# Retention on archive/ only (Section 20.1, OD-65):
# - keep the newest KEEP_MIN dumps regardless of age
# - keep every dump younger than KEEP_DAYS days
# - keep the oldest (first) dump of each of the last KEEP_WEEKLY ISO weeks among dumps older than KEEP_DAYS
# - delete everything else in archive/
do_retention() {
	local f n ts cutoff idx=0
	local -a all_desc=()
	local -A keep=()
	local -A week_oldest=()

	while IFS= read -r n; do
		[ -n "$n" ] && all_desc+=("$n")
	done < <(
		for f in "$ARCHIVE"/minicloud-*.dump; do
			[ -f "$f" ] || continue
			n=${f##*/}
			[[ $n =~ $DUMP_RE ]] || continue
			printf '%s\n' "$n"
		done | sort -r
	)

	[ "${#all_desc[@]}" -eq 0 ] && return 0

	cutoff=$(date -u -d "$KEEP_DAYS days ago" +%Y%m%dT%H%M%SZ)

	# Pass 1: newest KEEP_MIN and younger than KEEP_DAYS.
	# Also record the oldest dump per ISO week (among those older than KEEP_DAYS) by scanning ascending.
	for n in "${all_desc[@]}"; do
		idx=$((idx + 1))
		if [ "$idx" -le "$KEEP_MIN" ]; then
			keep["$n"]=1
		fi
		ts=${n#minicloud-}
		ts=${ts%%-schema*}
		if [[ ! $ts < $cutoff ]]; then
			keep["$n"]=1
		else
			local iso_dt week
			iso_dt="${ts:0:4}-${ts:4:2}-${ts:6:2} ${ts:9:2}:${ts:11:2}:${ts:13:2} UTC"
			week=$(date -u -d "$iso_dt" +%G-W%V)
			# Since all_desc is sorted newest-first, overwriting on each match leaves the oldest dump of that week.
			week_oldest["$week"]=$n
		fi
	done

	# Pass 2: pick the newest KEEP_WEEKLY ISO weeks from week_oldest.
	if [ "$KEEP_WEEKLY" -gt 0 ] && [ "${#week_oldest[@]}" -gt 0 ]; then
		local w kept_weeks=0
		while IFS= read -r w; do
			[ -n "$w" ] || continue
			kept_weeks=$((kept_weeks + 1))
			[ "$kept_weeks" -le "$KEEP_WEEKLY" ] || break
			keep["${week_oldest[$w]}"]=1
		done < <(printf '%s\n' "${!week_oldest[@]}" | sort -r)
	fi

	# Pass 3: delete anything in archive/ not in keep.
	for n in "${all_desc[@]}"; do
		if [ -z "${keep[$n]:-}" ]; then
			rm -f -- "$ARCHIVE/$n" "$ARCHIVE/$n.sha256"
			log "pruned: $n"
		fi
	done
}

process_incoming
do_retention
exit "$rc"
