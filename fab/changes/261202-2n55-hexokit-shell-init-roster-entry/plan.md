# Plan: Roster gives hexokit a ShellInit entry

**Change**: 261202-2n55-hexokit-shell-init-roster-entry
**Intake**: `intake.md`

## Requirements

### CLI: Roster shell integration

#### R1: hexokit roster row carries a ShellInit argv
The hexokit `Roster` entry in `src/cmd/shll/tools.go` SHALL carry `ShellInit: []string{"hexokit", "shell-init", shellPlaceholder}`. Roster order SHALL NOT change (hexokit stays first). The `Tool.ShellInit` doc comment SHALL list hexokit among the current integrators.

- **GIVEN** the hexokit binary is on PATH
- **WHEN** the user runs `shll shell-init zsh`
- **THEN** shll runs `hexokit shell-init zsh` and emits `# ── hexokit ──` followed by its stdout, before the `wt`, `tu`, `hop` blocks (roster order)

#### R2: Old or absent hexokit stays harmless
`runShellInit` SHALL compose hexokit exactly like any other integrator, with no new code path: completion-only output from an older `rk` (< v3.24.6) is composed verbatim with exit 0; a missing `hexokit` binary (ErrNotFound) is skipped silently with no separator; a non-zero `hexokit shell-init` drops its block and separator, writes one `shll shell-init: hexokit: …` line to stderr, and shll exits non-zero.

- **GIVEN** only hexokit is installed and its shell-init prints completion only
- **WHEN** `shll shell-init zsh` runs
- **THEN** stdout is `# ── hexokit ──\n` + that output, stderr is empty, exit 0
- **GIVEN** hexokit is not on PATH
- **WHEN** `shll shell-init zsh` runs
- **THEN** no hexokit separator or output appears and nothing is written to stderr for hexokit

#### R3: doctor applies the wiring check to hexokit
`shll doctor` SHALL treat hexokit as a shell-init tool (derived from `len(ShellInit) > 0`, no logic change): `shell_init: true`, WARN with the not-wired suggestion when shll's block is absent, OK + wired when present. Help text and comments in `doctor.go` SHALL no longer list hexokit/rk among tools without shell integration, and SHALL list hexokit among those with it.

- **GIVEN** all tools installed and an rc file without shll's block
- **WHEN** `shll doctor` runs
- **THEN** hexokit, wt, tu, hop are WARN; idea, fab-kit, gig are OK; exit 0

#### R4: Help, standards, docs and memory list hexokit as a shell-init tool
Every surface that enumerates which tools have shell integration SHALL include hexokit: `shell_init.go` Long help, `doctor.go` Long help, `docs/site/standards/shell-init.md` (+ synced embed `src/cmd/shll/standards/shell-init.md`), `README.md` and `docs/site/install.md` hexokit table rows (completion + tmux guard shim kept first on PATH), `fab/project/context.md`, and the uninstall comments enumerating the shell-integrated set.

- **GIVEN** the change is applied
- **WHEN** grepping those files for the shell-init tool list
- **THEN** hexokit appears in each and no surface still claims only tu/hop/wt

#### R5: PR evidence — start-up timing and macOS VM verification
The PR SHALL report `shll shell-init zsh` wall time before (main) and after (branch), and the result of the macOS VM check (`command -v tmux` is the shim and `rk doctor` passes in a new login shell with the branch's shll ahead of brew's), run under plan Rules 3–4.

- **GIVEN** the branch build
- **WHEN** timing and the VM check are run
- **THEN** both outcomes are recorded for the PR body

### Non-Goals

- LegacyNames fallback (`rk`/`run-kit`) in `runShellInit` — keeps composition logic unchanged; `shll update` moves old installs to `hexokit`
- Changing hexokit's own shell-init output (lazy `compinit`) — separate repo; only measured here
- Fixing the pre-existing README/install-table claims that `idea`/`fab-kit` add completion

## Tasks

### Phase 1: Core Implementation

- [x] T001 Add `ShellInit: []string{"hexokit", "shell-init", shellPlaceholder}` to the hexokit row and update the `Tool.ShellInit` doc comment in `src/cmd/shll/tools.go` <!-- R1 -->
- [x] T002 Update prose listing shell-init tools in `src/cmd/shll/shell_init.go` (Long), `src/cmd/shll/doctor.go` (Long + comments), `src/cmd/shll/uninstall.go` comments <!-- R3 -->

### Phase 2: Tests

- [x] T003 Update `src/cmd/shll/shell_init_test.go` (hexokit in all-integrators + deterministic-order fixtures, new only-hexokit completion-only case), `src/cmd/shll/doctor_test.go` (hexokit WARN when unwired, shell_init true), `src/cmd/shll/tools_test.go` (hexokit ShellInit assertion), and any uninstall test enumerating the set; run scoped then package tests <!-- R2 -->

