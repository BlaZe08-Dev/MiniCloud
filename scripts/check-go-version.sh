#!/usr/bin/env bash
# Fails when the Go on PATH is not the one go.mod names (ADR-0009). Run first by gate.sh and the DB targets.
set -u
cd "$(dirname "$0")/.."

# shortcut: exact match only; a go.mod line "go 1.22" would not match go1.22.2, upgrade if go.mod drops the patch.
want="go$(awk '$1 == "go" { print $2; exit }' go.mod)"
if [ "$want" = "go" ]; then echo "GO VERSION CHECK: no 'go' line in go.mod" >&2; exit 1; fi

# GOTOOLCHAIN=local: report the Go actually on PATH, never a downloaded one.
have=$(GOTOOLCHAIN=local go env GOVERSION 2>&1)
if [ "$have" != "$want" ]; then
  echo "GO VERSION MISMATCH: go.mod wants $want, but $(command -v go) reports $have"
  echo "see docs/adr/0009-postgres-persistence-and-driver.md (Toolchain guardrail)"
  exit 1
fi

if [ "$(go env GOTOOLCHAIN)" != "local" ]; then
  echo "GOTOOLCHAIN is '$(go env GOTOOLCHAIN)', must be 'local' (docs/adr/0009-postgres-persistence-and-driver.md, condition 2)" >&2
  exit 1
fi

echo "ok:     go version $have"
