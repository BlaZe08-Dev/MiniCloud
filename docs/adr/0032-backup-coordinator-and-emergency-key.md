# ADR 0032: Backup Coordinator and Emergency Key (V4)

## Status

**Draft (Proposed), 2026-12-24.** Task V4-0-DESIGN, builder Claude Code, auditor Gemini (later). Design only; nothing was built or run. Nothing here is decided except lines labelled [Decided]. Changes "failover deferred" in [ADR-0018](0018-ai-assisted-workflow-dispatch.md), as the owner decided on 2026-12-23. Builds on [ADR-0014](0014-lease-model-and-expiry.md), [ADR-0025](0025-authentication-and-transport-security.md), [ADR-0027](0027-multi-machine.md) and [ADR-0028](0028-operations-backup-metrics.md) Sections 3, 19 and 21. Concerns OD-17 and the new OD-68, OD-69 and OD-70.

Labels: **[Decided: source]**, **[Proposed]** (default), **[placeholder]** (chosen, not measured), **[Docs]** (PostgreSQL 16 documentation, Section 12), **[Inferred]**.

# Part A: a second coordinator

## 1. The plain truth first

**A second coordinator alone does not help.** Today the only live database is in a container on the same laptop as the coordinator. If that laptop dies, a second coordinator has nothing to read. The coordinator process itself is the easy part: it keeps almost nothing in memory, and systemd already restarts it.

So "a backup coordinator" really means **a second, always updated copy of the database**, and a safe way to change over to it.

## 2. Active/standby or both active

| | One active, one waiting (proposed) | Both active |
|---|---|---|
| Survives a dead laptop | yes, with a database copy | yes, with a database copy: **the same copy is needed** |
| More speed | no | hardly: both wait for the same database |
| Code to change | little | much: the assignment, the grace periods (SEC-028), the rate limits and the bans live in one process's memory |
| New kinds of error | at the changeover only | all the time |

**Proposed: one active, one waiting.** Both-active costs much and still needs everything in Section 3. Raft is not needed: PostgreSQL stays the truth.

## 3. Changeover: by a person or by itself

Two machines cannot tell "the other one is dead" from "the cable is cut". PostgreSQL's own manual says that it does not provide the software to notice a failed primary, and that the old primary must be told that it is no longer the primary [Docs]. A safe automatic changeover needs a **third machine** as a tie-breaker.

There is also a rule in this project that makes "automatic" harmful: **Zorin must work alone, with no network at all** [Decided: ADR-0028 Section 19]. If Zorin travels and is offline, an automatic backup at home would take over **every time**, and both would lead.

| | Manual, one command (proposed) | Automatic with a third machine |
|---|---|---|
| Machines | 2 | 3, always on |
| Time without service | until a person acts | about a minute [Inferred] |
| Zorin offline on a trip | keeps working | must stop leading, against ADR-0028 Section 19 |
| Extra software | none | a manager for PostgreSQL changeover |

**While nobody leads:** running jobs lose their lease, waiting jobs wait, nothing is lost that the copy has.

## 4. How it works

**Normal time.** Machine 2 runs a PostgreSQL that follows machine 1 (physical streaming replication, not synchronous). The coordinator is **installed on machine 2 but not started**. That is on purpose: workers and `mc` move on in their address list only if they get **no connection** (`internal/pki/failover.go`). A waiting coordinator that answers "not me" would trap them.

**Takeover,** on machine 2:

```text
mc takeover
  Machine 1 (zorin): no answer since 14:02.
  Copy of the database: up to date until 14:01:57.
  Jobs after that moment are lost.
  Is machine 1 switched off or cut from the network? Type its name to go on:
```

1. Ask machine 1. If it answers as leader, stop with an error (unless it is asked to hand over, step 6).
2. Promote the local PostgreSQL (`pg_promote`).
3. Raise the **term** by one, in the new table `coordinator_term` (one row: term, name, since), with an audit event.
4. Start the coordinator. It uses the existing start-up grace (ADR-0014), so running attempts whose lease the copy knows can go on.
5. Workers find it through the second address in their list.
6. **Planned change** (a laptop goes for repair): the same command with `--handover` stops machine 1 first and waits until the copy has everything. Nothing is lost.

`mc takeover` needs local administrator rights on machine 2. It is not a network route, so a stolen token cannot start it.

**Going back** is the same handover in the other direction, after machine 1's database was rebuilt as the copy. Never by itself.

