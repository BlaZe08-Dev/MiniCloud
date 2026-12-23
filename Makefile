.PHONY: all build build-worker-static test test-race test-docs go-version gate fmt vet run-coordinator run-worker demo clean db-up db-down db-psql db-reset-test test-db test-outage test-security test-stress test-compat test-mixed-fleet test-docker bench bench-db release verify-release

BIN_DIR := bin
MINICLOUD_VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo v1.4.0)
BUILD_LDFLAGS := -X github.com/BlaZe08-Dev/MiniCloud/internal/version.Version=$(MINICLOUD_VERSION)

all: fmt vet build test-race

build:
	@mkdir -p $(BIN_DIR)
	go build -trimpath -ldflags "$(BUILD_LDFLAGS)" -o $(BIN_DIR)/coordinator ./cmd/coordinator
	go build -trimpath -ldflags "$(BUILD_LDFLAGS)" -o $(BIN_DIR)/worker ./cmd/worker
	go build -trimpath -ldflags "$(BUILD_LDFLAGS)" -o $(BIN_DIR)/mc ./cmd/mc
	go build -trimpath -ldflags "$(BUILD_LDFLAGS)" -o $(BIN_DIR)/migrate ./cmd/migrate
	@echo "Build complete. Executables located in $(BIN_DIR)/"

# Static linux/amd64 worker binary for a second machine (ADR-0027 Section 8.1 item 2, G8). It has its own
# name because `make build` writes the dynamic worker to bin/worker.
build-worker-static:
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(BUILD_LDFLAGS)" -o $(BIN_DIR)/worker-static ./cmd/worker
	@echo "Static worker build complete: $(BIN_DIR)/worker-static"

# -p 1: ./... runs the PostgreSQL, faultinject and abuse packages as parallel test processes. When
# MINICLOUD_TEST_DATABASE_URL is set they share one test database, and the assignment pass lock is
# one advisory key per database (ADR-0017 note 15), so their passes make each other skip and the
# assignment tests fail (P4-08f audit M4). One package at a time avoids that. The cost is wall time.
test:
	go test -v -p 1 ./...

test-race:
	go test -v -race -p 1 ./...

test-docs:
	go test ./tests/docs

# Fails on a Go version mismatch with go.mod (ADR-0009); gate, test-db, test-security and test-outage run it first.
go-version:
	@scripts/check-go-version.sh

# AGENTS.md section 6 gates, logged to .gate.log; DB tests excluded (use test-db).
gate: go-version
	./scripts/gate.sh

fmt:
	gofmt -s -w .

vet:
	go vet ./...

run-coordinator: build
	./$(BIN_DIR)/coordinator

run-worker: build
	./$(BIN_DIR)/worker

demo: build
	@echo "=== Starting MiniCloud Local Core Demo ==="
	@bash scripts/demo.sh

# Database provisioning targets (Slice 3b)
db-up:
	@docker compose -f deployments/docker-compose.yml --env-file .env up -d --wait
	@echo "PostgreSQL container is running and healthy on $$(docker compose -f deployments/docker-compose.yml --env-file .env port postgres 5432)"

db-down:
	@docker compose --env-file .env -f deployments/docker-compose.yml down
	@echo "PostgreSQL container stopped (named volumes preserved)"

db-psql:
	@docker compose -f deployments/docker-compose.yml --env-file .env exec -it postgres sh -c 'psql -U "$$POSTGRES_USER" -d "$$POSTGRES_DB"'

db-reset-test:
	@docker compose -f deployments/docker-compose.yml --env-file .env exec -T postgres sh -c '\
		TARGET="minicloud_test"; \
		case "$$TARGET" in *_test) ;; *) echo "Refusing to reset non-test DB $$TARGET" >&2; exit 1 ;; esac; \
		psql -U "$$POSTGRES_USER" -d postgres -c "DROP DATABASE IF EXISTS minicloud_test;" && \
		psql -U "$$POSTGRES_USER" -d postgres -c "CREATE DATABASE minicloud_test;" && \
		psql -U "$$POSTGRES_USER" -d postgres -c "GRANT ALL PRIVILEGES ON DATABASE minicloud_test TO \"$$POSTGRES_USER\";"'
	@echo "Test database minicloud_test reset successfully."

