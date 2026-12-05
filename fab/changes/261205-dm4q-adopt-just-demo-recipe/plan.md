# Plan: Adopt the `just demo` recipe (pr-evidence conformance)

**Change**: 261205-dm4q-adopt-just-demo-recipe
**Intake**: `intake.md`

## Requirements

### Repo tooling: `just demo` recipe

#### R1: Recipe interface
The `justfile` SHALL expose `demo *args` as a one-line recipe delegating to `./scripts/demo.sh {{args}}` (Constitution VI). `scripts/demo.sh` SHALL accept exactly `<name> [--before [<ref>]]`, where `<name>` matches `^[A-Za-z0-9][A-Za-z0-9._-]*$` and a `<ref>` MUST NOT start with `-`. Any other argument shape SHALL print a message plus `Usage: just demo <name> [--before [<ref>]]` to stderr, print nothing to stdout, and exit 2. An unknown `<name>` (no `docs/demos/<name>.demo`) SHALL additionally print `Available demos:` and each available demo name (indented two spaces) to stderr, exit 2.

- **GIVEN** a repo with `docs/demos/x.demo`
- **WHEN** `scripts/demo.sh` runs with no args, two names, `x --unknown`, or `unknown`
- **THEN** it exits 2 with empty stdout and `Usage:` on stderr
- **AND** for `unknown` stderr also lists `Available demos:` and `  x`

#### R2: Isolated rig
Every command SHALL run on a throwaway rig: `cd <rig>/work`; `env -i HOME=<rig>/home PATH=<rig>/bin:/usr/bin:/bin TERM=xterm-256color LANG=C.UTF-8 NO_COLOR=1 bash -c "<command>" </dev/null`, bounded by `timeout 10s` (or `gtimeout`, or no bound if neither exists). `<rig>/bin` SHALL contain the built `shll` plus a fake executable for `brew` and for every binary shll can invoke from its hardcoded `Roster` (names, legacy names, and argv[0] of update/install/skill/shell-init/probe argv) — at minimum `brew hexokit rk run-kit fab-kit fab gig wt idea tu hop`. Each fake SHALL be a `#!/bin/sh` script that prints `fake <name>: <args>` on stdout and exits 0, performing no other action. The fake list SHALL be a named array constant (`FAKE_TOOLS`) in `scripts/demo.sh`.

- **GIVEN** a demo command `brew install x; hop update; echo "$HOME"`
- **WHEN** the demo runs
- **THEN** the transcript shows `fake brew: install x`, `fake hop: update`, and a `HOME` inside the scratch rig — never the caller's HOME or a real binary
- **AND** a command reading stdin sees EOF immediately

#### R3: Transcript format and outputs
For each non-blank, non-`#`-comment line of `docs/demos/<name>.demo`, the transcript SHALL emit `$ <command>`, the command's stdout (newline-terminated if non-empty), then `[stderr]` followed by stderr only when stderr is non-empty, then `[exit <code>]`. The After transcript SHALL be written to `.demo/<name>-after.md` and the Before transcript (with `--before`) to `.demo/<name>-before.md`, creating `.demo/` as needed. `/.demo/` SHALL be gitignored.

- **GIVEN** a demo line `echo output; echo problem >&2; exit 7`
- **WHEN** the demo runs
- **THEN** `.demo/<name>-after.md` contains `$ echo output; echo problem >&2; exit 7`, `output`, `[stderr]`, `problem`, `[exit 7]` in that order

#### R4: Builds
Each pass SHALL build shll with `go build -ldflags "-X main.version=<git describe --tags --always || dev>" -o <rig>/bin/shll ./cmd/shll` from the pass's `src/` directory, with `TEST_TELEMETRY_DIR` pointed inside the scratch dir. The script SHALL NOT invoke the tree's `scripts/build.sh` and SHALL NOT write into the repo outside `.demo/`. A working-tree build failure SHALL print `Could not build the working tree.` to stderr and exit 1.

- **GIVEN** a clean repo
- **WHEN** `just demo standards` runs
- **THEN** `git status --porcelain` afterward shows nothing except files under the ignored `.demo/`

#### R5: Before pass
With `--before <ref>`, the Before commit SHALL be `git rev-parse --verify --end-of-options "<ref>^{commit}"`. With bare `--before`, it SHALL be `git merge-base HEAD <branch>` where `<branch>` comes from `fab resolve --base-branch` when `fab` is on PATH and yields a non-empty value not starting with `-`; otherwise `git merge-base HEAD refs/remotes/origin/main`, then `refs/heads/main`. An unresolvable Before commit SHALL print `Could not resolve the Before commit. Check the base branch or pass a valid --before ref.` to stderr and exit 1 before building. The Before build SHALL run in a temporary `git worktree add --detach` under the scratch dir, which SHALL be removed (`git worktree remove --force`) along with the scratch dir on exit, including on INT/TERM/HUP.

