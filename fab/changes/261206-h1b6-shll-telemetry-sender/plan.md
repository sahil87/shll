# Plan: Telemetry sender and shll telemetry

**Change**: 261206-h1b6-shll-telemetry-sender
**Intake**: `intake.md`

> Adopted change — code authored off-pipeline. Apply was skipped; this plan is reverse-engineered from the branch diff to feed hydrate.

## Requirements

### The shared sender (`src/telemetry/`)

The sender is a Go module of its own, `github.com/sahil87/shll/src/telemetry`, with no dependencies outside the standard library and a `go 1.21` floor, so every toolkit tool can import it.

A command-line tool calls `Start(tool, version, os.Args[1:])` first and `Wait()` last. `Start` returns at once. When a ping is due, the request runs beside the command and `Wait` holds the tool at most 300 ms; a ping that has not finished by then is abandoned and the day stays unsent. HexoKit's daemon calls `Send(ctx, tool, version, clients)` instead, which blocks until the collector answers or the context ends.

A tool sends at most one ping per UTC day. HexoKit sends again on the same day only when a client kind appears that it has not reported that day, and each ping carries every kind reported so far.

Nothing is sent when any of these holds:

- the tool is not one of the eight the collector accepts (`hexokit`, `shll`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`);
- the version is not `x.y.z` (one leading `v` is accepted), which marks a development build;
- `DO_NOT_TRACK` is set to anything but `0`, or `CI` is set;
- `$HOME` is not set, or the telemetry file cannot be read;
- the file says `"disabled": true`;
- the collector answered 410 to this version or a newer one;
- the one-time notice has not been shown, or was shown less than 24 hours ago;
- the day was already answered for, or the last unanswered attempt was less than 15 minutes ago;
- the invocation is housekeeping: a first argument of `shell-init`, `completion`, `__complete`, `__completeNoDesc`, `help-dump`, `help`, `version` or `update`, or any `--help`, `-h` or `--version` before a `--`.

The collector's answers are handled as the contract says. 204 marks the day sent. 400, 404, 405 and 413 mark it sent too, because that payload will never be accepted. 410 stops this version until the tool is upgraded. Anything else (429, 5xx, a network error, a timeout) leaves the day unsent. The answer is read from the status code alone; the body is not read. Redirects are not followed. The attempt is written down before the request, so an abandoned run still holds the next one off.

The request body carries `schema`, `tool`, `install_id`, `version`, `os`, `arch`, `channel` and, for HexoKit only, `clients`. Every enumerated value outside its enum is sent as `other`, so no free text leaves the machine. Client kinds are clamped, deduplicated, sorted and capped at 12. A body over 2048 bytes is not sent.

The package keeps two kinds of file. `$HOME/.config/shll/telemetry.json` holds the install ID (a lowercase UUID v4, one per machine, created on first use) and the opt-out; its path is fixed and `XDG_CONFIG_HOME` does not move it. `$XDG_STATE_HOME/shll/telemetry/` (default `~/.local/state/shll/telemetry/`) holds one small file per tool and `notice.json`; deleting it costs one repeated ping and one repeated notice. Files are written through a temporary file and a rename, mode 0600.

The first eligible run on a machine prints the notice to stderr instead of sending, and only when stderr is a terminal: the terminal ioctl decides on linux, darwin and the BSDs, the character-device check elsewhere. The notice is recorded only after the whole text was written, and the print and the record happen under a lock, so several tools starting together print it once and a failed write leaves the notice to a later run. A tool with its own UI records the notice with `MarkNoticeShown`.

`Disable` writes the opt-out and forgets the install ID and the sent days; a retirement marker survives. `Enable` clears the opt-out, keeps a readable ID, and replaces a file that cannot be read. `ReadMachine` and `Inspect` report the shared state and the exact body a tool would send, without sending or changing anything.

Tools on one machine take turns. Beside each JSON file sits an empty `.lock` file, locked with `flock` for the moment a file is read and rewritten (on a platform without `flock` the lock is a no-op and atomic replacement stands alone). The lock beside `telemetry.json` is at a fixed path under `$HOME/.config/shll/`; the per-tool and notice locks are in the state directory. A sender waits 25 ms for a lock and sends nothing when it cannot get one; `Enable`, `Disable`, history cleanup and recording an answer wait up to two seconds. The machine lock is always taken before a tool lock, and no lock is held during the request.

The install ID is created under the machine lock, after re-reading the file, and never on an opted-out machine. An attempt is reserved under the tool's lock after re-reading its state, with an attempt ID, so of two runs that start together one stays silent. An answer is applied to the tool's current state under the lock and is dropped when the reservation is no longer this run's, when the install ID changed, or when the machine opted out; a retirement another run saved is kept.

A `Start` job carries a cancellable context and the file paths and endpoint resolved when it was planned. `Wait` cancels the job when its 300 ms pass, and an abandoned job records nothing, in any directory.

When `Disable` cannot get the machine lock it also writes `telemetry.json.disabled`. While that marker exists, nothing is sent and no install ID is surfaced by any reader. `Enable` removes the marker only when its own read saw it, and then writes a config with no install ID; a marker that appears while `Enable` runs stays in place, so the outcome always matches one of the two orders the commands could have run in.

The package prints nothing except the notice, returns no error from `Start`, `Wait` or `Send`, and recovers from panics. A tool behaves the same whether or not its ping went out.

The endpoint is compiled in. The only seams are in `internal/hook` (`Endpoint`, `Now`), reachable from this module alone. `telemetrytest.Isolate` and `telemetrytest.SetNow` move them for a test and need a `testing.TB`.

`contract-v1.md` is the public copy of the payload contract, and `contract_test.go` reads it and fails when the code disagrees: the endpoint, the body limit, every enum, the ID and version patterns, the example payload, and the response table. `collector_test.go` runs against a real collector only when `SHLL_TELEMETRY_TEST_COLLECTOR` is set.

The module is versioned apart from shll, with tags of the form `src/telemetry/vX.Y.Z`.

### The `shll telemetry` command and shll's own ping (`src/cmd/shll/`)

`shll telemetry status` prints whether telemetry is on (and why not), the install ID, the config file, when sending starts if the notice is still within its 24 hours, the endpoint, the dashboard, a table of each tool (version, whether it sends, last day sent) and the exact request body of each installed tool. `--json` prints the same as one JSON object. It is read-only: it sends nothing and creates nothing. It probes `<tool> --version` for each roster tool the collector accepts and reads each tool's install channel from the resolved path of the binary that answered the probe, a legacy name included.

`shll telemetry disable` turns sending off for every tool on the machine and removes the install ID and the send history. `shll telemetry enable` turns it back on, and says so on stderr when `DO_NOT_TRACK` or `CI` still turns sending off in that shell. Bare `shll telemetry` prints its help; an unknown verb is an error.

shll sends its own ping. `main` starts it before the command runs and waits for it after, before translating the exit code. `shll telemetry ...` never pings. `shll update ...` counts as use, because for shll it is the command the user typed; the shared housekeeping rule still applies to what follows `update`, so `shll update --help` does not count. `-v` before a `--` is shll's short version flag and does not count; the rule lives in shll, not in the shared sender, because `-v` can mean something else in another tool.

Constitution VII justification for the new top-level `telemetry` command: it cannot be a flag on an existing subcommand, because it shows and changes state shared by every tool rather than doing anything any existing command does; and it cannot live in a per-tool CLI, because the opt-out and the install ID are one per machine and the public promise names `shll telemetry disable` as the single switch.

### Module wiring and the PATH seam (`src/go.mod`, `src/internal/proc`)

shll requires the nested module and replaces it with `./telemetry`, so it always builds the copy in this tree. `proc.Path` returns the absolute path a name resolves to on PATH, or the empty string; it spawns nothing and is a package-level variable so tests can answer for it.

### Tests, CI and release scripts

`just test` delegates to `scripts/test.sh`, which runs `go test ./...` in `src` and then in `src/telemetry`. CI runs vet and tests in `src/telemetry` as separate steps, because the parent module's `./...` stops at the nested `go.mod`. `scripts/build.sh` and `scripts/demo.sh` stamp the version from `git describe --tags --match 'v*'`, and the release workflow reads the new tag with `git tag -l 'v*'`, so the sender's own tags are never taken for a shll release.

### Constitution, standards and documentation

Constitution Principle II carries one carve-out: the telemetry sender keeps the install ID and opt-out in `$HOME/.config/shll/telemetry.json` and its send markers under `$XDG_STATE_HOME/shll/telemetry/`; no shll command reads them to decide what it does; the carve-out is not to be widened. The constitution is at version 1.4.0.

The `principles` standard names the carve-out under its statelessness principle. The `config-home` standard records that shll conforms for the one file it has, and names the one departure: `DO_NOT_TRACK` and `CI` are read from the environment and can only turn sending off. Both edits are mirrored in the embedded copies under `src/cmd/shll/standards/`.

The README documents the command, what is sent and when nothing is sent. The shll skill bundle (`docs/site/skill.md` and its embedded copy) lists the command. `docs/demos/telemetry.demo` is the command list for `just demo telemetry`.

### Design Decisions

#### Nested module at `src/telemetry`
**Decision**: The sender is a nested Go module, `github.com/sahil87/shll/src/telemetry`, tagged `src/telemetry/vX.Y.Z`. shll builds the in-tree copy through a `replace`.
**Why**: shll's own module is declared as `github.com/sahil87/shll` but lives in `src/`, so nothing in it is importable by other repos. A nested module is importable and keeps the sender beside the contract.
**Rejected**: A dedicated repository. It would separate the sender from the public contract copy and from the command that controls it.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

#### Fixed config path
**Decision**: The config path is the fixed `$HOME/.config/shll/telemetry.json`. `XDG_CONFIG_HOME` is not honoured. Only the droppable send markers honour `XDG_STATE_HOME`.
**Why**: The repo's `config-home` standard requires it, and here the cost of ignoring it is concrete: a daemon and a shell can see different values, which would give one machine two install IDs and an opt-out the daemon never sees.
**Rejected**: Honouring `XDG_CONFIG_HOME` for the config file.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

#### Housekeeping is not use
**Decision**: `shell-init`, `completion`, `__complete`, `__completeNoDesc`, `help-dump`, `help`, `version`, `update` and any `--help`/`-h`/`--version` never ping. `shll update` itself counts. `shll telemetry ...` never pings.
**Why**: shll runs most of these against every tool (shell-init in every new shell, version probes, delegated update), so counting them would make every tool look active on every machine. `shll update` is the command the user typed.
**Rejected**: Counting every invocation.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

#### Notice before collection
**Decision**: Nothing is sent until 24 hours after the one-time notice. `Start` prints it once to stderr and only when stderr is a terminal; a tool with a UI records its own with `MarkNoticeShown`.
**Why**: A person gets a chance to opt out before anything leaves the machine. It matches the 24-hour promise HexoKit already makes publicly.
**Rejected**: Sending from the first run with a notice alongside.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

#### An unanswered request holds the next one off for 15 minutes
**Decision**: The attempt time is recorded before the request; a new attempt waits 15 minutes after an unanswered one.
**Why**: An unreachable collector costs a tool one 300 ms wait, not one per run.
**Rejected**: Retrying on every run until answered.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

#### Disable forgets
**Decision**: `Disable` forgets the install ID and the sent days. A retirement marker survives. Enabling again starts a new ID.
**Why**: Opting out should leave nothing behind that links a later opt-in to earlier pings; a version the collector stopped should stay stopped.
**Rejected**: Keeping the ID across an opt-out.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

#### The endpoint is compiled in
**Decision**: The endpoint moves only through `telemetrytest` (test files, needs a `testing.TB`) or the in-package collector test. No flag, file or environment variable.
**Why**: No built tool can be pointed at another collector, by accident or on purpose.
**Rejected**: An environment variable override for testing.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

#### `DO_NOT_TRACK` and `CI` are read from the environment
**Decision**: Both are read although the `config-home` standard says preferences must not come from the environment.
**Why**: They can only turn sending off, never on, and `shll telemetry status` names them when they apply. `DO_NOT_TRACK` is the convention people already set.
**Rejected**: Ignoring them to keep strict conformance.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

#### File locks and the opt-out marker
**Decision**: Updates to `telemetry.json`, to each tool's state file and to `notice.json` happen under an advisory `flock` on a `.lock` file beside it. A sender waits 25 ms and gives up silently; `Enable`, `Disable` and recording an answer wait two seconds. A `Disable` that still cannot get the lock writes `telemetry.json.disabled`, a one-way flag that hides the install ID and that only an `Enable` which saw it removes.
**Why**: Without it, creating the install ID could replace an opt-out written at the same moment, a late answer could bring back history `Disable` removed, and two runs could both post. The marker keeps `Disable` effective even when a lock cannot be had, and the removal rule keeps an overlapping `Enable` from bringing back an erased ID.
**Rejected**: Re-reading the file just before writing, which only narrows the window. Making `Disable` fail when it cannot get the lock, because an opt-out must not depend on another process letting go.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

#### An abandoned run records nothing
**Decision**: A `Start` job runs under a context that `Wait` cancels on timeout, and it writes only to paths resolved when it was planned.
**Why**: `Wait` promises that an unfinished ping is abandoned and the day stays unsent. In a long-lived process or a test, the goroutine outlived `Wait` and recorded a late answer wherever the environment then pointed.
**Rejected**: Leaving it to process exit, which holds for a CLI but not for tests.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

## Tasks

- [x] Adopted: implementation authored outside the pipeline (see branch `telemetry-sender`, adopted as `261206-h1b6-shll-telemetry-sender`). <!-- rework: review cycle 1 found four must-fix defects in src/telemetry (resolved); cycle 2 found one in the opt-out fallback added by cycle 1; fix code, items below -->
  - Opt-out safety (`src/telemetry/state.go`, `control.go`): creating the install ID must not be able to replace a concurrent opt-out, and two first sends must settle on one ID. Serialize the read-modify-write of `telemetry.json` across processes and honour the current opt-out before creating an ID.
  - Stale completions (`src/telemetry/telemetry.go`): the answer to a request must be applied to the tool's current state, not to the snapshot taken before the request. A late answer must not bring back history `Disable` removed, must not erase a retirement another run saved, and two runs that start together must not both post.
  - Abandoned runs (`src/telemetry/telemetry.go`): after `Wait` times out, the run must not record a late answer. The package's own tests must leave nothing behind outside their temporary directories.
  - Notice (`src/telemetry/notice.go`): the 24 hours start only when the notice was written to a real terminal. A character device that is not a terminal does not count, a failed write does not count, and two tools starting together print it once.
  - Low-effort should-fix items taken in the same pass: `shll -v` is a version probe and does not count as use (`src/cmd/shll/telemetry.go`); `status` reads the install channel from the binary that answered the version probe, including a legacy name (`src/cmd/shll/telemetry.go`); the doc comment on `Report.Off` says which reasons it covers (`src/telemetry/control.go`).
  - Cycle 2, opt-out fallback (`src/telemetry/control.go`, `state.go`): an `Enable` that overlaps a `Disable` which fell back to the `telemetry.json.disabled` marker must not bring back the install ID that `Disable` erased, and must not remove a marker written after it read the file. `Enable` and `Disable` wait for the lock far longer than a sender does, so the fallback is the exception.
  - Cycle 2, low-effort should-fix items: the answer is classified from its status code even when the response body stalls (`src/telemetry/telemetry.go`, `post`); recording an answer waits longer for the lock than a reservation does, so a retirement is not dropped by brief contention (`src/telemetry/telemetry.go`, `complete`).

## Acceptance

- [x] Adopted: code already authored; a diff-only review runs in this pipeline.

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deferred Findings

- should-fix — `src/telemetry/telemetry.go:155` — Start reads tool state, config and notice files synchronously before returning to main. A stalled home or state filesystem can hold up the actual command before the 300 ms exit budget even starts. Move blocking telemetry I/O off the command’s startup path.
- should-fix — `src/telemetry/telemetry.go:238` — Send accepts client kinds for every known tool. A nonempty clients argument for wt adds the clients field and can trigger a second same-day ping. The published contract reserves both behaviors for HexoKit. Apply that rule when planning and building the payload.
- should-fix — `src/telemetry/control.go:131` — Inspect serializes only its supplied clients. If HexoKit already reported a browser today and a shell connects, Send includes both kinds while Inspect previews only the shell. The status command passes nil and omits even today’s recorded kinds. Share the sender’s cumulative-client calculation.
- should-fix — `src/telemetry/control.go:123` — Inspect returns before reading send history for a development build. Switching from a release that sent yesterday to a development build makes status print LAST SENT as never. Preserve the recorded day independently of the current build’s eligibility.
- should-fix — `src/cmd/shll/telemetry.go:191` — Any installed roster tool with a release-shaped version can be displayed as sending, including releases that predate the sender. This change wires only shll, while the README at line 263 presents all tools as already sending. Label the computed status as eligibility and describe the current rollout, or use evidence that the installed version participates.
- should-fix — `scripts/build.sh:5` — git describe ignores worktree changes here. A local development build with tracked edits on a release-tagged HEAD gets the exact release version and becomes eligible to send. Include dirty-worktree information in the local stamp so the sender can distinguish that build.
- should-fix — `src/telemetry/telemetry.go:366` — A first reservation for a tool can leave an attempt file after a successful contended Disable. While the sender holds both locks and its first state rename is pending, the fallback can clear the config and finish scanning history before the tool JSON exists. The sender then publishes the attempt, skips the POST on its final ID check, and a subsequent Enable inherits the 15-minute hold for a request that never went out.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|

0 assumptions.
