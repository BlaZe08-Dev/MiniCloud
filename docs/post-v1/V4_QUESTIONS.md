# V4: twelve questions for the owner

Written by V4-0-DESIGN, 2026-12-24. Most important first. Please answer like "1 A, 2 B, ...". Everything here is **[Proposed]** until you answer. Things you decided on 2026-12-23 are not asked again.

"Cost" means money, work or a risk you accept. No answer = nothing is built that needs it.

---

## 1. Which AI program does MiniCloud control first? (OD-04, OD-05)

- **A: Claude Code.** *Example: you already have it on the laptop. MiniCloud starts it for you, like a colleague who opens the program.* Cost: each run costs money or uses your plan.
- **B: Codex CLI.** *Example: you would first install and sign in to a new program, like buying a new kitchen machine before the first cake.* Cost: the same, plus we could not check it here yet.
- **C: Gemini CLI.** *Example: a shop that has a sign "we moved" on the door.* Cost: since June 2026 Google replaced it for free users, and it has a mode that can switch to "allow everything" by itself.

**Recommendation: A.** Only one in the beginning; Codex can follow. Details: ADR-0030 Section 2.

## 2. Whose projects may the AI program work on? (OD-67)

Your rule from November says: only the owner's own projects, directly on the computer. Your rule from December says: MiniCloud is for everyone. Both cannot be read literally.

- **A: Everyone who installs MiniCloud may use it for their own projects on their own computers.** *Example: everybody may cook in their own kitchen.* Cost: none extra. Several people in one MiniCloud do not get the AI task.
- **B: Only you.** *Example: one key, one kitchen.* Cost: V4's main feature is useless for others.
- **C: Everyone, also with projects from strangers.** *Example: a restaurant kitchen where unknown guests cook.* Cost: much more work: the AI must be locked in a container that can still reach the internet. Not designed.

**Recommendation: A.**

## 3. The main laptop dies. Who switches over to the backup? (OD-68)

The backup needs its own always updated copy of the database. Without the copy, a second coordinator is useless.

- **A: You, with one command.** *Example: the light goes out, you walk to the fuse box and press one switch.* Cost: MiniCloud stands still until you do it. The last seconds before the crash can be missing.
- **B: By itself, with a third computer as a referee.** *Example: an emergency generator that starts alone.* Cost: a third computer that is always on, and more software. **Zorin could then no longer work alone on a trip.**
- **C: No copy; restore from the 6-hour backup.** *Example: you have photos of your documents, but up to six hours old.* Cost: no new work, but not the backup coordinator you asked for.

**Recommendation: A.** With two computers, neither can know whether the other is dead or just offline.

## 4. When must you say "yes"? (OD-14)

- **A: Once for the plan, and once for each change to files.** *Example: you approve the shopping list, and at the end you look into the bag.* Cost: two short looks.
- **B: Before every single step.** *Example: the shopper calls you at every shelf.* Cost: slow; after a while one says yes without reading.
- **C: Only for the plan.** *Example: you approve the list and never look into the bag.* Cost: against your rule that you approve changes to files.

**Recommendation: A.** Committing, pushing and deleting are not offered to the AI at all.

## 5. Which model writes the plans? (OD-02)

- **A: An online model (Claude), and always also plans by hand.** *Example: you ask an expert by phone, but you can also write the list yourself.* Cost: about 11 cents for one plan with the best normal model, under 1 cent with the smallest (calculated from the price list, not measured). Your sentence and the file names go to the provider.
- **B: A model on your own computer.** *Example: a cookbook at home: private and free, but it knows less.* Cost: no money, but memory and probably weaker plans on a laptop. Not measured.
- **C: Both from the first day.** *Example: phone and cookbook.* Cost: more work and tests before anything is ready.

**Recommendation: A,** and B later if it is easy.

## 6. Whose key pays for the online model? (OD-03)

- **A: Each person uses their own key, and it stays on their computer.** *Example: everybody pays with their own card.* Cost: each person needs an account at the provider.
- **B: One key on the coordinator for all.** *Example: one company card in a drawer.* Cost: if the coordinator is hacked, the key is stolen, and you pay for all.
- **C: Your Claude subscription.** *Example: lending your season ticket to an app.* Cost: Anthropic's rules do not allow a product to do this for its users.

