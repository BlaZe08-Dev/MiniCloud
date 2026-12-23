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
#                   [--max-bytes-per-day B] [--orphan-hours H] \
#                   [--quarantine-max-bytes B] [--quarantine-max-days D]
#
# Settings may also be passed via environment variables:
#   MINICLOUD_MOVER_INCOMING             drop-box directory (default: $HOME/minicloud-mover/incoming)
#   MINICLOUD_MOVER_ARCHIVE              archive directory (default: $HOME/minicloud-mover/archive)
#   MINICLOUD_MOVER_QUARANTINE           quarantine directory (default: <archive>/../quarantine)
#   MINICLOUD_MOVER_KEEP_DAYS            keep every dump younger than D days (default: 7)
#   MINICLOUD_MOVER_KEEP_WEEKLY          keep oldest dump of last W ISO weeks older than D days (default: 4)
#   MINICLOUD_MOVER_KEEP_MIN             never delete the newest N dumps (default: 28)
#   MINICLOUD_MOVER_MAX_BYTES_PER_DAY    daily byte limit from incoming/ (default: 1073741824)
#   MINICLOUD_MOVER_ORPHAN_HOURS         quarantine lone .dump or .sha256 older than H hours (default: 24)
#   MINICLOUD_MOVER_QUARANTINE_MAX_BYTES alert when quarantine/ exceeds B bytes (default: 1073741824)
#   MINICLOUD_MOVER_QUARANTINE_MAX_DAYS  prune quarantine/ items older than D days with alert (default: 30)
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
QUARANTINE_MAX_BYTES=${MINICLOUD_MOVER_QUARANTINE_MAX_BYTES:-1073741824}
QUARANTINE_MAX_DAYS=${MINICLOUD_MOVER_QUARANTINE_MAX_DAYS:-30}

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
	--quarantine-max-bytes)
		[ $# -ge 2 ] || die 2 "missing value for --quarantine-max-bytes"
		QUARANTINE_MAX_BYTES=$2; shift 2 ;;
	--quarantine-max-days)
		[ $# -ge 2 ] || die 2 "missing value for --quarantine-max-days"
		QUARANTINE_MAX_DAYS=$2; shift 2 ;;
	-h|--help)
		sed -n '2,27p' "$0" | sed 's/^# \{0,1\}//'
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
[[ $QUARANTINE_MAX_BYTES =~ ^[0-9]+$ && $QUARANTINE_MAX_BYTES -ge 1 ]] ||
	die 2 "--quarantine-max-bytes must be a positive integer"
[[ $QUARANTINE_MAX_DAYS =~ ^[0-9]+$ && $QUARANTINE_MAX_DAYS -ge 1 ]] ||
	die 2 "--quarantine-max-days must be a positive integer"

[ -d "$INCOMING" ] || die 2 "incoming directory does not exist: $INCOMING"
mkdir -p -- "$ARCHIVE" "$QUARANTINE"
chmod 700 -- "$ARCHIVE" "$QUARANTINE"

# Serialize mover runs so incoming moves, daily byte accounting, and retention never race.
exec 9>>"$ARCHIVE/.lock"
flock 9

DUMP_RE='^minicloud-[0-9]{8}T[0-9]{6}Z-schema[0-9]+\.dump$'
SHA_LINE_RE='^([0-9a-f]{64})  ([^/]+)$'
DAILY_STATE="$ARCHIVE/.daily-bytes"
ARCHIVE_INDEX="$ARCHIVE/.index"

sha_of() { sha256sum -- "$1" | cut -d' ' -f1; }
file_size() { stat -c '%s' -- "$1"; }