- **GIVEN** a repo with two commits on `main` and a working-tree change
- **WHEN** `scripts/demo.sh x --before HEAD~1` runs
- **THEN** both `.demo/x-before.md` and `.demo/x-after.md` exist and differ as the two builds differ
- **AND** `git worktree list` afterward shows only the main tree

#### R6: Report and incomplete passes
On completion the script SHALL print to stdout one line per produced file (`./.demo/<name>-<pass>.md (<N> bytes)`), then the paste-ready block: `### Before (<short-sha>)` + fenced `console` transcript (when produced), `### After (working tree)` + fenced `console` transcript. A Before pass that could not run SHALL be reported as `Before was not produced: <problem>.` where problem is one of `the temporary worktree could not be created`, `the rig could not be prepared`, `the base build failed`, `the base transcript could not be written`; the script still produces After and exits 0. Without `--before` the report SHALL say `Before was not produced. Use --before to compare with the base.` No `gh pr edit --attach` line is printed (text-only). Progress messages go to stderr.

- **GIVEN** a Before ref whose tree fails to compile
- **WHEN** `scripts/demo.sh x --before <ref>` runs
- **THEN** it exits 0, stdout contains `Before was not produced: the base build failed.` and `### After (working tree)`, and no `.demo/x-before.md` is listed

#### R7: Committed demo
The repo SHALL commit `docs/demos/standards.demo` running `shll standards`, `shll standards pr-evidence | head -n 5`, and `shll standards nope`, with a leading `#` comment describing it.

- **GIVEN** the working tree
- **WHEN** `just demo standards` runs
- **THEN** the After transcript shows the standards table, the first five lines of the pr-evidence standard, and the unknown-name error with `[stderr]` and a non-zero exit

#### R8: Tests drive the script
`src/cmd/shll/demo_test.go` SHALL test `scripts/demo.sh` by running it with `bash` against a fixture git repo built in `t.TempDir()` (copy of the real script, minimal `src/go.mod` + `src/cmd/shll/main.go`, `docs/demos/*.demo`), with isolated HOME and git config, capturing stdout/stderr/exit separately, covering R1–R6. A drift-guard test SHALL parse `FAKE_TOOLS` from the real `scripts/demo.sh` and fail if any binary derivable from the real `Roster` (Name for brew-managed entries, LegacyNames, and argv[0] of Update/Install/Skill/ShellInit/Probe.Argv), or `brew`, is missing.

- **GIVEN** a new roster entry whose binary is not in `FAKE_TOOLS`
- **WHEN** `go test ./...` runs
- **THEN** the drift-guard test fails naming the missing binary

### Docs: conformance and project context

#### R9: Project context documents usage and surface→evidence mapping
`fab/project/context.md` SHALL document `just demo <name> [--before [<ref>]]` (inputs, rig isolation, outputs, report, required tools `go`/`git`/`just`, no recordings/attach line), list `scripts/demo.sh` and `docs/demos/` in Repo shape, and carry a `| The diff… | Evidence |` table covering: CLI output changes; standards document / `shll standards` changes; `update`/`install`/`uninstall`/`doctor`/`setup` interactions with brew or roster tools (fake rig, with real-Homebrew-state behavior as an unrecordable surface); `scripts/install.sh` bootstrap (unrecordable → `No evidence:` + `scripts/test-install-*.sh`); no observable effect.

- **GIVEN** an author with a CLI-output diff
- **WHEN** they read context.md
- **THEN** it tells them which demo to run and how

#### R10: Standard page Conformance updated and embed synced
`docs/site/standards/pr-evidence.md` § Conformance SHALL carry a bullet describing shll's `just demo` (text transcripts from committed `docs/demos/<name>.demo`, `env -i` rig with temporary `HOME` and fake `brew`/roster tools, `--before [<ref>]`, gitignored `.demo/`, PR block, no attach line), and shll SHALL be removed from the no-recipe bullet (leaving `hop`, `wt`, `tu`, `idea`, `fab-kit`). The embedded copy `src/cmd/shll/standards/pr-evidence.md` SHALL be byte-identical (via `scripts/sync-standards.sh`).

- **GIVEN** the updated page
- **WHEN** `go test ./...` runs
- **THEN** `TestStandardsEmbedMatchesCanonical/pr-evidence` passes

#### R11: Backlog marked done
`fab/backlog.md` `[dm4q]` SHALL be checked (`- [x]`), text unchanged.

