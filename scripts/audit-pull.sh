#!/usr/bin/env bash
# Pulls audit events off the MiniCloud coordinator onto Mint (ADR-0028 Section 20.2, slice V3-5i).
# Appends JSONL lines to $MINICLOUD_AUDIT_DIR/audit-<yyyy-mm>.jsonl (mode 0600).
# Performs an anchor check before every pull; if the anchor event is missing or altered,
# writes nothing, logs "audit sequence changed at id <cursor>", and exits non-zero until
# restarted once with --reset-cursor <n>.
set -euo pipefail

umask 077

AUDIT_DIR="${MINICLOUD_AUDIT_DIR:-/srv/minicloud/audit}"
MC_BIN="${MINICLOUD_MC_BIN:-mc}"
export MINICLOUD_HTTP_TIMEOUT="${MINICLOUD_HTTP_TIMEOUT:-30s}"
RESET_CURSOR=""

usage() {
  cat <<'EOF'
Usage: audit-pull.sh [--dir <path>] [--reset-cursor <n>]
  --dir <path>          Audit output directory (default: $MINICLOUD_AUDIT_DIR or /srv/minicloud/audit)
  --reset-cursor <n>    Reset cursor to <n> (>= 0), start a new file, and pull events > <n>
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --dir)
      [ $# -ge 2 ] || { echo "audit-pull: --dir requires a value" >&2; exit 2; }
      AUDIT_DIR="$2"
      shift 2
      ;;
    --reset-cursor)
      [ $# -ge 2 ] || { echo "audit-pull: --reset-cursor requires a value" >&2; exit 2; }
      RESET_CURSOR="$2"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "audit-pull: unknown argument: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

if [ -n "$RESET_CURSOR" ] && ! printf '%s\n' "$RESET_CURSOR" | grep -Eqx '[0-9]+'; then
  echo "audit-pull: --reset-cursor must be a non-negative integer" >&2
  exit 2
fi

mkdir -p "$AUDIT_DIR"
chmod 700 "$AUDIT_DIR"

exec 9>"$AUDIT_DIR/.lock"
if ! flock -n 9; then
  echo "audit-pull: another run is already in progress" >&2
  exit 1
fi

exec /usr/bin/python3 -I - "$AUDIT_DIR" "$MC_BIN" "$RESET_CURSOR" <<'PY'
import datetime
import json
import os
import re
import subprocess
import sys

audit_dir, mc_bin, reset_raw = sys.argv[1], sys.argv[2], sys.argv[3]
state_path = os.path.join(audit_dir, "state.json")
active_path = os.path.join(audit_dir, "active_file")

TOKEN_RE = re.compile(r"mct_[A-Za-z0-9_-]+")


def redact(s: str) -> str:
    return TOKEN_RE.sub("mct_[REDACTED]", s)


def atomic_write(path: str, data: str) -> None:
    tmp = f"{path}.tmp.{os.getpid()}"
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as f:
            f.write(data)
        os.replace(tmp, path)
    except Exception:
        try:
            os.unlink(tmp)
        except OSError:
            pass
        raise


def mc_audit(after_id: int, limit: int) -> list[dict]:
    cmd = [mc_bin, "admin", "audit", "--after-id", str(after_id), "--limit", str(limit), "--json"]
    res = subprocess.run(cmd, capture_output=True, text=True, check=False)
    if res.returncode != 0:
        msg = redact((res.stderr or res.stdout or "").strip())
        raise RuntimeError(f"mc admin audit failed (exit {res.returncode}): {msg}")
    try:
        payload = json.loads(res.stdout)
    except json.JSONDecodeError as e:
        raise RuntimeError(f"invalid JSON from mc admin audit: {e}") from e
    events = payload.get("events")
    if not isinstance(events, list):
        raise RuntimeError("unexpected JSON from mc admin audit: missing events list")
    return events


def now_utc() -> datetime.datetime:
    return datetime.datetime.now(datetime.timezone.utc)


def target_file_for_month(ym: str) -> str:
    if os.path.exists(active_path):
        with open(active_path, "r", encoding="utf-8") as f:
            line = f.read().strip()
        if "\t" in line:
            rec_ym, fname = line.split("\t", 1)
            if rec_ym == ym and fname:
                return os.path.join(audit_dir, fname)
    return os.path.join(audit_dir, f"audit-{ym}.jsonl")


def new_reset_file(n: int) -> str:
    ts = now_utc()
    ym = ts.strftime("%Y-%m")
    stamp = ts.strftime("%Y%m%dT%H%M%SZ")
    base = f"audit-{ym}-from-{n}-{stamp}"
    candidate = f"{base}.jsonl"
    suffix = 1
    while os.path.exists(os.path.join(audit_dir, candidate)):
        candidate = f"{base}-{suffix}.jsonl"
        suffix += 1
    full = os.path.join(audit_dir, candidate)
    fd = os.open(full, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    os.close(fd)
    atomic_write(active_path, f"{ym}\t{candidate}\n")
    return full


def same_anchor(held: dict, remote: dict) -> bool:
    return (
        held.get("id") == remote.get("id")
        and held.get("at") == remote.get("at")
        and held.get("event") == remote.get("event")
        and held.get("actor_kind") == remote.get("actor_kind")
        and held.get("actor_id") == remote.get("actor_id")
    )


def save_state(cursor: int, anchor: dict | None) -> None:
    atomic_write(state_path, json.dumps({"cursor": cursor, "anchor": anchor}, separators=(",", ":")) + "\n")


def load_state() -> tuple[int, dict | None]:
    if not os.path.exists(state_path):
        return 0, None
    with open(state_path, "r", encoding="utf-8") as f:
        data = json.loads(f.read().strip())
    return int(data.get("cursor", 0)), data.get("anchor")


def main() -> int:
    if reset_raw != "":
        n = int(reset_raw)
        anchor = None
        if n > 0:
            evs = mc_audit(n - 1, 1)
            if len(evs) != 1 or evs[0].get("id") != n:
                print(
                    f"audit-pull: cannot reset cursor to {n}: anchor event {n} not found on coordinator",
                    file=sys.stderr,
                )
                return 1
            anchor = evs[0]
        save_state(n, anchor)
        new_reset_file(n)
        cursor = n
    else:
        cursor, held = load_state()

        if cursor > 0:
            if not isinstance(held, dict):
                print(f"audit sequence changed at id {cursor}", file=sys.stderr)
                return 1
            evs = mc_audit(cursor - 1, 1)
            if len(evs) != 1 or not same_anchor(held, evs[0]):
                print(f"audit sequence changed at id {cursor}", file=sys.stderr)
                return 1

    ym = now_utc().strftime("%Y-%m")
    out_path = target_file_for_month(ym)
    pulled = 0

    while True:
        batch = mc_audit(cursor, 1000)
        if not batch:
            break
        fd = os.open(out_path, os.O_WRONLY | os.O_CREAT | os.O_APPEND, 0o600)
        with os.fdopen(fd, "a", encoding="utf-8") as f:
            for ev in batch:
                f.write(json.dumps(ev, separators=(",", ":")) + "\n")
        last = batch[-1]
        cursor = int(last["id"])
        save_state(cursor, last)
        pulled += len(batch)
        if len(batch) < 1000:
            break

    print(f"audit-pull: pulled {pulled} events (cursor={cursor})")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as exc:
        print(f"audit-pull: {redact(str(exc))}", file=sys.stderr)
        sys.exit(1)
PY
