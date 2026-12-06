# Intake: Telemetry sender and shll telemetry

**Change**: 261206-h1b6-shll-telemetry-sender
**Created**: 2026-12-06

## Origin

> Adopted from the branch `telemetry-sender` (no PR yet). The code was authored off-pipeline and is being brought in via `/fab-adopt`; this intake is reconstructed from the branch diff plus facts the change's owner pre-confirmed through the orchestrating session.

This is step S1 of the shll telemetry v2 plan (a private planning document, not linked here): build the sending side. A collector is already live at `POST https://telemetry.shll.ai/v1/ping` and accepts eight tools (`hexokit`, `shll`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`). The public dashboard is https://telemetry.hexokit.com. This change adds the shared Go sender every tool will import, the `shll telemetry status|enable|disable` command, shll's own daily ping, and the public copy of the payload contract.

Interaction mode: one-shot adoption. The human-confirmation checkpoint was answered ahead of time: Origin, Why, What Changes and the eight design decisions below were supplied as confirmed facts, so nothing here is an open question.

## Why

The toolkit wants to count, publicly, how many machines actively use each tool, with a privacy promise small enough to state in a few lines. Without a sender, the collector and the dashboard have nothing to show.

The sending rules are the part that must not drift: when to ping, when to stay silent, the opt-out, the notice, and how to react to each answer from the collector. If each of the eight tools wrote its own sender, those rules would exist in eight repos and the public promise would be only as good as the weakest copy. One library means the rules exist once, are pinned to the published contract by a test, and change in one place.

shll is the natural home for the switch. The opt-out and the install ID are one per machine, not one per tool, so the command that shows and changes them belongs in the meta-tool rather than in any single tool's CLI.

## What Changes

### `src/telemetry/`: the shared sender, a nested Go module

A new module, `module github.com/sahil87/shll/src/telemetry`, standard library only, `go 1.21`.

- `telemetry.go` holds the entry points and the rules.
  - `Start(tool, version, args) *Run` and `(*Run).Wait()` for command-line tools. `Start` returns at once; the request runs beside the command; `Wait` holds the tool at most 300 ms. `Wait` on a nil `Run` returns at once.
  - `Send(ctx, tool, version, clients) (Outcome, Reason)` for HexoKit's daemon. It blocks until the collector answers or `ctx` ends, and sends again on the same day only for a client kind not yet reported; each ping carries the cumulative set.
  - `Housekeeping(args) bool` reports whether an invocation does not count as use.
  - `Reason` values say why nothing is sent (`ReasonUnknownTool`, `ReasonDevBuild`, `ReasonDoNotTrack`, `ReasonCI`, `ReasonNoHome`, `ReasonConfig`, `ReasonDisabled`, `ReasonRetired`, `ReasonNoNotice`, `ReasonGrace`, `ReasonSentToday`, `ReasonRetryLater`).
  - `Outcome` values say what one attempt came to: `Skipped`, `Sent` (204), `Rejected` (400, 404, 405, 413: the day counts as sent, the payload is never retried), `Retired` (410: this version stops), `Failed` (429, 5xx, network error, timeout: the day stays unsent).
  - Constants: `Endpoint`, `Dashboard`, `NoticeGrace` (24 h). Unexported: a 300 ms exit wait, a 5 s request timeout, a 15 minute retry hold. The answer is read from the status code alone. Redirects are not followed.
  - The package never returns an error to the caller from `Start`/`Wait`/`Send` and recovers from panics, so a tool behaves the same whether or not its ping went out.
- `payload.go` holds the request body (`schema`, `tool`, `install_id`, `version`, `os`, `arch`, `channel`, optional `clients`), the contract's enums, `Client`, `Tools()`, `Channel(exe)` (`brew` when the binary resolves into a Homebrew Cellar, else `other`), release-version parsing (`x.y.z` with one optional leading `v`; anything else is a development build), and client normalisation (clamp to enum, dedupe, sort, cap at 12). A value outside its enum is sent as `other`, so no free text leaves the machine.
- `state.go` holds the files. `ConfigPath()` is the fixed `$HOME/.config/shll/telemetry.json` (`install_id`, `disabled`). `StateDir()` is `$XDG_STATE_HOME/shll/telemetry` (default `~/.local/state/shll/telemetry`), with one small file per tool (`day`, `clients`, `attempt`, `retired`) and `notice.json`. Writes go through a temporary file and a rename; files are mode 0600. The install ID is a lowercase UUID v4 created on first use.
- `notice.go` holds the `Notice` text, `showNotice` (prints once to stderr, only when stderr is a terminal, and records the notice only after the whole text was written, under a lock so several tools starting together print it once) and `MarkNoticeShown(at)` for a tool with its own UI.
- `control.go` holds `Enable()`, `Disable()`, `ReadMachine() Machine` and `Inspect(tool, version, exe, clients) Report` (the exact body a tool would send, without sending or changing anything).
- `lock_unix.go` and `lock_other.go` hold `lockFile`, an advisory `flock` on a `.lock` file beside each JSON file (a no-op where `flock` is missing). `terminal_linux.go`, `terminal_bsd.go` and `terminal_other.go` hold `isTerminal`: the terminal ioctl on linux, darwin and the BSDs, the character-device check elsewhere.
- `internal/hook` holds the two seams tests replace: `Endpoint` and `Now`. It is internal to the module, so an importing tool cannot reach it.
- `telemetrytest/` exports `Isolate(t, endpoint)` and `SetNow(t, now)`. It is the only way to move the endpoint and it needs a `testing.TB`.
- `contract-v1.md` is the public copy of the payload contract. Its body below the header note is not this repo's to edit.
- `README.md` documents the module for importing tools.
- Tests: `telemetry_test.go` (the rules above), `contract_test.go` (reads `contract-v1.md` and fails when the code and the contract disagree: endpoint, body limit, enums, patterns, example payload, response handling, largest payload), `concurrency_test.go` and `lock_unix_test.go` (abandoned runs, stale answers, opt-out races, lock contention), `terminal_linux_test.go`, `telemetrytest/telemetrytest_test.go`, and `collector_test.go`, which runs against a real collector only when `SHLL_TELEMETRY_TEST_COLLECTOR` is set and is skipped otherwise.

### `src/cmd/shll/`: the `shll telemetry` command and shll's own ping

- `telemetry.go` adds `newTelemetryCmd()` with three verbs.
  - `shll telemetry status [--json]`: whether telemetry is on (and why not), the install ID, the config file path, when sending starts, the endpoint, the dashboard, and per tool: version, whether it sends, the last day sent, and the exact request body. Read-only; it sends nothing and creates nothing. It probes `<tool> --version` for each roster tool the collector accepts.
  - `shll telemetry disable`: writes `{"disabled": true}`, forgets the install ID and the sent days.
  - `shll telemetry enable`: clears the opt-out; notes on stderr when `DO_NOT_TRACK` or `CI` still turns sending off in this shell.
  - Bare `shll telemetry` prints its help.
- `startTelemetry(args)` decides whether an invocation of shll counts: `shll telemetry ...` never pings; `shll update ...` counts (the leading `update` is dropped before the shared housekeeping check); `-v`, shll's short version flag, does not count; everything else goes through `telemetry.Start`.
- `version.go` gains `probeToolVersionWithName`, which also returns the binary name that answered the version probe, so `status` reads the install channel of that binary (a legacy `rk` or `run-kit` included).
- `main.go` starts the ping before `rootCmd.Execute()` and calls `Wait()` after it, before the exit code is translated.
- `root.go` registers the command and lists it in the root help.
- `telemetry_test.go` covers status text and JSON, that the printed payload is what is sent, disable/enable, which invocations count, that a development build sends nothing, and the root help line.

### `src/go.mod` and `src/internal/proc`

- `src/go.mod` requires `github.com/sahil87/shll/src/telemetry v0.0.0` and `replace`s it with `./telemetry`, so shll always builds the in-tree copy.
- `src/internal/proc/proc.go` gains `proc.Path`, a PATH lookup seam that returns the resolved path (or `""`) and spawns nothing. `status` uses it to work out each tool's install channel.

### Build, test and release scripts

- `scripts/test.sh` (new), `justfile` and `.github/workflows/ci.yml`: tests and vet now also run in `src/telemetry`, because a nested module is outside `./...` of the parent.
- `scripts/build.sh`, `scripts/demo.sh` and `.github/workflows/release.yml`: tag lookups now match `v*` only. The module will be tagged `src/telemetry/vX.Y.Z`, and those tags are not shll releases.

### Constitution and standards

- `fab/project/constitution.md`: Principle II gains one carve-out for the telemetry files; version 1.3.0 → 1.4.0.
- `docs/site/standards/principles.md` and `docs/site/standards/config-home.md`, plus their synced embedded copies under `src/cmd/shll/standards/`: one clause each, recording the carve-out and shll's conformance.

### Documentation and evidence

- `README.md`: a `shll telemetry` section, the composition table row, the contract link, and the statelessness sentence.
- `docs/site/skill.md` plus the embedded copy `src/cmd/shll/skill/skill.md`: one capability line.
- `docs/demos/telemetry.demo`: the command list for `just demo telemetry`.
- `docs/memory/ci/demo.md`: the version-stamp sentence already carries `--match 'v*'`.

### Fixes made during review

The pipeline's review ran three passes and found five defects, all in how concurrent tools and late answers were handled. Each is fixed, with tests, and the exported API is unchanged.

- Creating the install ID could replace an opt-out written at the same moment, and two first sends could settle on different IDs. The read-modify-write of `telemetry.json` now happens under a lock, after re-reading the file, and an opted-out machine gets no ID.
- The answer to a request was applied to the state read before the request. It is now applied to the current state under the tool's lock, and dropped when the reservation is no longer this run's, the install ID changed, or the machine opted out. Two runs that start together no longer both post.
- After `Wait` timed out, the request and its writer kept running; in the package's own tests that wrote a state file into the developer's real state directory. A `Start` job now carries a cancellable context and the paths and endpoint resolved when it was planned; `Wait` cancels it, and an abandoned job records nothing.
- The 24 hours could start without a notice having been shown: any character device but the null device counted as a terminal, and the marker was written before the text. The terminal check is now the terminal ioctl, and the marker is written only after the full text was.
- `Disable` falls back to a `telemetry.json.disabled` marker when it cannot get the lock within two seconds. While the marker exists nothing is sent and no install ID is surfaced; `Enable` removes only a marker its own read saw, and then starts without the old ID.

Smaller fixes in the same passes: `shll -v` no longer counts as use; `status` reads the install channel from the binary that answered the probe; the `Report.Off` doc comment names the reasons it covers; a stalled response body no longer turns a received answer into a failure; recording an answer waits longer for the lock than reserving an attempt does.

### Constitution VII justification for the new top-level `telemetry` command

It cannot be a flag on an existing subcommand, because it shows and changes state shared by every tool rather than doing anything any existing command does; and it cannot live in a per-tool CLI, because the opt-out and the install ID are one per machine and the public promise names `shll telemetry disable` as the single switch.

### Design decisions

1. **Nested module at `src/telemetry`, not a dedicated repo.** shll's own module is declared as `github.com/sahil87/shll` but lives in `src/`, so nothing in it is importable by other repos. A nested module with its own tags (`src/telemetry/vX.Y.Z`) is importable and keeps the sender beside the contract.
2. **The config path is the fixed `$HOME/.config/shll/telemetry.json`; `XDG_CONFIG_HOME` is not honoured**, per this repo's `config-home` standard. A daemon and a shell can see different values, which would give one machine two install IDs and an opt-out the daemon never sees. Only the droppable send markers honour `XDG_STATE_HOME`.
3. **Housekeeping invocations are not use and never ping**: `shell-init`, `completion`, `__complete`, `help-dump`, `help`, `version`, `update`, and any `--help`/`-h`/`--version`. shll runs most of these against every tool (shell-init in every new shell, version probes, delegated update), so counting them would make every tool look active on every machine. `shll update` itself counts, because the user typed it. `shll telemetry ...` never pings.
4. **Notice before collection.** Nothing is sent until 24 hours after the one-time notice. `Start` prints it once to stderr and only when stderr is a terminal; a tool with a UI (HexoKit) records its own with `MarkNoticeShown`. This matches the 24-hour promise HexoKit already makes publicly.
5. **An unanswered request keeps the next attempt away for 15 minutes**, so an unreachable collector costs a tool one 300 ms wait, not one per run.
6. **`Disable` forgets the install ID and the sent days** (a retirement marker survives); enabling again starts a new ID.
7. **The endpoint is compiled in.** It moves only through `telemetrytest` (test files) or the in-package collector test; no flag, file or environment variable.
8. **`DO_NOT_TRACK` and `CI` are read from the environment** although the `config-home` standard says preferences must not be. They can only turn sending off, and `shll telemetry status` names them.

## Affected Memory

- `telemetry/sender`: (new) the nested sender module: layout, exported API, the sending rules, the files it keeps, the contract pin, the test seams, how it is versioned and tagged, and the design decisions above
- `cli/telemetry`: (new) `shll telemetry status|enable|disable`, the status text and `--json` document, `startTelemetry` and which invocations of shll count, the Constitution VII justification
- `cli/commands`: (modify) root wiring gains `newTelemetryCmd()` and the root help line; `main.go` starts the ping and waits at exit; `src/go.mod` requires and replaces the nested module; the user-facing surface count
- `cli/standards-conformance`: (modify) the `config-home` posture is no longer "N/A, shll has no config file": shll conforms for `telemetry.json`, with the `DO_NOT_TRACK`/`CI` departure
- `cli/standards-content`: (modify) the `config-home` conformance list and the principles page's statelessness clause record the telemetry carve-out
- `cli/version`: (modify) `scripts/build.sh` stamps the version from `git describe --tags --match 'v*'`
- `cli/skill`: (modify) the embedded shll bundle gains the telemetry capability line
- `internal/proc`: (modify) the `Path` lookup seam
- `ci/release-workflow`: (modify) the released tag is read with `git tag -l 'v*'`; CI runs vet and tests in `src/telemetry` as well; `just test` delegates to `scripts/test.sh`
- `ci/demo`: (modify) the version stamp uses `--match 'v*'` (the edit is already in the diff)

## Impact

- 45 files: 19 modified, 26 new. About 3,580 lines in new files, of which about 1,810 are tests across `src/telemetry/*_test.go`, `src/telemetry/telemetrytest/` and `src/cmd/shll/telemetry_test.go`.
- New public surface: one top-level subcommand (`shll telemetry`) with three verbs and a `--json` document; one importable Go module with an exported API other repos will depend on.
- New runtime behaviour in every shll invocation: `main` starts a ping attempt and waits up to 300 ms at exit when one is in flight. A development build (any version that is not `x.y.z`) never sends.
- New network dependency: an outbound `POST` to `https://telemetry.shll.ai/v1/ping`, at most once per tool per UTC day, never from tests (they use local servers) and never from demo builds (stamped from `git describe`, so not a release version).
- New files on a user's machine: `~/.config/shll/telemetry.json` and `$XDG_STATE_HOME/shll/telemetry/`, each JSON file with an empty `.lock` file beside it, and `telemetry.json.disabled` in the rare case `Disable` could not get the lock.
- Constitution amended (Principle II carve-out, 1.3.0 → 1.4.0); two published standards pages gain a clause.
- Build and release: tag lookups narrowed to `v*`; CI and `just test` cover the second module.
- Not in this change: tagging the module, any other tool importing it, and the HexoKit daemon wiring.

## Open Questions

None. The checkpoint facts were confirmed ahead of the run.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Origin, Why, What Changes and the eight design decisions are taken as confirmed | Supplied as pre-confirmed facts by the session orchestrating on the owner's behalf, and each was checked against the diff | S:95 R:80 A:90 D:95 |
| 2 | Certain | Change type is `feat` | A new command, a new module and new runtime behaviour | S:90 R:95 A:95 D:95 |
| 3 | Certain | The body of `src/telemetry/contract-v1.md` below its header note is frozen; review suggestions about its wording are declined | Stated as a rule for this adoption; the collector is built against its own copy and the two must match | S:95 R:70 A:90 D:95 |
| 4 | Certain | The exported API and behaviour of `src/telemetry` are not changed for nice-to-have findings; only real defects are fixed | Stated as a rule for this adoption; other repos will import this API | S:95 R:60 A:90 D:90 |
| 5 | Certain | The housekeeping verb list also holds `__completeNoDesc`, beyond the verbs named in the design decision | Read from `telemetry.go`; it is cobra's second hidden completion verb and belongs with `__complete` | S:85 R:90 A:95 D:90 |
| 6 | Confident | The sender module gets a memory domain of its own (`telemetry/sender`) instead of a file under `internal/` | `internal/` mirrors `src/internal/` packages; the sender is a separate public module at `src/telemetry` that other repos import. Easy to move later with `/docs-reorg-memory` | S:55 R:85 A:70 D:60 |
| 7 | Certain | New files under `src/`, `scripts/` and `src/telemetry/` are part of this change although `source_paths` in `fab/project/config.yaml` lists `cmd` and `internal` | Every one is named in the confirmed list of what changed; they were staged so the untracked-file guard passes | S:85 R:85 A:75 D:80 |
| 8 | Confident | Adoption moves the work to a branch named after the change (`261206-h1b6-shll-telemetry-sender`), leaving `telemetry-sender` where it was | The ship step requires the branch name to contain the change name; `telemetry-sender` tracked `origin/main`, which the branch table treats as a non-renamable branch | S:60 R:85 A:80 D:70 |
| 9 | Confident | No test or demo can reach the real collector | Tests point the sender at `httptest` servers through `telemetrytest.Isolate`; the collector test is skipped unless its variable is set; demo builds are stamped `vX.Y.Z-N-gSHA`, which is a development build, and run under a temporary `HOME` with no notice recorded | S:80 R:60 A:85 D:85 |
| 10 | Certain | Tagging the module (`src/telemetry/v0.1.0`), importing it from the other tools and wiring HexoKit's daemon are later steps, outside this change | The diff holds none of them and the adoption rules forbid creating a tag | S:80 R:90 A:80 D:85 |
| 11 | Confident | The `status --json` document is new public surface whose existing fields keep their meaning | A code comment on `telemetryStatus` says new fields are added as optional; no standard in this repo fixes the shape | S:65 R:70 A:75 D:75 |

11 assumptions (7 certain, 4 confident, 0 tentative, 0 unresolved).
