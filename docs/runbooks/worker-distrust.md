# Runbook: Stop a Worker Trusting Its Coordinator (`worker distrust`)

This runbook is the worker-side kill switch of [ADR-0028](../adr/0028-operations-backup-metrics.md) Section 21 (slice V3-5j). Use it when the coordinator machine may be hacked ([The Coordinator Machine Was Hacked](coordinator-compromised.md) Step 1): one command on each worker stops it and removes its trust in the current CA, and systemd will not start it again until it is enrolled against a **new** CA.

Steps marked **Generic** apply to any deployment. Steps marked **Owner setup** use the owner's machines (Mint, user `blazeee`; `zorin-1`, user `minicloud`). The owner step was tried on a **copy** of Mint's state directory on 2026-12-24 ([run record](../runs/2026-12-24-v3-gate-run.md)); running it against the live service, SSH over Tailscale, and full re-enrollment remain `[Not run]`.

## 1. What the command does

**Generic.**

```text
worker distrust [--reason <text>] [--state-dir <dir>] [--ca-file <file>]
```

`--state-dir` and `--ca-file` default to `MINICLOUD_NODE_STATE_DIR` (else `~/.minicloud`) and `MINICLOUD_CA_FILE`. It needs no coordinator URL, no network and no `sudo`. In order, each step safe to repeat:

0. Prints the state directory and CA file it uses. If the directory holds no `node.key` / `node.crt`, no earlier `DISTRUSTED` marker and no `distrusted-cas`, it writes nothing and exits 1 with `no node identity in <dir>; pass the service's --state-dir`.
1. Appends the SHA-256 of every certificate in the CA file (DER bytes, so line breaks, comments and order do not matter) to `distrusted-cas` in the state directory (`0600`, one line per certificate: fingerprint, UTC time, reason). A CA file with no certificate is refused (exit 1, nothing written). The list only grows.
2. Writes the marker `DISTRUSTED` (`0600`, the same lines). An earlier marker is kept.
3. Deletes `node.key`, `node.crt` and any half-finished renewal pair (`node.key.new`, `node.crt.new`); also the files named by `MINICLOUD_NODE_CERT_FILE` / `MINICLOUD_NODE_KEY_FILE` when those are set in the shell.
4. Prints what it did and the undo. Exit 0.

If a step fails (a full disk, for example), it does not stop: it records the failure and runs every later step, writes an empty `DISTRUSTED` if the full one cannot be written (that still stops the worker), always deletes the key if it can, and retries the failed writes once after the deletions. `node.crt` is kept only if neither the marker nor the list could be written, so the next run still recognises the directory. Then it exits 1 and names each failed step (see section 2).

`--reason` is at most 200 bytes on one line; without it the reason is `no reason given`.

The worker obeys the marker:

