---
type: memory
description: "shll telemetry status, enable, disable, and flush. Covers pending uses in text and JSON status, the shared opt-out, upload results, and shll's recording policy."
---
# cli/telemetry

**Domain**: cli

## Command surface

`newTelemetryCmd()` in `src/cmd/shll/telemetry.go` registers machine-wide status, controls, and upload. Bare `shll telemetry` prints help. An unknown verb is a usage error. The help describes local use records, the background flush started by tools, uploads by the HexoKit daemon, and the eligibility rules shared by both paths. See [shared telemetry](/telemetry/sender.md).

| Invocation | Behavior |
|---|---|
| `shll telemetry status [--json]` | Probes installed versions and previews payloads. The status command creates no telemetry files and sends no ping. |
| `shll telemetry disable` | Writes the machine opt-out, forgets the install ID, pending uses, and send history, and prints confirmation. Recorded version retirements survive. |
| `shll telemetry enable` | Clears the machine opt-out and prints confirmation. Reports an active `DO_NOT_TRACK` or `CI` suppressor on stderr. |
| `shll telemetry flush` | Uploads eligible uses recorded today and reports the outcome per tool. |

## Flush

`runTelemetryFlush` calls `upload.Flush` under a 45-second context limit. It exits `0` for every collector outcome. It prints `Nothing recorded today is waiting to be sent.` when the uploader returns no results. Otherwise it prints one `<tool>: <result>` line per result.

| Outcome | Result text |
|---|---|
| Sent | `sent` |
| Rejected | `the collector did not accept it; it is not retried today` |
| Retired | `the collector asked this version to stop` |
| Failed | `no answer from the collector; it is tried again later` |
| Skipped | `not sent` or `not sent — <reason>` |

## Status text and version probes

Status prints the machine's `Telemetry: on` or `Telemetry: off — <reason>` line, `Install ID`, `File`, and the endpoint and dashboard. `Sending starts` appears during the 24-hour notice grace period. The machine reason checks the environment, a config read problem, the opt-out, then the notice and its grace period.

The `TOOL`, `VERSION`, `SENDS`, `LAST SENT` table lists shll first, then the members of the telemetry roster in shll roster order. An unavailable version probe gives `not installed`. Status uses `probeToolVersionWithName` and `proc.Path` to resolve the install channel from the executable that answered, including the `rk` and `run-kit` legacy names for HexoKit. The `SENDS` column reports standing eligibility, including build version, environment, config, notice, and retirement. The table uses `-` for an empty release version and `never` when there is no answered day. A pending use appends ` (use recorded YYYY-MM-DD, not sent yet)` to `LAST SENT`.

The body previews follow the table for tools with a release payload. `Inspect` builds the preview from the probed release and executable, which can differ from the version and channel stored in a pending use. The preview carries an empty `install_id` before the first ID is allocated. Status inspects tools with no client kinds supplied. The text explains the additional `clients` field when a HexoKit preview is present.

## JSON status

`--json` writes one indented object using `telemetryStatus` and `telemetryToolStatus`. Optional additions preserve the meaning of existing fields.

| Object | Required fields | Optional fields |
|---|---|---|
| Machine | `enabled` (boolean), `config_path`, `endpoint`, `dashboard` (strings), `tools` (array) | `reason`, `install_id`, `notice_shown_at`, `sending_starts` (strings). Notice timestamps are UTC RFC 3339. |
| Tool row | `name` (string), `installed`, `sends` (booleans) | `version`, `reason`, `last_sent_day`, `recorded_day` (strings), `payload` (embedded JSON object). Day fields use UTC `YYYY-MM-DD`. `recorded_day` identifies a pending use. |

## shll invocation policy

`main` calls `startTelemetry(os.Args[1:])` before executing the root command and calls `Wait` before translating the command's exit code. `Wait` returns immediately in production. The exit code depends on the root command's result.

- Leading `telemetry` skips recording shll's own use for every telemetry verb. A flush therefore processes the recorded uses without starting another flush for itself.
- Leading `update` is stripped before the shared housekeeping check, so a user-run `shll update` counts. `shll update --help` is still housekeeping.
- `-v` before `--` skips recording at shll's boundary. The shared filter handles `--version`, help flags, and housekeeping verbs including `skill`.

## Constitution VII justification

The telemetry command brings status, opt-out, and upload together for the state shared across all tools on one machine. `shll telemetry disable` provides one switch for every tool. The `flush` verb sends from the same machine-wide state the other verbs show and manage.
