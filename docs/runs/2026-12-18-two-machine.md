# Two-machine run, 2026-12-18 (ADR-0027 Section 9.2, T0 to T9)

Recorded by task V3-4e1 (Claude Code). The run was done by the owner with `scripts/test-two-machine.sh` on machine 1, at `main` `4f18290` (`v1.4.0-419-g4f18290`). Evidence labels as in AGENTS.md Section 2.

## Result

| Step | What it tests | Result |
|---|---|---|
| T0 | preconditions (binary, auth, certificate names, ports, clocks) | PASS |
| T1 | enroll and approve machine 2, run a job there | PASS |
| T2 | Wi-Fi off on machine 2, shorter than the lease | PASS |
| T3 | Wi-Fi off on machine 2, longer than the lease | PASS (try 2) |
| T4 | Wi-Fi off on machine 1, longer than the lease | PASS (try 3) |
| T5a | coordinator killed while machine 2 is cut off, healed inside the startup grace | PASS |
| T5b | coordinator killed while machine 2 is cut off, healed after the startup grace | PASS |
| T6a | machine 2 suspended | **FAIL** (hardware limit of machine 2, accepted) |
| T6b | machine 1 suspended | PASS (try 2) |
| T7 | machine 1 changes its address | PASS |
| T8 | drain, upgrade, undrain machine 2 | PASS |
| T9 | revoke machine 2 | PASS |

The script printed `RESULT: FAIL` because of T6a [executed: run.log below].

**Owner decision (2026-12-18, A):** the run is accepted, with T6a recorded as a hardware limit of machine 2 [Decided: owner].

## Failed tries and their causes

| Try | What the script saw | Cause | Label |
|---|---|---|---|
| T3 try 1 | `T3.lost`: attempt 1 `COMPLETED`, not `LOST` | Mint's Wi-Fi was back after about 16 s, before the lease sweep (lease 15 s), so the result was correctly accepted. Not a MiniCloud fault. | owner report; consistent with run.log |
| T4 try 1 | `T4.local_worker`: machine 1's worker stayed `HEALTHY` for 30 s; both workers' results committed at 09:21:45, about 2 s after the cut was seen | Wi-Fi on machine 1 was switched off at 09:21:36 and on again at 09:21:40 (3.4 s later) by the desktop's Wi-Fi switch (`gnome-shell`, uid 1000); NetworkManager reconnected and DHCP gave back `192.168.1.25` at 09:21:45. The address check (`T4.address`, at 09:21:43) ran in the gap. Not a MiniCloud fault: the worker on machine 1 never missed its 10 s heartbeat timeout, and the delivered results were valid. | executed: `journalctl -u NetworkManager` on machine 1 (see V3-4e1 report) |
| T4 try 2 | the same | Wi-Fi off at 09:22:44.21, on again at 09:22:44.98 (0.8 s later), address back at 09:22:49 | executed: same journal |
| T4 try 3 | PASS | Wi-Fi off 09:25:06, on 09:25:25, after the script's NOW | executed: same journal |
| T6a try 1 | `mint-test kept sending heartbeats for 180 s; the link was not cut` | Suspend did not happen on the Mint laptop: suspend had been masked there. The owner unmasked it for the test (and masked it again afterwards). | owner report |
| T6a try 2 | `T6a.lost` passed, then `gave up waiting: mint-test is connected and HEALTHY again` | The Mint laptop rebooted instead of resuming: `uptime -s` gave 09:35:40 and `m2.sh slept` gave 0. The worker started again from the owner's terminal, so the wake-up checks (`T6a.slept`, `T6a.final`, `T6a.aborted`) could not run. | owner report |
| T6a try 3 | `both workers are connected and HEALTHY` not reached | The worker on the Mint laptop was not running after the reboot; the owner then typed `next`. | run.log |
| T6b try 1 | `T6b.slept`: 18 | Zorin slept only 18 s, under the 20 s the step needs; repeated. | run.log |

The half of T6a that the hardware allowed passed: with machine 2 asleep past the lease, its job was finished by machine 1 with one result (`T6a.lost`, try 2) [executed: run.log].

The repeated `ERROR internal server error err=context_canceled` lines in the coordinator log (64 in the run) are a worker cancelling its in-flight lease renewal right after its result is committed, not a server fault. 42 of them match, to 0.1 s, a `lease renewal transport error ... context canceled` line of the worker on machine 1 (the Mint worker's log was not kept) [executed: log comparison in the V3-4e1 report]. V3-4e1 logs this case at INFO.

## Other facts from the run

- **T7:** no router reservation was used. The Airtel/Nokia router's page needs `https://` and a login, so the owner set a manual address with `nmcli` (`192.168.1.60`), then switched back to `auto`, which gave back `192.168.1.25` [owner report; DHCP line at 09:52:59 in machine 1's NetworkManager journal, executed].
- **Copying files to machine 2** (`scp` run on machine 2) needs an SSH server on machine 1. It was present [owner report].
- **Suspend on machine 2** was masked, as on a laptop kept as a server; the owner unmasked it for T6a and masked it again afterwards [owner report].

These lessons are in `docs/runbooks/remote-worker.md` (Step 1, Step 11, "Run the Two-Machine Test") and in the script since V3-4e1.

## systemd service checks (V3-4e, runbook Part 6)