- **At startup**, before any network call: with the marker, or with any certificate of `MINICLOUD_CA_FILE` on `distrusted-cas`, it logs `worker distrusted: <time> <reason>; re-enroll with a new CA (worker enroll)` and exits with **status 78**.
- **While running**: it checks the marker once a second, and also before every request it would send. When the marker appears it cancels running attempts (a container is stopped through the container task's normal cancel path), sends nothing more to the coordinator (no result, heartbeat, decline or drain; the leases simply expire), and exits 78. A certificate renewal that was in flight is destroyed, not installed.
- **systemd**: the worker unit template has `RestartPreventExitStatus=78`, so `Restart=on-failure` does not restart it, and a manual `systemctl start` exits 78 again at once.

## 2. Run it on the worker machine

**Generic.** Run it as the account the worker service runs as, with the service's state directory and CA file. Read both from the unit first:

```bash
systemctl show -p User -p Environment <worker-unit>
```

- If `Environment` has no `MINICLOUD_NODE_STATE_DIR`, the service uses `~/.minicloud` of its `User`, which is also the command's default when you run it as that user.
- If it sets `MINICLOUD_NODE_STATE_DIR` (or `MINICLOUD_CA_FILE`, `MINICLOUD_NODE_CERT_FILE`, `MINICLOUD_NODE_KEY_FILE`), an SSH shell does not have them: pass `--state-dir` and `--ca-file` (and export the two file variables) with the unit's values.

```bash
sudo -u <unit-user> <path>/worker distrust --state-dir <dir> --ca-file <ca.crt> --reason "coordinator compromised"
```

Then check that the service stopped and stays stopped:

```bash
systemctl status <worker-unit> --no-pager       # failed, status=78, not restarting
journalctl -u <worker-unit> -n 20 | grep 'worker distrusted'
```

If the command exits 1 with `no node identity in <dir>`, the directory is not the service's: read the unit again and pass its `--state-dir`. Nothing was written.

If it exits 1 with `<n> step(s) failed`, it did everything it could, but the worker may still be running. Now:

```bash
sudo systemctl stop <worker-unit>
df -h <state-dir>            # free space on this filesystem
sudo -u <unit-user> <path>/worker distrust --state-dir <dir> --ca-file <ca.crt> --reason "coordinator compromised"   # the same command again
```

The second run finds the directory (by the marker, `distrusted-cas` or the kept `node.crt`) and finishes; it must end with exit 0 and the undo text.

## 3. Run it remotely

**Generic.** The command needs nothing from the coordinator, so it works while the coordinator machine is unreachable or hostile. You need a way into the worker machine that does not go through the coordinator machine, for example SSH (keys only) over a VPN. Run the same command as one SSH command:

```bash
ssh <unit-user>@<worker-host> '<path>/worker distrust --state-dir <dir> --ca-file <ca.crt> --reason "coordinator compromised"'
```

**Owner setup** `[Tried on a copy of Mint's state directory on 2026-12-24; live service and SSH over Tailscale not run]`. On 2026-12-24, `worker distrust` ran with the real binary on a **copy** of Mint's state directory: the marker and `distrusted-cas` were written, `node.key` and `node.crt` were deleted in the copy, start was refused with exit 78, the real directory was unchanged and the service stayed `active`; full re-enrollment was not tried ([run record](../runs/2026-12-24-v3-gate-run.md)). Mint's unit (`deployments/systemd/minicloud-worker.service`) sets no `MINICLOUD_NODE_STATE_DIR`, and runs as `blazeee`, so the default directory is the service's:

```bash
ssh blazeee@100.86.149.114 '/home/blazeee/minicloud/worker distrust --ca-file /home/blazeee/minicloud/ca.crt --reason "coordinator compromised"'
```

Whether Mint has an SSH server reachable over Tailscale is not known yet; V3-5g sets one up and records it. The local worker `zorin-1` (ADR-0028 Section 19.1, unit written by V3-5d) sets `MINICLOUD_NODE_STATE_DIR`:

```bash
systemctl show -p User -p Environment minicloud-worker-local
sudo -u minicloud /usr/local/lib/minicloud/worker distrust --state-dir /var/lib/minicloud-worker --ca-file /etc/minicloud/tls/ca.crt --reason "coordinator compromised"
```

## 4. Undo: enroll against a new CA

**Generic.** There is no `undistrust`: trusting the same CA again would defeat the purpose.

1. On the (rebuilt) coordinator, make a new CA and server certificate (`coordinator ca init --force`, `coordinator ca issue-server`), as in ADR-0028 Section 20.4 step 5.
2. Put the **new** `ca.crt` where the worker's `MINICLOUD_CA_FILE` points.
3. Create an enrollment token there (`mc admin enroll-token create`) and copy it to the worker (`0600`).
4. On the worker: `worker enroll --token-file <file>`. While any certificate of the CA file is on `distrusted-cas` it refuses with `this CA was distrusted on <time>; install the new CA first` and sends nothing. Against a new CA it enrolls, removes `DISTRUSTED`, and keeps `distrusted-cas`.
5. Approve the node after checking its fingerprint (`mc admin node approve <node_id>`), then `sudo systemctl reset-failed <worker-unit>` and `sudo systemctl start <worker-unit>`.

## 5. What a mistaken distrust costs

**Generic.** The worker will never trust that CA again, so getting it back needs a new CA on the coordinator, not only a new enrollment token. A new CA ends every node certificate it signed, so **every** worker re-enrolls (steps 2 to 5 above) and every `mc` client and server certificate moves to the new `ca.crt` [Inferred: Section 20.4 step 5]. No job data is lost: the distrusted worker's leases expire and its jobs are retried elsewhere (at-least-once). Plan about the time of one re-enrollment per worker; ADR-0028 Section 20.5 has only placeholder times.

To try the command without that cost, run it against a throwaway state directory and CA, never the service's.