### Phase 3: Docs

- [x] T004 Update `docs/site/standards/shell-init.md` then run `scripts/sync-standards.sh`; update hexokit rows in `README.md` and `docs/site/install.md`; update `fab/project/context.md` shell-init lists <!-- R4 -->

### Phase 4: Evidence

- [x] T005 Measure `shll shell-init zsh` timing main vs branch; run the macOS VM verification per plan Rules 3–4 (check `xcode-select -p` first; ask the user if CLT are missing); record results in `## Notes` for the PR body <!-- R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: hexokit row has `ShellInit {"hexokit","shell-init",shellPlaceholder}`; `TestRosterOrder` unchanged and passing
- [x] A-002 R2: tests cover hexokit composed first, completion-only hexokit composed verbatim, missing hexokit skipped silently
- [x] A-003 R3: doctor tests assert hexokit WARNs when unwired and reports `shell_init: true`
- [x] A-004 R4: all listed surfaces name hexokit as a shell-init tool; embedded standards copy matches `docs/site/standards/` (README.md:217 fixed in rework)
- [x] A-005 R5: timing numbers and VM verification outcome are recorded for the PR

### Edge Cases & Error Handling

- [x] A-006 R2: hexokit shell-init failure drops its block + separator and reports on stderr only (existing failure test still holds with hexokit present)

### Code Quality

- [x] A-007 Pattern consistency: hexokit row uses the same ShellInit form as wt/tu/hop
- [x] A-008 No unnecessary duplication: no new composition logic; doctor wiring stays derived from `len(ShellInit) > 0`
- [x] A-009: Subprocess invocation continues to route through `internal/proc`
- [x] A-010: `go test ./...` passes; `go vet` clean

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

### Evidence (T005)

**Start-up time** (Mac mini host, hexokit v3.24.5 installed, median of 60 runs):

| Measure | main | branch | Δ |
|---|---|---|---|
| `shll shell-init zsh` | 14.5 ms | 19.8 ms | +5.3 ms |
| `zsh -f` + `compinit -C` + `eval "$(shll shell-init zsh)"` | 31.2 ms | 36.4 ms | +5.2 ms |

Composed zsh blob grows from 382 to 635 lines (hexokit completion + shim re-assert).

**macOS VM** (`macOS` 27.2.1, arm64; current VM state per the plan's macOS exception — CLT present, snapshot untouched):

1. One-liner `zsh -lc "curl -fsSL https://hexokit.com/install | sh"` over non-interactive ssh → exit 0; hexokit 3.24.2 → 3.24.6, shll v0.2.1.
   `~/.zshrc` was not created because Homebrew was already present in this VM state (the fresh-Mac path in `persist_brew_shellenv` creates it); created it empty and ran `shll setup shell zsh`, as the installer would.
2. Before (brew's shll v0.2.1), `zsh -lic`: `command -v tmux` → `/opt/homebrew/bin/tmux`; `rk doctor` → `[FAIL] tmux-guard shim — … PATH resolves tmux to /opt/homebrew/bin/tmux` (M6 reproduced).
3. After (branch shll first on PATH via `.zprofile`), new login shell: `command -v tmux` → `~/.local/share/rk/shims/tmux`; `rk doctor` → `[ OK ] tmux-guard shim — installed; PATH resolves tmux to the shim`; `shll doctor` → `hexokit OK v3.24.6 wired`.
4. `rk doctor` also showed `[FAIL] gig context hook not registered` before and after — unrelated: the installer's `shll setup agent` → `hexokit agent setup` exited 1 with `refusing to write without confirmation: stdin is not a TTY`. After `rk agent setup --yes`, `rk doctor` exits 0 with zero FAIL rows.
5. Harness bits removed (temporary key, `.zprofile` PATH line, branch binary); VM shut down.

Unrelated findings: `rk-desktop` install skipped — `release v3.24.6 has no arm64 DMG asset`; hexokit agent setup's gig-hook step refuses without a TTY under `shll install`.

## Deletion Candidates

- None — this change adds hexokit to the existing shell-init composition without making existing code redundant

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | No doctor logic change; hexokit gains the wiring check by derivation | Wiring check keys on `len(ShellInit) > 0` | S:85 R:90 A:90 D:90 |
| 2 | Confident | Update `fab/project/context.md` shell-init lists too | It enumerates shell-init tools; Brief says "any doc" | S:65 R:90 A:75 D:75 |
| 3 | Confident | Record evidence in plan `## Notes` and the PR body | Brief asks it be reported in the PR | S:75 R:90 A:75 D:80 |

3 assumptions (1 certain, 2 confident, 0 tentative).