dump_name_epoch() {
	local n=$1 ts iso_dt
	ts=${n#minicloud-}
	ts=${ts%%-schema*}
	iso_dt="${ts:0:4}-${ts:4:2}-${ts:6:2} ${ts:9:2}:${ts:11:2}:${ts:13:2} UTC"
	date -u -d "$iso_dt" +%s
}

record_archive_index() {
	local name=$1 epoch=$2 tmp
	declare -A idx_map=()
	if [ -r "$ARCHIVE_INDEX" ]; then
		while read -r ep fn; do
			[ -n "${fn:-}" ] && idx_map["$fn"]=$ep
		done <"$ARCHIVE_INDEX"
	fi
	idx_map["$name"]=$epoch
	tmp=$(mktemp "$ARCHIVE/.index.XXXXXX")
	for fn in "${!idx_map[@]}"; do
		printf '%s %s\n' "${idx_map[$fn]}" "$fn"
	done >"$tmp"
	chmod 0600 -- "$tmp"
	mv -f -- "$tmp" "$ARCHIVE_INDEX"
}

quarantine_file() {
	local src=$1 base dst ts suffix=1 qtmp
	if [ ! -e "$src" ] && [ ! -L "$src" ]; then
		return 0
	fi
	base=${src##*/}
	dst="$QUARANTINE/$base"
	if [ -e "$dst" ] || [ -L "$dst" ]; then
		ts=$(date -u +%Y%m%dT%H%M%SZ)
		dst="$QUARANTINE/$base.$ts.$$"
		while [ -e "$dst" ] || [ -L "$dst" ]; do
			suffix=$((suffix + 1))
			dst="$QUARANTINE/$base.$ts.$$.$suffix"
		done
	fi
	if [ -f "$src" ] && [ ! -L "$src" ]; then
		if qtmp=$(mktemp "$QUARANTINE/.tmp-quar.XXXXXX" 2>/dev/null); then
			if cp --reflink=never -- "$src" "$qtmp" 2>/dev/null &&
				chmod 0600 -- "$qtmp" 2>/dev/null &&
				sync -- "$qtmp" 2>/dev/null; then
				mv -n -- "$qtmp" "$dst" 2>/dev/null || true
			fi
			if [ -e "$qtmp" ] || [ ! -e "$dst" ]; then
				rm -f -- "$qtmp"
			else
				rm -f -- "$src"
				sync -- "$QUARANTINE" 2>/dev/null || true
			fi
		fi
		# Fall back to mv -n if the source could not be copied (e.g. mode 000 unreadable file).
		if [ -e "$src" ]; then
			mv -n -- "$src" "$dst" 2>/dev/null || true
		fi
	else
		mv -n -- "$src" "$dst" 2>/dev/null || true
	fi
	if [ -e "$src" ] || [ -L "$src" ]; then
		log "alert: failed to move $src to quarantine"
		rc=1
		return 0
	fi
	if [ ! -L "$dst" ] && [ -f "$dst" ]; then
		if ! chmod 0600 -- "$dst"; then
			log "alert: chmod 0600 failed on $dst"
			rc=1
		fi
		if ! touch -- "$dst"; then
			log "alert: touch failed on $dst"
			rc=1
		fi
	fi
}

quarantine_pair() {
	local name=$1 reason=$2
	quarantine_file "$INCOMING/$name"
	quarantine_file "$INCOMING/$name.sha256"
	log "quarantined: $name ($reason)"
}

today_utc=$(date -u +%Y-%m-%d)
bytes_today=0
if [ -r "$DAILY_STATE" ]; then
	read -r st_date st_bytes _rest <"$DAILY_STATE" || true
	if [ "${st_date:-}" = "$today_utc" ] && [[ ${st_bytes:-} =~ ^[0-9]+$ ]]; then
		bytes_today=$st_bytes
	fi
fi

save_daily_state() {
	local tmp
	tmp=$(mktemp "$ARCHIVE/.daily-bytes.XXXXXX")
	printf '%s %s\n' "$today_utc" "$bytes_today" >"$tmp"
	chmod 0600 -- "$tmp"
	mv -f -- "$tmp" "$DAILY_STATE"
}

rc=0

validate_sha_file() {
	local sha_file=$1 expected_name=$2 want_line line_count
	if [ ! -r "$sha_file" ]; then
		return 1
	fi
	want_line=$(head -n 1 -- "$sha_file" 2>/dev/null) || return 1
	line_count=$(wc -l <"$sha_file" 2>/dev/null) || return 1
	if [ "$line_count" -ne 1 ] || ! [[ $want_line =~ $SHA_LINE_RE ]]; then
		return 1
	fi
	VALID_WANT_SHA=${BASH_REMATCH[1]}
	if [ "${BASH_REMATCH[2]}" != "$expected_name" ]; then
		return 1
	fi
	return 0
}

# Stage a file into archive/ via a temporary name created by the mover's own account with 0600
# (always a real copy, never mv/reflink/hardlink, even on the same filesystem). Checks checksum
# before rename, syncs the temp file, and renames with mv -n (never overwriting).
stage_into_archive() {
	local src=$1 dst_name=$2 want_sha=${3:-} tmp got_sha src_sha
	tmp=$(mktemp "$ARCHIVE/.tmp-move.XXXXXX") || return 1
	if ! cp --reflink=never -- "$src" "$tmp" 2>/dev/null; then
		rm -f -- "$tmp"
		return 1
	fi
	if ! chmod 0600 -- "$tmp"; then
		log "alert: chmod 0600 failed on $tmp"
		rm -f -- "$tmp"
		return 1
	fi
	if [ -n "$want_sha" ]; then
		if ! got_sha=$(sha_of "$tmp" 2>/dev/null) || [ "$got_sha" != "$want_sha" ]; then
			rm -f -- "$tmp"
			return 1
		fi
	else
		if ! src_sha=$(sha_of "$src" 2>/dev/null) || ! got_sha=$(sha_of "$tmp" 2>/dev/null) || [ "$got_sha" != "$src_sha" ]; then
			rm -f -- "$tmp"
			return 1
		fi
	fi
	if ! sync -- "$tmp" 2>/dev/null; then
		rm -f -- "$tmp"
		return 1
	fi
	mv -n -- "$tmp" "$ARCHIVE/$dst_name" 2>/dev/null || true
	if [ ! -f "$ARCHIVE/$dst_name" ] || [ -e "$tmp" ]; then
		rm -f -- "$tmp"
		return 1
	fi
	sync -- "$ARCHIVE" 2>/dev/null || true
	return 0
}

set_archive_meta() {
	local ts_epoch=$1 f
	shift
	for f in "$@"; do
		if ! chmod 0600 -- "$f"; then
			log "alert: chmod 0600 failed on $f"
			rc=1
			return 1
		fi
		if ! touch -d "@$ts_epoch" -- "$f"; then
			log "alert: touch failed on $f"
			rc=1
			return 1
		fi
	done
	return 0
}

# Log one alert naming any archived files still owned by another account (archived before V3-5b-fix2),
# while keeping them readable and in retention.
check_archive_ownership() {
	local my_uid f u
	local -a wrong_owner=()
	my_uid=$(id -u)
	for f in "$ARCHIVE"/minicloud-*.dump "$ARCHIVE"/minicloud-*.dump.sha256; do
		[ -f "$f" ] && [ ! -L "$f" ] || continue
		u=$(stat -c '%u' -- "$f" 2>/dev/null || echo "")
		if [ "$u" != "$my_uid" ]; then
			wrong_owner+=("${f##*/}")
		fi
	done
	if [ "${#wrong_owner[@]}" -gt 0 ]; then
		log "alert: archived files not owned by uid $my_uid (run one-time chown/chmod per docs/runbooks/backup.md): ${wrong_owner[*]}"
		rc=1
	fi
}

# If archive/<name> exists next to archive/<name>.sha256 and does NOT match its own .sha256
# (e.g. half-written by a crash during a cross-filesystem mv), quarantine the broken archived
# dump with an alert so the good copy from incoming/ can take its place. Returns 0 if
# quarantined, 1 if valid or not repairable (never replaces a valid archived dump).
repair_broken_archive_dump() {
	local name=$1 arc_sha
	if [ ! -f "$ARCHIVE/$name" ] || [ -L "$ARCHIVE/$name" ] ||
		[ ! -f "$ARCHIVE/$name.sha256" ] || [ -L "$ARCHIVE/$name.sha256" ]; then
		return 1
	fi
	if ! validate_sha_file "$ARCHIVE/$name.sha256" "$name"; then
		return 1
	fi
	if ! arc_sha=$(sha_of "$ARCHIVE/$name" 2>/dev/null); then
		return 1
	fi
	if [ "$arc_sha" = "$VALID_WANT_SHA" ]; then
		return 1
	fi
	quarantine_file "$ARCHIVE/$name"
	log "alert: archived $name does not match its .sha256 (quarantined)"
	return 0
}

process_incoming() {
	local entry sha_name sha_file name want_sha got_sha sz arc_sha tmpf
	local now_epoch orphan_secs name_epoch mtime_epoch
	now_epoch=$(date -u +%s)
	orphan_secs=$((ORPHAN_HOURS * 3600))

	# Remove stale temp files left by a crash during a previous copy into archive/ or quarantine/.
	for tmpf in "$ARCHIVE"/.tmp-move.* "$QUARANTINE"/.tmp-quar.*; do
		if [ -e "$tmpf" ] || [ -L "$tmpf" ]; then
			rm -f -- "$tmpf"
			log "removed stale temp file: ${tmpf##*/}"
		fi
	done

	# 1. Process *.sha256 in arrival order (mtime ascending).
	while IFS= read -r -d '' entry; do
		sha_name=${entry#* }
		sha_file="$INCOMING/$sha_name"
		if [ ! -e "$sha_file" ] && [ ! -L "$sha_file" ]; then
			continue
		fi
		name=${sha_name%.sha256}

		# Refuse symlinks and non-regular files for .sha256.
		if [ -L "$sha_file" ] || [ ! -f "$sha_file" ]; then
			quarantine_file "$sha_file"
			if [ -e "$INCOMING/$name" ] || [ -L "$INCOMING/$name" ]; then
				quarantine_file "$INCOMING/$name"
			fi
			log "quarantined: $sha_name (not a regular file)"
			rc=1
			continue
		fi

		# Crash-repair case A: dump is in archive/ without its .sha256, and .sha256 is in incoming/.
		if [ ! -e "$INCOMING/$name" ] && [ ! -L "$INCOMING/$name" ]; then
			if [[ $name =~ $DUMP_RE ]] && [ -f "$ARCHIVE/$name" ] && [ ! -L "$ARCHIVE/$name" ] &&
				[ ! -e "$ARCHIVE/$name.sha256" ] && [ ! -L "$ARCHIVE/$name.sha256" ]; then
				if ! validate_sha_file "$sha_file" "$name"; then
					quarantine_file "$sha_file"
					log "quarantined: $sha_name (malformed sha256 during repair)"
					rc=1
					continue
				fi
				if ! arc_sha=$(sha_of "$ARCHIVE/$name" 2>/dev/null); then
					log "alert: failed to hash archived $name during repair"
					rc=1
					continue
				fi
				if [ "$arc_sha" = "$VALID_WANT_SHA" ]; then
					if ! stage_into_archive "$sha_file" "$name.sha256" ""; then
						log "alert: failed to move $sha_name to archive during repair"
						rc=1
						continue
					fi
					rm -f -- "$sha_file"
					set_archive_meta "$now_epoch" "$ARCHIVE/$name.sha256" || continue
					record_archive_index "$name" "$(stat -c '%Y' -- "$ARCHIVE/$name" 2>/dev/null || echo "$now_epoch")"
					log "repaired: moved $sha_name to archive"
				else
					quarantine_file "$sha_file"
					log "alert: duplicate name refused (checksum mismatch with archive): $name"
					rc=1
				fi
				continue
			fi

			# F7: lone .sha256 waits ORPHAN_HOURS before quarantine.
			if ! mtime_epoch=$(stat -c '%Y' -- "$sha_file" 2>/dev/null); then
				rc=1
				continue
			fi
			if [ $((now_epoch - mtime_epoch)) -ge "$orphan_secs" ]; then
				quarantine_file "$sha_file"
				log "quarantined: $sha_name (orphan sha256 older than ${ORPHAN_HOURS}h without dump)"
				rc=1
			fi
			continue
		fi

		# Refuse symlinks and non-regular files for .dump.
		if [ -L "$INCOMING/$name" ] || [ ! -f "$INCOMING/$name" ]; then
			quarantine_pair "$name" "not a regular file"
			rc=1
			continue
		fi

		if ! [[ $name =~ $DUMP_RE ]]; then
			quarantine_pair "$name" "invalid dump name"
			rc=1
			continue
		fi

		# F2: refuse names dated more than 1 day in the future (and impossible dates).
		if ! name_epoch=$(dump_name_epoch "$name" 2>/dev/null); then
			quarantine_pair "$name" "invalid dump name (bad date)"
			rc=1
			continue
		fi
		if [ "$name_epoch" -gt $((now_epoch + 86400)) ]; then
			quarantine_pair "$name" "future-dated dump name"
			log "alert: future-dated dump name refused: $name"
			rc=1
			continue
		fi

		if ! validate_sha_file "$sha_file" "$name"; then
			quarantine_pair "$name" "malformed sha256 file"
			rc=1
			continue
		fi
		want_sha=$VALID_WANT_SHA

		if ! got_sha=$(sha_of "$INCOMING/$name" 2>/dev/null); then
			if [ ! -e "$INCOMING/$name" ] && [ ! -L "$INCOMING/$name" ]; then
				log "alert: $name vanished before checksum"
				quarantine_file "$sha_file"
			else
				quarantine_pair "$name" "unreadable dump (sha256sum failed)"
			fi
			rc=1
			continue
		fi
		if [ "$got_sha" != "$want_sha" ]; then
			quarantine_pair "$name" "checksum mismatch"
			rc=1
			continue
		fi

		# Same name already in archive?
		if [ -e "$ARCHIVE/$name" ] || [ -L "$ARCHIVE/$name" ]; then
			if repair_broken_archive_dump "$name"; then
				: # Broken archived dump was quarantined; fall through to G1(c) below.
			else
				if ! arc_sha=$(sha_of "$ARCHIVE/$name" 2>/dev/null); then
					log "alert: failed to hash archived $name"
					quarantine_pair "$name" "cannot verify against archive"
					rc=1
					continue
				fi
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
		fi

		# F1: Flood guard: single file > whole daily limit goes to quarantine;
		# file exceeding remaining budget is skipped (left for tomorrow), continue with later files.
		if ! sz=$(file_size "$INCOMING/$name" 2>/dev/null); then
			log "alert: failed to stat $name"
			quarantine_file "$sha_file"
			rc=1
			continue
		fi
		if [ "$sz" -gt "$MAX_BYTES_PER_DAY" ]; then
			quarantine_pair "$name" "exceeds daily limit ($sz > $MAX_BYTES_PER_DAY)"
			log "alert: incoming file exceeds daily limit: $name ($sz > $MAX_BYTES_PER_DAY)"
			rc=1
			continue
		fi
		if [ $((bytes_today + sz)) -gt "$MAX_BYTES_PER_DAY" ]; then
			log "alert: incoming over limit (today=$bytes_today, file=$sz, limit=$MAX_BYTES_PER_DAY); skipping $name"
			rc=1
			continue
		fi

		# G1(c): .sha256 already in archive/ without its dump (crash between the two moves), and pair re-sent.
		if [ -e "$ARCHIVE/$name.sha256" ] || [ -L "$ARCHIVE/$name.sha256" ]; then
			if [ -f "$ARCHIVE/$name.sha256" ] && [ ! -L "$ARCHIVE/$name.sha256" ] &&
				validate_sha_file "$ARCHIVE/$name.sha256" "$name" && [ "$VALID_WANT_SHA" = "$want_sha" ]; then
				if ! stage_into_archive "$INCOMING/$name" "$name" "$want_sha"; then
					log "alert: move to archive did not complete for $name (no overwrite)"
					rc=1
					continue
				fi
				rm -f -- "$INCOMING/$name" "$INCOMING/$name.sha256"
			else
				quarantine_pair "$name" "duplicate name refused (archive sha256 mismatch)"
				log "alert: duplicate name refused (archive sha256 mismatch): $name"
				rc=1
				continue
			fi
		else
			# F3: Stage .sha256 first, then .dump, both via temp files with checksum+sync+mv -n.
			if ! stage_into_archive "$INCOMING/$name.sha256" "$name.sha256" ""; then
				log "alert: move to archive did not complete for $name (no overwrite)"
				rc=1
				continue
			fi
			if ! stage_into_archive "$INCOMING/$name" "$name" "$want_sha"; then
				rm -f -- "$ARCHIVE/$name.sha256"
				log "alert: move to archive did not complete for $name (no overwrite)"
				rc=1
				continue
			fi
			rm -f -- "$INCOMING/$name.sha256" "$INCOMING/$name"
		fi

		# F5: Verify checksum after move; if wrong, quarantine archived copy so a later correct send is accepted.
		if ! arc_sha=$(sha_of "$ARCHIVE/$name" 2>/dev/null) || [ "$arc_sha" != "$want_sha" ]; then
			quarantine_file "$ARCHIVE/$name"
			quarantine_file "$ARCHIVE/$name.sha256"
			log "alert: archived checksum mismatch after move for $name (quarantined)"
			rc=1
			continue
		fi
		set_archive_meta "$now_epoch" "$ARCHIVE/$name" "$ARCHIVE/$name.sha256" || continue
		record_archive_index "$name" "$now_epoch"

		bytes_today=$((bytes_today + sz))
		save_daily_state
		log "archived: $name ($sz bytes)"
	done < <(find "$INCOMING" -maxdepth 1 -mindepth 1 -name '*.sha256' -printf '%T@ %f\0' | sort -z -n)

	# 2. Repair crash-mid-move case B (.sha256 in archive/, .dump in incoming/) and quarantine orphan .dump files.
	local dump_file dname
	for dump_file in "$INCOMING"/*.dump; do
		if [ ! -e "$dump_file" ] && [ ! -L "$dump_file" ]; then
			continue
		fi
		dname=${dump_file##*/}
		[ -e "$INCOMING/$dname.sha256" ] && continue

		# F4: refuse symlinks and non-regular files immediately.
		if [ -L "$dump_file" ] || [ ! -f "$dump_file" ]; then
			quarantine_file "$dump_file"
			log "quarantined: $dname (not a regular file)"
			rc=1
			continue
		fi

		# Crash-repair case B: .sha256 is in archive/ without its .dump (or with a broken .dump).
		if [[ $dname =~ $DUMP_RE ]] && [ -f "$ARCHIVE/$dname.sha256" ] && [ ! -L "$ARCHIVE/$dname.sha256" ]; then
			repair_broken_archive_dump "$dname" || true
			if [ ! -e "$ARCHIVE/$dname" ] && [ ! -L "$ARCHIVE/$dname" ] &&
				validate_sha_file "$ARCHIVE/$dname.sha256" "$dname"; then
				if ! got_sha=$(sha_of "$dump_file" 2>/dev/null); then
					quarantine_file "$dump_file"
					log "alert: unreadable orphan dump during repair: $dname"
					rc=1
					continue
				fi
				if [ "$got_sha" = "$VALID_WANT_SHA" ]; then
					if ! stage_into_archive "$dump_file" "$dname" "$VALID_WANT_SHA"; then
						log "alert: repair move did not complete for $dname"
						rc=1
						continue
					fi
					rm -f -- "$dump_file"
					set_archive_meta "$now_epoch" "$ARCHIVE/$dname" || continue
					record_archive_index "$dname" "$now_epoch"
					log "repaired: moved $dname to archive"
					continue
				else
					quarantine_file "$dump_file"
					log "alert: orphan dump checksum mismatch with archive sha256: $dname"
					rc=1
					continue
				fi
			fi
		fi

		if ! mtime_epoch=$(stat -c '%Y' -- "$dump_file" 2>/dev/null); then
			rc=1
			continue
		fi
		if [ $((now_epoch - mtime_epoch)) -ge "$orphan_secs" ]; then
			quarantine_file "$dump_file"
			log "quarantined: $dname (orphan dump older than ${ORPHAN_HOURS}h without .sha256)"
			rc=1
		fi
	done
}

# Retention on archive/ only (Section 20.1, OD-65; F2 arrival record):
# - keep the newest KEEP_MIN dumps by arrival time regardless of age
# - keep every dump whose arrival time is younger than KEEP_DAYS days
# - keep the oldest-arrived dump of each of the last KEEP_WEEKLY ISO weeks among dumps older than KEEP_DAYS
# - delete everything else in archive/
do_retention() {
	local f n ep cutoff_epoch now_epoch idx=0
	local -a all_desc=()
	local -A arrival=()
	local -A keep=()
	local -A week_oldest=()

	if [ -r "$ARCHIVE_INDEX" ]; then
		while read -r ep n; do
			[ -n "${n:-}" ] && [[ ${ep:-} =~ ^[0-9]+$ ]] && arrival["$n"]=$ep
		done <"$ARCHIVE_INDEX"
	fi

	now_epoch=$(date -u +%s)
	for f in "$ARCHIVE"/minicloud-*.dump; do
		[ -f "$f" ] && [ ! -L "$f" ] || continue
		n=${f##*/}
		[[ $n =~ $DUMP_RE ]] || continue
		if [ -z "${arrival[$n]:-}" ]; then
			arrival["$n"]=$(stat -c '%Y' -- "$f" 2>/dev/null || echo "$now_epoch")
		fi
	done

	while IFS= read -r n; do
		[ -n "$n" ] && all_desc+=("$n")
	done < <(
		for n in "${!arrival[@]}"; do
			[ -f "$ARCHIVE/$n" ] || continue
			printf '%015d %s\n' "${arrival[$n]}" "$n"
		done | sort -r | cut -d' ' -f2-
	)

	[ "${#all_desc[@]}" -eq 0 ] && return 0

	cutoff_epoch=$((now_epoch - KEEP_DAYS * 86400))

	# Pass 1: newest KEEP_MIN and younger than KEEP_DAYS (by arrival record).
	for n in "${all_desc[@]}"; do
		idx=$((idx + 1))
		if [ "$idx" -le "$KEEP_MIN" ]; then
			keep["$n"]=1
		fi
		ep=${arrival[$n]}
		if [ "$ep" -ge "$cutoff_epoch" ]; then
			keep["$n"]=1
		else
			local week
			week=$(date -u -d "@$ep" +%G-W%V 2>/dev/null || true)
			if [ -n "$week" ]; then
				# Since all_desc is sorted newest-first, overwriting on each match leaves the oldest dump of that week.
				week_oldest["$week"]=$n
			fi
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

	# Pass 3: delete anything in archive/ not in keep, and rewrite .index with kept entries.
	local tmp_idx
	tmp_idx=$(mktemp "$ARCHIVE/.index.XXXXXX")
	for n in "${all_desc[@]}"; do
		if [ -z "${keep[$n]:-}" ]; then
			rm -f -- "$ARCHIVE/$n" "$ARCHIVE/$n.sha256"
			log "pruned: $n"
		else
			printf '%s %s\n' "${arrival[$n]}" "$n" >>"$tmp_idx"
		fi
	done
	chmod 0600 -- "$tmp_idx"
	mv -f -- "$tmp_idx" "$ARCHIVE_INDEX"
}

# F6: Quarantine age limit and size cap.
# - Prune items older than QUARANTINE_MAX_DAYS with an alert (never silently delete younger items).
# - Alert if remaining quarantine bytes exceed QUARANTINE_MAX_BYTES.
do_quarantine_maintenance() {
	local qf qname now_epoch age_secs mtime_epoch q_bytes=0 sz
	now_epoch=$(date -u +%s)
	age_secs=$((QUARANTINE_MAX_DAYS * 86400))

	for qf in "$QUARANTINE"/*; do
		if [ ! -e "$qf" ] && [ ! -L "$qf" ]; then
			continue
		fi
		qname=${qf##*/}
		mtime_epoch=$(stat -c '%Y' -- "$qf" 2>/dev/null || echo "$now_epoch")
		if [ $((now_epoch - mtime_epoch)) -ge "$age_secs" ]; then
			rm -rf -- "$qf"
			log "alert: quarantine age limit hit (${QUARANTINE_MAX_DAYS}d), pruned: $qname"
		else
			sz=$(stat -c '%s' -- "$qf" 2>/dev/null || echo 0)
			q_bytes=$((q_bytes + sz))
		fi
	done

	if [ "$q_bytes" -gt "$QUARANTINE_MAX_BYTES" ]; then
		log "alert: quarantine over size cap (bytes=$q_bytes, cap=$QUARANTINE_MAX_BYTES)"
		rc=1
	fi
}

process_incoming
check_archive_ownership
do_retention
do_quarantine_maintenance
exit "$rc"
