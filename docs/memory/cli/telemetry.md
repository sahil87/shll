---
type: memory
description: "Shll telemetry commands, text and JSON status, the machine-wide opt-out, and the invocation policy for shll's own ping."
---
# cli/telemetry

**Domain**: cli

## Command surface

`newTelemetryCmd()` in `src/cmd/shll/telemetry.go` registers the machine-wide status and controls for the [shared telemetry sender](/telemetry/sender.md). Bare `shll telemetry` prints help. An unknown verb is a usage error.

| Invocation | Behavior |
|---|---|
| `shll telemetry status [--json]` | Probes installed versions and previews payloads. The status command creates no telemetry files and sends no ping. |
| `shll telemetry disable` | Writes the machine opt-out, forgets the install ID and send history, and prints confirmation. Recorded version retirements survive. |
| `shll telemetry enable` | Clears the machine opt-out and prints confirmation. Reports an active `DO_NOT_TRACK` or `CI` suppressor on stderr. |

## Status text and version probes

Status prints the machine's `Telemetry: on` or `Telemetry: off — <reason>` line, `Install ID`, `File`, and the endpoint and dashboard. `Sending starts` appears during the 24-hour notice grace period. The machine reason checks the environment, a config read problem, the opt-out, then the notice and its grace period.

The `TOOL`, `VERSION`, `SENDS`, `LAST SENT` table lists shll first, then the members of the telemetry roster in shll roster order. An unavailable version probe gives `not installed`. Status uses `probeToolVersionWithName` and `proc.Path` to resolve the install channel from the executable that answered, including the `rk` and `run-kit` legacy names for HexoKit. The `SENDS` column reports standing eligibility, including build version, environment, config, notice, and retirement. The table uses `-` for an empty release version and `never` for an empty recorded day.

The body previews follow the table for tools with a release payload. The preview carries an empty `install_id` before the first ID is allocated. Status inspects tools with no client kinds supplied. The text explains the additional `clients` field when a HexoKit preview is present.

## JSON status

`--json` writes one indented object using `telemetryStatus` and `telemetryToolStatus`. Optional additions preserve the meaning of existing fields.

| Object | Required fields | Optional fields |
|---|---|---|
| Machine | `enabled` (boolean), `config_path`, `endpoint`, `dashboard` (strings), `tools` (array) | `reason`, `install_id`, `notice_shown_at`, `sending_starts` (strings). Notice timestamps are UTC RFC 3339. |
| Tool row | `name` (string), `installed`, `sends` (booleans) | `version`, `reason`, `last_sent_day` (strings), `payload` (embedded JSON object). The recorded day uses `YYYY-MM-DD`. |

## shll invocation policy

`main` calls `startTelemetry(os.Args[1:])` before executing the root command and waits for the returned run before translating the command's exit code. The exit code depends on the root command's result.

- Leading `telemetry` skips shll's own ping for every telemetry verb.
- Leading `update` is stripped before the shared housekeeping check, so a user-run `shll update` counts. `shll update --help` is still housekeeping.
- `-v` before `--` skips sending at shll's boundary. The shared filter handles `--version`, help flags, and housekeeping verbs.

## Constitution VII justification

The machine-wide telemetry status and control operations have a distinct purpose from the commands available as flag hosts. A per-tool CLI would scope the operation too narrowly because the opt-out and install ID are shared across the toolkit. `shll telemetry disable` provides one switch for every tool on the machine.
