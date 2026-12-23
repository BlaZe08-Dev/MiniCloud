# Two-place run (Kolkata part), 2026-12-23 (V3-5g)

Recorded by task `V3-5-run-records` (Gemini) from the owner's terminal output on 2026-12-23 (IST). Only facts observed in that output are recorded here; anything not present is marked **not recorded**. Evidence labels follow `AGENTS.md` Section 2.

**Scope:** Kolkata checks only (both laptops on the home Wi-Fi). **Not run yet:** everything in Durgapur, and a job over the Tailscale route.

## Summary

| Area | What was run | Result | Label |
|---|---|---|---|
| Coordinator service (`Zorin`) | `minicloud-coordinator` active under `minicloud`, `0.0.0.0:8443`, schema 17, `/readyz` ready | PASS | executed |
| Reissued server cert & Tailscale `/readyz` | Cert reissued for `mc-coord`, `192.168.1.25`, `100.80.20.31`, `127.0.0.1`; `/readyz` answered on Tailscale IP; `mint-1` reconnected | PASS | executed |
| Firewall (`ufw` + `ts-input`) | Per-interface `ufw` rules for `wlo1` and `tailscale0`; `iptables -S ts-input` checked (accepts `tailscale0` before `ufw`; 2 devices on tailnet) | PASS (disclosed) | executed |
| Local worker (`zorin-1`) | Enrolled (`5d478d58-31f8-4463-a238-0b67effe1818`), approved with fingerprint, service active, `HEALTHY` | PASS | executed |
| Remote worker (`mint-1`) | Drained, upgraded (static binary, sha256 checked on both sides), started, undrained, `HEALTHY`; 4 echo jobs `SUCCEEDED` (2 `zorin-1`, 2 `mint-1`) | PASS | executed |
| Backup & Mint mover | `mcbackup`, `minicloud-incoming`, mover timer, two CIFS automounts; initial `STATUS_LOGON_FAILURE` fixed; H3 ownership fixed with new mover; 3 archived dumps, checksums OK | PASS | executed |
| Audit puller (`mint-audit`) | Client `mint-audit` (`audit:read`), token expires 2027-03-23; puller result 0, 17 events copied | PASS | executed |
| Metrics (`prometheus`) | Client `prometheus` (`metrics:read`), token expires 2027-03-23; Prometheus 2.45.3 on `100.86.149.114:9090`, `up` = 1, scrape 55 ms, `minicloud_jobs{state="SUCCEEDED"}` = 6 | PASS | executed |
| Cleanup | Old key files and `coordinator.env` removed from home folder after `cmp`; both workers `HEALTHY` | PASS | executed |
| Wi-Fi off test (Kolkata) | `nmcli radio wifi off` on Zorin: `mint-1` `UNHEALTHY`, 2 echo jobs `SUCCEEDED` on `zorin-1`; Wi-Fi on -> `mint-1` `HEALTHY` in ~30 s | PASS | executed |
| Durgapur & Tailscale job | Everything in Durgapur; running a job over the Tailscale route | **Not run** | — |

## Timeline (2026-12-23 IST)

- **02:44** — Zorin at `b73ae20`, `wlo1` `192.168.1.25`. Pre-change dump `minicloud-20261222T211452Z-schema17.dump` taken.
- **02:46** — `minicloud-coordinator` active as a systemd service under account `minicloud`, bind `0.0.0.0:8443`, schema 17, `/readyz` ready.
  - `mint-1` was `UNHEALTHY` at first because Mint was off (shut down normally on 2026-12-21 16:29). Mint started at **02:49**; `mint-1` became `HEALTHY` without any change.
- **02:51** — Job `job_1_d43a7f598f6e` (`echo`) `SUCCEEDED`.
- **02:53** — Server certificate reissued for `mc-coord`, `192.168.1.25`, `100.80.20.31`, `127.0.0.1`; `/readyz` answered on the Tailscale address (`100.80.20.31`); `mint-1` reconnected.
- **02:54** — `ufw` rules verified: port `22` from `192.168.1.14`; port `8443` on `wlo1` from `192.168.1.14`; port `8443` on `tailscale0` from `100.86.149.114`. `iptables -S ts-input` contains `-A ts-input -i tailscale0 -j ACCEPT`, so Tailscale accepts all `tailscale0` traffic before `ufw`. The tailnet has two devices: Zorin and Mint.
- **02:55** — From Mint, `/readyz` answered ready over both addresses. Mint `/etc/hosts` order: `192.168.1.25 mc-coord`, then `100.80.20.31 mc-coord`.
- **02:58 to 02:59** — `zorin-1` enrolled (node `5d478d58-31f8-4463-a238-0b67effe1818`), approved with its fingerprint, systemd service active, `HEALTHY`.
- **03:00 to 03:03** — Mint worker drained, upgraded (static binary, sha256 checked on both sides), started, undrained, `HEALTHY`.
- **03:03** — Four `echo` jobs `SUCCEEDED`, one attempt each: two on `zorin-1`, two on `mint-1`.
- **03:27 to 03:34** — Backup account `mcbackup`, Samba share `minicloud-incoming`, mover timer, and two CIFS automounts set up. The first mount failed with `STATUS_LOGON_FAILURE` (the typed passwords differed); after setting the password again, both routes mounted.
- **03:33 to 03:34** — First automatic-unit dump written and sent in about 1 s; archived on Mint at 03:34. The archived file belonged to `mcbackup` (finding H3, fixed in PR #185).
- **06:03, 12:18, 18:34** — Unattended timer dumps ran at 06:03, 12:18, and 18:34. The copies at 12:18 and 18:34 failed with `"no reachable destination"` (no reachable destination; cause at 12:18 not recorded; Mint was started at 19:15); the 12:18 dump was sent at 13:00. Zorin was restarted at 18:32 and both automounts were active afterwards.
- **19:18** — New mover installed on Mint; ownership corrected; result `0`; three archived dumps, all checksums `OK`.
- **19:19** — Manual start of the copy unit sent the 18:34 dump.
- **19:20 to 19:22** — Clients `mint-audit` (`audit:read`) and `prometheus` (`metrics:read`) created, tokens expire `2027-03-23`. Audit puller ran: result `0`, 17 events copied.
- **19:26** — Prometheus `2.45.3` on Mint listening only on `100.86.149.114:9090`; `up` = `1` for `mc-coord:8443`; targets page `UP`, scrape `55 ms`; `minicloud_jobs{state="SUCCEEDED"}` = `6`.
- **19:28** — Old key files and `coordinator.env` removed from the home folder after `cmp`; both workers still `HEALTHY`.
- **20:20 to 20:22** — Wi-Fi off test on Zorin (`nmcli radio wifi off`). After 60 s: `ping` returned `"Network is unreachable"`; `mint-1` was `UNHEALTHY` (last heartbeat `20:20:28`), `zorin-1` stayed `HEALTHY`. Two `echo` jobs (`job_1_ecfe04943e26`, `job_2_421cd6cc92d3`) `SUCCEEDED` on `zorin-1`, one attempt each. Wi-Fi turned back on: `mint-1` returned `HEALTHY` by `20:22:10` (within about 30 s) without any action.

## Not recorded / not run

- **Not run:** Durgapur checks (Wi-Fi-first fallback to Tailscale when `192.168.1.25` is unreachable, and `/mnt/mint-ts` backup copy); running a job over the Tailscale route.
- **Not recorded:** exact `sha256` digests, exact job IDs for the four 03:03 jobs, and exact dump filenames for the 06:03/12:18/18:34 timer runs (except `minicloud-20261223T130427Z-schema17.dump` in the restore drill).