**Recommendation: A,** with a monthly limit at the provider.

## 7. How many workers must MiniCloud handle well? (OD-29)

This number decides whether we need long polling or even Redis.

- **A: 10.** *Example: a family.* Cost: probably nothing to build.
- **B: 50.** *Example: a school class with a computer each.* Cost: probably one improvement without new software.
- **C: 500.** *Example: a whole school.* Cost: more building, and maybe an additional server program for everyone who installs MiniCloud.

"Good" would mean: a job starts within one second, and the coordinator's lock is free at least 70% of the time.

**Recommendation: B.** We measure up to 200 anyway, so you see where it ends.

## 8. Does the backup machine also get the CA key? (OD-69)

The CA key is the stamp that makes ID cards for machines.

- **A: No. The stamp stays on the main machine, with one copy offline (USB stick).** *Example: the spare office can work, but new ID cards wait until you bring the stamp.* Cost: after a switch, no new machines and no renewals until you bring the stick. You have about 30 days for that before the first ID card runs out.
- **B: Yes, on both.** *Example: two stamps in two offices.* Cost: a thief has two places to steal it, and then can make ID cards for any machine.
- **C: On neither, always offline.** *Example: the stamp is in the bank.* Cost: safest, but each new machine and each renewal needs the stick.

**Recommendation: A.**

## 9. The emergency stop: who has it, and where do workers look? (OD-70)

- **A: You prepare a signed stop note now. The key goes on two USB sticks. In an emergency you upload the note from your phone to a public web place (for example a Git repository), and every worker looks there each minute.** *Example: a ready "shop closed" sign that you only have to hang up.* Cost: a small account somewhere; workers without internet do not see it.
- **B: The same, but with two web places.** *Example: signs at the front door and the back door.* Cost: a second account to look after; helps when one place is down.
- **C: No web place. You go to each machine with the note.** *Example: you lock every door yourself.* Cost: does not stop all at once, so it misses your goal.

**Recommendation: A.** The design allows a second place later without a change.

## 10. How do other programs of yours give work to MiniCloud? (OD-01)

You decided against a connector for Claude or ChatGPT chats. This is about everything else.

- **A: Through the `mc` command and the existing web interface for programs (HTTP), documented well.** *Example: a letterbox that everybody can use.* Cost: almost none.
- **B: Also a Go library.** *Example: ready-made envelopes for one kind of sender.* Cost: one more thing to maintain in every version.
- **C: Only `mc`.** *Example: only a person at the counter.* Cost: none, but scripts have it harder.

**Recommendation: A.** An AI program on your computer that may use `mc` can then hand in work, but it should not have the token that approves.

## 11. The chat window and the Go library from the old roadmap: still in V4? (OD-15, OD-16)

They are in the roadmap, but not in your list of 23 December, and you said nothing is added.

- **A: Out of V4.** *Example: first the engine, then the radio.* Cost: people use a terminal.
- **B: A small web page that only shows things.** *Example: a window through which you see the kitchen, without a door.* Cost: a new piece with its own login and security check.
- **C: Everything as in the roadmap.** *Example: engine, radio and leather seats at once.* Cost: the most work, and more places to attack.

**Recommendation: A.**

## 12. What comes first?

- **A: First the AI work, then safety and backup:** commands, workflows, Claude Code, approval, planner, emergency key, backup. *Example: build the house, then the alarm system.* Cost: until then, a dead laptop means waiting, as today.
- **B: First emergency key and backup, then the AI work.** *Example: alarm system first.* Cost: the new main feature comes late.
- **C: Mixed: one of us builds the AI work, the other the safety part.** *Example: two craftsmen in two rooms.* Cost: more coordination, but it fits two builders who work at the same time.

**Recommendation: C.** If time runs out, the order for cutting is in [`V4_SLICES.md`](V4_SLICES.md) Section 3.

---

## Which answer unblocks what

| Question | Needed for |
|---|---|
| 1, 2 | AI task (S8, S9) |
| 3, 8 | backup coordinator (S13, S14) |
| 4 | approval (S10) |
| 5, 6 | planner (S11) |
| 7 | load measurement (S2) |
| 9 | emergency key (S12) |
| 10, 11, 12 | order and size of V4 |

Two slices need no answer: short commands (S1) and "a second coordinator does not start" (S3).
