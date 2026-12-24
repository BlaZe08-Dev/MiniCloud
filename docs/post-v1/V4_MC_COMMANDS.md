# V4: shorter `mc` commands

Status: **[Proposed]**, designed, not executed (V4-0-DESIGN, 2026-12-24). Owner decision 2026-12-23: simpler commands, so that nobody has to look them up. "Today" was read from `cmd/mc/main.go` and `cmd/mc/admin.go` at `0165f8a`.

## Rules

1. One verb and one thing: `mc stop 7f3a`.
2. **Every old command keeps working,** with the same output and exit codes. Scripts do not break. Old ones move to `mc help all`.
3. No JSON on the command line for a common task.
4. An ID can be shortened to its unique first characters (4 or more). `last` means the newest job or workflow this client started. If several match, `mc` lists them and does nothing.
5. `mc` alone shows the six commands people need most. A typing mistake gives one suggestion and runs nothing.
6. `--json` on every reading command, for scripts.
7. Anything that stops, removes or approves says what it will do. It asks first if it cannot be undone.

## Old to new

| Task | Today | New | Needs on the server |
|---|---|---|---|
| Set up this computer | four or five environment variables | `mc setup` (asks for address, CA file, token file; saves the **paths**, never the token) | nothing |
| Is everything well? | `mc workers`, and guessing | `mc status` | nothing |
| Run a test job | `mc submit --task echo --payload '"hello"'` | `mc run echo hello` | nothing |
| Wait some seconds | `mc submit --task sleep --payload '{"duration_ms":5000}'` | `mc run sleep 5s` | nothing |
| Compute a hash loop | `mc submit --task sha256_loop --payload '{"iterations":1000,"input":"x"}'` | `mc run sha256_loop x --times 1000` | nothing |
| Run a container | `mc submit --task container --payload '{...}'` | `mc run container <image@digest> -- go test ./...` | nothing |
| Ask for memory | not possible in `mc` | `mc run ... --memory 2GB` | nothing, the API has it |
| See my jobs | not possible | `mc list` | **new route** `GET /v1/jobs`, own jobs only, in pages |
| See one job | `mc get <id>` and `mc attempts <id>` | `mc show <id>` | nothing |
| Wait for a job | not possible | `mc wait <id>` (exit code 0 only if it succeeded) | nothing |
| Stop a job | not possible in `mc`, only over the API | `mc stop <id>` | nothing, the route exists |
| See machines | `mc workers`, `mc admin node list` | `mc machines` | nothing |
| Add a machine | `mc admin enroll-token create`, then `mc admin node approve <id> --fingerprint ...` | `mc machines add`, `mc machines approve <id>` (shows the fingerprint and asks) | nothing |
| Pause a machine | `mc admin worker drain <id>` | `mc machines pause <id>` | nothing |
| Go on | `mc admin worker undrain <id>` | `mc machines resume <id>` | nothing |
| Remove a machine | `mc admin node revoke <id>` | `mc machines remove <id>` (asks) | nothing |
| Give a person access | `mc admin client create`, then `mc admin token create --client ...` | `mc people add <name>` (prints the token once) | nothing |
| Take access away | `mc admin client revoke <id>` | `mc people remove <name>` (asks) | nothing |
| See who did what | `mc admin audit --since 24h` | `mc history` | nothing |

## New in V4

| Task | Command | From |
|---|---|---|
| Let the AI write a plan | `mc plan "add a test for the login page"` | ADR-0031 |
| See what would be sent to the model | `mc plan --show "..."` | ADR-0031 |
| Check and run a plan | `mc run plan.json` (shows it, asks for a yes) | ADR-0029, ADR-0031 |
| Look at a change | `mc review last` | ADR-0030 |
| Say yes or no | `mc approve last`, `mc reject last` | ADR-0030 |
| Put the change into my folder | `mc apply last` (new branch) | ADR-0029 |
| Try the failed steps again | `mc retry last` | ADR-0029 |
| Take over on the backup machine | `mc takeover` | ADR-0032 |
| Prepare the emergency notice | `mc emergency setup`, `mc emergency check` | ADR-0032 |

`mc run <name>.json` means a plan and anything else a task; task names have no dot, so there is no mix-up. `approve` refuses `last` when more than one approval is waiting, and it always prints the name and the hash of what is approved.

## One line per common wish

```text
mc run echo hello
mc list
mc show last
mc stop last
mc plan "fix the typo in the start page"
mc run plan.json
mc review last
mc approve last
mc apply last
mc machines
```

## Settings file

`~/.config/minicloud/config.json` holds address, CA file path and token **file path**. Environment variables win over the file, and options win over both, so today's setups do not change. `mc` refuses a token file that others can read.

## Tests (planned)

- `TestMC_OldCommandsUnchanged` (planned: output and exit code of each old command against a stored copy)
- `TestMC_EveryRowOfTheTable` (planned: new and old command send the same request)
- `TestMC_ShortIDAmbiguousDoesNothing` (planned), `TestMC_TypoRunsNothing` (planned)
- `TestAPI_ListJobs_OnlyOwn` (planned), `TestAPI_ListJobs_PageLimit` (planned)
- `TestMC_SetupNeverStoresToken` (planned)
- A gate row: a person who never used MiniCloud does five tasks with only `mc help`. What they had to look up is written down.