- **GIVEN** the backlog
- **WHEN** the change lands
- **THEN** `[dm4q]` reads `- [x] [dm4q] …`

### Non-Goals

- VHS/GIF recordings and the `gh pr edit --attach` line — shll has no visual surface.
- A `roster.demo` exercising `version`/`doctor` — optional per intake; not required (see Assumptions).
- Changing any shll subcommand behavior.

### Design Decisions

#### Build with `go build`, not `scripts/build.sh`
**Decision**: `scripts/demo.sh` builds each pass with a direct `go build -ldflags "-X main.version=…" ./cmd/shll` from that tree's `src/`.
**Why**: `scripts/build.sh` re-runs `sync-standards.sh` (rewriting embedded copies) and writes `bin/` — side effects a demo must not have — and the Before tree's script may differ from the After tree's.
**Rejected**: Calling each tree's `scripts/build.sh` — mutates the working tree and couples the demo to historical build-script behavior.
*Introduced by*: 261205-dm4q-adopt-just-demo-recipe

#### Fakes cover every Roster-derivable binary, guarded by a test
**Decision**: `FAKE_TOOLS` lists `brew` plus every binary the Roster can make shll exec; a Go test parses the array from the real script and diffs it against the real `Roster`.
**Why**: The rig must never reach a real binary; the Roster is hardcoded (Constitution: Tool Roster Source of Truth), so a new tool without a fake would otherwise silently fall through to `/usr/bin` or fail confusingly.
**Rejected**: Generating fakes from `shll list --json` at run time — couples the demo to the binary under test and differs between Before and After builds.
*Introduced by*: 261205-dm4q-adopt-just-demo-recipe

## Tasks

### Phase 1: Setup

- [x] T001 [P] Add `demo *args` one-line recipe to `justfile` and `/.demo/` to `.gitignore` <!-- R1 -->
- [x] T002 [P] Create `docs/demos/standards.demo` <!-- R7 -->

### Phase 2: Core Implementation

- [x] T003 Write `scripts/demo.sh` (executable): arg parsing, Before resolution, scratch/cleanup traps, `build_shll`, `prepare_rig` with `FAKE_TOOLS`, `run_command`, `transcript`, Before/After passes, report — ported from `/home/sahil/code/sahil87/gig/scripts/demo.sh` minus `.tape`/VHS/attach <!-- R1 R2 R3 R4 R5 R6 -->
- [x] T004 Write `src/cmd/shll/demo_test.go`: fixture repo helper, usage, transcript, isolation/fakes, Before (ref, bare via `main`, unresolvable ref, failing base build, worktree cleanup), and the `FAKE_TOOLS`↔`Roster` drift guard; run `cd src && go test ./...` <!-- R8 -->

### Phase 3: Integration & Edge Cases

- [x] T005 Run `just demo standards --before` in this repo; confirm the report shape, that `git status` stays clean apart from `.demo/`, and save the output for the PR body <!-- R4 R6 R7 -->

### Phase 4: Polish

- [x] T006 [P] Update `fab/project/context.md` (Repo shape, PR evidence section, surface→evidence table) <!-- R9 -->
- [x] T007 [P] Update `docs/site/standards/pr-evidence.md` § Conformance, run `./scripts/sync-standards.sh`, mark `[dm4q]` done in `fab/backlog.md` <!-- R10 R11 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `justfile` has a one-line `demo *args` recipe calling `./scripts/demo.sh {{args}}`; usage errors exit 2 with empty stdout and `Usage:` on stderr
- [x] A-002 R2: commands run under `env -i` with rig HOME/PATH, `NO_COLOR=1`, stdin `/dev/null`, 10s timeout; `FAKE_TOOLS` named array with fakes printing `fake <name>: <args>`
- [x] A-003 R3: transcript format `$ cmd` / stdout / `[stderr]` (only when non-empty) / `[exit N]`; files at `.demo/<name>-{before,after}.md`; `/.demo/` gitignored
- [x] A-004 R4: builds use direct `go build` with ldflags version; no write to repo outside `.demo/`
- [x] A-005 R5: Before resolution follows ref → fab base branch → origin/main → main; temp detached worktree removed on exit <!-- verified: resolve_before matches the R5 order literally; caveat: `fab resolve --base-branch` returns the bare name `main`, which git resolves to the local branch, so a stale local main (here 701ac7a vs origin/main 56a00df) yields an older Before. See Deferred Findings -->
- [x] A-006 R6: report lists files, prints `### Before (<sha>)` / `### After (working tree)` fenced `console` blocks, no attach line
- [x] A-007 R7: `docs/demos/standards.demo` exists with the three commands <!-- verified: contains the three R7 commands plus a fourth awk line excerpting § Conformance -->
- [x] A-008 R8: `src/cmd/shll/demo_test.go` drives the real script against a fixture repo and includes the Roster drift guard; `go test ./...` passes
- [x] A-009 R9: `fab/project/context.md` documents usage and the surface→evidence table
- [x] A-010 R10: standard page Conformance updated; embedded copy byte-identical
- [x] A-011 R11: `[dm4q]` checked in `fab/backlog.md`