# Database URL rule shared by test-db and test-security (GATE-1), in tests/require-own-db.sh: the
# exported MINICLOUD_TEST_DATABASE_URL first, then the make variable, then .env. The script refuses an
# unset URL, a name not ending in _test and the shared minicloud_test (override ALLOW_SHARED_DB=1),
# and prints the URL. The assignment advisory key is database-wide (ADR-0017 INV-22), so two test
# processes on one database break each other's tests; the guard keeps agents off the shared one.
ALLOW_SHARED_DB ?=
MINICLOUD_TEST_DATABASE_URL ?=
RESOLVE_DB_URL = ALLOW_SHARED_DB="$${ALLOW_SHARED_DB:-$(ALLOW_SHARED_DB)}" tests/require-own-db.sh $@ "$(MINICLOUD_TEST_DATABASE_URL)"

# Coverage rule (GATE-1, GATE-2): every test that needs MINICLOUD_TEST_DATABASE_URL runs in exactly one
# of test-db, test-security or test-outage. scripts/check-db-coverage.sh enforces it in make gate: it
# finds database tests by the unset run's skip messages (not by name), reads the targets from the
# variables here (make print-VAR), and fails on a database test that no target runs or two targets run.
# test-db runs:
#   - every test in DB_PACKAGES;
#   - the INTEGRATION_PACKAGE tests named in tests/db-integration-tests.list (every DB test there
#     except the OUTAGE_TESTS ones). Add a new DB test there by name, any name (GATE-2 removed the old
#     name-prefix pattern; the gate checker finds unlisted DB tests). The target fails when a listed
#     name is not found by go test -list, because go test -run exits 0 for a pattern matching nothing.
#   - the "postgres" subtests of DB_REVIEW_PACKAGE (-run DB_REVIEW_RUN), so the "memory" subtests that
#     the unset gate already runs are not run twice. A top-level review test without subtests would
#     run in full here.
# One test process at a time per test database (-p 1, and the go test calls run one after the other):
# the assignment pass advisory key is database-wide (ADR-0017 INV-22, implementation note 15), so two
# test processes on one database make each other's passes skip and the assignment tests fail.
DB_PACKAGES := ./internal/storage/postgres/... ./internal/coordinator/...
INTEGRATION_PACKAGE := ./tests/integration/
DB_INTEGRATION_TEST_LIST := tests/db-integration-tests.list
DB_REVIEW_PACKAGE := ./tests/review/
DB_REVIEW_RUN := /^postgres$$

test-db: go-version
	@if [ ! -f $(DB_INTEGRATION_TEST_LIST) ]; then echo "$(DB_INTEGRATION_TEST_LIST) missing" >&2; exit 1; fi
	@set -e; \
	URL=$$($(RESOLVE_DB_URL)); \
	ACT=$$(mktemp); trap 'rm -f "$$ACT"' EXIT; \
	env -u MINICLOUD_TEST_DATABASE_URL go test -list . $(INTEGRATION_PACKAGE) | grep '^Test' | LC_ALL=C sort > "$$ACT" || true; \
	MISSING=$$(LC_ALL=C sort $(DB_INTEGRATION_TEST_LIST) | LC_ALL=C comm -23 - "$$ACT"); \
	if [ -n "$$MISSING" ]; then \
		echo "FALSE-GREEN GUARD: names in $(DB_INTEGRATION_TEST_LIST) not found by go test -list:" >&2; echo "$$MISSING" | sed 's/^/  /' >&2; \
		exit 1; \
	fi; \
	RUN="^($$(paste -sd'|' $(DB_INTEGRATION_TEST_LIST)))$$"; \
	MINICLOUD_TEST_DATABASE_URL="$$URL" go test -v -race -count=1 -p 1 $(DB_PACKAGES); \
	MINICLOUD_TEST_DATABASE_URL="$$URL" go test -v -race -count=1 -run "$$RUN" $(INTEGRATION_PACKAGE); \
	MINICLOUD_TEST_DATABASE_URL="$$URL" go test -v -race -count=1 -run '$(DB_REVIEW_RUN)' $(DB_REVIEW_PACKAGE)