## 5. What if both think they lead?

**Case 1: two coordinators on one database** (a wrong start by hand). Today nothing prevents this. Proposed, and useful even without the rest of this ADR: at start the coordinator takes a PostgreSQL session advisory lock on its own connection, and does not start if it is taken. If it loses that connection, it stops. In the short time between, the database can still get writes from the old one, so each writing transaction also takes a **shared** transaction lock and compares the term; the new leader takes the same lock exclusively while it raises the term. After that no write with the old term can commit. The cost per transaction must be measured (V4 load plan).

**Case 2: two databases,** after a takeover while machine 1 is in fact alive. No lock can help, because the databases do not know each other. Protection in layers:

1. The person confirms that machine 1 is off.
2. **Every answer carries the term. A worker stores the highest term it has seen and refuses orders from a lower one,** also after a restart. So a worker that has met the new leader never goes back.
3. Each coordinator knows its partner's address and asks for its term at start and every 10 s [placeholder]. If the partner leads with a higher term, it stops at once and does not start again. Partners prove themselves by certificate. **A worker's word is not enough,** or a bad worker could switch off the leader; a worker's report only triggers the question.
4. If the partner does not answer, the coordinator goes on. Otherwise Zorin could not work alone.

**What is left, stated plainly.** If machine 1 is alive and cut off, and a person took over anyway, then machine 1 and any worker that reaches only machine 1 (its local worker does) go on until the network is back. A job that was waiting in both databases can run **twice**. For AI steps this costs money and makes a second patch, but each patch still needs its own yes (ADR-0030). It cannot be excluded with two machines.

**Afterwards** machine 1's database has diverged. It is never mixed in. It is kept under another name, a list of its jobs since the split is printed for the owner, and it is then rebuilt as a copy. A person deletes the old data, not MiniCloud.

## 6. What machine 2 needs for PostgreSQL

| Need | Note |
|---|---|
| The same PostgreSQL major version (16) and processor type | physical replication [Docs] |
| A path to machine 1's database | today it listens on `127.0.0.1` only. Proposed: a second listener on the private network address with TLS and certificates, for one replication account only. **This opens a new door and is a security review of its own.** |
| Disk | the full size of the database, plus the log |
| A limit on machine 1 for the log kept for an absent copy | the default is **unlimited** [Docs], so a copy that is switched off can fill machine 1's disk. Set `max_slot_wal_keep_size`, and show an alarm |
| The same care as machine 1 | the copy holds everything, including token hashes and job contents |
| The dumps, as today | a copy repeats mistakes: a deleted row is deleted in both within moments. **It does not replace the backup** |

**What can be lost:** replication is asynchronous, so the last moments are missing [Docs]. If the copy was cut off for two days, two days are missing. Synchronous replication would lose nothing, but then machine 1 cannot save anything while machine 2 is away [Docs], which breaks "Zorin works alone".

**Files of workflows** (snapshots, patches) are not in the database and not copied in this design (ADR-0029 Section 6). After a takeover, unfinished workflows may need a new start.

## 7. Where the CA key lives

The CA key can make a certificate for any machine. Today it lies on the coordinator, and the coordinator does not start without it [confirmed by code reading].

| | On both machines | Only on machine 1, with a copy offline (proposed) |
|---|---|---|
| After a takeover | everything works | jobs run; no new machine can join and no certificate can be renewed until the key is brought from the offline copy |
| Places to steal it from | two | one |

Node certificates last 90 days and are renewed after 60, so a working worker has at least about 30 days left when renewal stops. Needed code: start without the CA key with enrolment switched off (the routes already depend on it), and say so clearly in the log. **Machine 2 needs its own server certificate made in advance**; both names must be in what workers accept.

The token hashes and node approvals are in the database and come with the copy.

# Part B: the emergency key

## 8. What exists and what is missing

`worker distrust` (ADR-0028 Section 21) makes one worker refuse a hacked coordinator for good, but someone has to run it on every machine. The owner decided that one key must stop all [Decided: 2026-12-23]. A hacked coordinator cannot be asked to pass on the message, so it needs another way.

## 9. Design

- **Key pair:** Ed25519, from Go's standard library. `mc emergency setup` makes it on a computer that is **not** the coordinator. The private key goes to a USB stick and a second one elsewhere. It is never stored on a coordinator or a worker.
- **Stop notice:** a small text file, at most 4 KiB, signed as a whole:

```text
minicloud-stop-v1
ca-sha256: <fingerprint of the CA not to trust any more>
issued: 2026-12-24T10:00:00Z
signature: <Ed25519>
```

- **Made in advance.** The notice names only the CA, so setup can sign it at once. In an emergency nobody has to find the USB stick and a computer: **the owner uploads one ready file from a phone.** It has the same power as the key for this CA, so it is kept as carefully.
- **Where workers look:** one or two `https` addresses that do not depend on the coordinator or its laptop, for example a file in a public Git repository. The content is no secret. Each worker asks every 60 s [placeholder], with a small random delay.
- **By hand:** `worker distrust --notice <file>` for a machine with no internet.
- **On a valid notice for its CA** the worker does exactly what `worker distrust` does today: writes the marker, deletes its node key, stops its jobs, exits with 78. No new stopping code.

## 10. Questions the owner asked

| Question | Answer |
|---|---|
| **Who holds the key?** | The owner of the installation, on two offline sticks. No agent, no worker, no coordinator |
| **How does a worker check it offline?** | It has the public key as a local file since its installation. Checking the signature needs no network. **But the message must reach it:** a worker with no internet does not learn of the notice until someone brings the file |
| **How is replay prevented?** | A notice counts only for the CA it names. An old one is harmless after the CA was replaced, and one from another MiniCloud names another CA. There is no "start again" message that could be replayed: the only way back is a new CA (ADR-0028 Section 21) |
| **"At once"?** | Within about a minute for every worker that is online. Not in the same second |
| **Channel not reachable?** | Keep working, never stop [Decided direction: ADR-0028 Section 21.6]. An attacker who can block the channel can so delay the stop. The worker warns in its log and shows "not reached for 24 h" in `mc machines` |
| **Key stolen?** | The thief can stop all workers, once, until the CA is replaced. They cannot run anything or read anything |
| **Key lost?** | The ready notice still works. For the next CA, make a new key and bring the new public key to each machine by hand |
| **Can the coordinator hand out the public key?** | No. A hacked one would hand out its own. It is a file placed at installation, and `mc emergency check` shows on each machine which key it has |

**What it does not do:** it does not clean the hacked machine, and it does not help a worker that is itself hacked. Then the plan in ADR-0028 Section 20 applies.

## 11. Tests (planned)

- Same database: `TestCoordinator_SecondOneRefusesToStart` (planned), `TestTerm_OldLeaderCannotCommit` (planned)
- Two databases: `TestSplit_WorkerRefusesLowerTerm_AfterRestart` (planned), `TestSplit_OldLeaderStopsWhenPartnerIsHigher` (planned), `TestSplit_WorkerCannotDemoteLeader` (planned), `TestSplit_IsolatedLeaderGoesOn` (planned: records the known remaining risk)
- Takeover: `scripts/test-takeover.sh` (planned) with two PostgreSQL containers on one machine: kill the first, take over, run a job; then bring the first back and see it refuse. **One recorded run on two real machines is a gate row.**
- CA: `TestCoordinator_StartsWithoutCAKey_EnrollOff` (planned)
- Notice: `TestNotice_WrongCA_WrongKey_ChangedByte_TooLarge` (planned: all ignored), `TestNotice_ChannelDownKeepsWorking` (planned), `TestNotice_ValidStopsRunningJobs` (planned)

## 12. Sources (read 2026-12-23 and 2026-12-24)

PostgreSQL 16: [standby servers](https://www.postgresql.org/docs/16/warm-standby.html), [failover](https://www.postgresql.org/docs/16/warm-standby-failover.html), [hot standby](https://www.postgresql.org/docs/16/hot-standby.html), [replication settings](https://www.postgresql.org/docs/16/runtime-config-replication.html), [explicit locking](https://www.postgresql.org/docs/16/explicit-locking.html), [pg_rewind](https://www.postgresql.org/docs/16/app-pgrewind.html).

## 13. Changes to other documents when accepted

ADR-0018 item 11 and the consensus rule in `AGENTS.md` (failover is no longer deferred; Raft still is), `docs/roadmap.md`, `docs/protocol.md` (term in every answer), `docs/schema.md` (`coordinator_term`), ADR-0025 Section 4.2 (start without the CA key), ADR-0028 Section 21.6 (now designed here), SEC-028, `docs/runbooks/`.
