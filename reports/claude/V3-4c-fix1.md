Task: V3-4c-fix1
Branch: agent/claude/V3-4c-fix1
Work tip (last commit before this report): fe61941
Date: 2026-12-17

# Handoff V3-4c-fix1

All nine findings of `docs/agents/reviews/V3-4c-audit.md` are fixed in `docs/runbooks/remote-worker.md` and `Makefile`.

**Before the owner starts:** `~/MiniCloud` must have this branch merged, because `main` has neither the runbook nor `make build-worker-static` yet.

## What changed

| Finding | Fix |
|---|---|
| F-1 | Step 6 allows ports 22 and 8443 from machine 2 only, then enables `ufw` last, then shows `sudo ufw status numbered` |
| F-2 | Step 6a saves the state found before. The undo deletes both rules; `sudo ufw disable` is a separate block, only for a firewall that was off |
| F-3 | Both tokens go straight to `0600` files; `set -C` protects an existing admin token |
| F-4 | Database check in "Before you start"; the URL is read from `~/MiniCloud/.env`, never typed |
| F-5 | The `[y/N]` question is shown |
| F-6 | The address-change row covers `mc` on machine 1; new row for machine 2's address |
| F-7 | Step 13 checks that 8443 answers before it reads anything into 5433 being refused |
| F-8 | `coordinator.env`, `mc.env` and `worker.env` (no secrets), with a note on when to load each |
| F-9 | The static build writes `bin/worker-static`; the upgrade compares SHA-256; re-enrollment always needs approval; lost-machine row and no-clone rule added |

Also new: "Before you start" checklist, terminal names T1 to T3, real values with a placeholder table.

## Points for the orchestrator

- **`make db-up` would recreate the Postgres container today** (`docker compose --dry-run`: `Container minicloud-postgres Recreate`). The data is in the `minicloud_pgdata` volume, but every connection would drop. The checklist therefore runs it only if the container is not healthy. `make db-up` was not run. The cause was not investigated further than a differing compose config hash.
- ADR-0027 Section 3.3 says an address change needs "no reissue". That is true for the worker, but not for `mc` on machine 1 when it uses the IP address. The ADR is not owned by this task and was not changed.
- `docs/configuration.md` still says to replace `bin/worker` in its upgrade steps. That is correct for a worker on machine 1; the remote runbook has its own steps.

## Gates (executed)

`flock ~/.minicloud-heavy.lock make gate` on `fe61941`:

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

`make test-docs` was run last, with this report present: passed. `make test-db` was not run (no Go code changed).

## Rehearsal (executed)

Commands were extracted by a script from the runbook text and run unedited, except for `<node_id>`, `<fp>` and `<job_id>`, and the variations Part 5 describes (`--node`, `--force`, the new address).

- Two network namespaces on machine 1 stood in for the two machines, with `192.168.1.25` and `192.168.1.14`. `192.168.1.99` is a third device. Each had its own `/etc/hosts`; the real `ufw` program worked on a private copy of its configuration. The real firewall and hosts file were not touched.
- The database was `minicloud_claude_test`, loaded with a copy of the owner's `minicloud` (migration 7).
- **Stand-ins:** `sudo` ran the command directly. `scp` was a local copy that first required port 22 to be reachable. A plain listener stood in for sshd.
- **Two non-zero exits, both from the setup:** `docker ps` has no Docker socket there (it passes on the real machine, below), and `sed -i` cannot write to `/etc` there. The same `sed` expression removed only the `mc-coord` line from a copy.
- After the address change, a job finished after 14 s with the worker not restarted.

Read-only commands on the real machine 1:

```
minicloud-postgres Up 28 minutes (healthy)
System clock synchronized: yes
              NTP service: active
wlo1             UP             192.168.1.25/24 
3 packets transmitted, 3 received, 0% packet loss, time 2004ms
```

**Not tested:** the real machine 2, the router, the real firewall, real `scp` and `sudo` prompts, Wi-Fi, and whether SSH over Tailscale survives `ufw enable`.

## Security review