Owner-run, orchestrator-recorded on 2026-12-18 (`main` `eb0d064`):

**Real setup (runbook Steps 2–16):**
- Coordinator on Zorin, started by hand in a terminal: `192.168.1.25:8443`, auth `on`, PostgreSQL.
- Server certificate for `192.168.1.25`, `mc-coord`, and `127.0.0.1`.
- `ufw` was inactive before; now active with only `22/tcp` and `8443/tcp` from `192.168.1.14`.
- Step 1 was skipped: no router reservation. Both addresses come from DHCP as before (`.25`, `.14`).
- Mint: node `f0bda6ea-dd9f-44de-b913-f998163a0ef9`, worker ID `mint-1`.
  - Checksums of the worker and `ca.crt` matched.
  - Port 5433 is unreachable from Mint.
  - A smoke job `sleep` `SUCCEEDED` with output `{"slept_ms":200}`.
- Service installed from `deployments/systemd/minicloud-worker.service`; Wi-Fi at boot check: empty permissions, `psk-flags` `0`.

**Part 6 checks:**
1. **Boot: PASS.** `sudo reboot` at about 15:11, no login. `mint-1` `HEALTHY` with a heartbeat at 15:11:31.
2. **Late network: PASS.**
   - Wi-Fi was turned off, the service restarted (15:13:41), and Wi-Fi turned back on 90 s later.
   - Afterwards: `NRestarts=0`, `active`.
   - Not separately reported by the owner: the exact time it was `HEALTHY` again after Wi-Fi came back. It was `HEALTHY` later in the session.
3. **Revoke: PASS** (the service stopped; no endless restarts). Revoked at about 15:16.
   - The journal shows the worker log `"worker stopping: the coordinator refused this ..."` at 15:16:43, then restarts at 15:17:13, 15:17:43, and 15:18:14 (each refused), then at 15:18:44 `"Start request repeated too quickly"`.
   - Final state: `failed`, `NRestarts=4`, and `grep -c 'starting MiniCloud worker process'` over the last 5 min gave `3`.
   - **Why not the runbook's 5/5:** `StartLimitBurst=5` in 600 s counts every start of the unit in the window: the boot start (about 15:11), the manual restart of check 2 (15:13:41), and the 3 automatic restarts. The limit still did its job.
   - Re-enrolled afterwards: `enroll-token create --node`, `worker enroll --force`, approve with the new fingerprint, `reset-failed`, start. `mint-1` `HEALTHY` at 15:27:00.

## Environment

| | Machine 1 (coordinator, worker `zorin-test`) | Machine 2 (worker `mint-test`) |
|---|---|---|
| OS | Zorin OS 18.2, Linux 7.0.0-44-generic, x86_64 | Linux Mint 22.3, glibc 2.39, x86_64 (runbook values) |
| Address | `192.168.1.25` on `wlo1` (Wi-Fi); `192.168.1.60` during T7 | `192.168.1.14` on `wlp2s0` (Wi-Fi) |
| Software | Go 1.27.4, PostgreSQL 16 in Docker on `127.0.0.1:5433`, own test database and schema | static worker built on machine 1 from the same commit (sha256 `0b36846d…d60a`) |

- Commit: `4f1829038c295cdf2c88fbc7f141ed0fb1cb0b85` (`v1.4.0-419-g4f18290`, clean tree). Coordinator on `192.168.1.25:8443`, TLS 1.3, `MINICLOUD_AUTH_MODE=on`, node mTLS.
- Network: one home Wi-Fi network (Airtel/Nokia router, 5 GHz). Lease, startup grace and outage grace were set per step by the script (printed in the log).
- Logs on machine 1: `~/minicloud-runs/two-machine-20261218-090957/` (`run.log`, `coordinator.log`, `zorin-test.log`); only `run.log` is copied here.

## run.log

Checked for secrets before copying (V3-4e1): no bearer token (`mct_`), enrollment token (`mce_`), private key or certificate block, database URL, password or `Authorization` header is in it; the long strings are SHA-256 sums, certificate fingerprints, node IDs and the commit. Nothing was removed. It is copied unchanged.

