---
type: memory
description: "Shared Go telemetry sender. Covers the public API, send eligibility and timing, notice and opt-out, state files and locking, the pinned payload contract, and test isolation."
---
# telemetry/sender

**Domain**: telemetry

## Module and source layout

`github.com/sahil87/shll/src/telemetry` is a standalone Go 1.21 module under `src/telemetry/` with standard-library dependencies only. Its release tags use `src/telemetry/vX.Y.Z`. shll builds the in-tree copy through `replace` in `src/go.mod`. The built-in endpoint is [the ping endpoint](https://telemetry.shll.ai/v1/ping), and the aggregate counts are published on [the telemetry dashboard](https://telemetry.hexokit.com).

| Source | Role |
|---|---|
| `telemetry.go` | CLI and daemon entry points, eligibility, attempt reservation, response handling, and HTTP transport |
| `payload.go` | Roster and enumeration checks, release parsing, install channel, client normalization, and JSON encoding |
| `state.go`, `control.go` | Paths, config and state persistence, machine controls, and read-only views |
| `notice.go`, `terminal_*.go` | Notice text and delivery, persisted notice time, and platform terminal detection |
| `lock_unix.go`, `lock_other.go` | Platform-specific advisory locking with an atomic-file fallback |
| `internal/hook`, `telemetrytest` | Internal endpoint and clock seams and the public helpers for tests |

## Exported API

| API | Behavior |
|---|---|
| `Start(tool, version, args) *Run`, `(*Run).Wait()` | Plan a CLI ping from local files and send it in the background if due. Pass `os.Args[1:]`, or `nil` after classifying an invocation as use. `Wait` is nil-safe and cancels unfinished work after 300 ms. |
| `Send(ctx, tool, version, clients) (Outcome, Reason)` | Attempt a synchronous ping, with caller cancellation and a five-second HTTP timeout. A `[]Client` describes UI client kinds. The caller records any notice it delivers. |
| `Housekeeping(args)` | Classify command arguments that do not count as use. |
| `Tools()`, `Channel(exe)` | Return the accepted tool names and determine the install channel. `Channel` resolves symlinks and uses the running executable for an empty path. A path under a Homebrew `Cellar` gives `brew`. Other paths give `other`. |
| `ConfigPath()`, `StateDir()` | Resolve the machine config file and the droppable state directory. |
| `Notice`, `NoticeGrace`, `NoticeShownAt()`, `MarkNoticeShown(at)` | Provide the notice text, the 24-hour grace period, and the notice timestamp. `MarkNoticeShown` serves UI callers, keeps the earliest valid record, and clamps future timestamps to the current time. |
| `Enable()`, `Disable()` | Change the shared opt-out and return filesystem errors to the caller. |
| `ReadMachine() Machine`, `Inspect(tool, version, exe, clients) Report` | Read machine configuration and preview per-tool payloads. `Inspect` includes the recorded day for release builds and standing suppression reasons. Daily and retry limits are evaluated by the sender. |

`Start`, `Wait`, and `Send` return no error to the host command. The one-time terminal notice is the sender's only output. `Endpoint` and `Dashboard` expose the built-in addresses. `Client` describes a surface, OS, browser, and form. `Outcome` identifies the result of an attempt, and `Reason` describes an eligibility gate, with `ReasonNone` for an empty reason.

## Eligibility and response handling

- The collector roster is `hexokit`, `shll`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, and `hop`. Sending requires a numeric `x.y.z` release version, with one optional leading `v` and up to four digits per component.
- Nonempty `CI` suppresses sending. Nonempty `DO_NOT_TRACK` suppresses it except for `0`. A missing `$HOME`, unreadable or invalid config, or a machine opt-out also suppresses sending.
- Shared housekeeping covers a leading `shell-init`, `completion`, `__complete`, `__completeNoDesc`, `help-dump`, `help`, `version`, or `update`. Flags `--help`, `-h`, and `--version` suppress sending before an argument delimiter `--`. shll applies its own invocation policy at the CLI boundary. See [shll's invocation policy](/cli/telemetry.md#shll-invocation-policy).
- The sender requires a recorded notice at least 24 hours old. `Start` prints the notice to stderr at the first eligible terminal invocation without a notice record. Linux, Darwin, and the BSDs use a terminal ioctl. Other builds use a character-device check that excludes the null device. Terminal delivery records the notice after the full write succeeds. `Send` is silent and uses the same notice gate.
- A tool sends once per UTC day when no response has counted for the day. `Send` can send again for a new UI client kind and includes the cumulative acknowledged set for that day. An unanswered reservation holds off another request for 15 minutes. A retirement suppresses its recorded version and all older releases.

The sender posts JSON and classifies the response from its status headers. Redirects are disabled and the response body is closed without draining it. State changes apply to the current reservation.

| Result | State change |
|---|---|
| `Skipped` | No HTTP request. `Reason` can identify the eligibility gate. |
| `Sent` (`204`) | Records the UTC day and client kinds and clears the attempt. |
| `Rejected` (`400`, `404`, `405`, `413`) | Records the same daily state as a successful response. |
| `Retired` (`410`) | Records the retired release and clears the attempt. The highest recorded retirement is retained. |
| `Failed` | Retains prior send history and keeps the retry hold for a reserved attempt. |

## Config, state, and locking

| Path | Contents |
|---|---|
| `$HOME/.config/shll/telemetry.json` | The `disabled` flag and an optional `install_id`. The install ID is a lowercase UUID v4 shared by the tools and allocated when a first ping is due. `XDG_CONFIG_HOME` has no effect on this path. |
| `$XDG_STATE_HOME/shll/telemetry/<tool>.json` | Last counted UTC day (`day`), client kinds for that day (`clients`), RFC 3339 request timestamp (`attempt`), reservation ID (`attempt_id`), and retired release (`retired`), as applicable. |
| `$XDG_STATE_HOME/shll/telemetry/notice.json` | `shown_at`, the recorded notice time. |
| `$HOME/.config/shll/telemetry.json.disabled` | Fallback opt-out when `Disable` fails to acquire the machine config lock. The marker suppresses sending and hides any install ID. |

An unset or relative `XDG_STATE_HOME` selects `$HOME/.local/state/shll/telemetry/`. State is disposable. Removing the directory preserves the machine opt-out and install ID and discards the notice and per-tool send records. JSON writes use a mode-0600 temporary file and rename.

On platforms with `flock`, a separate `.lock` file beside each config, tool state, or notice file keeps the lock inode stable across JSON replacements. Reservations acquire the config lock before the tool lock, recheck eligibility, and record a unique attempt before POST. The request runs with both locks released. Completion reacquires them, reads current state, and applies the answer only while the attempt ID and enabled install ID still match. Reservations and notice recording allow 25 ms per lock. Interactive controls, history cleanup, and recording a response allow two seconds per lock, subject to caller cancellation for sender work. Platforms without `flock` use atomic file replacement alone.

`Disable` clears the install ID and per-tool send history while retaining retirement. History cleanup takes the tool's lock and leaves lock files in place. `Enable` clears the opt-out and repairs invalid config. It retains a readable ID on ordinary enable and drops any hidden ID before removing a fallback marker it observed. A marker that appears after its config read survives that enable.

CLI jobs retain their resolved file paths and endpoint. If `Wait` abandons a job, its context prevents a late response from recording state. A reservation already written still holds off retries.

## Contract and tests

Payloads carry a schema version, tool, install ID, release, OS, architecture, and channel, with client kinds for the UI reporting use case. The encoder clamps unrecognized enumerated values to `other`, sorts and deduplicates client kinds, caps them at 12, and checks the 2,048-byte limit. `contract_test.go` pins the endpoint, limits, enums, ID and version patterns, example payload, and response handling. See [the payload contract](../../../src/telemetry/contract-v1.md).

`internal/hook` contains the endpoint and clock seams. `telemetrytest.Isolate(t, endpoint)` requires `testing.TB`, supplies an isolated home and mature notice, clears environment suppressors, and restores the endpoint in test cleanup. `telemetrytest.SetNow(t, now)` substitutes the test clock. Unit, cancellation, terminal, and contention tests exercise the sender and use local collectors for HTTP. `collector_test.go` is opt-in through `SHLL_TELEMETRY_TEST_COLLECTOR` and otherwise skips.

## Design Decisions

### Nested module at `src/telemetry`

**Decision**: Ship the reusable sender as a nested Go module with path-prefixed release tags. shll resolves it through a local `replace`.
**Why**: Consumers can import a module by its repository-relative path, and the sender stays with the command and contract it serves.
**Rejected**: A dedicated repository would separate ownership of the sender, controls, and contract.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

### Fixed machine config path

**Decision**: Resolve the config directly under `$HOME/.config/shll/`. Honor `XDG_STATE_HOME` for droppable send state.
**Why**: The `config-home` standard gives a daemon and a shell a common opt-out and install ID even when their XDG config environments differ.
**Rejected**: Using `XDG_CONFIG_HOME` for machine config can split the opt-out and the ID by process environment.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

### Housekeeping classification

**Decision**: Exclude shell integration, completion, help, version, and delegated updates from usage. shll classifies its own user-facing update and telemetry controls at its entry point.
**Why**: Routine queries and delegated operations run across the toolkit independently of a user's choice to use an individual tool.
**Rejected**: Counting every invocation inflates usage via probes and shell startup.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

### Notice before collection

**Decision**: Require delivery of a one-time notice and a 24-hour grace period before sending.
**Why**: The user has time to opt out before collection begins.
**Rejected**: Sending on the same invocation that delivers the notice gives the user no chance to opt out first.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

### Retry hold for an unanswered attempt

**Decision**: Record the attempt before sending and hold retries for 15 minutes without a usable response.
**Why**: An unavailable collector does not add an exit wait to every invocation.
**Rejected**: Retrying on every use increases CLI latency and repeatedly contacts an unavailable collector.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

### Forgetting the install ID and history on opt-out

**Decision**: `Disable` clears the install ID and send history while preserving retirement. A later opt-in allocates a fresh install ID when a ping is due.
**Why**: An opt-out breaks the association with earlier usage, and the collector's retirement still applies to the stopped version.
**Rejected**: Keeping the ID would link a later opt-in to earlier pings.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

### Compiled-in endpoint

**Decision**: Compile the endpoint into the sender. Tests can substitute it through the module's internal seams.
**Why**: A shipped tool cannot be redirected by local configuration.
**Rejected**: A runtime environment override would expose endpoint substitution in shipped tools.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

### Environment suppressors

**Decision**: Accept `DO_NOT_TRACK` and `CI` as off-only gates and show the active gate in `shll telemetry status`.
**Why**: `DO_NOT_TRACK` follows a common opt-out convention, and CI jobs can suppress sending without writing machine config.
**Rejected**: Ignoring these variables removes a way to silence sending in a shell or CI process.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

### Advisory locks and fallback opt-out

**Decision**: Lock config, notice, and per-tool state updates on platforms with `flock`. Keep reservations bounded to 25 ms per lock and allow control and completion writes up to two seconds per lock. Publish the fallback marker when `Disable` cannot take the config lock. `Enable` removes only a marker it observed and drops the hidden ID first.
**Why**: A lock coordinates concurrent reservations and completions. The marker keeps the opt-out effective during contention and survives an `Enable` that read the older config.
**Rejected**: A second read alone leaves a race before publication. Requiring `Disable` to acquire the lock would make the opt-out depend on another process releasing it.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`

### Canceling a CLI ping at exit

**Decision**: Cancel unfinished CLI work when `Wait` times out. Resolve its paths and endpoint when the job is planned.
**Why**: An abandoned request leaves the day unsent, and work in a long-lived process stays tied to the paths it started with.
**Rejected**: Relying on process exit leaves background jobs active in tests and other long-lived hosts.
*Introduced by*: `261206-h1b6-shll-telemetry-sender`