# P4-4e executed fault-injection and API-abuse security suite. The database URL follows the shared
# rule above (RESOLVE_DB_URL: exported, then make variable, then .env; minicloud_test refused unless
# ALLOW_SHARED_DB=1).
# The fault proxy simulates every outage; this target never touches the shared container and never
# sets the container-control variables.
# The sorted names printed by go test -list for the pattern
# must equal tests/security-tests.list exactly: a count alone would stay green when one test is
# renamed and another added, and go test -run exits 0 for a pattern that matches nothing. On a
# difference the target prints the missing and the extra names and fails. After adding, removing or
# renaming a security test, regenerate the list with:
#   env -u MINICLOUD_TEST_DATABASE_URL go test -list '^(TestFault_|TestAbuse_)' ./tests/faultinject/ ./tests/abuse/ | grep '^Test' | LC_ALL=C sort > tests/security-tests.list
# The two packages run one after the other (-p 1). The assignment pass lock is one advisory key per
# database (ADR-0017 note 15), and both packages use the one test database, each test in its own
# schema, so a pass in one package makes a pass in the other skip and the test sees nothing
# reserved. Measured in P4-08f fix round 1: before -p 1, 4 of 6 runs failed with a skipped pass.
SECURITY_TESTS := ^(TestFault_|TestAbuse_)
SECURITY_TEST_LIST := tests/security-tests.list
SECURITY_PACKAGES := ./tests/faultinject/ ./tests/abuse/

test-security: go-version
	@if [ ! -f $(SECURITY_TEST_LIST) ]; then echo "$(SECURITY_TEST_LIST) missing" >&2; exit 1; fi
	@set -e; \
	URL=$$($(RESOLVE_DB_URL)); \
	ACT=$$(mktemp); trap 'rm -f "$$ACT"' EXIT; \
	env -u MINICLOUD_TEST_DATABASE_URL go test -list '$(SECURITY_TESTS)' $(SECURITY_PACKAGES) | grep '^Test' | LC_ALL=C sort > "$$ACT" || true; \
	if ! diff -q $(SECURITY_TEST_LIST) "$$ACT" >/dev/null; then \
		echo "FALSE-GREEN GUARD: pattern '$(SECURITY_TESTS)' does not match $(SECURITY_TEST_LIST)" >&2; \
		echo "missing (in the list, not found by go test -list):" >&2; LC_ALL=C comm -23 $(SECURITY_TEST_LIST) "$$ACT" | sed 's/^/  /' >&2; \
		echo "extra (found by go test -list, not in the list):" >&2; LC_ALL=C comm -13 $(SECURITY_TEST_LIST) "$$ACT" | sed 's/^/  /' >&2; \
		exit 1; \
	fi; \
	MINICLOUD_TEST_DATABASE_URL="$$URL" go test -v -race -count=1 -p 1 -timeout 20m -run '$(SECURITY_TESTS)' $(SECURITY_PACKAGES)

# GATE-3 release-gate stress tests (docs/security/test-plan.md section 2.2): tests/stress/ behind the
# stress build tag, so gate, test-db and test-security never compile them. They build the coordinator
# and worker binaries from this tree (sectest.Binaries), start them on 127.0.0.1 against the own test
# database (RESOLVE_DB_URL, the GATE-1 rule), and run about 4 minutes. Not part of any default target.
# -timeout 90m stays above 6 subtests x the 10-minute drain bound: a go test timeout panic skips
# t.Cleanup and leaves the coordinator and workers running (GATE-3 mutant M3).
test-stress: go-version
	@set -e; \
	URL=$$($(RESOLVE_DB_URL)); \
	MINICLOUD_TEST_DATABASE_URL="$$URL" go test -tags stress -count=1 -timeout 90m -v ./tests/stress/

