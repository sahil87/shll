# Plan: Telemetry tools record, shll uploads

**Change**: 261207-7s52-telemetry-record-and-upload
**Intake**: `intake.md`

> Adopted change — code authored off-pipeline. Apply was skipped; this plan is reverse-engineered from the branch diff to feed hydrate.

## Requirements

### Sender: tools record instead of sending (`src/telemetry`, package `telemetry`)

`Start` makes no network request. On a counted run it writes the use into the tool's state file under `$XDG_STATE_HOME/shll/telemetry/` as `pending`: the UTC day, the tool's version, its install channel, and the time the uploader was last started for it. It then starts `shll telemetry flush` detached in the background. A housekeeping run, a development build, `CI`, `DO_NOT_TRACK`, the opt-out, a missing or young notice, and a retired version all record nothing. The first eligible run on a machine still prints the notice instead.

The uploader is started at most once per tool per day, and again only after 15 minutes while a use is still unsent. The child runs in its own session on unix, from an explicit argument slice found on `PATH`, with no shell and the null device for input and output. A machine without `shll` on `PATH` records uses that are never sent, and reports nothing.

`Wait` returns at once outside tests. `StartFrom(tool, version, exe, args)` lets a tool whose running binary is not the installed one state the installed entry point, so the install channel is read from that path. `Start` is `StartFrom` with an empty path.

`Housekeeping` also treats `skill` as a housekeeping verb and `-v` as the version flag when it is the first argument.

`Inspect` reports a recorded-but-unsent use in `Report.RecordedDay`. `Flushed` describes what a flush did for one tool. `ReasonStale` says a use was recorded on an earlier day. `UploaderCommand()` returns the command line the tools start.

Package `telemetry` links no network code and no random source. The collector's status codes are named constants, and the install ID comes from `hook.NewID`. `TestThisPackageLinksNoNetworkCode` fails if that changes.

The engine (planning, reserving an attempt, completing it, the locks) stays in package `telemetry`. It reaches the uploader as a value in `internal/hook`, and takes the function that posts as an argument. Recording a use and dropping a pending use each happen under the tool's lock after re-reading the file. A pending use is dropped only when it is still the same use. A completed attempt clears the pending use.

### Uploader (`src/telemetry/upload`)

`upload.Flush(ctx)` sends one ping for every tool that has a use recorded today and has not been answered, and returns one `Flushed` per tool with a recorded use. It applies every rule again in its own environment. A use recorded on an earlier UTC day is dropped and reported as stale. A use whose day was already answered, or whose version is retired, is dropped too. The ping carries the recorded version and the recorded install channel.

`upload.Send(ctx, tool, version, clients)` is the HexoKit daemon's direct ping, with the behaviour `telemetry.Send` had. `telemetry.Send` no longer exists.

The package owns the HTTP client, which does not follow redirects, and the source of random IDs.

### Test helper (`src/telemetry/telemetrytest`)

`Isolate` makes the upload run inside the test's process, so a test server sees the ping without a shll binary on `PATH`, and `Wait` gives that upload up to 300 ms. It restores the previous hooks when the test ends.

### `shll telemetry` (`src/cmd/shll/telemetry.go`)

`shll telemetry flush` uploads the recorded uses under a 45 second limit and prints one line per tool, or `Nothing recorded today is waiting to be sent.` It exits 0 whatever the collector answered. `shll telemetry status` shows a recorded-but-unsent use, as `recorded_day` in `--json` and in the last column of the text table. The help text describes the record-then-upload model. No `shll telemetry ...` invocation records a use, so `flush` never starts itself.

### Contract, constitution, build and documentation

`src/telemetry/contract-v1.md` changes wording in three places and no field, rule or answer. `fab/project/constitution.md` is 1.5.0: the telemetry carve-out names the recorded uses and the one detached child. `scripts/build.sh` stamps with `--dirty`, so a build of a tree with uncommitted changes is a development build. `scripts/demo.sh` is unchanged. `README.md`, `src/telemetry/README.md`, `docs/site/skill.md`, the two standards lines and their embedded copies describe the new model. `docs/demos/telemetry.demo` runs `shll telemetry flush`.

### Design Decisions

#### Record locally, upload from a program that already has a network stack

**Decision**: A command-line tool records its use in a local file and starts `shll telemetry flush` right after. shll or the HexoKit daemon sends the ping.
**Why**: Sending from every tool cost each one 5 to 6 MB of binary, a wait of up to 300 ms at exit, and exit plumbing. Starting the uploader straight away still gets the ping out within about a second and on the right UTC day.
**Rejected**: Every tool sending its own ping (v0.1.0), for the costs above.
*Introduced by*: `261207-7s52-telemetry-record-and-upload`

#### Machines that are not counted

**Decision**: A tool on a machine with neither shll nor a running HexoKit daemon is not counted, nor is a machine whose shll is too old to know `flush`. This is stated publicly.
**Why**: The tool has no network code of its own, so nothing on such a machine can send.
**Rejected**: Keeping a fallback sender in each tool would bring the network code back into every binary.
*Introduced by*: `261207-7s52-telemetry-record-and-upload`

#### The engine stays in package `telemetry`; the poster and ID source are injected

