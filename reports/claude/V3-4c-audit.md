Task: V3-4c-audit
Branch: agent/claude/V3-4c-audit
Work tip (last commit before this report): c876c5c
Date: 2026-12-17

# V3-4c-audit: CHANGES REQUIRED

Audited `agent/gemini/V3-4c` at `6880373`. 2 major and 7 minor findings. Full evidence: `docs/agents/reviews/V3-4c-audit.md`.

**Both majors are in Step 6 of `docs/runbooks/remote-worker.md` (firewall) and affect the setup on 2026-12-18:**

- **F-1 (major):** Step 6 opens only port 8443, but the `scp` in Step 11 needs SSH (port 22) on machine 1. `ufw` is off there today, so enabling it as written blocks the copy and any other LAN SSH. Before `sudo ufw enable`, also run `sudo ufw allow from <m2-ip> to any port 22 proto tcp`.
- **F-2 (major):** the undo deletes the rule but leaves `ufw` on and denying all incoming traffic, also after a reboot. If `ufw` was inactive before, finish with `sudo ufw disable`.

**Minor:**

- F-3: no command for saving the two tokens with mode 0600; a normal save is refused by `mc`.
- F-4: no step to start PostgreSQL, and the database password is typed into shell history.
- F-5: the approval `[y/N]` question is not shown.
- F-6: after an address change, `mc` on machine 1 fails the certificate check.
- F-7: the port 5433 check says OK even when machine 1 is unreachable.
- F-8: later `mc` commands need the Step 7 exports again in a new terminal.
- F-9: `make build` overwrites the static worker; "approve if needed" is always needed; lost-laptop and disk-clone rules are missing.

**Works (executed):** static stamped binary; `mc-coord` through Go's own resolver, with a failing control; certificates; migration of a copy of the owner database from version 7; auth `on` (401 without a token) and `off` refused off loopback; enrollment; approval; a job; drain, restart and undrain; re-enrollment; revoke. The `docs/configuration.md` change matches the ADR.

**Not tested:** real machine 2, router, real firewall, `scp` between machines, Wi-Fi, and SSH over Tailscale with `ufw` on. `make test-db` was not run (no Go change).

**Gates:** `make gate` on `6880373`: GATE PASSED, PASS 1047 SKIP 259 FAIL 0. `make test-docs`, run last with this report present: passed.