### Scenario Coverage

- [x] A-012 R5: a test runs `--before` against a fixture with two commits and asserts both transcripts, the short SHA, and worktree cleanup
- [x] A-013 R7: `just demo standards --before` run in the real repo produced a Before/After block <!-- verified: apply run produced a block but bare --before resolved to stale 701ac7a; review re-ran `just demo standards --before refs/remotes/origin/main` -> Before (56a00df) showing the old Conformance bullet -->

### Edge Cases & Error Handling

- [x] A-014 R6: a failing base build is reported as `Before was not produced: the base build failed.` with After still produced and exit 0
- [x] A-015 R5: an unresolvable `--before` ref exits 1 with the resolve message and no build
- [x] A-016 R1: a `--before` ref starting with `-` is rejected as a usage error

### Code Quality

- [x] A-017 Pattern consistency: `scripts/demo.sh` follows gig's structure and shll's script conventions (`set -euo pipefail`, repo-root cd, header comment); tests follow existing `_test.go` helper style
- [x] A-018 No unnecessary duplication: one runner script; no duplicated logic in the justfile
- [x] A-019 Readability over cleverness: functions are small and named for what they do
- [x] A-020 Composition over reimplementation: the demo builds and runs real shll; fakes stand in only for external CLIs
- [x] A-021 No magic strings: paths, timeout, PATH, and fake list are named constants at the top of the script
- [x] A-022 No god functions: no function in `scripts/demo.sh` or `demo_test.go` exceeds ~50 lines without reason
- [x] A-023 No hardcoded Homebrew prefixes: the rig PATH uses only `<rig>/bin:/usr/bin:/bin`

### Security

- [x] A-024 R2: the rig never inherits the caller's environment (`env -i`) and fakes perform no action, so demos cannot mutate the real machine or leak secrets from env vars; the `--before` ref is passed after `--end-of-options` and rejected when it starts with `-`

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change adds new functionality without making existing code redundant

## Deferred Findings

- scope — `scripts/demo.sh:54-59` (R5) — bare `--before` uses `git merge-base HEAD <branch>` with the bare name from `fab resolve --base-branch`, which git resolves to the local branch; when local `main` is stale (the norm in a worktree setup where the primary checkout holds `main`), Before is an older ancestor instead of the merge base with the PR's real base (`refs/remotes/origin/<branch>`). Reproduced: bare `--before` -> 701ac7a (pre-#126), true merge base 56a00df. The fab-less fallback already prefers origin/main, so the two paths disagree. Fix: try `refs/remotes/origin/$branch` before `$branch` (as `_review.md` does) and revise R5/A-005 and the context.md wording to match
- scope — `scripts/demo.sh:93-94`, `docs/demos/standards.demo:3-4` (R2/R7) — `bash -c` without `pipefail` reports a pipeline's last-stage exit, so `shll standards pr-evidence | head -n 5` shows `[exit 0]` even when shll failed (seen in the 701ac7a Before: stderr error + `[exit 0]`). Consider `bash -o pipefail -c` or note the masking in context.md

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Confident | Skip the optional `roster.demo`; ship only `standards.demo` | Intake marks it optional; `version`/`doctor` output on fakes is not a meaningful scenario and adds test surface | S:50 R:90 A:70 D:60 |
| 2 | Confident | `FAKE_TOOLS` includes `run-kit` (legacy name) in addition to the intake's list | Roster LegacyNames for hexokit are `rk` and `run-kit`; drift guard requires full coverage | S:60 R:90 A:85 D:80 |
| 3 | Confident | Exit 0 when Before failed but After succeeded | Failure is reported in-band per the standard; mirrors gig | S:70 R:85 A:80 D:75 |
| 4 | Certain | Tests copy the real script into a fixture repo (not run in the real repo) | gig's proven pattern; avoids building the real binary in tests and lets tests create commits | S:80 R:85 A:90 D:85 |
| 5 | Confident | Keep the `(verified 2026-12-05)` Conformance heading date | Today's date; content re-verified in this change | S:70 R:95 A:85 D:85 |

5 assumptions (1 certain, 4 confident, 0 tentative).
