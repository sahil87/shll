# Intake: Telemetry tools record, shll uploads

**Change**: 261207-7s52-telemetry-record-and-upload
**Created**: 2026-12-07

## Origin

> Adopted from the branch `telemetry-record-upload` (no PR yet). The code was authored off-pipeline and is being brought in via `/fab-adopt`; this intake is reconstructed from the branch diff plus facts the change's owner pre-confirmed through the orchestrating session.

The owner decided on 2026-12-07, after the first telemetry round shipped (PR #130, module tag `src/telemetry/v0.1.0`), that the command-line tools should stop talking to the network. A tool records that it was used; something that already has a network stack sends. This change is the library and shll half of that decision. The other seven tools then only bump the dependency.

Interaction mode: one-shot adoption. The human-confirmation checkpoint was answered ahead of time: Origin, Why, What Changes and the six design decisions below were supplied as confirmed facts, so nothing here is an open question.

## Why

In v0.1.0 every tool sent its own ping. That had three costs in every command-line tool:

- 5 to 6 MB of binary, almost all of it TLS;
- a wait of up to 300 ms at exit while the ping was in flight;
- exit plumbing in each tool to hold the process open for that wait.

Measured with this change: `wt` built against it is 7,983,892 bytes, against 14,079,810 with v0.1.0 and 7,865,106 before any telemetry. wt's existing telemetry tests pass against it unchanged.

If nothing changes, every tool keeps paying that size and that exit wait for one small request a day. Splitting the work fixes it without changing what is counted or what is sent: the tool writes one small local record, and a program that already carries a network stack (shll, or the HexoKit daemon) sends the ping. The payload, the rules that stop sending and the collector's answers stay as they are.

## What Changes

### `src/telemetry` (package `telemetry`): tools record instead of sending

- `Start(tool, version, args)` no longer posts. On a counted run it writes the use into the tool's state file under `$XDG_STATE_HOME/shll/telemetry/` as `pending` (the UTC day, the version, the install channel, and the time the uploader was last started for it), then starts `shll telemetry flush` detached in the background.
- The uploader is started at most once per tool per day, and again only after 15 minutes while a use is still unsent (`retryAfter`, the same constant that holds off a repeated request).
- `spawn_unix.go` starts the child in its own session (`Setsid`) so it outlives the tool and is not stopped by a Ctrl-C meant for the tool; `spawn_other.go` is the fallback for platforms without it. Both look `shll` up on `PATH`, pass an explicit argument slice with no shell, give the child the null device for input and output, and reap it from a goroutine. A missing `shll` is silent.
- `Wait` has nothing to wait for outside tests. It stays so a tool keeps one call to make before it exits.
- `StartFrom(tool, version, exe, args)` is new: a tool whose running binary is not the installed one (fab-kit's runtime) states where it was installed from, and the install channel is read from that path. `Start` is `StartFrom` with an empty `exe`.
- `Housekeeping` now also treats `skill` and a leading `-v` as not use, so the tools stop deciding those separately.
- `Report.RecordedDay` (from `Inspect`) and the `Flushed` type are new. `ReasonStale` ("recorded on an earlier day") is new.
- The package links no network code and no random source. The collector's status codes are spelled out as constants instead of importing `net/http`, and `newInstallID` asks `hook.NewID`. `TestThisPackageLinksNoNetworkCode` enforces this with `go list -deps`.
- The engine (`plan`, `reserve`, `run`, `complete`, the locks) stays in package `telemetry`. It is exposed to the uploader as an unexported `engine` value handed over through `internal/hook`, with `Send` and `Flush` methods that take the function that posts.
- New engine pieces: `record` (writes the pending use under the tool's lock), `kickedLately`, `dropPending` (removes a pending use that will never be sent, under the tool's lock, only if it is still the same use), and `complete` now clears `Pending` with the attempt.

### `src/telemetry/upload` (new package): the half that talks to the collector

- `upload.Flush(ctx) []telemetry.Flushed` sends one ping per tool with a use recorded today and reports what happened to each.
- `upload.Send(ctx, tool, version, clients)` is the HexoKit daemon's direct ping. It was `telemetry.Send` in v0.1.0. That is the one breaking API change.
- The package owns the HTTP client (redirects not followed) and the random ID source (`randomID`, installed as `hook.NewID` in `init`).
- It drives the engine through `internal/hook` (`hook.Engine`, `hook.Post`, `hook.NewID`), so tools never link it.

### Rules apply twice; a late use is dropped

- Every rule that stops a tool applies when the tool records (in its environment) and again when the uploader sends (in its own): development build, `CI`, `DO_NOT_TRACK`, the opt-out, the notice and its 24 hours, a retired version.
- A use recorded on an earlier UTC day is dropped, never sent late, because the collector stamps the day on receipt. `Flush` also drops a pending use when the day was already answered or the version is retired.

### `src/telemetry/internal/hook` and `telemetrytest`

- `hook` gains `Post` (the posting function's type), `Engine`, `Kick` and `NewID`.
- `telemetrytest.Isolate` now sets `hook.Kick` so the upload runs inside the test's process. A tool's existing tests ("the test server saw one ping") keep working with only a dependency bump, and no shll binary is needed on `PATH`.

### `src/cmd/shll/telemetry.go`: `shll telemetry flush`

- New verb `shll telemetry flush`: calls `upload.Flush` under a 45 s limit, prints one line per tool (or `Nothing recorded today is waiting to be sent.`), and exits 0 whatever the collector answered.
- `status` shows a recorded-but-unsent use (`recorded_day` in `--json`, a parenthesis in the text table).
- Help text is rewritten for the new model.
- `shll telemetry ...` never records a use, which also stops `flush` from starting itself.

### `src/telemetry/contract-v1.md`

Three wording changes: who sends; a late use is dropped; the root page sentence. No field, rule or answer changed. The collector's copy gets the identical edit in its own repo. The body below the header note is not to be reworded here.

### `scripts/build.sh`

`git describe ... --dirty`, so a local build with uncommitted changes on a release tag is a development build and is never counted. `scripts/demo.sh` is deliberately unchanged (its test pins the stamp).

### `fab/project/constitution.md` 1.4.0 → 1.5.0

The telemetry carve-out in Principle II now names the recorded uses, and says the sender starts one detached child process without a caller's deadline (Principle I), from an explicit argument slice, with no shell and no output, and that the child bounds itself.

### Documentation and evidence

- `README.md`, `src/telemetry/README.md`, `docs/site/skill.md`, and the two standards lines (`docs/site/standards/config-home.md`, `docs/site/standards/principles.md`), with their synced embedded copies under `src/cmd/shll/`.
- `docs/demos/telemetry.demo` gains `shll telemetry flush`.

### Tests

- `src/telemetry/record_test.go` (new): a tool records and the uploader sends; one install ID across tools; the recorded channel is carried; an earlier day's use is dropped; an unanswered upload is tried again later; the switches apply when recording and when uploading; the uploader is started in the background; the package links no network code.
- `src/telemetry/engine_test.go` (new) and edits to `telemetry_test.go`, `concurrency_test.go`, `lock_unix_test.go` for the engine's new signature.
- `src/telemetry/upload/upload_test.go` and `process_test.go` (new), and `collector_test.go` moved into `upload/`. The collector test runs only when `SHLL_TELEMETRY_TEST_COLLECTOR` is set.
- `src/cmd/shll/telemetry_test.go`: `flush` sends what the tools recorded, and `flush` is not a use of shll.

### Fixes made during review

The pipeline's review ran three passes. The first found six defects and the second two more, all in how a recorded use is written, uploaded and cleared when several things happen at once, and in how the tests are kept apart from the real machine. Each is fixed, with tests. The exported API is unchanged by these fixes.

- A tool that had decided to record while telemetry was on could write its use, and start the uploader, after `shll telemetry disable` had cleared the tool's history. `record` now rechecks every rule under the machine lock and the tool lock before it writes.
- A flush could post a use that an opt-out had removed in the meantime, under a new install ID. Before it reserves a request, a flush now checks under the locks that the use it read is still in the file unchanged and is still today's. It checks the day once more just before posting.
- An answer cleared whatever use was pending. It now clears only a use it covers: a 204 or a rejection clears a use for that day, and a 410 clears a use of the retired version or an older one, not a newer release's.
- A run held off by the 15 minutes after an unanswered request recorded nothing, so a tool whose only run of a day fell inside that hold was not counted. Such a run now records today's use without starting the uploader, and the first run after the hold starts it.
- A newer release of a tool run while an older release's request was in flight did not save its version. Inside the hold a run still starts no uploader, but it saves a changed version or install channel.
- A run planned just before UTC midnight could overwrite the next day's use with the earlier day's. `record` reads the clock under the lock and writes nothing when the day has moved on.
- The hold on starting the uploader was per version, so two installed releases of one tool could start a child on every run. It is now per tool and UTC day, and is judged from the clock read under the lock.
- When a flush finds the use it read replaced by another use for the same day, it reads the file again and tries that tool once more. A flush stamps its attempt with the time it reserved the request, and re-evaluates a same-day drop against the current file.
- The test binary that stands in for `shll telemetry flush` uploaded whenever one environment variable was set. It now does so only when started as exactly `telemetry flush` and only for an endpoint on this machine.
- `telemetrytest.Isolate` and the module's own test fixture restored the endpoint and the hooks while an in-process upload could still be running. Their cleanup now stops and waits for every upload first, so none can run against the real HOME or the real endpoint.

Left for the owner, recorded under `## Deferred Findings` in `plan.md`: `shll telemetry status` previews the body for the installed version and channel even when a pending use was recorded by a different one; and a request reserved just before UTC midnight and abandoned just after leaves its 15 minute hold in place.

### Constitution VII

No new top-level subcommand. `flush` is a verb under the existing `shll telemetry` command, because it uploads the same machine-wide state that command already shows and changes.

### Design decisions

1. **Record locally, upload by shll or the HexoKit daemon, instead of every tool sending.** The tool starts the uploader itself right after recording, so the ping still goes out within about a second and on the right UTC day.
2. **Not counted, and stated publicly:** a tool on a machine with neither shll nor a running HexoKit daemon, and a machine whose shll is too old to know `flush`.
3. **The engine stays in package `telemetry` and the poster and ID source are injected,** rather than moving the reviewed locking code into a new package. The test for no network dependency is what keeps the split honest.
4. **`skill` is not use for any tool, shll included:** reading a tool's skill bundle is reading its documentation.
5. **The detached child is the one process started without a deadline; it bounds itself** (5 s per request, 45 s per flush in shll).
6. **The release order matters and is the owner's to run:** shll first (so `flush` exists), then the tools.

## Affected Memory

- `telemetry/sender`: (modify) the record-then-upload model: `Start`/`StartFrom`/`Wait`, the `pending` use in the tool's state file, when the uploader is started, the detached child, the `upload` package (`Flush`, `Send`), the `internal/hook` seams, the rules applying twice, dropping a late use, `Housekeeping` additions, `telemetrytest.Isolate` running the upload in-process, the no-network-code test, and the six design decisions above. The file currently describes the v0.1.0 model, where each tool sends.
- `cli/telemetry`: (modify) the `flush` verb and its output lines, the recorded-but-unsent use in `status` text and `--json`, the rewritten help, and that `shll telemetry ...` never records a use
- `cli/commands`: (modify) `telemetry.go` now has four verbs; the constitution reference moves to 1.5.0 and names the detached child
- `cli/version`: (modify) `scripts/build.sh` stamps with `git describe ... --dirty`
- `cli/skill`: (modify) the capability line is `status|enable|disable|flush`
- `cli/standards-content`: (modify) the principles and config-home clauses name the recorded uses
- `cli/standards-conformance`: (modify) the config-home receipt: recorded uses sit with the send markers; the environment suppressors turn recording off as well as sending
- `ci/demo`: (modify) `just demo telemetry` also runs `shll telemetry flush`; `scripts/demo.sh` keeps its stamp without `--dirty`

## Impact

- 31 files: 23 modified, 1 moved (`collector_test.go` into `upload/`), 7 new. About 1,940 lines added and 230 removed, of which about 1,290 added lines are tests.
- Exported API of the module: `telemetry.Send` moves to `upload.Send` (breaking for the HexoKit daemon, the one caller). Added: `telemetry.StartFrom`, `telemetry.Flushed`, `telemetry.ReasonStale`, `telemetry.UploaderCommand`, `Report.RecordedDay`, `upload.Flush`, `upload.Send`.
- Runtime: a command-line tool makes no network request and no longer waits at exit. On a counted run it writes one small file and starts one detached `shll telemetry flush` process. shll gains the outbound request the tools lost.
- CLI surface: one new verb (`shll telemetry flush`), one new JSON field in `status --json` (`recorded_day`), changed help text.
- State on a user's machine: the per-tool state file gains a `pending` object. No new file.
- Constitution amended (1.4.0 → 1.5.0); two published standards pages change one clause each; the public contract copy changes wording only.
- Build: `scripts/build.sh` stamps `-dirty` for a tree with uncommitted changes.
- Not in this change: tagging the module, releasing shll, the other seven tools' dependency bump, and the HexoKit daemon's move to `upload.Send`. The release order (shll first, then the tools) is the owner's to run.

## Open Questions

None. The checkpoint facts were confirmed ahead of the run.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Tools record a use locally and shll or the HexoKit daemon uploads it | Confirmed by the owner; the diff implements exactly this | S:95 R:70 A:95 D:95 |
| 2 | Certain | `telemetry.Send` moving to `upload.Send` is the one breaking API change and is intended | Confirmed by the owner; the diff shows no other removed export | S:95 R:60 A:90 D:95 |
| 3 | Certain | A use recorded on an earlier UTC day is dropped, never sent late | Confirmed by the owner; the contract says the collector stamps the day on receipt | S:95 R:75 A:95 D:95 |
| 4 | Certain | `skill` and a leading `-v` are housekeeping for every tool | Confirmed by the owner; `housekeepingVerbs` and `versionShorthand` in the diff | S:95 R:85 A:95 D:95 |
| 5 | Certain | The engine stays in package `telemetry`, with the poster and ID source injected through `internal/hook` | Confirmed by the owner; pinned by `TestThisPackageLinksNoNetworkCode` | S:95 R:70 A:95 D:90 |
| 6 | Certain | The detached `shll telemetry flush` child is the one process started without a caller's deadline | Confirmed by the owner and written into constitution 1.5.0 | S:95 R:70 A:90 D:90 |
| 7 | Certain | `src/telemetry/contract-v1.md` below its header note stays exactly as it is in the worktree | Confirmed by the owner: the collector's copy already matches it byte for byte | S:100 R:60 A:95 D:100 |
| 8 | Certain | The change type is `feat` | A new verb, a new package and new exported API; the suggested PR title is `feat:` | S:90 R:95 A:95 D:95 |
| 9 | Confident | Affected memory is `telemetry/sender` and `cli/telemetry` plus six smaller files, with the `upload` package documented inside `telemetry/sender` rather than in a new file | Inferred from which memory files describe the changed paths; hydrate may split the file if it grows too large | S:70 R:90 A:80 D:70 |
| 10 | Certain | `scripts/demo.sh` staying without `--dirty` is deliberate, not an omission | Confirmed by the owner ("its test pins the stamp"); the diff leaves the file untouched | S:85 R:90 A:80 D:80 |
| 11 | Certain | `flush` needs no Constitution VII justification as a top-level command because it is a verb under `shll telemetry` | Inferred from the diff: `newTelemetryCmd` gains a child command and `root.go` is unchanged | S:75 R:85 A:90 D:85 |

11 assumptions (10 certain, 1 confident, 0 tentative, 0 unresolved).
