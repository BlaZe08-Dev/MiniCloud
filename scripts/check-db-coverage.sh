#!/usr/bin/env bash
# GATE-2: every test that skips in the unset run because it needs the test database must run in
# exactly one of the database targets (Makefile "Coverage rule"). Reads the go test -v log of the
# unset run (default .gate.log) and the target definitions from the Makefile (make print-VAR), so
# the patterns live in one place. A test is a database test by its skip message, never by its name.
# Exit 0: all covered. Exit 1: uncovered or double-covered tests (listed), or an unknown skip
# message that names MINICLOUD_TEST_DATABASE_URL.
set -euo pipefail
cd "$(dirname "$0")/.."
LOG=${1:-.gate.log}
[ -f "$LOG" ] || { echo "check-db-coverage: $LOG missing" >&2; exit 1; }

# One make call; values come back one per line in this order.
mapfile -t V < <(make -s --no-print-directory print-DB_PACKAGES print-INTEGRATION_PACKAGE \
  print-DB_INTEGRATION_TEST_LIST print-DB_REVIEW_PACKAGE print-DB_REVIEW_RUN \
  print-SECURITY_PACKAGES print-SECURITY_TEST_LIST print-OUTAGE_TESTS)
[ "${#V[@]}" -eq 8 ] || { echo "check-db-coverage: could not read the target variables from the Makefile" >&2; exit 1; }
list_re() { printf '^(%s)$' "$(grep -v '^$' "$1" | paste -sd'|')"; }

# Targets: name, packages, -run pattern ("" runs everything), as go test would apply them.
TARGETS="test-db packages	${V[0]}
test-db list ${V[2]}	${V[1]}	$(list_re "${V[2]}")
test-db review rule	${V[3]}	${V[4]}
test-security ${V[6]}	${V[5]}	$(list_re "${V[6]}")
test-outage OUTAGE_TESTS	${V[1]}	${V[7]}"

MODULE=$(awk '$1 == "module" { print $2; exit }' go.mod)

awk -v module="$MODULE" -v targets="$TARGETS" '
# Database skip messages, exact text after "file.go:N: ":
#   tests/integration/postgres_wiring_test.go:33   skipping postgres integration test: MINICLOUD_TEST_DATABASE_URL is unset
#   tests/review/sec022_probe_test.go:170          skipping postgres probe: MINICLOUD_TEST_DATABASE_URL is unset
#   tests/internal/sectest/pg.go:55                skipping database test: MINICLOUD_TEST_DATABASE_URL is unset
#   internal/storage/postgres/migrator_test.go:26,187,654 and testhelper_test.go:25
#                                                  skipping postgres test: MINICLOUD_TEST_DATABASE_URL is unset
#   internal/storage/postgres/migrator_test.go:549 skipping postgres test: MINICLOUD_TEST_DATABASE_URL is not set
# plus the outage tests, which need the database but skip earlier on container control:
#   tests/integration/container_guard_test.go:37   skipping: this test stops and starts the shared minicloud-postgres container (...
function known(m) {
  return m == "skipping postgres integration test: MINICLOUD_TEST_DATABASE_URL is unset" ||
         m == "skipping postgres probe: MINICLOUD_TEST_DATABASE_URL is unset" ||
         m == "skipping database test: MINICLOUD_TEST_DATABASE_URL is unset" ||
         m == "skipping postgres test: MINICLOUD_TEST_DATABASE_URL is unset" ||
         m == "skipping postgres test: MINICLOUD_TEST_DATABASE_URL is not set" ||
         index(m, "skipping: this test stops and starts the shared minicloud-postgres container (") == 1
}
# "./a/b/..." matches a/b and below; "./a/b/" matches a/b only.
function pkgmatch(pkg, spec,   p) {
  p = spec; sub(/^\.\//, "", p); sub(/\/$/, "", p)
  if (p ~ /\/\.\.\.$/) { sub(/\/\.\.\.$/, "", p); p = module "/" p; return pkg == p || index(pkg, p "/") == 1 }
  return pkg == module "/" p
}
# go test -run: the pattern splits on "/", element i must match name level i; a name with fewer levels
# than the pattern still runs (go test runs the parent to look for matching subtests).
# shortcut: splits on every "/", fine for the Makefile patterns; upgrade if one gets "/" inside [...].
function runmatch(name, pat,   np, pp, n, k, i) {
  if (pat == "") return 1
  n = split(name, np, "/"); k = split(pat, pp, "/")
  for (i = 1; i <= k && i <= n; i++) if (pp[i] != "" && np[i] !~ pp[i]) return 0
  return 1
}
BEGIN {
  nt = split(targets, tl, "\n")
  for (i = 1; i <= nt; i++) { split(tl[i], f, "\t"); tname[i] = f[1]; tpkgs[i] = f[2]; trun[i] = f[3] }
}
/^=== (RUN|CONT|NAME) / { cur = $3; next }
/^[ \t]+[^ \t]+\.go:[0-9]+: / && cur != "" {
  m = $0; sub(/^[ \t]+[^ \t]+\.go:[0-9]+: /, "", m)
  if (known(m)) db[cur] = 1; else if (m ~ /MINICLOUD_TEST_DATABASE_URL/) odd[cur] = m
  next
}
/^[ \t]*--- SKIP: / {
  name = $3
  if (name in db) pend[++np] = name
  else if (name in odd) unknown[++nu] = name ": " odd[name]
  next
}
/^(ok|FAIL)[ \t]+[^ \t]/ {
  for (i = 1; i <= np; i++) {
    total++; hits = ""; c = 0
    for (j = 1; j <= nt; j++) {
      split(tpkgs[j], ps, " "); inpkg = 0
      for (q in ps) if (pkgmatch($2, ps[q])) inpkg = 1
      if (inpkg && runmatch(pend[i], trun[j])) { c++; hits = hits (hits == "" ? "" : ", ") tname[j] }
    }
    if (c == 0) bad[++nb] = "  uncovered: " $2 " " pend[i]
    if (c > 1) bad[++nb] = "  double-covered: " $2 " " pend[i] " (" hits ")"
  }
  np = 0; cur = ""; delete db; delete odd
}
END {
  for (i = 1; i <= nu; i++) print "  unknown database skip message (add it to scripts/check-db-coverage.sh): " unknown[i]
  for (i = 1; i <= nb; i++) print bad[i]
  if (nu + nb > 0) { print "DB COVERAGE FAILED: " total " database skips, " nb+0 " not in exactly one target, " nu+0 " unknown skip messages (Makefile Coverage rule, docs/testing-postgres.md)"; exit 1 }
  if (total == 0) { print "DB COVERAGE FAILED: no database skips found in the log"; exit 1 }
  print "DB COVERAGE OK: " total " database skips, each in exactly one target"
}' "$LOG"
