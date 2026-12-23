# MiniCloud Release Checklist

This checklist documents the procedure for producing official MiniCloud releases. These release steps are labelled **[Decided]** by the `v1.1.0` release (2026-11-20), formalizing the procedure, build flags, and packaging conventions from verified release facts.

> **Ownership rule:** Only the repository owner executes tags and GitHub releases (Steps 3 and 5). Agents and the orchestrator never tag a commit or publish a release.

---

### Step 1 [Decided]: Preconditions

1. **Environment preparation and branch state:**
   - Close the browser and IDE first to eliminate background CPU load and memory contention.
   - Working tree must be completely clean on `main`:
     ```bash
     git checkout main
     git pull --ff-only origin main
     test -z "$(git status -s)" || { echo "ERROR: working tree not clean"; exit 1; }
     ```
2. **Execute quality gates on `main`:**
   - Execute the gate commands in order:
     ```bash
     make gate    # scripts/gate.sh: Go version (go1.27.4, ADR-0009), gofmt -l, go vet, go build, make test-docs,
                  # go test -v -race -count=1 ./... with MINICLOUD_TEST_DATABASE_URL unset, then scripts/check-db-coverage.sh;
                  # must end with "GATE PASSED" (log: .gate.log)
     # The guard refuses the shared minicloud_test that ~/MiniCloud/.env points at: export an idle agent's `.env`
     # (~/MiniCloud-claude/.env for minicloud_claude_test, or ~/MiniCloud-gemini/.env for minicloud_gemini_test).
     ( export MINICLOUD_TEST_DATABASE_URL="$(grep -E '^MINICLOUD_TEST_DATABASE_URL=' ~/MiniCloud-claude/.env | cut -d= -f2-)"
       make test-db && make test-security &&
       make test-compat COMPAT_TAG=v1.4.0 &&                      # schema 11 -> 17 since v1.4.0 (item 3 below)
       make test-mixed-fleet &&                                   # v1.4.0 and new workers together; takes the heavy lock itself
       uptime && make test-stress && uptime )                     # about 10 minutes; start with every agent idle and load below 1.0
                                                                  # the subshell keeps the export out of later commands
     make test-docker                                             # container tests as mcworker; takes the heavy lock itself
     make test-outage CONFIRM=minicloud-postgres                  # run last with every agent idle
     ```
   - Never put `make test-docker` or `make test-mixed-fleet` inside `flock ~/.minicloud-heavy.lock`: they take that lock themselves and would wait forever.
   - A `SKIP` line is not a pass: `make test-compat` and `make test-mixed-fleet` skip, with exit code 0, when `MINICLOUD_TEST_DATABASE_URL` is unset.
   - `make gate` prints the top-level `PASS`/`SKIP`/`FAIL` counts; for the database targets, count top-level lines starting with `--- PASS`, `--- SKIP`, and `--- FAIL`.
3. **Run schema compatibility check (when the schema version increased):**
   - For a release whose schema version is higher than the latest released tag's, run `make test-compat COMPAT_TAG=<latest release>` (in the same subshell with an idle agent's `MINICLOUD_TEST_DATABASE_URL`) and record the result.
   - The check runs without authentication. **`v1.4.0` has no authentication and no TLS, and ignores `MINICLOUD_AUTH_MODE=on`:** started with today's settings it serves plain HTTP to anyone who reaches the port (checked on loopback, `docs/runs/2026-12-23-v3-gate-g1.md`). Before a rollback to `v1.4.0`, set `MINICLOUD_HTTP_ADDR=127.0.0.1:8080`; remote workers and clients then stay disconnected until the upgrade is repeated. Say this in the release notes.
4. **Run the restore drill (when the release adds a migration, and at least every 3 months):**
   - Follow `docs/runbooks/restore.md` Part A with a real dump and record it in `docs/runs/<date>-restore-drill.md` (ADR-0028 Section 4.5).
   - A recorded drill counts for the release if no migration was added after it and it is less than 3 months old. For `v1.5.0`, `docs/runs/2026-12-23-restore-drill.md` (schema 17) counts as long as no migration after `000017` is merged.
5. **Upgrade both laptops to the release commit and do the short check (owner):**
   - Take a backup first (`docs/runbooks/backup.md` Part 5). Coordinator and local worker: `docs/runbooks/coordinator.md` Section 6. Remote worker: `docs/runbooks/remote-worker.md` Part 3 (drain, replace, undrain).
   - Short check: one job succeeds on each machine; turn Wi-Fi on the second machine off and on once, and its worker is `HEALTHY` again; the coordinator log has no `connection closed by the per-address limits` line for that machine's address.
   - Record the commit and the result in `docs/runs/`.

---

### Step 2 [Decided]: Version verification

1. Check compiled version in `internal/version/version.go`:
   - `internal/version.Version` must match the release tag (e.g. `v1.5.0`).
   - If overriding via build flags, pass `-ldflags "-X github.com/BlaZe08-Dev/MiniCloud/internal/version.Version=<tag>"`.

---

### Step 3 [Decided]: Tag locally, then build release binaries and archive

