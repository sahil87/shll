---
type: memory
description: "Shared Go telemetry recorder and uploader. Covers CLI and daemon APIs, pending state, eligibility and locking, response handling, the payload contract, and test isolation."
---
# telemetry/sender

**Domain**: telemetry

## Overview

Command-line tools record one pending use per tool and UTC day. `shll telemetry flush` and the HexoKit daemon upload recorded uses. See [shll's telemetry commands](/cli/telemetry.md).

`github.com/sahil87/shll/src/telemetry` is a Go 1.21 module with standard-library dependencies. It exports `Endpoint` and `Dashboard`. [Ping endpoint](https://telemetry.shll.ai/v1/ping), [public dashboard](https://telemetry.hexokit.com).

## API and source layout

| API | Behavior |
|---|---|
| `telemetry.Start(tool, version, args) *Run` | Handles CLI use. Pass `os.Args[1:]` or `nil` if the caller already classified use. |
| `telemetry.StartFrom(tool, version, exe, args) *Run` | Like `Start`, with an explicit entry point for the install channel, such as fab-kit's Homebrew router. An empty `exe` uses the running executable. |
| `(*Run).Wait()` | Nil-safe and immediate in production. With the test uploader, it waits up to 300 ms and cancels unfinished work on timeout. |
| `telemetry.Housekeeping(args)`, `Tools()`, `Channel(exe)` | Classify arguments, list accepted tools, and resolve the install channel. `Channel` follows symlinks and returns `brew` for a path under a `Cellar` directory or `other` otherwise. |
| `telemetry.UploaderCommand() string` | Returns the command text `shll telemetry flush` for display. |
| `telemetry.ConfigPath()`, `StateDir()`, `Enable()`, `Disable()` | Resolve shared paths and control the machine opt-out. The control functions report filesystem errors. |
| `telemetry.Notice`, `NoticeGrace`, `NoticeShownAt()`, `MarkNoticeShown(at)` | Expose the text, grace period, and timestamp. `MarkNoticeShown` keeps the earliest valid time and clamps future times to the current time. |
| `telemetry.ReadMachine() Machine`, `Inspect(tool, version, exe, clients) Report` | Read config and preview a release payload. `Report.RecordedDay` gives the pending UTC day, `LastDay` the answered day, and `Off` the standing suppression reason. |
| `upload.Flush(ctx) []telemetry.Flushed` | Returns one result per tool with a pending use, with `Tool`, `Outcome`, and `Reason`. `ReasonStale` means “recorded on an earlier day.” |
| `upload.Send(ctx, tool, version, clients) (telemetry.Outcome, telemetry.Reason)` | Synchronously sends a direct daemon ping with UI client kinds in `[]Client`. |

`telemetry.go` owns recording and the send engine, `state.go` and `control.go` own storage and views, and `payload.go` encodes pings. `upload/upload.go` owns HTTP and random IDs. Requests honor caller cancellation, cap runtime at five seconds, and disable redirects. The engine classifies HTTP status codes.

## Eligibility and recording

- The collector roster is `hexokit`, `shll`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, and `hop`. Recording and upload each require a release version with three numeric components of up to four digits each and an optional leading `v`.
- Nonempty `CI`, nonempty `DO_NOT_TRACK` other than `0`, a missing `$HOME`, invalid or unreadable config, a machine opt-out, and retirement of the release suppress both recording and sending. Each process checks its own environment and reads the shared files.
- Shared housekeeping recognizes `shell-init`, `completion`, `__complete`, `__completeNoDesc`, `help-dump`, `help`, `version`, `update`, `skill`, and `-v` as leading arguments. `--help`, `-h`, and `--version` count as housekeeping before an argument delimiter `--`. See [shll's invocation policy](/cli/telemetry.md#shll-invocation-policy).
- Both paths require a notice at least 24 hours old. On a first eligible terminal run, `Start` prints it to stderr and records successful delivery. Terminal detection uses an ioctl where supported and a character-device check excluding the null device elsewhere. The daemon supplies and records its own notice.

`record` rereads config and tool state under both locks. It skips a plan for a different UTC day or an answered day. The 15-minute launch hold is per tool and UTC day across versions. The locked clock reading governs the hold and stamps `kicked` when a run starts the uploader. A timestamp less than 15 minutes ahead also holds after clock rollback. During either the launch hold or the request retry hold, a run can record use or update version and channel while preserving that day's `kicked` timestamp.

`spawn.go` looks up `shll` on `PATH` and runs `shll telemetry flush --detach`, waiting up to 250 ms for it to return. shll starts the upload as a process of its own (`proc.StartDetached`, `Setsid` on unix) and exits, so the tool has no child left to collect; a tool that replaces itself with another program right afterwards leaves nothing in the process table. A non-zero exit means the uploader predates `--detach`: the tool then starts `shll telemetry flush` itself in its own session (`spawn_unix.go`), with the null device for I/O, and reaps it in a goroutine. A missing uploader is silent. The process test binary stands in for shll only when started under the name `shll`.

## Upload and response handling

`Flush` reapplies eligibility and drops stale uses. Under both locks, it verifies the whole pending entry and its UTC day before reserving an attempt or creating an ID. A same-day replacement triggers one reread and retry. An absent use or a different day ends that tool's attempt.

A flush timestamps its reservation under lock. An unused reservation that crosses midnight before POST keeps its retry hold. Posting runs outside the locks with a fresh day and install ID check. Completion locks both files and matches the attempt and install IDs. Pending drops compare the full entry and recheck current eligibility for same-day uses.

`upload.Send` uses the same reservation and completion engine for a direct daemon ping. It can send again on an answered day when the call adds a client kind, and carries the cumulative acknowledged kinds for that day.

| Result | State change |
|---|---|
| `Skipped` | No request. `Reason` can identify the eligibility gate. |
| `Sent` (`204`) | Records the UTC day and client kinds, clears the attempt, and clears a pending use for that day. |
| `Rejected` (`400`, `404`, `405`, `413`) | Records the day as answered and applies the same cleanup as `Sent`. |
| `Retired` (`410`) | Retains the highest retirement and clears the attempt. A pending use for the stopped release or an older release is cleared. A newer release stays pending. |
| `Failed` | Keeps the pending use, prior send history, and the hold on a reserved attempt. |

## Config, state, and locking

| Path | Contents |
|---|---|
| `$HOME/.config/shll/telemetry.json` | `disabled` and the optional `install_id`. The shared lowercase UUID v4 is allocated when the first ping is due. `XDG_CONFIG_HOME` has no effect. |
| `$XDG_STATE_HOME/shll/telemetry/<tool>.json` | Answered UTC `day`, its `clients`, the RFC 3339 `attempt` timestamp, `attempt_id`, `retired` release, and `pending`, as applicable. |
| `$XDG_STATE_HOME/shll/telemetry/notice.json` | The recorded notice time in `shown_at`. |
| `$HOME/.config/shll/telemetry.json.disabled` | Fallback opt-out when `Disable` cannot take the config lock. It hides any install ID and suppresses recording and sending. |

The `pending` object contains UTC `day` in `YYYY-MM-DD` form, the tool's `version` and `channel`, and an optional RFC 3339 `kicked` timestamp. An unset or relative `XDG_STATE_HOME` selects `$HOME/.local/state/shll/telemetry/`. Removing that state directory discards the notice, recorded uses, and send markers. The machine opt-out and install ID stay in the config file.

JSON writes use a mode-0600 temporary file and rename. With `flock`, separate `.lock` files keep inodes stable. The config lock precedes the tool lock. Recording, reservation, pending cleanup, and notice recording allow 25 ms per lock. Controls, history removal, and completion allow two seconds per lock. Platforms without `flock` use atomic replacement alone.

`Disable` clears the install ID, pending uses, and send history while preserving retirement and lock files. `Enable` clears the opt-out and repairs invalid config. It keeps a readable ID on ordinary enable and removes only a fallback marker that it observed, after clearing the hidden ID. A marker published after the config read survives that enable.

## Contract and tests

Payloads carry schema version, tool, install ID, release, OS, architecture, channel, and optional UI client kinds. Unknown enum values become `other`. Clients are sorted, deduplicated, and capped at 12. Requests are capped at 2,048 bytes. `contract_test.go` pins the endpoint, limits, enums, patterns, example, and response codes. [Payload contract](../../../src/telemetry/contract-v1.md).

`internal/hook` provides `Engine` for state operations, transport type `Post`, ID generator `NewID`, and test launcher `Kick`. `Endpoint` and `Now` are test seams. `TestThisPackageLinksNoNetworkCode` uses `go list -deps` to keep network code and random sources out of the recorder.

`telemetrytest.Isolate(t, endpoint)` supplies a temporary HOME, mature notice, cleared suppressors, and an in-process uploader. It cancels and joins all uploads before restoring hooks and environment. `SetNow(t, now)` sets the clock. The module fixture likewise joins canceled uploads. The process test binary requires exact `telemetry flush` arguments and an HTTP(S) loopback IP literal to upload. The opt-in collector test reads `SHLL_TELEMETRY_TEST_COLLECTOR`.

## Design Decisions

### Local recording and shared upload

**Decision**: CLI tools record locally and start shll to upload. The HexoKit daemon can upload from the same state.
**Why**: A detached launch can send promptly while keeping the HTTP stack and request wait out of each tool. The collector counts pings on the UTC day it receives them.
**Rejected**: Per-tool HTTP adds TLS dependencies and exit latency to every CLI.
*Introduced by*: `261207-7s52-telemetry-record-and-upload`

### Uploader availability

**Decision**: A recorded use needs a shll that supports `telemetry flush` or a running HexoKit daemon to count. The public documentation states that dependency.
**Why**: Those processes provide the transport for the recorded use.
**Rejected**: An HTTP fallback in the recorder restores the dependency and latency costs of per-tool upload.
*Introduced by*: `261207-7s52-telemetry-record-and-upload`

### State engine and injected transport

**Decision**: Keep planning, reservation, completion, and locking in `telemetry`. Supply the poster and ID generator through `internal/hook`.
**Why**: Both entry points share the state rules. A dependency test protects the small recorder package.
**Rejected**: A separate engine package adds a boundary around state and locks already owned by `telemetry`.
*Introduced by*: `261207-7s52-telemetry-record-and-upload`

### Skill reads are housekeeping

**Decision**: Treat a leading `skill` as housekeeping across the toolkit, including shll.
**Why**: Skill bundles are tool documentation.
**Rejected**: Counting skill reads credits documentation probes as tool use.
*Introduced by*: `261207-7s52-telemetry-record-and-upload`

### Detached uploader deadline

**Decision**: The detached uploader owns its 45-second flush limit and five-second per-request limit.
**Why**: The child can finish after the tool exits.
**Rejected**: A caller-owned deadline couples the upload lifetime to the tool invocation.
*Introduced by*: `261207-7s52-telemetry-record-and-upload`

### Release order

**Decision**: The release owner ships shll with `telemetry flush` before tool releases that depend on it.
**Why**: Users can install the uploader before receiving a recorder that relies on it.
**Rejected**: Releasing the recorders first leaves uses unsent where shll lacks the flush verb and no daemon is running.
*Introduced by*: `261207-7s52-telemetry-record-and-upload`

### Nested module at `src/telemetry`

**Decision**: Tag the module as `src/telemetry/vX.Y.Z`. shll uses a local `replace` in `src/go.mod`.
**Why**: Consumers import it by repository-relative path and the module stays with the CLI and contract it serves.
**Rejected**: A dedicated repository separates ownership of the module, controls, and contract.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

### Fixed machine config path

**Decision**: Resolve config from `$HOME/.config/shll/` and honor `XDG_STATE_HOME` for droppable telemetry state.
**Why**: A daemon and a shell share one opt-out and install ID across XDG config environments.
**Rejected**: Using `XDG_CONFIG_HOME` can split the machine opt-out and ID by process.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

### Housekeeping classification

**Decision**: Exclude shell integration, completion, help, version probes, and delegated updates. shll classifies its own update and telemetry controls at its entry point.
**Why**: Routine probes and delegated commands run independently of a user's use of an individual tool.
**Rejected**: Counting every invocation inflates usage via shell startup and probes.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

### Notice before collection

**Decision**: Require delivery of a one-time notice and a 24-hour grace period.
**Why**: The user has time to opt out before collection.
**Rejected**: Collecting on the invocation that delivers the notice removes that opportunity.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

### Retry hold for an unanswered attempt

**Decision**: Record the attempt before sending and hold retries for 15 minutes without a usable response.
**Why**: Repeated invocations avoid hammering an unavailable collector.
**Rejected**: Retrying on every use repeatedly contacts an unavailable collector.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

### Clearing usage history on opt-out

**Decision**: Clear the shared install ID, recorded uses, and send history on opt-out while retaining retirement.
**Why**: Opt-out breaks the association with earlier usage and a stopped release stays stopped.
**Rejected**: Keeping the ID links any later opt-in to earlier pings.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

### Compiled-in endpoint

**Decision**: Compile the endpoint into the programs and allow test substitution through the internal seam.
**Why**: Local configuration cannot redirect a release's pings.
**Rejected**: A runtime environment override exposes endpoint substitution in shipped tools.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

### Environment suppressors

**Decision**: Accept `DO_NOT_TRACK` and `CI` as off-only gates and show the active gate in `shll telemetry status`.
**Why**: A shell or CI job can suppress telemetry without writing machine config.
**Rejected**: Ignoring the variables removes that per-process control.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

### Advisory locks and fallback opt-out

**Decision**: Use bounded advisory locks where supported and publish the opt-out marker when `Disable` cannot acquire the config lock.
**Why**: Locks coordinate reservations and completions. The marker keeps opt-out effective during contention.
**Rejected**: Making opt-out wait solely on the config lock makes it depend on a concurrent writer.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`
