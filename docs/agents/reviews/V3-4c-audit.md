# Review V3-4c

Commit reviewed: `6880373` (`agent/gemini/V3-4c`; `origin/main` at `415e83c` merged, already up to date). Auditor: Claude Code. Date: 2026-12-17.

Verdict: **CHANGES REQUIRED**. 2 major, 7 minor. Both majors are in Step 6 (firewall) of `docs/runbooks/remote-worker.md`, and both are text-only fixes. The static build, the `docs/configuration.md` change and every MiniCloud command in the runbook work.

**For the owner, before 2026-12-18:** until the runbook is fixed, use these commands in place of the Step 6 block:

```bash
sudo ufw status verbose          # write down whether it says inactive
sudo ufw default deny incoming
sudo ufw allow from <m2-ip> to any port 8443 proto tcp
sudo ufw allow from <m2-ip> to any port 22 proto tcp    # needed by the scp in Step 11
sudo ufw enable
```

Full undo, if ufw was inactive before: `sudo ufw delete allow from <m2-ip> to any port 8443 proto tcp`, the same with port 22, then `sudo ufw disable`.

## How it was run

- Machine 1, Steps 3 to 5, 7 to 9, 14 and 16, and the machine 1 parts of upgrade and uninstall: real binaries, commands copied from the runbook, temporary `HOME`, database `minicloud_claude_test`. `<m1-ip>` was a Docker bridge address of this machine (`172.18.0.1`), which is not loopback and not on the Wi-Fi.
- The test database was first loaded with a copy of the owner's `minicloud` database (read with `pg_dump`, not changed), because that is what Step 5 will migrate tomorrow. It is at migration 7, with no workers and no jobs.
- Machine 2: the static worker ran on this machine in a private mount namespace with its own `/etc/hosts`. The real `/etc/hosts` was not touched.
- Firewall: the real `ufw` ran in a private network namespace, with a second namespace as machine 2. The real firewall was not touched.

## Handoff claims re-run

| Claim | Result | Match |
|---|---|---|
| `make build-worker-static` gives a static, stamped binary | `statically linked`; `ldd`: `not a dynamic executable`; `CGO_ENABLED=0`; version `v1.4.0-381-g6880373` | yes |
| Nothing the worker needs is lost without cgo | `os/user` and `plugin` are in neither build; only `runtime/cgo` goes away. `mc-coord` resolves (below) | yes |
| CA, server certificate, `/readyz`, `401` without a token | as printed in the runbook | yes |
| Enroll, approve, `HEALTHY`, job `SUCCEEDED` | yes, apart from the approval prompt (F-5) | partly |
| Drain, restart, undrain, revoke | as printed; the worker stays `DRAINING` across the restart and exits 0 on SIGINT | yes |
| AM-4 applied | several `--host` values, bind advice and link are all present and match ADR-0027 Sections 3.2, 3.3 and 13 | yes |
| `make gate` | see Gates | yes |

Resolver evidence (**executed**), static binary with `GODEBUG=netdns=2`:

```
go package net: confVal.netCgo = false  netGo = false
go package net: using the Go DNS resolver
go package net: hostLookupOrder(mc-coord) = files,dns
enrolled node 0e9c90a1-cc90-4df4-87e9-ab92d9832ff8 (pending until approved: mc admin node approve 0e9c90a1-cc90-4df4-87e9-ab92d9832ff8)
```

Control, same binary without the hosts line: `dial tcp: lookup mc-coord on 127.0.0.53:53: server misbehaving`, exit 1.

Migration of the copied owner database (**executed**): `Successfully applied 9 migration(s).`

## Findings

### F-1 (major): Step 6 blocks the SSH that Step 11 needs

Location: `docs/runbooks/remote-worker.md` Steps 6 and 11. Evidence: **executed**.