1. **Create the annotated tag locally on `main` (do not push yet):**
   Go stamps the module version into each binary from git (`vX.Y.Z` when the tag exists on `HEAD`, or a pseudo-version when it does not). Tagging locally before `go build` ensures the binaries carry the release version and any normal clone reproduces the exact checksum, while nothing is published yet. If anything fails in Step 3 or Step 4, delete the local tag with `git tag -d "${RELEASE_TAG}"` before fixing.
   ```bash
   RELEASE_TAG="v1.5.0"
   git tag -a "${RELEASE_TAG}" -m "MiniCloud ${RELEASE_TAG}: minor release"
   ```
2. **Build and package with `make release` (outside the repository):**
   `make release TAG="${RELEASE_TAG}"` runs the checklist's build (`-trimpath`, `CGO_ENABLED=0 GOOS=linux GOARCH=amd64`, `-ldflags "-s -w -X github.com/BlaZe08-Dev/MiniCloud/internal/version.Version=${RELEASE_TAG}"`) and deterministic tarball steps (`SOURCE_DATE_EPOCH` from the tag commit time, sorted entries, owner/group `0`, `gzip -n`, `SHA256SUMS.txt`) into `DIST_DIR` outside the repository (default `../dist`). It refuses a dirty working tree, a missing tag, or `HEAD` not matching the tag.
   ```bash
   make release TAG="${RELEASE_TAG}" DIST_DIR=/tmp/minicloud-dist
   ```
   *(The `-X` flag uses the `BlaZe08-Dev/MiniCloud` module path since MOD-PATH; the old `.../Minicloud` path silently does nothing. Binary sizes are not comparable with `v1.1.0`, which was built with `go1.22.2`. Requires GNU tar 1.28 or later for `--sort`.)*

---

### Step 4 [Decided]: Verify archive and binaries

1. **Verify reproducibility across two checkouts:**
   ```bash
   make verify-release TAG="${RELEASE_TAG}" DIST_DIR=/tmp/minicloud-dist
   ```
   This clones the tag into two different temporary paths, runs `make release` in each, checks `cmp` on all four binaries and on the tarball plus `SHA256SUMS.txt`, and compares them against the current tree and `/tmp/minicloud-dist`.
2. **Verify checksum integrity:**
   ```bash
   (cd /tmp/minicloud-dist && sha256sum -c SHA256SUMS.txt)
   ```
3. **Inspect archive contents:**
   - Ensure the tarball unpacks into `minicloud-${RELEASE_TAG}-linux-amd64/` holding `README.md` and the four binaries (`coordinator`, `worker`, `mc`, `migrate`).
4. **Verify binary behavior:**
   - Binaries under `cmd/` do not provide a `-version` or `--version` flag. `go version -m <binary>` prints the Go version (must be `go1.27.4`) and the release version on the `mod` line (for example `mod	github.com/BlaZe08-Dev/MiniCloud	v1.5.0`), because the annotated tag was created locally on `HEAD` in Step 3; with `-trimpath` it does not record `-ldflags`. Only `worker` links `internal/version`: `strings worker | grep -cx "${RELEASE_TAG}"` must print `1`. `coordinator`, `mc` and `migrate` carry no version string.
   - If any check fails, delete the local tag before fixing (`git tag -d "${RELEASE_TAG}"`); nothing has been pushed yet.
   - `mc help` or `mc --help` prints usage.
   - To verify worker runtime version reporting, register a test worker and check the `version` attribute in `GET /v1/workers`.

---

### Step 5 [Decided]: Push tag and GitHub release

1. **Push the verified annotated tag to `origin`:**
   ```bash
   git push origin "${RELEASE_TAG}"
   ```
2. **Prepare release notes outside the repository:**
   - Copy `docs/release/${RELEASE_TAG}-notes.md` to a temporary file outside the repository (e.g. `/tmp/release-notes-${RELEASE_TAG}.md`).
   - Append the final gate results from the owner's verification run to that temporary file.
   - Do not put gate numbers in the committed notes.
3. **Publish GitHub release:**
   ```bash
   gh release create "${RELEASE_TAG}" \
     --verify-tag \
     "/tmp/minicloud-dist/minicloud-${RELEASE_TAG}-linux-amd64.tar.gz" \
     /tmp/minicloud-dist/SHA256SUMS.txt \
     --title "MiniCloud ${RELEASE_TAG}" \
     --notes-file "/tmp/release-notes-${RELEASE_TAG}.md"
   ```
   *(Fact verified from v1.0.0: Release body begins with `MiniCloud <tag>: ...` and summarizes final gate verification counts).*
4. **Optional post-publish verification (when run outside the repository):**
   - Download the published files with `gh release download "${RELEASE_TAG}" -R BlaZe08-Dev/MiniCloud` (the `-R` flag is required outside the repository) and run `sha256sum -c SHA256SUMS.txt`.

---

### Step 6 [Decided]: Post-release updates

1. Update `docs/PROJECT_STATE.md`:
   - Record tag, commit hash, and final gate counts.
2. Update `README.md`:
   - Update current release badges, version statements, and download links.
3. Update the Project context (orchestrator):
   - Update project context and release state across documentation.