**Decision**: The planning and locking code stays where it was reviewed. The `upload` package supplies the function that posts and the source of random IDs through `internal/hook`.
**Why**: The locking code was reviewed in the previous change and moving it would put that review at risk. A test that lists the package's dependencies keeps the split honest.
**Rejected**: Moving the engine into a new package that both halves import.
*Introduced by*: `261207-7s52-telemetry-record-and-upload`

#### `skill` is not use

**Decision**: `skill` is a housekeeping verb for every tool, shll included.
**Why**: Reading a tool's skill bundle is reading its documentation.
**Rejected**: Leaving each tool to decide, which is how `-v` and `skill` came to be handled separately.
*Introduced by*: `261207-7s52-telemetry-record-and-upload`

#### One detached child without a caller's deadline

**Decision**: The uploader child is the one process started without a deadline. It bounds itself: 5 seconds per request, 45 seconds per flush in shll.
**Why**: The child has to outlive the tool that started it, so the tool's context cannot bound it.
**Rejected**: Waiting for the upload in the tool, which is the exit wait this change removes.
*Introduced by*: `261207-7s52-telemetry-record-and-upload`

#### Release order

**Decision**: shll is released first, so `flush` exists, and then the tools. The owner runs the releases.
**Why**: A tool released before shll would record uses that nothing sends.
**Rejected**: Releasing in any order and accepting uncounted days.
*Introduced by*: `261207-7s52-telemetry-record-and-upload`

## Tasks

- [x] Adopted: implementation authored outside the pipeline (see branch `telemetry-record-upload`). <!-- rework: review cycle 1 found six must-fix defects in how a recorded use is written, uploaded and cleared, and in test isolation (resolved); cycle 2 found two more orderings in `record`; fix code, items below -->
  - Opt-out while recording (`src/telemetry/telemetry.go`, `record`): a tool that planned while telemetry was on must not write a pending use, or start the uploader, after `Disable` has cleared the tool's history. Recheck eligibility under the machine lock and the tool lock before writing.
  - Opt-out while uploading (`src/telemetry/telemetry.go`, `Flush`, `reserve`): the uploader must not post a use that is no longer the one recorded. Under the reservation locks, a flush verifies that the pending use it read is still in the file unchanged, and that it is still that use's UTC day. Otherwise it posts nothing and leaves the file's current use alone.
  - Answers that do not cover the pending use (`src/telemetry/telemetry.go`, `complete`): an answer clears only a pending use it covers. A 410 for one version must not delete a pending use recorded by a newer version; a 204 for one day must not delete a use recorded for another day.
  - A held-off request must not lose today's use (`src/telemetry/telemetry.go`, `StartFrom`): when the only thing stopping a run is the 15 minute hold after an unanswered request, the run still records today's use. It does not start the uploader during the hold; the next run after the hold does.
  - Test stand-in for the uploader (`src/telemetry/upload/process_test.go`, `TestMain`): the test binary acts as `shll telemetry flush` only when it was started as exactly that command, and only for an endpoint on this machine. An inherited environment variable alone must not make `go test` upload.
  - In-process uploads outlive their test (`src/telemetry/telemetrytest/telemetrytest.go`, `Isolate`; the same pattern in `src/telemetry/telemetry_test.go`, `newRig`): the cleanup stops and waits for every upload the fixture started before it restores the hooks, so no upload can run against the restored HOME and endpoint.
  - Low-effort should-fix items taken in the same pass: the hold on starting the uploader is per tool and UTC day, not per version, so two installed releases of one tool cannot start a child on every run, and a `Kicked` time slightly in the future still holds (`src/telemetry/telemetry.go`, `kickedLately`, `record`); the UTC day recheck above.
  - Cycle 2, a newer release during a request in flight (`src/telemetry/telemetry.go`, `record`): a run inside the hold never starts the uploader, but it still saves a changed version or install channel into today's pending use, so a 410 for the older release cannot take the newer release's use with it.
  - Cycle 2, a run that crosses midnight (`src/telemetry/telemetry.go`, `record`): a run planned on one UTC day must not write that day's use once the clock has moved to the next day. Under the locks, `record` compares the current UTC day with the day it planned for and writes nothing when they differ.
  - Cycle 2, low-effort should-fix items: `record` judges the hold, and stamps the time the uploader was started, from the clock read under the lock, not from the time the run was planned; when a flush finds the use it read replaced by another use for the same day, it reads the file again and tries that tool once more.

## Acceptance

- [x] Adopted: code already authored; a diff-only review runs in this pipeline.

## Assumptions

0 assumptions.

## Deferred Findings

- should-fix — `src/telemetry/telemetry.go:505` — If UTC midnight falls between reservation and POST, run returns ReasonStale and leaves its attempt ID and timestamp on disk. A tool used at 00:01 records the new day but suppresses its uploader for the rest of the 15-minute hold, even though no request went out. Clear that unused reservation under the locks only if its attempt ID still matches, preserving any newer pending use.
- should-fix — `src/telemetry/control.go:137` — Status advertises the exact request body, but Inspect builds it from the currently installed version and executable. If a tool is upgraded or reinstalled after recording, Flush sends the pending version and channel while status shows different values. Use the recorded metadata for the pending payload preview.