- Tokens never appear on screen or in a command line (executed: no raw token in the rehearsal output). No secret is in the three settings files.
- Port 22 stays open to machine 2 after setup, because the upgrade uses it. Anyone with machine 2 can try to log in to machine 1 by SSH; the lost-machine row removes both rules.
- Findings: none new.

Tests added: none (text and one Makefile output name).

## Rehearsal output

`$S` replaces the temporary directory. Tokens were redacted before writing.

```text

##### [m1] ## Before you start (block 1)
$ docker ps --filter name=minicloud-postgres --format '{{.Names}} {{.Status}}'
failed to connect to the docker API at unix:///var/run/docker.sock; check if the path is correct and if the daemon is running: dial unix /var/run/docker.sock: connect: no such file or directory
[exit 1]

##### [m1] ### Step 3 (block 1)
$ mkdir -p -m 0700 "$HOME/.config/minicloud-tls"
$
$ cat > "$HOME/.config/minicloud-tls/coordinator.env" <<'END'
$ export MINICLOUD_STORAGE_DRIVER=postgres
$ export MINICLOUD_DATABASE_URL="$(grep -E '^MINICLOUD_DATABASE_URL=' "$HOME/MiniCloud/.env" | cut -d= -f2-)"
$ export MINICLOUD_AUTH_MODE=on
$ export MINICLOUD_HTTP_ADDR="192.168.1.25:8443"
$ export MINICLOUD_TLS_CLIENT_CA_FILE="$HOME/.config/minicloud-tls/ca.crt"
$ export MINICLOUD_CA_KEY_FILE="$HOME/.config/minicloud-tls/ca.key"
$ export MINICLOUD_TLS_CERT_FILE="$HOME/.config/minicloud-tls/server.crt"
$ export MINICLOUD_TLS_KEY_FILE="$HOME/.config/minicloud-tls/server.key"
$ END
$
$ cat > "$HOME/.config/minicloud-tls/mc.env" <<'END'
$ export MINICLOUD_COORDINATOR_URL="https://192.168.1.25:8443"
$ export MINICLOUD_CA_FILE="$HOME/.config/minicloud-tls/ca.crt"
$ export MINICLOUD_TOKEN_FILE="$HOME/.config/minicloud-tls/admin.tok"
$ END
[exit 0]

##### [m1] ### Step 3 (block 2)
$ cd ~/MiniCloud
$ . "$HOME/.config/minicloud-tls/coordinator.env"
$ [ -n "$MINICLOUD_DATABASE_URL" ] && echo "database URL loaded"
database URL loaded
[exit 0]
700 $S/m1/.config/minicloud-tls
664 $S/m1/.config/minicloud-tls/coordinator.env
664 $S/m1/.config/minicloud-tls/mc.env

##### [m1] ### Step 4 (block 1)
$ make build
$ ./bin/coordinator ca init
$ ./bin/coordinator ca issue-server --host 192.168.1.25 --host mc-coord --host 127.0.0.1
go build -ldflags "-X github.com/BlaZe08-Dev/MiniCloud/internal/version.Version=v1.4.0-384-gb19da47-dirty" -o bin/coordinator ./cmd/coordinator
go build -ldflags "-X github.com/BlaZe08-Dev/MiniCloud/internal/version.Version=v1.4.0-384-gb19da47-dirty" -o bin/worker ./cmd/worker
go build -ldflags "-X github.com/BlaZe08-Dev/MiniCloud/internal/version.Version=v1.4.0-384-gb19da47-dirty" -o bin/mc ./cmd/mc
go build -ldflags "-X github.com/BlaZe08-Dev/MiniCloud/internal/version.Version=v1.4.0-384-gb19da47-dirty" -o bin/migrate ./cmd/migrate
Build complete. Executables located in bin/
MiniCloud CA created
  certificate: $S/m1/.config/minicloud-tls/ca.crt
  key:         $S/m1/.config/minicloud-tls/ca.key (mode 0600, keep it on this machine)
  fingerprint: sha256:5a8149afb81473e2426ffbcc244a6815c63d920fd17b401d7badb96016861697
server certificate issued for 192.168.1.25, mc-coord, 127.0.0.1
  certificate: $S/m1/.config/minicloud-tls/server.crt
  key:         $S/m1/.config/minicloud-tls/server.key (mode 0600)
  fingerprint: sha256:7582fc8a30b266a191c5e3531e84f9da596aa431c7f138a7074e55dbf1d6e9a1
[exit 0]

##### [m1] ### Step 5 (block 1)
$ ./bin/migrate
$ (umask 077; set -C; ./bin/coordinator admin bootstrap --name owner > "$HOME/.config/minicloud-tls/admin.tok")
$ stat -c '%a %s %n' "$HOME/.config/minicloud-tls/admin.tok"
Successfully applied 9 migration(s).
600 48 $S/m1/.config/minicloud-tls/admin.tok
[exit 0]
--- again:

##### [m1] ### Step 5 (block 1)
$ ./bin/migrate
$ (umask 077; set -C; ./bin/coordinator admin bootstrap --name owner > "$HOME/.config/minicloud-tls/admin.tok")
$ stat -c '%a %s %n' "$HOME/.config/minicloud-tls/admin.tok"
Database is already up to date. 0 migrations applied.
bash: line 2: $S/m1/.config/minicloud-tls/admin.tok: cannot overwrite existing file
600 48 $S/m1/.config/minicloud-tls/admin.tok
[exit 0]

##### [m1] ### Step 6 (block 1)
$ sudo ufw status verbose | tee "$HOME/.config/minicloud-tls/ufw-before.txt"
$ grep '^DEFAULT_INPUT_POLICY' /etc/default/ufw | tee -a "$HOME/.config/minicloud-tls/ufw-before.txt"
Status: inactive
DEFAULT_INPUT_POLICY="DROP"
[exit 0]
   before:
   from 192.168.1.14 to port 22: open
   from 192.168.1.14 to port 8443: blocked
   from 192.168.1.14 to port 5433: blocked
   from 192.168.1.99 to port 22: open
   from 192.168.1.99 to port 8443: blocked
   from 192.168.1.99 to port 5433: blocked

##### [m1] ### Step 6 (block 2)
$ sudo ufw default deny incoming
$ sudo ufw allow from 192.168.1.14 to any port 22 proto tcp
$ sudo ufw allow from 192.168.1.14 to any port 8443 proto tcp
$ sudo ufw enable
$ sudo ufw status numbered
Default incoming policy changed to 'deny'
(be sure to update your rules accordingly)
Rules updated
Rules updated
Firewall is active and enabled on system startup
Status: active

     To                         Action      From
     --                         ------      ----
[ 1] 22/tcp                     ALLOW IN    192.168.1.14
[ 2] 8443/tcp                   ALLOW IN    192.168.1.14

[exit 0]
   after:
   from 192.168.1.14 to port 22: open
   from 192.168.1.14 to port 8443: open
   from 192.168.1.14 to port 5433: blocked
   from 192.168.1.99 to port 22: blocked
   from 192.168.1.99 to port 8443: blocked
   from 192.168.1.99 to port 5433: blocked

##### [m1] ### Step 7 (block 3)
$ curl -s --cacert "$MINICLOUD_CA_FILE" "$MINICLOUD_COORDINATOR_URL/readyz"
$ curl -s -o /dev/null -w "%{http_code}\n" --cacert "$MINICLOUD_CA_FILE" "$MINICLOUD_COORDINATOR_URL/v1/workers"
$ ./bin/mc workers
{"status":"ready"}
401
Registered Workers (0 total):
WORKER ID   STATUS   AVAILABLE/TOTAL   LAST HEARTBEAT   TASKS
[exit 0]

##### [m1] ### Step 8 (block 1)
$ make build-worker-static
$ file bin/worker-static
$ go version -m bin/worker-static | grep -E 'CGO_ENABLED|GOOS|GOARCH'
$ sha256sum bin/worker-static "$HOME/.config/minicloud-tls/ca.crt"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "-X github.com/BlaZe08-Dev/MiniCloud/internal/version.Version=v1.4.0-384-gb19da47-dirty" -o bin/worker-static ./cmd/worker
Static worker build complete: bin/worker-static
bin/worker-static: ELF 64-bit LSB executable, x86-64, version 1 (SYSV), statically linked, Go BuildID=9Z8Ipt9u6I8viEfoE2qW/Huwr-fixdfcnNMv3qghP/sDwJXpyrEGbYgVQY4sVY/d4TlUB6CvclC23r4XvnH, BuildID[sha1]=c71c031c8ec33e61c02f1276ab6c3ff829cd76d6, with debug_info, not stripped
	build	CGO_ENABLED=0
	build	GOARCH=amd64
	build	GOOS=linux
82e4d7a46c08ff70be5bc0258c3c0e15a7d0c2cee36e1801d6eaadc2a6c20d60  bin/worker-static
11833e1be0e268a35bb738faa39f4faba12bb3ff70a2837f75204561917845f8  $S/m1/.config/minicloud-tls/ca.crt
[exit 0]

##### [m1] ### Step 9 (block 1)
$ (umask 077; ./bin/mc admin enroll-token create --expires 1h > "$HOME/.config/minicloud-tls/enroll.tok")
$ stat -c '%a %s %n' "$HOME/.config/minicloud-tls/enroll.tok"
enrollment token et_8698188d2b43351a89c214db, single use, expires 2026-12-17T23:22:33.061659+05:30; shown once, give it to the node in a 0600 file
600 48 $S/m1/.config/minicloud-tls/enroll.tok
[exit 0]

##### [m2] ### Step 10 (block 1)
$ cat /etc/os-release
$ uname -m
$ ldd --version | head -n 1
$ timedatectl | grep -E 'synchronized|NTP'
$ df -h "$HOME"
$ command -v curl || echo "curl missing: sudo apt install curl"
$ env | grep -i proxy || echo "no proxy env set"
PRETTY_NAME="Zorin OS 18.2"
NAME="Zorin OS"
VERSION_ID="18"
VERSION="18.2"
VERSION_CODENAME=noble
ID=zorin
ID_LIKE="ubuntu debian"
HOME_URL="https://zorin.com/os/"
SUPPORT_URL="https://help.zorin.com/"
BUG_REPORT_URL="https://zorin.com/os/feedback/"
PRIVACY_POLICY_URL="https://zorin.com/legal/privacy/"
UBUNTU_CODENAME=noble
LOGO=zorin-logo
x86_64
ldd (Ubuntu GLIBC 2.39-0ubuntu8.13) 2.39
System has not been booted with systemd as init system (PID 1). Can't operate.
Failed to connect to bus: Host is down
Filesystem      Size  Used Avail Use% Mounted on
/dev/nvme0n1p2  468G   96G  349G  22% /
/usr/bin/curl
no proxy env set
[exit 0]

##### [m2] ### Step 11 (block 1)
$ mkdir -p -m 0700 "$HOME/minicloud"
$ scp neelesh@192.168.1.25:MiniCloud/bin/worker-static "$HOME/minicloud/worker"
$ scp neelesh@192.168.1.25:.config/minicloud-tls/ca.crt "$HOME/minicloud/ca.crt"
$ (umask 077; scp neelesh@192.168.1.25:.config/minicloud-tls/enroll.tok "$HOME/minicloud/enroll.tok")
$ chmod 0755 "$HOME/minicloud/worker"
$ chmod 0644 "$HOME/minicloud/ca.crt"
$ chmod 0600 "$HOME/minicloud/enroll.tok"
$ sha256sum "$HOME/minicloud/worker" "$HOME/minicloud/ca.crt"
82e4d7a46c08ff70be5bc0258c3c0e15a7d0c2cee36e1801d6eaadc2a6c20d60  $S/m2/minicloud/worker
11833e1be0e268a35bb738faa39f4faba12bb3ff70a2837f75204561917845f8  $S/m2/minicloud/ca.crt
[exit 0]

##### [m1] ### Step 11 (block 2)
$ rm -f "$HOME/.config/minicloud-tls/enroll.tok"
[exit 0]

##### [m2] ### Step 12 (block 1)
$ grep -q 'mc-coord' /etc/hosts || printf '%s\tmc-coord\n' '192.168.1.25' | sudo tee -a /etc/hosts
$ getent hosts mc-coord
192.168.1.25	mc-coord
192.168.1.25    mc-coord
[exit 0]

##### [m2] ### Step 12 (block 2)
$ cat > "$HOME/minicloud/worker.env" <<'END'
$ export MINICLOUD_COORDINATOR_URL="https://mc-coord:8443"
$ export MINICLOUD_CA_FILE="$HOME/minicloud/ca.crt"
$ export MINICLOUD_WORKER_ID="mint-1"
$ END
$ . "$HOME/minicloud/worker.env"
[exit 0]

##### [m2] ### Step 13 (block 1)
$ curl -sS -m 10 --cacert "$MINICLOUD_CA_FILE" "$MINICLOUD_COORDINATOR_URL/readyz"
$ timeout 2 bash -c 'cat < /dev/null > /dev/tcp/mc-coord/5433' 2>/dev/null && echo "UNEXPECTED: 5433 reachable" || echo "OK: 5433 refused/unreachable"
{"status":"ready"}
OK: 5433 refused/unreachable
[exit 0]

##### [m2] ### Step 14 (block 1)
$ "$HOME/minicloud/worker" enroll --token-file "$HOME/minicloud/enroll.tok" --display-name mint-1 && rm -f "$HOME/minicloud/enroll.tok"
enrolled node 8414fb39-335d-46b0-8fda-46140c53b4ef (pending until approved: mc admin node approve 8414fb39-335d-46b0-8fda-46140c53b4ef)
certificate fingerprint sha256:58b02f4ef748de5aee706c7e0a2d283546dcb20e9734b0bae6127eef2f0e2f61
[exit 0]

##### [m1] ### Step 14 (block 2)
$ ./bin/mc admin node list
$ ./bin/mc admin node approve 8414fb39-335d-46b0-8fda-46140c53b4ef --fingerprint sha256:58b02f4ef748de5aee706c7e0a2d283546dcb20e9734b0bae6127eef2f0e2f61
NODE                                   NAME     STATE     SERIAL                             CRED_STATE   FINGERPRINT                                                               NOT_AFTER                          REVOKED
8414fb39-335d-46b0-8fda-46140c53b4ef   mint-1   pending   ad7608858161c1d04b5b6d74b74d2062   pending      sha256:58b02f4ef748de5aee706c7e0a2d283546dcb20e9734b0bae6127eef2f0e2f61   2027-03-17T22:22:35.322197+05:30   -
node 8414fb39-335d-46b0-8fda-46140c53b4ef (mint-1)
certificate fingerprint sha256:58b02f4ef748de5aee706c7e0a2d283546dcb20e9734b0bae6127eef2f0e2f61
Approve only if this is the fingerprint the worker printed. Approve? [y/N] node approved: 8414fb39-335d-46b0-8fda-46140c53b4ef sha256:58b02f4ef748de5aee706c7e0a2d283546dcb20e9734b0bae6127eef2f0e2f61
[exit 0]

##### [m2] Step 15
{"time":"2026-12-17T22:22:35.399783713+05:30","level":"INFO","msg":"starting MiniCloud worker process...","worker_id":"mint-1"}
{"time":"2026-12-17T22:22:35.399973745+05:30","level":"INFO","msg":"starting worker agent","worker_id":"mint-1","coordinator_url":"https://mc-coord:8443","slots":4}
{"time":"2026-12-17T22:22:35.406860086+05:30","level":"INFO","msg":"worker successfully registered with coordinator","worker_id":"mint-1"}

##### [m1] ### Step 16 (block 1)
$ ./bin/mc workers
$ ./bin/mc submit --task sleep --payload '{"duration_ms":200}'
Registered Workers (1 total):
WORKER ID   STATUS    AVAILABLE/TOTAL   LAST HEARTBEAT   TASKS
mint-1      HEALTHY   4/4               22:22:39         [echo sleep sha256_loop]
Job Submitted Successfully!
  ID:           job_1_09abd25509c0
  Task:         sleep
  State:        QUEUED
  Max Attempts: 3
[exit 0]

##### [m1] ### Step 16 (block 2)
$ ./bin/mc get job_1_09abd25509c0
Job Details:
  ID:           job_1_09abd25509c0
  Task:         sleep
  State:        SUCCEEDED
  Attempt ID:   att_job_1_09abd25509c0_1
  Created At:   2026-12-17T22:22:39+05:30
  Updated At:   2026-12-17T22:22:39+05:30
  Result:
    Exit Code:  0
    Output:     {"slept_ms":200}
[exit 0]

######## Part 3

##### [m1] ## Part 3 (block 1)
$ cd ~/MiniCloud
$ . "$HOME/.config/minicloud-tls/mc.env"
$ ./bin/mc admin worker drain mint-1 --wait
worker drained: mint-1
worker drained and idle: mint-1
[exit 0]
[worker exit 0]
{"time":"2026-12-17T22:22:41.502168973+05:30","level":"INFO","msg":"worker agent shutting down","worker_id":"mint-1"}
{"time":"2026-12-17T22:22:41.502190634+05:30","level":"INFO","msg":"worker process exited cleanly"}

##### [m1] ## Part 3 (block 2)
$ make build-worker-static
$ sha256sum bin/worker-static
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "-X github.com/BlaZe08-Dev/MiniCloud/internal/version.Version=v1.4.0-384-gb19da47-dirty" -o bin/worker-static ./cmd/worker
Static worker build complete: bin/worker-static
82e4d7a46c08ff70be5bc0258c3c0e15a7d0c2cee36e1801d6eaadc2a6c20d60  bin/worker-static
[exit 0]

##### [m2] ## Part 3 (block 3)
$ cp "$HOME/minicloud/worker" "$HOME/minicloud/worker.prev"
$ scp neelesh@192.168.1.25:MiniCloud/bin/worker-static "$HOME/minicloud/worker.new"
$ chmod 0755 "$HOME/minicloud/worker.new"
$ sha256sum "$HOME/minicloud/worker.new"
82e4d7a46c08ff70be5bc0258c3c0e15a7d0c2cee36e1801d6eaadc2a6c20d60  $S/m2/minicloud/worker.new
[exit 0]

##### [m2] ## Part 3 (block 4)
$ mv "$HOME/minicloud/worker.new" "$HOME/minicloud/worker"
[exit 0]
{"time":"2026-12-17T22:22:41.748052613+05:30","level":"INFO","msg":"starting MiniCloud worker process...","worker_id":"mint-1"}
{"time":"2026-12-17T22:22:41.748253306+05:30","level":"INFO","msg":"starting worker agent","worker_id":"mint-1","coordinator_url":"https://mc-coord:8443","slots":4}
{"time":"2026-12-17T22:22:41.753973781+05:30","level":"INFO","msg":"worker successfully registered with coordinator","worker_id":"mint-1"}
{"time":"2026-12-17T22:22:43.7580461+05:30","level":"INFO","msg":"worker drained by the coordinator; running attempts continue","worker_id":"mint-1"}

##### [m1] ## Part 3 (block 5)
$ ./bin/mc admin worker undrain mint-1
$ ./bin/mc workers
worker undrained: mint-1
Registered Workers (1 total):
WORKER ID   STATUS    AVAILABLE/TOTAL   LAST HEARTBEAT   TASKS
mint-1      HEALTHY   4/4               22:22:45         [echo sleep sha256_loop]
[exit 0]

######## Part 5: re-enroll
[worker exit 0]
{"time":"2026-12-17T22:22:45.779970818+05:30","level":"INFO","msg":"worker agent shutting down","worker_id":"mint-1"}
{"time":"2026-12-17T22:22:45.779991488+05:30","level":"INFO","msg":"worker process exited cleanly"}

##### [m1] ### Step 9 (block 1)
$ (umask 077; ./bin/mc admin enroll-token create --node 8414fb39-335d-46b0-8fda-46140c53b4ef --expires 1h > "$HOME/.config/minicloud-tls/enroll.tok")
$ stat -c '%a %s %n' "$HOME/.config/minicloud-tls/enroll.tok"
enrollment token et_7231532cb4bbc5aad9ee1739, single use, expires 2026-12-17T23:22:45.82362+05:30; shown once, give it to the node in a 0600 file
600 48 $S/m1/.config/minicloud-tls/enroll.tok
[exit 0]

##### [m2] ### Step 11 (block 1)
$ mkdir -p -m 0700 "$HOME/minicloud"
$ scp neelesh@192.168.1.25:MiniCloud/bin/worker-static "$HOME/minicloud/worker"
$ scp neelesh@192.168.1.25:.config/minicloud-tls/ca.crt "$HOME/minicloud/ca.crt"
$ (umask 077; scp neelesh@192.168.1.25:.config/minicloud-tls/enroll.tok "$HOME/minicloud/enroll.tok")
$ chmod 0755 "$HOME/minicloud/worker"
$ chmod 0644 "$HOME/minicloud/ca.crt"
$ chmod 0600 "$HOME/minicloud/enroll.tok"
$ sha256sum "$HOME/minicloud/worker" "$HOME/minicloud/ca.crt"
82e4d7a46c08ff70be5bc0258c3c0e15a7d0c2cee36e1801d6eaadc2a6c20d60  $S/m2/minicloud/worker
11833e1be0e268a35bb738faa39f4faba12bb3ff70a2837f75204561917845f8  $S/m2/minicloud/ca.crt
[exit 0]

##### [m2] ### Step 14 (block 1)
$ "$HOME/minicloud/worker" enroll --force --token-file "$HOME/minicloud/enroll.tok" --display-name mint-1 && rm -f "$HOME/minicloud/enroll.tok"
enrolled node 8414fb39-335d-46b0-8fda-46140c53b4ef (pending until approved: mc admin node approve 8414fb39-335d-46b0-8fda-46140c53b4ef)
certificate fingerprint sha256:f42bef5fa1df3fa8f387b0aa8060423dba7ea93c4befb2a285aaf1834dad164d
[exit 0]

##### [m1] ### Step 14 (block 2)
$ ./bin/mc admin node list
$ ./bin/mc admin node approve 8414fb39-335d-46b0-8fda-46140c53b4ef --fingerprint sha256:f42bef5fa1df3fa8f387b0aa8060423dba7ea93c4befb2a285aaf1834dad164d
NODE                                   NAME     STATE      SERIAL                             CRED_STATE   FINGERPRINT                                                               NOT_AFTER                          REVOKED
8414fb39-335d-46b0-8fda-46140c53b4ef   mint-1   approved   ad7608858161c1d04b5b6d74b74d2062   approved     sha256:58b02f4ef748de5aee706c7e0a2d283546dcb20e9734b0bae6127eef2f0e2f61   2027-03-17T22:22:35.322197+05:30   -
8414fb39-335d-46b0-8fda-46140c53b4ef   mint-1   approved   39347cea9b2aa2cfcdf7ab3e4d1954e8   pending      sha256:f42bef5fa1df3fa8f387b0aa8060423dba7ea93c4befb2a285aaf1834dad164d   2027-03-17T22:22:45.953825+05:30   -
node 8414fb39-335d-46b0-8fda-46140c53b4ef (mint-1)
certificate fingerprint sha256:f42bef5fa1df3fa8f387b0aa8060423dba7ea93c4befb2a285aaf1834dad164d
Approve only if this is the fingerprint the worker printed. Approve? [y/N] node approved: 8414fb39-335d-46b0-8fda-46140c53b4ef sha256:f42bef5fa1df3fa8f387b0aa8060423dba7ea93c4befb2a285aaf1834dad164d
[exit 0]
{"time":"2026-12-17T22:22:46.062768772+05:30","level":"INFO","msg":"starting MiniCloud worker process...","worker_id":"mint-1"}
{"time":"2026-12-17T22:22:46.062997799+05:30","level":"INFO","msg":"starting worker agent","worker_id":"mint-1","coordinator_url":"https://mc-coord:8443","slots":4}
{"time":"2026-12-17T22:22:46.068747589+05:30","level":"INFO","msg":"worker successfully registered with coordinator","worker_id":"mint-1"}

######## Part 5: machine 1 address changes to 192.168.1.26
-- mc by new IP:
Error querying workers: Get "https://192.168.1.26:8443/v1/workers": tls: failed to verify certificate: x509: certificate is valid for 192.168.1.25, 127.0.0.1, not 192.168.1.26
192.168.1.26    mc-coord
Job Details:
  ID:           job_1_9ac188043db6
  Task:         echo
  State:        SUCCEEDED
  Attempt ID:   att_job_1_9ac188043db6_1
  Created At:   2026-12-17T22:22:52+05:30
  Updated At:   2026-12-17T22:23:06+05:30
  Result:
    Exit Code:  0
    Output:     {"echo":{"m":1}}
job submitted after the change finished after 14 s; worker process still the same: yes
-- mc by name, worker not restarted:
Registered Workers (1 total):
WORKER ID   STATUS    AVAILABLE/TOTAL   LAST HEARTBEAT   TASKS
mint-1      HEALTHY   4/4               22:23:06         [echo sleep sha256_loop]

######## Part 4

##### [m1] ## Part 4 (block 1)
$ cd ~/MiniCloud
$ . "$HOME/.config/minicloud-tls/mc.env"
$ ./bin/mc admin worker drain mint-1 --wait
$ ./bin/mc admin node list
worker drained: mint-1
worker drained and idle: mint-1
NODE                                   NAME     STATE      SERIAL                             CRED_STATE   FINGERPRINT                                                               NOT_AFTER                          REVOKED
8414fb39-335d-46b0-8fda-46140c53b4ef   mint-1   approved   ad7608858161c1d04b5b6d74b74d2062   approved     sha256:58b02f4ef748de5aee706c7e0a2d283546dcb20e9734b0bae6127eef2f0e2f61   2027-03-17T22:22:35.322197+05:30   -
8414fb39-335d-46b0-8fda-46140c53b4ef   mint-1   approved   39347cea9b2aa2cfcdf7ab3e4d1954e8   approved     sha256:f42bef5fa1df3fa8f387b0aa8060423dba7ea93c4befb2a285aaf1834dad164d   2027-03-17T22:22:45.953825+05:30   -
[exit 0]
[worker exit 0]
{"time":"2026-12-17T22:23:06.367327935+05:30","level":"INFO","msg":"worker agent shutting down","worker_id":"mint-1"}
{"time":"2026-12-17T22:23:06.367343835+05:30","level":"INFO","msg":"worker process exited cleanly"}

##### [m1] ## Part 4 (block 2)
$ ./bin/mc admin node revoke 8414fb39-335d-46b0-8fda-46140c53b4ef
node revoked: 8414fb39-335d-46b0-8fda-46140c53b4ef
[exit 0]

##### [m2] ## Part 4 (block 3)
$ rm -rf "$HOME/.minicloud" "$HOME/minicloud"
$ sudo sed -i '/[[:space:]]mc-coord$/d' /etc/hosts
sed: couldn't open temporary file /etc/sedp1ddHZ: Permission denied
[exit 4]
127.0.0.1 localhost
192.168.1.26	mc-coord

##### [m1] ### Step 6 (block 3)
$ cat "$HOME/.config/minicloud-tls/ufw-before.txt"
$ sudo ufw delete allow from 192.168.1.14 to any port 8443 proto tcp
$ sudo ufw delete allow from 192.168.1.14 to any port 22 proto tcp
Status: inactive
DEFAULT_INPUT_POLICY="DROP"
Rule deleted
Rule deleted
[exit 0]
   after the two deletes:
   from 192.168.1.14 to port 22: blocked
   from 192.168.1.14 to port 8443: blocked
   from 192.168.1.14 to port 5433: blocked
   from 192.168.1.99 to port 22: blocked
   from 192.168.1.99 to port 8443: blocked
   from 192.168.1.99 to port 5433: blocked

##### [m1] ### Step 6 (block 4)
$ sudo ufw disable
Firewall stopped and disabled on system startup
[exit 0]
Status: inactive
   after the full undo:
   from 192.168.1.14 to port 22: open
   from 192.168.1.14 to port 8443: blocked
   from 192.168.1.14 to port 5433: blocked
   from 192.168.1.99 to port 22: open
   from 192.168.1.99 to port 8443: blocked
   from 192.168.1.99 to port 5433: blocked
```
