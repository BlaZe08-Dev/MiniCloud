# MiniCloud Operations Runbooks

Index of operational runbooks, ordered by **what do you want to do?**. Each runbook marks steps as **Generic** (applies to any MiniCloud deployment) or **Owner setup** (specific to the owner's two machines: Zorin as machine 1 and Mint as machine 2), and marks unexecuted procedures `[Not run: ...]`.

---

## Day-to-day operations

| What do I want to do? | Runbook |
|---|---|
| Run the coordinator and local worker as systemd services on machine 1 (start, stop, upgrade, enroll `zorin-1`) | [Coordinator & Local Worker](coordinator.md) |
| Set up a remote worker on machine 2 (manual start or `systemd` unit) | [Remote Worker](remote-worker.md) |
| Onboard or offboard a remote developer (`mc` client, tokens, routes, worker limit) | [Remote Developer Access](remote-access.md) |
| Run container tasks safely under rootless Docker (`mcworker`) | [Rootless Docker for mcworker](mcworker-rootless-docker.md) |
| Use the coordinator in two places (home Wi-Fi and Tailscale) without editing files | [Two-Place Network](two-place-network.md) |
| Back up PostgreSQL locally and copy dumps to machine 2 (drop box + mover) | [Database Backup & Mover](backup.md) |
| Run the restore drill or restore the database | [Database Restore & Drill](restore.md) |
| Scrape `/metrics` with Prometheus on machine 2 | [Metrics & Prometheus](metrics.md) |
| Pull the audit log off the coordinator onto machine 2 | [Off-Machine Audit Log Pull](audit-pull.md) |
| Run the planned maintenance checks on both laptops | [Planned Owner Session Checklist](owner-session.md) |
| Build a reproducible release from a clean checkout | [Release Checklist](../release/RELEASE_CHECKLIST.md) |

---

## It broke, what now?

| Symptom or incident | Where to look |
|---|---|
| **Coordinator won't start or `/readyz` fails** | [Coordinator & Local Worker](coordinator.md#5-checking-and-troubleshooting) (check `journalctl -u minicloud-coordinator`, PostgreSQL on `127.0.0.1:5433`, and stop any manual instance holding port `8443`). |
| **Database lost or corrupted; need to restore or run a drill** | [Database Restore & Drill](restore.md#part-b-real-restore-replaces-the-live-database) (run Part A drill first; Part B replaces `minicloud`). |
| **New disk or new machine (rebuild machine 1 from Mint's archive)** | [Database Restore & Drill](restore.md#part-d-new-disk-or-new-machine) (new CA, restore from Mint `archive/`, reset audit cursor). |
| **Backup copy or mover failing** (`offsite copy failed`, `quarantined`, `held.list`, `sent.list` lost) | [Database Backup & Mover](backup.md#part-6-checking-owner) (Part 6 checking, Part 7 `sent.list` lost, Part 8 mover alerts). |
| **Audit puller stopped with `audit sequence changed`** | [Off-Machine Audit Log Pull](audit-pull.md) (inspect the gap before running `--reset-cursor`). |
| **Remote worker offline, revoked, or Wi-Fi/Tailscale switched** | [Remote Worker](remote-worker.md) and [Two-Place Network](two-place-network.md#6-what-works-where). |
| **Coordinator machine hacked, or maybe hacked** | [The Coordinator Machine Was Hacked](coordinator-compromised.md): start with Step 1. It uses [Worker Distrust](worker-distrust.md) to stop the workers. |