```text
== test-two-machine: log /home/neelesh/minicloud-runs/two-machine-20261218-090957/run.log
== waiting for ~/.minicloud-heavy.lock
== building v1.4.0-419-g4f18290 (4f1829038c295cdf2c88fbc7f141ed0fb1cb0b85)
Build complete. Executables located in /home/neelesh/minicloud-runs/state/bin/
Static worker build complete: bin/worker-static
Static worker build complete: /home/neelesh/minicloud-runs/state/up/worker-static
Successfully applied 16 migration(s).
   coordinator up on 192.168.1.25:8443: lease 60 s, startup grace 60 s, outage grace 60 s

==== T0: preconditions
   ok T0.worker_binary: bin/worker-static is built from this commit: current
 build vcs.revision=4f1829038c295cdf2c88fbc7f141ed0fb1cb0b85
 build vcs.modified=false
0b36846d9ee77c61c22b5855c18d239cac21c32241291990799e5e7d7500d60a  bin/worker-static
267720ddff3409535949a439975e73c4546805bb05a2387a2046cc6d8eae276a  /home/neelesh/minicloud-runs/state/pki/ca.crt
   ok T0.no_token: authentication is on: a request without a token is refused: 401
   ok T0.cert_names: the server certificate is valid for 192.168.1.25 and mc-coord: 200 200
  >>> Plug both laptops into power, and stop any other MiniCloud worker on the Mint laptop.
  >>> On the Mint laptop, copy the test files (this replaces only the folder of an earlier test):
  >>>     rm -rf ~/minicloud-test; scp -rp neelesh@192.168.1.25:minicloud-runs/state/m2 ~/minicloud-test
  >>> then run:
  >>>     bash ~/minicloud-test/m2.sh check
  >>> Type here the last line it prints (for example open-closed-synced-1):       [09:13:14] typed: open-closed-synced-0
   ok T0.port8443: machine 2 reaches the coordinator on port 8443: open
   ok T0.port5433: machine 2 cannot reach PostgreSQL (port 5433): closed
   ok T0.sync: machine 2's clock is synchronized: synced
   ok T0.clock: the two clocks differ by at most 60 s: 0
PASS T0

==== T1: enroll and approve machine 2, run a job there
  >>> On the Mint laptop run: bash ~/minicloud-test/m2.sh enroll
  >>> then:                    bash ~/minicloud-test/m2.sh start      (leave this one running)
  >>> Press Enter here when the worker says 'node pending approval'.       [09:14:59] typed: 
   submitted job job_1_9b0c887d4db5 before the approval; watching it for 10 s
   ok T1.before_approval: before approval machine 2 gets no work: QUEUED results=0
  >>> The node waiting for approval has this fingerprint:
  >>>     sha256:caf4de6c13f37f34778b8b9a7063d714673eac80004ec14fb90c92ff6dc1cbb8
  >>> Does the Mint laptop show exactly the same? (yes or no)       [09:15:41] typed: yes
   ok T1.fingerprint: the owner compared the fingerprints: yes
node approved: 6c0c82c6-0d55-4299-8db6-6aab7e9ce93f sha256:caf4de6c13f37f34778b8b9a7063d714673eac80004ec14fb90c92ff6dc1cbb8
   ok T1.job: after approval machine 2 runs the job: SUCCEEDED results=1 1:mint-test:COMPLETED
node approved: 5b85ca14-84cf-4e3c-82be-9e5266d6fee1 sha256:db00439e744a3c1e99be0cb0e92a38b309c52613ee68ff9515cd1e98b803dd60
   ok T1.nodes: the two workers belong to different nodes: different
   job job_1_9b0c887d4db5:
     attempt 1 on mint-test: COMPLETED, started 09:15:45, ended 09:15:45
   mc: Registered Workers (2 total):
   mc: WORKER ID    STATUS    AVAILABLE/TOTAL   LAST HEARTBEAT   TASKS
   mc: mint-test    HEALTHY   4/4               09:15:44         [echo sleep sha256_loop]
   mc: zorin-test   HEALTHY   4/4               09:15:45         [echo sleep sha256_loop]
PASS T1

==== T2: Wi-Fi off on machine 2, shorter than the lease
  >>> Press Enter to start T2, or type skip.       [09:15:52] typed: 
   coordinator up on 192.168.1.25:8443: lease 60 s, startup grace 60 s, outage grace 60 s
  >>> Put the mouse on the Wi-Fi switch of the MINT laptop, then turn Wi-Fi OFF. No hurry; I watch the heartbeats.
   09:16:19 cut seen: last heartbeat of mint-test at 09:16:12; following job job_10_56e9d6ebd7ee
   ok T2.seen_unhealthy: the coordinator noticed the cut: UNHEALTHY
  >>> NOW turn Wi-Fi back ON on the MINT laptop, quickly.
   09:16:29 mint-test is back, about 17 s after the cut
   ok T2.final: a cut shorter than the lease: attempt 1 commits: SUCCEEDED results=1 1:mint-test:COMPLETED
   job job_10_56e9d6ebd7ee:
     attempt 1 on mint-test: COMPLETED, started 09:16:11, ended 09:16:29
   ok T2.all_jobs: every job finished, none failed, none has two successful attempts: unfinished=0 failed=0 double=0
PASS T2

==== T3: Wi-Fi off on machine 2, longer than the lease
  >>> Press Enter to start T3, or type skip.       [09:16:43] typed: 
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 15 s, outage grace 60 s
   control: 4 jobs of 10 s, no cut
   ok T3.control: without a cut the same jobs finish on attempt 1: 4 of 4 on attempt 1
  >>> Put the mouse on the Wi-Fi switch of the MINT laptop, then turn Wi-Fi OFF. No hurry; I watch the heartbeats.
   09:17:39 cut seen: last heartbeat of mint-test at 09:17:32; following job job_22_10700ad1ebe2
FAIL T3.lost: a cut longer than the lease: attempt 1 is LOST: got 'SUCCEEDED results=1 1:mint-test:COMPLETED', expected '(RETRYING|RUNNING|SUCCEEDED) results=[01] 1:mint-test:LOST.*'
   coordinator log: {"time":"2026-12-18T09:17:48.224511846+05:30","level":"INFO","msg":"job result committed","job_id":"job_20_6deac49faa3f","attempt_id":"att_job_20_6deac49faa3f_1","final_state":"SUCCEEDED","exit_code":0,"error_class":""}
   coordinator log: {"time":"2026-12-18T09:17:48.536717044+05:30","level":"INFO","msg":"job result committed","job_id":"job_22_10700ad1ebe2","attempt_id":"att_job_22_10700ad1ebe2_1","final_state":"SUCCEEDED","exit_code":0,"error_class":""}
   coordinator log: {"time":"2026-12-18T09:17:49.144233695+05:30","level":"ERROR","msg":"internal server error","err":"context_canceled"}
   coordinator log: {"time":"2026-12-18T09:17:52.794793687+05:30","level":"INFO","msg":"job result committed","job_id":"job_26_cb9c4be63233","attempt_id":"att_job_26_cb9c4be63233_1","final_state":"SUCCEEDED","exit_code":0,"error_class":""}
   coordinator log: {"time":"2026-12-18T09:17:52.795621213+05:30","level":"ERROR","msg":"internal server error","err":"context_canceled"}
FAIL T3 (try 1)
  >>> If Wi-Fi is off somewhere, turn it on again. Then type: again (repeat T3), next (go on) or stop       [09:20:13] typed: again
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 15 s, outage grace 60 s
   control: 4 jobs of 10 s, no cut
   ok T3.control: without a cut the same jobs finish on attempt 1: 4 of 4 on attempt 1
  >>> Put the mouse on the Wi-Fi switch of the MINT laptop, then turn Wi-Fi OFF. No hurry; I watch the heartbeats.
   09:20:40 cut seen: last heartbeat of mint-test at 09:20:34; following job job_9_14765db40b80
   ok T3.lost: a cut longer than the lease: attempt 1 is LOST: RETRYING results=0 1:mint-test:LOST
  >>> NOW turn Wi-Fi back ON on the MINT laptop, quickly.
   09:21:00 mint-test is back, about 26 s after the cut
   ok T3.final: the job finished on the other worker, with one result: SUCCEEDED results=1 1:mint-test:LOST 2:zorin-test:COMPLETED
   job job_9_14765db40b80:
     attempt 1 on mint-test: LOST, started 09:20:32, ended 09:20:48
     attempt 2 on zorin-test: COMPLETED, started 09:20:50, ended 09:21:00
   ok T3.all_jobs: every job finished, none failed, none has two successful attempts: unfinished=0 failed=0 double=0
PASS T3

==== T4: Wi-Fi off on machine 1, longer than the lease
  >>> Press Enter to start T4, or type skip.       [09:21:10] typed: 
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 15 s, outage grace 60 s
   control: 4 jobs of 10 s, no cut
   ok T4.control: without a cut the same jobs finish on attempt 1: 4 of 4 on attempt 1
  >>> Turn Wi-Fi OFF on THIS laptop (Zorin, machine 1). No hurry; I watch the heartbeats.
   submit failed (expected while machine 1 is offline): curl: (7) Failed to connect to mc-coord port 8443 after 0 ms: Couldn't connect to server
   submit failed (expected while machine 1 is offline): curl: (7) Failed to connect to mc-coord port 8443 after 0 ms: Couldn't connect to server
   submit failed (expected while machine 1 is offline): curl: (7) Failed to connect to mc-coord port 8443 after 0 ms: Couldn't connect to server
   09:21:43 cut seen: last heartbeat of mint-test at 09:21:36; following job job_11_71c44c195e66
   ok T4.address: machine 1's LAN address is gone (if it stays, this is not a valid T4): gone
FAIL T4.local_worker: machine 1's own worker is cut off too: got 'HEALTHY', expected 'UNHEALTHY'
   coordinator log: {"time":"2026-12-18T09:21:45.323074739+05:30","level":"INFO","msg":"job result committed","job_id":"job_9_7b1fae500049","attempt_id":"att_job_9_7b1fae500049_1","final_state":"SUCCEEDED","exit_code":0,"error_class":""}
   coordinator log: {"time":"2026-12-18T09:21:45.330715126+05:30","level":"INFO","msg":"job result committed","job_id":"job_11_71c44c195e66","attempt_id":"att_job_11_71c44c195e66_1","final_state":"SUCCEEDED","exit_code":0,"error_class":""}
   coordinator log: {"time":"2026-12-18T09:21:45.541288093+05:30","level":"INFO","msg":"job result committed","job_id":"job_12_278ee9eca1be","attempt_id":"att_job_12_278ee9eca1be_1","final_state":"SUCCEEDED","exit_code":0,"error_class":""}
   coordinator log: {"time":"2026-12-18T09:21:46.132126807+05:30","level":"INFO","msg":"job result committed","job_id":"job_10_614888502b0a","attempt_id":"att_job_10_614888502b0a_1","final_state":"SUCCEEDED","exit_code":0,"error_class":""}
   coordinator log: {"time":"2026-12-18T09:21:50.411794947+05:30","level":"INFO","msg":"job result committed","job_id":"job_8_4823ad44432d","attempt_id":"att_job_8_4823ad44432d_1","final_state":"SUCCEEDED","exit_code":0,"error_class":""}
FAIL T4 (try 1)
  >>> If Wi-Fi is off somewhere, turn it on again. Then type: again (repeat T4), next (go on) or stop       [09:22:19] typed: again
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 15 s, outage grace 60 s
   control: 4 jobs of 10 s, no cut
   ok T4.control: without a cut the same jobs finish on attempt 1: 4 of 4 on attempt 1
  >>> Turn Wi-Fi OFF on THIS laptop (Zorin, machine 1). No hurry; I watch the heartbeats.
   submit failed (expected while machine 1 is offline): curl: (7) Failed to connect to mc-coord port 8443 after 0 ms: Couldn't connect to server
   submit failed (expected while machine 1 is offline): curl: (7) Failed to connect to mc-coord port 8443 after 0 ms: Couldn't connect to server
   09:22:48 cut seen: last heartbeat of mint-test at 09:22:42; following job job_9_a0ada6d5f24d
   ok T4.address: machine 1's LAN address is gone (if it stays, this is not a valid T4): gone
FAIL T4.local_worker: machine 1's own worker is cut off too: got 'HEALTHY', expected 'UNHEALTHY'
   coordinator log: {"time":"2026-12-18T09:22:49.829985034+05:30","level":"INFO","msg":"job result committed","job_id":"job_9_a0ada6d5f24d","attempt_id":"att_job_9_a0ada6d5f24d_1","final_state":"SUCCEEDED","exit_code":0,"error_class":""}
   coordinator log: {"time":"2026-12-18T09:22:49.836846886+05:30","level":"INFO","msg":"job result committed","job_id":"job_7_a8e537d62588","attempt_id":"att_job_7_a8e537d62588_1","final_state":"SUCCEEDED","exit_code":0,"error_class":""}
   coordinator log: {"time":"2026-12-18T09:22:50.89127557+05:30","level":"INFO","msg":"job result committed","job_id":"job_10_90c041d97ba2","attempt_id":"att_job_10_90c041d97ba2_1","final_state":"SUCCEEDED","exit_code":0,"error_class":""}
   coordinator log: {"time":"2026-12-18T09:22:51.465316864+05:30","level":"INFO","msg":"job result committed","job_id":"job_8_78c8496f29ae","attempt_id":"att_job_8_78c8496f29ae_1","final_state":"SUCCEEDED","exit_code":0,"error_class":""}
   coordinator log: {"time":"2026-12-18T09:22:52.974723708+05:30","level":"INFO","msg":"job result committed","job_id":"job_11_3f57933d7428","attempt_id":"att_job_11_3f57933d7428_1","final_state":"SUCCEEDED","exit_code":0,"error_class":""}
FAIL T4 (try 2)
  >>> If Wi-Fi is off somewhere, turn it on again. Then type: again (repeat T4), next (go on) or stop       [09:24:47] typed: again
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 15 s, outage grace 60 s
   control: 4 jobs of 10 s, no cut
   ok T4.control: without a cut the same jobs finish on attempt 1: 4 of 4 on attempt 1
  >>> Turn Wi-Fi OFF on THIS laptop (Zorin, machine 1). No hurry; I watch the heartbeats.
   submit failed (expected while machine 1 is offline): curl: (7) Failed to connect to mc-coord port 8443 after 0 ms: Couldn't connect to server
   submit failed (expected while machine 1 is offline): curl: (7) Failed to connect to mc-coord port 8443 after 0 ms: Couldn't connect to server
   09:25:12 cut seen: last heartbeat of mint-test at 09:25:06; following job job_8_26401f96af9b
   ok T4.address: machine 1's LAN address is gone (if it stays, this is not a valid T4): gone
   ok T4.local_worker: machine 1's own worker is cut off too: UNHEALTHY
   ok T4.waiting: attempt 1 is LOST, the job waits, and there is no attempt 2: RETRYING results=0 1:mint-test:LOST
  >>> NOW turn Wi-Fi back ON on THIS laptop (Zorin), quickly.
   09:25:30 mint-test is back, about 24 s after the cut
   ok T4.final: attempt 2 finished on either worker, with one result: SUCCEEDED results=1 1:mint-test:LOST 2:mint-test:COMPLETED
   job job_8_26401f96af9b:
     attempt 1 on mint-test: LOST, started 09:25:04, ended 09:25:22
     attempt 2 on mint-test: COMPLETED, started 09:25:30, ended 09:25:40
  >>> On the Mint laptop, in a second terminal, run: bash ~/minicloud-test/m2.sh aborted 96af9b
  >>> Type here what it prints (yes or no):       [09:25:49] typed: yes
   ok T4.aborted: machine 2's worker was told 409 for its lost attempt and dropped the result: yes
   ok T4.all_jobs: every job finished, none failed, none has two successful attempts: unfinished=0 failed=0 double=0
PASS T4

==== T5a: coordinator killed while machine 2 is cut off, healed inside the startup grace
  >>> Press Enter to start T5a, or type skip.       [09:25:52] typed: 
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 60 s, outage grace 60 s
  >>> Put the mouse on the Wi-Fi switch of the MINT laptop, then turn Wi-Fi OFF. No hurry; I watch the heartbeats.
   09:26:09 cut seen: last heartbeat of mint-test at 09:26:02; following job job_5_cb3851933da7
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 60 s, outage grace 60 s
   ok T5a.held_by_grace: the lease has expired, but the startup grace keeps attempt 1: RUNNING, lease expired
  >>> NOW turn Wi-Fi back ON on the MINT laptop, quickly.
   09:26:26 mint-test is back, about 23 s after the cut
   ok T5a.final: healed inside the grace: attempt 1 commits: SUCCEEDED results=1 1:mint-test:COMPLETED
   ok T5a.uncut_worker: machine 1's job survives the same restart on attempt 1: SUCCEEDED results=1 1:zorin-test:COMPLETED
   job job_5_cb3851933da7:
     attempt 1 on mint-test: COMPLETED, started 09:26:01, ended 09:26:28
   job job_8_4c855fa2b475:
     attempt 1 on zorin-test: COMPLETED, started 09:26:07, ended 09:26:17
   ok T5a.all_jobs: every job finished, none failed, none has two successful attempts: unfinished=0 failed=0 double=0
PASS T5a

==== T5b: coordinator killed while machine 2 is cut off, healed after the startup grace
  >>> Press Enter to start T5b, or type skip.       [09:26:30] typed: 
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 15 s, outage grace 60 s
  >>> Put the mouse on the Wi-Fi switch of the MINT laptop, then turn Wi-Fi OFF. No hurry; I watch the heartbeats.
   09:26:47 cut seen: last heartbeat of mint-test at 09:26:40; following job job_5_8680a53a92bb
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 15 s, outage grace 60 s
   ok T5b.lost: still cut off after the grace: attempt 1 is LOST: RETRYING results=0 1:mint-test:LOST
  >>> NOW turn Wi-Fi back ON on the MINT laptop, quickly.
   09:27:14 mint-test is back, about 34 s after the cut
   ok T5b.final: the job finished on the other worker, with one result: SUCCEEDED results=1 1:mint-test:LOST 2:zorin-test:COMPLETED
   ok T5b.uncut_worker: machine 1's job survives the same restart on attempt 1: SUCCEEDED results=1 1:zorin-test:COMPLETED
   job job_5_8680a53a92bb:
     attempt 1 on mint-test: LOST, started 09:26:39, ended 09:27:02
     attempt 2 on zorin-test: COMPLETED, started 09:27:04, ended 09:27:14
   job job_8_f2e24bf82f2e:
     attempt 1 on zorin-test: COMPLETED, started 09:26:45, ended 09:26:55
  >>> On the Mint laptop, in a second terminal, run: bash ~/minicloud-test/m2.sh aborted 3a92bb
  >>> Type here what it prints (yes or no):       [09:27:18] typed: yes
   ok T5b.aborted: machine 2's worker was told 409 for its lost attempt and dropped the result: yes
   ok T5b.all_jobs: every job finished, none failed, none has two successful attempts: unfinished=0 failed=0 double=0
PASS T5b

==== T6a: machine 2 suspended
  >>> Press Enter to start T6a, or type skip.       [09:27:22] typed: 
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 15 s, outage grace 60 s
  >>> On the Mint laptop, in a second terminal, run: bash ~/minicloud-test/m2.sh slept
  >>> Type here the number it prints:       [09:28:29] typed: 0
  >>> SUSPEND the Mint laptop now (menu > Suspend). No hurry; I watch the heartbeats.
FAIL T6a: mint-test kept sending heartbeats for 180 s; the link was not cut
   coordinator log: {"time":"2026-12-18T09:31:31.191959811+05:30","level":"INFO","msg":"job result committed","job_id":"job_86_7cfd331efb9a","attempt_id":"att_job_86_7cfd331efb9a_1","final_state":"SUCCEEDED","exit_code":0,"error_class":""}
   coordinator log: {"time":"2026-12-18T09:31:31.295547491+05:30","level":"INFO","msg":"job submitted and queued","job_id":"job_91_afc532a207cc","task_type":"sleep","state":"QUEUED","max_attempts":10}
   coordinator log: {"time":"2026-12-18T09:31:31.321011149+05:30","level":"INFO","msg":"job dispatched to worker","job_id":"job_91_afc532a207cc","attempt_id":"att_job_91_afc532a207cc_1","attempt_no":1,"worker_id":"mint-test","policy":"round_robin","fallback_reason":""}
   coordinator log: {"time":"2026-12-18T09:31:33.27058972+05:30","level":"INFO","msg":"job result committed","job_id":"job_87_f3eceaa9f4a6","attempt_id":"att_job_87_f3eceaa9f4a6_1","final_state":"SUCCEEDED","exit_code":0,"error_class":""}
   coordinator log: {"time":"2026-12-18T09:31:33.284733946+05:30","level":"ERROR","msg":"internal server error","err":"context_canceled"}
FAIL T6a (try 1)
  >>> If Wi-Fi is off somewhere, turn it on again. Then type: again (repeat T6a), next (go on) or stop       [09:33:32] typed: again
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 15 s, outage grace 60 s
  >>> On the Mint laptop, in a second terminal, run: bash ~/minicloud-test/m2.sh slept
  >>> Type here the number it prints:       [09:33:49] typed: 
   that does not look right; please type it again
  >>> Type here the number it prints:       [09:33:52] typed: 0
  >>> SUSPEND the Mint laptop now (menu > Suspend). No hurry; I watch the heartbeats.
   09:34:22 cut seen: last heartbeat of mint-test at 09:34:16; following job job_12_b7e8842be12c
   ok T6a.lost: machine 2 sleeps past the lease: its job is finished by the other worker: SUCCEEDED results=1 1:mint-test:LOST 2:zorin-test:COMPLETED
  >>> NOW wake the Mint laptop and log in.
FAIL T6a: gave up waiting: mint-test is connected and HEALTHY again
   coordinator log: {"time":"2026-12-18T09:34:45.111212495+05:30","level":"WARN","msg":"lease renewal rejected","job_id":"job_12_b7e8842be12c","attempt_id":"att_job_12_b7e8842be12c_2","reporting_worker":"zorin-test","reason":"job is already in a terminal state"}
   coordinator log: {"time":"2026-12-18T09:34:50.615434564+05:30","level":"WARN","msg":"lease renewal rejected","job_id":"job_8_a0da08d62ccd","attempt_id":"att_job_8_a0da08d62ccd_1","reporting_worker":"mint-test","reason":"job is already in a terminal state"}
   coordinator log: {"time":"2026-12-18T09:34:50.623517122+05:30","level":"WARN","msg":"rejecting result for already-terminal job","job_id":"job_12_b7e8842be12c","attempt_id":"att_job_12_b7e8842be12c_1"}
   coordinator log: {"time":"2026-12-18T09:34:51.717209137+05:30","level":"WARN","msg":"lease renewal rejected","job_id":"job_10_647958964b52","attempt_id":"att_job_10_647958964b52_1","reporting_worker":"mint-test","reason":"job is already in a terminal state"}
   coordinator log: {"time":"2026-12-18T09:34:57.508091157+05:30","level":"ERROR","msg":"internal server error","err":"context_canceled"}
FAIL T6a (try 2)
  >>> If Wi-Fi is off somewhere, turn it on again. Then type: again (repeat T6a), next (go on) or stop       [09:39:10] typed: again
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 15 s, outage grace 60 s
FAIL T6a: gave up waiting: both workers are connected and HEALTHY (is the worker on the Mint laptop running? 'bash ~/minicloud-test/m2.sh start')
   coordinator log: {"time":"2026-12-18T09:39:10.922494801+05:30","level":"INFO","msg":"connected to postgres storage","schema_version":17,"max_conns":20}
   coordinator log: {"time":"2026-12-18T09:39:10.922528885+05:30","level":"INFO","msg":"audit event retention","retention":"0s","keep_forever":true}
   coordinator log: {"time":"2026-12-18T09:39:10.922533945+05:30","level":"INFO","msg":"dispatch policy configured","policy":"round_robin","assignment_accept_window":"5s","assignment_interval":"1s","assignment_max_lapses":3,"assignment_fallback_age":"30s","assignment_batch_limit":50,"assignment_min_yield":"10ms"}
   coordinator log: {"time":"2026-12-18T09:39:10.922539315+05:30","level":"INFO","msg":"node routes local-only decision","local_only":false}
   coordinator log: {"time":"2026-12-18T09:39:10.922747246+05:30","level":"INFO","msg":"coordinator listening for requests","addr":"192.168.1.25:8443"}
FAIL T6a (try 3)
  >>> If Wi-Fi is off somewhere, turn it on again. Then type: again (repeat T6a), next (go on) or stop       [09:43:24] typed: next

==== T6b: machine 1 suspended
  >>> Press Enter to start T6b, or type skip.       [09:43:28] typed: 
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 15 s, outage grace 60 s
  >>> SUSPEND THIS laptop (Zorin, machine 1) now, wait about 25 seconds, then wake it and log in.
  >>> Less than 20 or more than 50 seconds of sleep does not count; then repeat the step.
   09:44:19 awake again; following job job_17_9c8273dd217b
FAIL T6b.slept: seconds machine 1 really slept (20 to 49: longer than the lease, shorter than the 60 s delivery): got '18', expected '[234][0-9]'
   coordinator log: {"time":"2026-12-18T09:43:51.746266523+05:30","level":"INFO","msg":"job dispatched to worker","job_id":"job_18_b6d7f76efd50","attempt_id":"att_job_18_b6d7f76efd50_1","attempt_no":1,"worker_id":"zorin-test","policy":"round_robin","fallback_reason":""}
   coordinator log: {"time":"2026-12-18T09:43:52.012411699+05:30","level":"INFO","msg":"job submitted and queued","job_id":"job_21_0d19c243cb56","task_type":"sleep","state":"QUEUED","max_attempts":10}
   coordinator log: {"time":"2026-12-18T09:44:19.476664034+05:30","level":"WARN","msg":"reaped inactive workers due to heartbeat timeout","count":2,"worker_ids":["zorin-test","mint-test"],"timeout":10000000000}
   coordinator log: {"time":"2026-12-18T09:44:19.498193693+05:30","level":"WARN","msg":"lease sweeper opened an outage grace window: reaping suppressed","until":"2026-12-18T04:15:19.470377Z","window":60000000000}
   coordinator log: {"time":"2026-12-18T09:44:19.498237285+05:30","level":"INFO","msg":"lease sweeper: expired attempts held back by grace","suppressed":8}
FAIL T6b (try 1)
  >>> If Wi-Fi is off somewhere, turn it on again. Then type: again (repeat T6b), next (go on) or stop       [09:45:00] typed: again
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 15 s, outage grace 60 s
  >>> SUSPEND THIS laptop (Zorin, machine 1) now, wait about 25 seconds, then wake it and log in.
  >>> Less than 20 or more than 50 seconds of sleep does not count; then repeat the step.
   09:45:53 awake again; following job job_6_59f418892505
   ok T6b.slept: seconds machine 1 really slept (20 to 49: longer than the lease, shorter than the 60 s delivery): 35
   ok T6b.grace: the sweeper saw the gap and opened the outage grace: opened
   09:45:59 mint-test is back, about 41 s after the cut
   ok T6b.final: no lease was expired by the sleep: attempt 1 commits: SUCCEEDED results=1 1:mint-test:COMPLETED
   ok T6b.after_wake: it committed after the wake-up, not before the sleep: after
   job job_6_59f418892505:
     attempt 1 on mint-test: COMPLETED, started 09:45:07, ended 09:45:59
   ok T6b.all_jobs: every job finished, none failed, none has two successful attempts: unfinished=0 failed=0 double=0
PASS T6b

==== T7: machine 1 changes its address
  >>> Press Enter to start T7, or type skip.       [09:46:03] typed: 
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 15 s, outage grace 60 s
  >>> On the Mint laptop run: bash ~/minicloud-test/m2.sh starts
  >>> Type here the number it prints:       [09:46:20] typed: 0
  >>> In the router, reserve a different free address for THIS laptop (Zorin), then turn its Wi-Fi off and on.
  >>> Type here the new address of this laptop:       [09:51:33] typed: 192.168.1.60
   coordinator up on 192.168.1.60:8443: lease 15 s, startup grace 15 s, outage grace 60 s
   ok T7.before_hosts: before the hosts change machine 2 stays disconnected: UNHEALTHY
  >>> On the Mint laptop run (do NOT restart the worker):
  >>>     sudo sed -i '/[[:space:]]mc-coord$/s/^[^[:space:]]*/192.168.1.60/' /etc/hosts
   ok T7.after_hosts: after the hosts change it reconnects: HEALTHY
   ok T7.job: it runs a job over the new address: SUCCEEDED results=1 1:mint-test:COMPLETED
   job job_1_3daf1bc3715c:
     attempt 1 on mint-test: COMPLETED, started 09:52:12, ended 09:52:12
  >>> On the Mint laptop run again: bash ~/minicloud-test/m2.sh starts
  >>> Type here the number it prints:       [09:52:23] typed: 0
   ok T7.no_restart: the worker was not restarted: same
  >>> Put everything back. In the router, reserve 192.168.1.25 for this laptop (Zorin) again, then turn its Wi-Fi off and on.
  >>> On the Mint laptop run:
  >>>     sudo sed -i '/[[:space:]]mc-coord$/s/^[^[:space:]]*/192.168.1.25/' /etc/hosts
  >>> Press Enter here when both are done.       [09:53:37] typed: 
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 15 s, outage grace 60 s
   ok T7.restored: machine 2 is back on the old address: HEALTHY
   ok T7.all_jobs: every job finished, none failed, none has two successful attempts: unfinished=0 failed=0 double=0
PASS T7

==== T8: drain, upgrade, undrain machine 2
  >>> Press Enter to start T8, or type skip.       [09:53:43] typed: 
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 15 s, outage grace 60 s
worker drained: mint-test
worker drained and idle: mint-test
   ok T8.while_drained: the drained worker gets no attempt: 0 new attempts
  >>> On the Mint laptop press Ctrl-C in the worker's terminal, then run:
  >>>     bash ~/minicloud-test/m2.sh upgrade
  >>>     bash ~/minicloud-test/m2.sh start
   ok T8.after_upgrade: the upgraded worker is back and still drained: DRAINING, new version
   ok T8.still_drained: the drained worker gets no attempt: 0 new attempts
worker undrained: mint-test
   ok T8.undrained: undrain makes it HEALTHY: HEALTHY
   ok T8.works_again: it gets work again: yes
   ok T8.all_jobs: every job finished, none failed, none has two successful attempts: unfinished=0 failed=0 double=0
PASS T8

==== T9: revoke machine 2
  >>> Press Enter to start T9, or type skip.       [09:54:14] typed: 
   coordinator up on 192.168.1.25:8443: lease 15 s, startup grace 15 s, outage grace 60 s
   ok T9.before_revoke: just before the revoke the worker finishes a job: yes
node revoked: 6c0c82c6-0d55-4299-8db6-6aab7e9ce93f
   ok T9.stopped: the revoked worker is gone: UNHEALTHY
  >>> On the Mint laptop the worker must have stopped by itself. Run: bash ~/minicloud-test/m2.sh rejected
  >>> Type here what it prints (yes or no):       [09:54:54] typed: yes
   ok T9.rejected: it stopped with the rejection error: yes
   ok T9.no_new_work: the revoked worker gets no attempt: 0 new attempts
   ok T9.all_jobs: every job finished, none failed, none has two successful attempts: unfinished=0 failed=0 double=0
PASS T9

==== summary
T0   PASS
T1   PASS
T2   PASS
T3   PASS (try 2)
T4   PASS (try 3)
T5a  PASS
T5b  PASS
T6a  FAIL
T6b  PASS (try 2)
T7   PASS
T8   PASS
T9   PASS
RESULT: FAIL
== cleaned up on this laptop. On the Mint laptop: stop the worker (Ctrl-C) and run: rm -rf ~/minicloud-test
== log: /home/neelesh/minicloud-runs/two-machine-20261218-090957/run.log
```
