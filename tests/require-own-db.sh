#!/bin/sh
# Shared database URL rule for make test-db and make test-security (GATE-1).
# Usage: tests/require-own-db.sh <target> [<make variable value>]
# Resolves MINICLOUD_TEST_DATABASE_URL in this order: the exported variable (even if empty), then the
# make variable passed as $2, then the MINICLOUD_TEST_DATABASE_URL line of .env in the current
# directory. Refuses an unset URL, a name not ending in _test, and the shared minicloud_test (unless
# ALLOW_SHARED_DB=1), exit 2. On success prints the resolved URL on stdout and nothing else.
set -e

TARGET="${1:-test-db}"
if [ -n "${MINICLOUD_TEST_DATABASE_URL+x}" ]; then
	RAW_URL="$MINICLOUD_TEST_DATABASE_URL"
elif [ -n "${2:-}" ]; then
	RAW_URL="$2"
elif [ -f .env ]; then
	RAW_URL=$(grep -E '^MINICLOUD_TEST_DATABASE_URL=' .env | cut -d= -f2- || true)
else
	RAW_URL=""
fi

# Extract database name handling ports, query strings, and optional scheme.
NO_QUERY="${RAW_URL%%\?*}"
if [ "$NO_QUERY" != "${NO_QUERY#*://}" ]; then
	REST="${NO_QUERY#*://}"
	if [ "$REST" != "${REST#*/}" ]; then
		PATH_PART="${REST#*/}"
		DB_NAME="${PATH_PART%%/*}"
	else
		DB_NAME=""
	fi
else
	DB_NAME="${NO_QUERY##*/}"
fi

# 1. Empty or unset database URL is always refused (ALLOW_SHARED_DB cannot bypass this).
if [ -z "$DB_NAME" ]; then
	cat >&2 << EOF
ERROR: make $TARGET refused: MINICLOUD_TEST_DATABASE_URL is unset.
Database tests require a database URL so PostgreSQL test cases are executed rather than skipped.
Set MINICLOUD_TEST_DATABASE_URL in .env or the environment to an isolated database name ending in '_test'.
Example: MINICLOUD_TEST_DATABASE_URL=postgres://blazeee:minicloud@127.0.0.1:5433/minicloud_gemini_test?sslmode=disable
EOF
	exit 2
fi

# 2. Database name must end in _test; override does not bypass it.
case "$DB_NAME" in
	*_test) ;;
	*)
		cat >&2 << EOF
ERROR: make $TARGET refused: database name does not end in "_test".
The PostgreSQL test helpers (for example tests/internal/sectest/pg.go guardDatabaseName) refuse names not ending in "_test" with a fatal safety violation.
Set MINICLOUD_TEST_DATABASE_URL in .env or the environment to an isolated database name ending in '_test'.
Example: MINICLOUD_TEST_DATABASE_URL=postgres://blazeee:minicloud@127.0.0.1:5433/minicloud_gemini_test?sslmode=disable
EOF
		exit 2
		;;
esac

# 3. Shared database minicloud_test is refused unless ALLOW_SHARED_DB=1 is set.
if [ "$DB_NAME" = "minicloud_test" ]; then
	if [ "${ALLOW_SHARED_DB:-0}" != "1" ]; then
		cat >&2 << EOF
ERROR: make $TARGET refused: database is the shared "minicloud_test".
Two test processes on one database break each other's assignment tests (the advisory key is database-wide, ADR-0017 INV-22); tests/internal/sectest/pg.go guardDatabaseName also refuses it.
Set MINICLOUD_TEST_DATABASE_URL in .env or the environment to an isolated database name ending in '_test'.
Example: MINICLOUD_TEST_DATABASE_URL=postgres://blazeee:minicloud@127.0.0.1:5433/minicloud_gemini_test?sslmode=disable
To override this guard and run anyway, pass ALLOW_SHARED_DB=1 (e.g. ALLOW_SHARED_DB=1 make $TARGET).
EOF
		exit 2
	fi
fi

printf '%s\n' "$RAW_URL"