# V3-1 real-Docker tests (ADR-0024 Section 11.1): the docker-tag tests of DOCKER_TEST_PACKAGES, built
# here as the owner, then run as mcworker through the root-owned T1 wrapper (Section 10.3 item 7,
# OD-36 A: NOPASSWD sudoers rule) against mcworker's rootless daemon. Heavy: the target takes
# ~/.minicloud-heavy.lock itself, once per test binary, so do NOT wrap make test-docker in flock (the
# inner flock would wait for the outer one forever). No database URL reaches the tests (the wrapper
# runs them with env -i). The tests FAIL, never skip, when the wrapper, the daemon or the pinned image
# is missing. DOCKER_TEST_WRAPPER and DOCKER_TEST_IMAGE exist to show those failures; leave them unset.
DOCKER_TEST_WRAPPER ?= /usr/local/libexec/minicloud/mc-test-as-mcworker
DOCKER_TEST_IMAGE ?=
DOCKER_TEST_PACKAGES := ./internal/executor/container/ ./internal/worker/ ./cmd/worker/
DOCKER_TEST_TIMEOUT := 45m
test-docker: export DOCKER_TEST_IMAGE := $(DOCKER_TEST_IMAGE)
test-docker: go-version
	@if [ ! -x "$(DOCKER_TEST_WRAPPER)" ]; then \
		echo "FAIL: T1 wrapper $(DOCKER_TEST_WRAPPER) missing or not executable: run docs/runbooks/mcworker-rootless-docker.md Steps 8-9" >&2; exit 1; \
	fi
	@set -e; mkdir -p $(BIN_DIR); \
	BIN=$$(mktemp "$(CURDIR)/$(BIN_DIR)/test-docker.XXXXXX"); trap 'rm -f "$$BIN"' EXIT; \
	for p in $(DOCKER_TEST_PACKAGES); do \
		if [ -n "$$DOCKER_TEST_IMAGE" ]; then \
			q=$${p#./}; q=$${q%/}; \
			go test -c -tags docker -ldflags "-X github.com/BlaZe08-Dev/MiniCloud/$$q.dockerTestImage=$$DOCKER_TEST_IMAGE" -o "$$BIN" "$$p"; \
		else \
			go test -c -tags docker -o "$$BIN" "$$p"; \
		fi; \
		echo "== $$p: running as mcworker"; \
		flock ~/.minicloud-heavy.lock sudo -n -u mcworker "$(DOCKER_TEST_WRAPPER)" -test.v '-test.run=^TestDocker_' -test.timeout=$(DOCKER_TEST_TIMEOUT) < "$$BIN"; \
	done

# Rollback compatibility (ADR-0023 Sections 9.2 and 15.1, V2-3b decision D1): the coordinator of
# COMPAT_TAG (default: the latest release) must start and run one submit-claim-commit on this tree's
# schema. Builds the tag in a throwaway worktree under ~/mc-mut-claude and uses a new schema of the
# own test database, both removed afterwards. Not part of test-db; skips when
# MINICLOUD_TEST_DATABASE_URL is unset (export it, as for test-db). Run once per slice that changes
# the schema, for the latest release and for v1.2.0.
COMPAT_TAG ?= v1.4.0
# The tag reaches the recipe only as an environment variable, quoted (F-V2-3b-audit-1).
test-compat: export COMPAT_TAG := $(COMPAT_TAG)
test-compat: go-version
	./scripts/test-compat.sh "$$COMPAT_TAG"

# Mixed fleet (ADR-0026 Section 11, V3-3d): a v1.4.0 worker, a V3-2 worker and this tree's agent against
# this tree's coordinator, auth off and on, with drain, SIGKILL and two positive controls; about 1
# minute. Heavy: the script takes ~/.minicloud-heavy.lock itself, so do NOT wrap it in flock. Not part
# of test-db; skips when MINICLOUD_TEST_DATABASE_URL is unset (export it, as for test-compat).
test-mixed-fleet: go-version
	./scripts/test-mixed-fleet.sh

# DANGEROUS: runs the tests that stop and start the SHARED minicloud-postgres container.
# Never part of test-db or any default target. Requires CONFIRM=minicloud-postgres.
OUTAGE_TESTS := ^(TestPostgresWiring_DatabaseOutageAndRecovery|TestSecurity_PartD_Outage_MidDispatchAndMidCommit|TestSecurity_PartD_LeakScan)$$
OUTAGE_TEST_COUNT := 3

test-outage: go-version
	@printf '\033[1m\033[31mWARNING: test-outage STOPS AND STARTS THE SHARED minicloud-postgres CONTAINER.\033[0m\n' >&2
	@printf '\033[1mEvery agent and worktree using 127.0.0.1:5433 loses its database during the run.\033[0m\n' >&2
	@if [ "$(CONFIRM)" != "minicloud-postgres" ]; then echo "REFUSED: re-run as: make test-outage CONFIRM=minicloud-postgres" >&2; exit 1; fi
	@if [ ! -f .env ]; then echo ".env file missing" >&2; exit 1; fi
	@set -e; \
	URL=$$(grep -E '^MINICLOUD_TEST_DATABASE_URL=' .env | cut -d= -f2-); \
	if [ -z "$$URL" ]; then echo "MINICLOUD_TEST_DATABASE_URL not set in .env" >&2; exit 1; fi; \
	N=$$(env -u MINICLOUD_TEST_DATABASE_URL go test -list '$(OUTAGE_TESTS)' $(INTEGRATION_PACKAGE) | grep -c '^Test' || true); \
	if [ "$$N" != "$(OUTAGE_TEST_COUNT)" ]; then echo "FALSE-GREEN GUARD: outage pattern lists $$N tests, expected $(OUTAGE_TEST_COUNT)" >&2; exit 1; fi; \
	MINICLOUD_TEST_DATABASE_URL="$$URL" MINICLOUD_ALLOW_CONTAINER_RESTART=1 MINICLOUD_CONFIRM_CONTAINER=minicloud-postgres \
		go test -v -race -count=1 -run '$(OUTAGE_TESTS)' $(INTEGRATION_PACKAGE)

clean:
	rm -rf $(BIN_DIR)

# Benchmark harness (ADR-0021). Not part of any test gate. Own database only: the database name
# must equal BENCH_ALLOWED_DB (default minicloud_claude_test) and the host must be 127.0.0.1:5433;
# minicloud_test is always refused. The database must already be migrated (mcbench never migrates).
# Usage: make bench SCENARIO=s1 BENCH_OUT=docs/benchmarks BENCH_ARGS="-policy fifo_pull"
# Close other work first: mcbench aborts above a 1-minute load average of 1.0 (-max-load).
# s6 (flip-flop, ADR-0023 Section 11) needs -node-interval; add -dry-run for a run that is not a result:
#   make bench SCENARIO=s6 BENCH_OUT=<dir outside the repository> BENCH_ARGS="-node-interval 2s"
BENCH_ALLOWED_DB ?= minicloud_claude_test
SCENARIO ?= s1
bench: build
	@if [ ! -f .env ]; then echo ".env file missing" >&2; exit 1; fi
	@URL=$$(grep -E '^MINICLOUD_TEST_DATABASE_URL=' .env | cut -d= -f2-); \
	if [ -z "$$URL" ]; then echo "MINICLOUD_TEST_DATABASE_URL not set in .env" >&2; exit 1; fi; \
	go run ./cmd/mcbench -scenario $(SCENARIO) -db-url "$$URL" -allowed-db $(BENCH_ALLOWED_DB) -bin-dir $(BIN_DIR) $(if $(BENCH_OUT),-out $(BENCH_OUT)) $(BENCH_ARGS)

# C4 (V2-2b) coordinator DB path and Service.mu measurement harness, internal/storage/postgres/
# benchdb_test.go behind the benchdb build tag, so make gate and make test-db never compile it. Measurement
# only, not part of any gate. Database URL: the GATE-1 rule (RESOLVE_DB_URL; minicloud_test refused). It
# first runs one reduced configuration under -race as a correctness check (its numbers are not results),
# then the matrix. Parameters are BENCH_DB_* environment variables (see the file header), for example
#   BENCH_DB_WORKERS=1,4 BENCH_DB_REPS=1 BENCH_DB_JOBS=50 make bench-db
# BENCH_DB_OUT=<dir> records one JSON file per cell and refuses a 1-minute load average >= 1.0.
BENCH_DB_RUN := ^TestBenchDB$$
BENCH_DB_RACE_ENV := BENCH_DB_WORKERS=4 BENCH_DB_REPS=1 BENCH_DB_JOBS=50 BENCH_DB_QUEUES=backlog BENCH_DB_OUT=

bench-db: go-version
	@set -e; \
	URL=$$($(RESOLVE_DB_URL)); \
	MINICLOUD_TEST_DATABASE_URL="$$URL" $(BENCH_DB_RACE_ENV) \
		go test -race -tags benchdb -count=1 -run '$(BENCH_DB_RUN)' -v ./internal/storage/postgres/; \
	MINICLOUD_TEST_DATABASE_URL="$$URL" BENCH_DB_COMMIT=$$(git rev-parse --short HEAD) \
		BENCH_DB_DIRTY=$$(if [ -z "$$(git status --porcelain)" ]; then echo false; else echo true; fi) \
		go test -tags benchdb -count=1 -timeout 0 -run '$(BENCH_DB_RUN)' -v ./internal/storage/postgres/

# Prints one variable (make -s print-VAR); scripts/check-db-coverage.sh reads the database targets with it.
print-%:
	@printf '%s\n' '$($*)'

# Reproducible release build and verification (ADR-0028 Section 7, V3-5e).
# Usage:
#   make release TAG=vX.Y.Z
#   make verify-release TAG=vX.Y.Z
DIST_DIR ?= $(abspath $(CURDIR)/..)/dist
TAG ?=

release: go-version
	@set -eu; \
	if [ -z "$(TAG)" ]; then echo "ERROR: TAG is required (usage: make release TAG=vX.Y.Z)" >&2; exit 1; fi; \
	if [ -n "$$(git status --porcelain)" ]; then echo "ERROR: working tree is dirty; commit or stash changes first" >&2; exit 1; fi; \
	if ! git rev-parse -q --verify "refs/tags/$(TAG)" >/dev/null; then echo "ERROR: git tag '$(TAG)' does not exist" >&2; exit 1; fi; \
	TAG_COMMIT=$$(git rev-parse "$(TAG)^{commit}"); \
	HEAD_COMMIT=$$(git rev-parse HEAD); \
	if [ "$$HEAD_COMMIT" != "$$TAG_COMMIT" ]; then echo "ERROR: HEAD ($$HEAD_COMMIT) does not match tag $(TAG) ($$TAG_COMMIT)" >&2; exit 1; fi; \
	STAGE="$(DIST_DIR)/minicloud-$(TAG)-linux-amd64"; \
	TARBALL="minicloud-$(TAG)-linux-amd64.tar.gz"; \
	SOURCE_DATE_EPOCH=$$(git log -1 --format=%ct "$$TAG_COMMIT"); \
	rm -rf "$$STAGE"; \
	mkdir -p "$$STAGE"; \
	for bin in coordinator worker mc migrate; do \
		CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
			-ldflags "-s -w -X github.com/BlaZe08-Dev/MiniCloud/internal/version.Version=$(TAG)" \
			-o "$$STAGE/$$bin" "./cmd/$$bin"; \
	done; \
	MOD_VER=$$(go version -m "$$STAGE/coordinator" | awk '$$1 == "mod" { print $$3; exit }'); \
	if [ "$$MOD_VER" != "$(TAG)" ]; then \
		rm -rf "$$STAGE"; \
		echo "ERROR: tag '$(TAG)' is not reproducible: go build stamped module version '$$MOD_VER' instead of '$(TAG)' (go.mod module path has no /vN suffix, so v2+ or non-semver tags fall back to a pseudo-version that differs between full and --depth 1 clones)" >&2; \
		exit 1; \
	fi; \
	cp README.md "$$STAGE/"; \
	tar --sort=name --owner=0 --group=0 --numeric-owner --mode='u+rwX,go+rX,go-w' \
		--mtime="@$$SOURCE_DATE_EPOCH" -C "$(DIST_DIR)" -cf - "minicloud-$(TAG)-linux-amd64" \
		| gzip -n > "$(DIST_DIR)/$$TARBALL"; \
	(cd "$(DIST_DIR)" && sha256sum "$$TARBALL" > SHA256SUMS.txt); \
	echo "Release built in $(DIST_DIR): $$TARBALL"; \
	cat "$(DIST_DIR)/SHA256SUMS.txt"

verify-release: go-version
	@set -eu; \
	if [ -z "$(TAG)" ]; then echo "ERROR: TAG is required (usage: make verify-release TAG=vX.Y.Z)" >&2; exit 1; fi; \
	if ! git rev-parse -q --verify "refs/tags/$(TAG)" >/dev/null; then echo "ERROR: git tag '$(TAG)' does not exist" >&2; exit 1; fi; \
	TMP1=$$(mktemp -d /tmp/mc-verify-a.XXXXXX); \
	TMP2=$$(mktemp -d /tmp/mc-verify-longer-b.XXXXXX); \
	TMP_CUR=$$(mktemp -d /tmp/mc-verify-cur.XXXXXX); \
	trap 'rm -rf "$$TMP1" "$$TMP2" "$$TMP_CUR"' EXIT; \
	trap 'rm -rf "$$TMP1" "$$TMP2" "$$TMP_CUR"; exit 130' INT TERM HUP; \
	git clone --branch "$(TAG)" --depth 1 "file://$(CURDIR)" "$$TMP1/src" >/dev/null 2>&1; \
	git clone --branch "$(TAG)" --depth 1 "file://$(CURDIR)" "$$TMP2/src" >/dev/null 2>&1; \
	$(MAKE) -C "$$TMP1/src" release TAG="$(TAG)" DIST_DIR="$$TMP1/dist"; \
	$(MAKE) -C "$$TMP2/src" release TAG="$(TAG)" DIST_DIR="$$TMP2/dist"; \
	for bin in coordinator worker mc migrate; do \
		cmp "$$TMP1/dist/minicloud-$(TAG)-linux-amd64/$$bin" "$$TMP2/dist/minicloud-$(TAG)-linux-amd64/$$bin"; \
		echo "cmp OK: $$bin"; \
	done; \
	cmp "$$TMP1/dist/minicloud-$(TAG)-linux-amd64.tar.gz" "$$TMP2/dist/minicloud-$(TAG)-linux-amd64.tar.gz"; \
	echo "cmp OK: minicloud-$(TAG)-linux-amd64.tar.gz"; \
	diff -u "$$TMP1/dist/SHA256SUMS.txt" "$$TMP2/dist/SHA256SUMS.txt"; \
	TAG_COMMIT=$$(git rev-parse "$(TAG)^{commit}"); \
	HEAD_COMMIT=$$(git rev-parse HEAD); \
	if [ "$$HEAD_COMMIT" = "$$TAG_COMMIT" ] && [ -z "$$(git status --porcelain)" ]; then \
		$(MAKE) -C "$(CURDIR)" release TAG="$(TAG)" DIST_DIR="$$TMP_CUR/dist"; \
		for bin in coordinator worker mc migrate; do \
			cmp "$$TMP_CUR/dist/minicloud-$(TAG)-linux-amd64/$$bin" "$$TMP1/dist/minicloud-$(TAG)-linux-amd64/$$bin"; \
			echo "cmp current tree OK: $$bin"; \
		done; \
		cmp "$$TMP_CUR/dist/minicloud-$(TAG)-linux-amd64.tar.gz" "$$TMP1/dist/minicloud-$(TAG)-linux-amd64.tar.gz"; \
		echo "cmp current tree OK: minicloud-$(TAG)-linux-amd64.tar.gz"; \
		diff -u "$$TMP_CUR/dist/SHA256SUMS.txt" "$$TMP1/dist/SHA256SUMS.txt"; \
	fi; \
	if [ -f "$(DIST_DIR)/SHA256SUMS.txt" ]; then \
		diff -u "$(DIST_DIR)/SHA256SUMS.txt" "$$TMP1/dist/SHA256SUMS.txt"; \
		if [ -f "$(DIST_DIR)/minicloud-$(TAG)-linux-amd64.tar.gz" ]; then \
			cmp "$(DIST_DIR)/minicloud-$(TAG)-linux-amd64.tar.gz" "$$TMP1/dist/minicloud-$(TAG)-linux-amd64.tar.gz"; \
			echo "cmp $(DIST_DIR) OK: minicloud-$(TAG)-linux-amd64.tar.gz"; \
		fi; \
		if [ -d "$(DIST_DIR)/minicloud-$(TAG)-linux-amd64" ]; then \
			for bin in coordinator worker mc migrate; do \
				cmp "$(DIST_DIR)/minicloud-$(TAG)-linux-amd64/$$bin" "$$TMP1/dist/minicloud-$(TAG)-linux-amd64/$$bin"; \
				echo "cmp $(DIST_DIR) OK: $$bin"; \
			done; \
		fi; \
	fi; \
	echo "verify-release PASSED for $(TAG)"