Step 6 denies all incoming traffic, allows only port 8443, and enables `ufw`. Step 11 then runs `scp` on machine 2 against machine 1, which needs port 22 on machine 1. On the owner's machine 1 `ufw` is off today (`ENABLED=no`) and sshd listens on `0.0.0.0:22`, so following the steps stops the setup at Step 11. It also cuts any other SSH access over the LAN. The runbook has a general sentence about SSH "if you use it", but gives no command and does not say its own Step 11 uses it.

```
### Step 6 as written
Firewall is active and enabled on system startup
[ 1] 8443/tcp                   ALLOW IN    10.9.0.2
  from 10.9.0.2 port 22: blocked
  from 10.9.0.2 port 8443: open
### with the SSH rule
  from 10.9.0.2 port 22: open
  from 10.9.0.2 port 8443: open
  from 10.9.0.3 port 22: blocked
  from 10.9.0.3 port 8443: blocked
```

Fix: add `sudo ufw allow from <m2-ip> to any port 22 proto tcp` before `ufw enable`, with a note to add a rule for any other device that uses SSH. A USB stick avoids the need for port 22.

### F-2 (major): the undo does not undo

Location: Step 6 "To undo this rule later", and Part 4 item 5. Evidence: **executed**.

The undo deletes one rule. If `ufw` was inactive before, it stays active, stays enabled at boot, and denies everything incoming, SSH included:

```
### runbook undo
Rule deleted
Status: active
Default: deny (incoming), allow (outgoing), deny (routed)
  from 10.9.0.2 port 22: blocked
  from 10.9.0.2 port 8443: blocked
### ufw disable
Firewall stopped and disabled on system startup
  from 10.9.0.2 port 22: open
```

Fix: have Step 6 record the starting state. If it was inactive, the undo ends with `sudo ufw disable`; if it was active, restore the old default policy. Deleting by rule text (`sudo ufw delete allow from ...`) is safer than by number, because numbers shift after each delete.

### F-3 (minor): saving the tokens has no command, and the obvious way fails or leaks

Location: Steps 5 and 9. Evidence: **executed** (mode), **inferred** (history, race).

The owner must save `mct_...` and `mce_...` by hand. With this machine's umask (`0002`) a normal save gives mode 0664 and `mc` refuses it: `admin.tok has mode 0664; it must not be readable or writable by group or others (use 0600)`. Typing the token in an `echo` puts it in the shell history. Creating `/tmp/enroll.tok` first and running `chmod` after leaves it readable by other accounts for a moment. Both commands print only the token on stdout, so a redirect is enough:

```bash
(umask 077; set -C; ./bin/coordinator admin bootstrap --name owner > "$HOME/.config/minicloud-tls/admin.tok")
(umask 077; ./bin/mc admin enroll-token create --expires 1h > "$HOME/.config/minicloud-tls/enroll.tok")
```

`set -C` keeps a refused second bootstrap from emptying a good token file. The Step 11 `scp` path changes to match.

### F-4 (minor): database preconditions are missing, and the password goes into shell history

Location: Step 3. Evidence: **confirmed by code reading** of the runbook.

No step says PostgreSQL must be running (`make db-up` from `~/MiniCloud`), or where `<user>:<password>` comes from. Typing the URL stores the password in the history file. `~/MiniCloud/.env` is the documented place for it, so load it from there:

```bash
export MINICLOUD_DATABASE_URL="$(grep -E '^MINICLOUD_DATABASE_URL=' .env | cut -d= -f2-)"
```

### F-5 (minor): approval asks a question the runbook does not show

Location: Step 14. Evidence: **executed**.

With `--fingerprint` but not `--yes`, the command prints the node and fingerprint, then `Approve? [y/N]`. The expected output shows only `node approved: ...`. Pressing Enter gives `Error: not approved`, exit 1. Fix: show the prompt and say to type `y`. Do not add `--yes`.

### F-6 (minor): after an address change, `mc` on machine 1 stops working

Location: Part 5, first row. Evidence: **executed**.

The row says no certificate reissue is needed. That holds for machine 2, but the runbook has machine 1 use the IP address, and the new one is not in the certificate:

```
Error querying workers: Get "https://172.17.0.1:8443/v1/workers": tls: failed to verify certificate: x509: certificate is valid for 172.18.0.1, 127.0.0.1, not 172.17.0.1
```

By name the same certificate worked. Fix: the row should say to add `<m1-ip> mc-coord` to machine 1's hosts file and use `https://mc-coord:8443` for `mc`, or to reissue with `--force`. ADR-0027 Section 3.3 has the same gap for `mc` on machine 1; the orchestrator may want a note there.

### F-7 (minor): Step 13 reports OK when machine 1 is not reachable at all

Location: Step 13. Evidence: **executed**: the command prints `OK: 5433 refused/unreachable` for an address with no host.

ADR-0027 Section 9.2 T0 asks for a positive control. Nothing before enrollment tests the link either. Fix: first run `curl -s --cacert "$HOME/minicloud/ca.crt" https://mc-coord:8443/readyz` on machine 2 and expect `{"status":"ready"}`. This also finds firewall, hosts-file and clock problems before the one-time token is used. `curl` may need installing on Mint.

### F-8 (minor): later machine 1 commands depend on an earlier terminal

Location: Steps 9, 14 and 16, Parts 3 and 4. Evidence: **executed**.

Every `mc` command needs the three exports from Step 7. An upgrade or uninstall weeks later starts in a new terminal and fails with `dial tcp 127.0.0.1:8080: connect: connection refused`. The certificate row in Part 5 likewise needs the Step 3 exports, and restarting the worker needs those of Step 15. Fix: one line at the start of each part naming the exports, or a small env file without secrets.

### F-9 (minor): smaller gaps

- `make build` overwrites `bin/worker` with the dynamic build (**executed**). Say to run `make build-worker-static` last, right before the copy. Part 3 also copies a new binary without the SHA-256 comparison that Step 11 has.
- Part 5, node certificate: "approve if needed" should be "approve". A re-enrolled credential always starts `pending` (**executed**; ADR-0025 Section 6.2).
- ADR-0027 Section 4.3 items 5 and 6 are missing: revoke a lost or stolen machine 2, and never clone its disk after first start.

## ADR conformance

- Bind address is the LAN IP, not `0.0.0.0`: yes. `off` on a non-loopback address is refused at start (**executed**).
- PostgreSQL is not exposed: no step changes its `127.0.0.1` binding, and port 5433 was refused on the non-loopback address (**executed**).
- Files for machine 2 are limited to the binary, `ca.crt` and the enrollment token: yes. No systemd unit: correct, that is V3-4e.
- Static target does not change `make build`: yes.

## Attacks attempted that did NOT find issues

- Migrating a copy of the real database from migration 7: works.
- Repeating `ca issue-server` or `admin bootstrap`: both refuse and replace nothing.
- The firewall rule against a third address on the same network: blocked. Machine 1 can still reach its own address with `ufw` on, so local `mc` keeps working.
- PostgreSQL for local agents with `ufw` on: it uses loopback, which `ufw` allows (**inferred**; the namespace test covered only machine 1's own address).
- Re-keying with a node-bound token and `--force`: works, and the worker waits for approval.
- The uninstall `sed`: removes only the `mc-coord` line.

## Not tested

- Anything on the real machine 2, the router, the real `ufw`, `scp` between two machines, or Wi-Fi.
- Tailscale is active on machine 1. Whether SSH over Tailscale survives `ufw enable` was not tested.
- `make test-db`: not run, because the slice changes no Go code.

## Gates

`flock ~/.minicloud-heavy.lock make gate`, run on `6880373` before this review was added (**executed**):

```
ok:     go version go1.27.4
./scripts/gate.sh
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 812 database skips, each in exactly one target
PASS 1047 SKIP 259 FAIL 0
-- tail of .gate.log
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	2.003s
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 812 database skips, each in exactly one target
GATE PASSED (259 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

`make test-docs` was run again last, after the report; its result is in `reports/claude/V3-4c-audit.md`.

Tests added: none.
