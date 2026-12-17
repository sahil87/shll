# Plan: Managed tmux in check-updates & Login-Shell PATH Wiring

**Change**: 261217-qneo-check-updates-tmux-login-path-wiring
**Intake**: `intake.md`

## Requirements

### Non-Goals

- Modifying `src/cmd/shll/update.go` (owned by Wave 1 step S1) or `src/cmd/shll/cycle_tmux.go` (owned by Wave 1 step S3) — Wave 1 runs in parallel with disjoint file ownership.
- Adding `tmux` to `Roster` — `Roster` remains the 8 HexoKit toolkit tools (Constitution III).
- Removing `~/.local/share/rk/shims/tmux` or changing `hexokit` `shell-init` — owned by Wave 2 step H3 in `hexokit`.

### Design Decisions

#### Managed `tmux` row appended after `Roster` in `check-updates` using `releases.CompareTmuxVersion`
**Decision**: Append a dedicated `tmux` target after `Roster` in `checkUpdateTargets()` (not added to `Roster`), probe managed `releases.InstalledVersion(home, "tmux", "tmux")` first with fallback to system `tmux -V` or `"none"` (without spawning an ephemeral tmux server), and evaluate `update_available` via `!tmuxManaged || releases.CompareTmuxVersion(latest, installed) > 0` and `notable` via `rowUpdateAvailable(r) && notify != versions.NotifyNever`.
**Why**: `changelog.CompareVer` compares only leading numeric dot-components (`3.8` vs `3.8` → `0`) and ignores letter/`-hk<N>` suffixes (`3.8a-hk1` vs `3.8a-hk3`), which would falsely treat behind/stock tmux as up to date. Appending `tmux` after `Roster` matches `shll doctor` ordering and keeps `Roster` unchanged (Constitution III).
**Rejected**: Adding `tmux` to `Roster` (breaks Constitution III and `TestRosterOrder`); using `changelog.CompareVer`/`versions.Notable` (returns `false` on `3.8a → 3.8a-hk3` and `3.8a-hk1 → 3.8a-hk3`); calling `probeTmuxStatus` directly (spawns an ephemeral tmux server for `#{hexokit_features}`).
*Introduced by*: 261217-qneo-check-updates-tmux-login-path-wiring

#### Split shell wiring derived from `filepath.Dir(rcPath)` with auto-created PATH file
**Decision**: Split `shll setup shell` into a 1-line `# >>> shll path >>>` block in `~/.zshenv` (zsh) or `~/.profile`/`~/.bash_profile` (bash) — auto-created at `0644` when absent — and a 1-line `# >>> shll >>>` (`eval "$(shll shell-init <shell>)"`) block in `~/.zshrc`/`~/.bashrc` (retaining the "never creates rc files" exit-2 invariant). Derive the PATH file from `filepath.Dir(rcPath)` when `--rc-file` is omitted, and keep `--rc-file <path>` scoped solely to `<path>`.
**Why**: Non-interactive SSH, systemd `zsh -lc`, and long-lived daemons read `~/.zshenv`/`~/.profile`, not `~/.zshrc`. Fresh macOS/Linux accounts rarely pre-create `~/.zshenv`. Deriving `pathFile` from `filepath.Dir(rcPath)` preserves `runShellSetupDefault`'s signature so `update.go` (owned by S1) triggers in-place migration via `resolveWiringFact` with zero edits to `update.go`, and keeps map-backed `env` tests hermetic.
**Rejected**: Refusing when `~/.zshenv` is absent (fails fresh installs); changing `runShellSetupDefault` signature in `update.go` (violates Wave 1 S1/S2 file disjointness); leaving 6-line `_rk_shims` surgery in `~/.zshrc` and `shll shell-init` (redundant once `sahil87/tmux` carries the native guard).
*Introduced by*: 261217-qneo-check-updates-tmux-login-path-wiring

### Deprecated Requirements

#### `_rk_shims` move-to-front `PATH` surgery in `shll setup shell` and `shll shell-init`
**Reason**: Once `sahil87/tmux` ships the native bare-`kill-server` guard and `hexokit` retires `~/.local/share/rk/shims/tmux`, `shll/bin` and `rk/shims` no longer collide on `tmux`, eliminating the need for 6 lines of shell string surgery in rc files and `shell-init`.
**Migration**: `shll setup shell` and `shll update` rewrite existing verbose `# >>> shll >>>` blocks in place to the 1-line `eval "$(shll shell-init <shell>)"` block and write the 1-line `# >>> shll path >>>` block into `~/.zshenv`/`~/.profile`. `shll shell-init` emits only the single 1-line `shll/bin` `PATH` guard under `# ── shll ──`.

### cli: check-updates

#### R1: Managed `tmux` row in `shll check-updates` and `--json`
`shll check-updates` SHALL include a managed `tmux` row appended after `Roster` (without modifying `Roster`) in both human table output and `--json` (schema 1) with `name: "tmux"` and `formula: "tmux"`. Installed version SHALL resolve from managed `releases.InstalledVersion(home, "tmux", "tmux")` first; when absent, it SHALL fall back to non-managed system `tmux -V` (parsed via `releases.ParseTmuxVersion`) or `"none"` when no `tmux` is present, without spawning an ephemeral tmux server.

- **GIVEN** managed `tmux` is absent and stock system `tmux 3.8a` is on `PATH`, and latest `sahil87/tmux` is `3.8a-hk3`
- **WHEN** `shll check-updates --json` runs on `--source released`
- **THEN** `tools[]` includes `{"name":"tmux","formula":"tmux","installed":"3.8a","latest":"3.8a-hk3","notify":"minor","update_available":true,"notable":true}`
- **AND** `shll check-updates` human output shows `tmux` with `3.8a -> 3.8a-hk3` and `update available (notable)`

- **GIVEN** neither managed nor system `tmux` is installed, and latest `sahil87/tmux` is `3.8a-hk3`
- **WHEN** `shll check-updates --json` runs on `--source released`
- **THEN** `tools[]` includes `tmux` with `"installed":"none"`, `"latest":"3.8a-hk3"`, `"update_available":true`, and `"notable":true`

- **GIVEN** managed `tmux 3.8a-hk1` is installed and latest `sahil87/tmux` is `3.8a-hk3`
- **WHEN** `shll check-updates --json` runs
- **THEN** `tools[]` reports `"installed":"3.8a-hk1"`, `"latest":"3.8a-hk3"`, `"update_available":true`, and (on `released`) `"notable":true`

- **GIVEN** managed `tmux 3.8a-hk3` is installed and latest `sahil87/tmux` is `3.8a-hk3`
- **WHEN** `shll check-updates --json` runs
- **THEN** `tools[]` reports `"update_available":false` and (on `released`) `"notable":false`

#### R2: `tmux` latest-version resolution across `released` and `github` backends and `shll.ai/versions.json`
On `--source released`, `shll check-updates` SHALL look up `"tmux"` in the fetched manifest first and fall back to `versions.LatestGitHubTag(ctx, releases.TmuxRepo)` with `notify: "minor"` when `"tmux"` is absent from the manifest; if the fallback also fails, `tmux` SHALL degrade per-tool (omitted from `--json`, `unavailable` in human table, exit 0). On `--source github`, `shll check-updates` SHALL resolve `"tmux"` via `versions.LatestGitHubTag(ctx, releases.TmuxRepo)` and omit `notify`/`notable` in `--json`. In addition, `versions-policy.json` SHALL declare `"tmux": {"notify":"minor"}` and `site/lib.mjs` SHALL accept `<major>.<minor><letter>[-hk<N>]` tmux release tags alongside semver while remaining fail-closed on invalid tags.

- **GIVEN** a `versions.json` manifest that does not yet contain a `"tmux"` entry and a GitHub redirect for `sahil87/tmux` to `v3.8a-hk3`
- **WHEN** `shll check-updates --source released --json` runs
- **THEN** `tmux` resolves `latest: "3.8a-hk3"`, `notify: "minor"`, and computes `update_available`/`notable` normally

- **GIVEN** a `versions.json` manifest without `"tmux"` and a failing GitHub redirect for `sahil87/tmux`
- **WHEN** `shll check-updates --source released` runs
- **THEN** `tmux` degrades to `unavailable` in human output (omitted from `--json`) and the command exits 0

- **GIVEN** `versions-policy.json` includes `"tmux": {"notify":"minor"}` and GitHub returns tag `v3.8a-hk3`
- **WHEN** `buildVersionsManifest` runs in `site/lib.mjs`
- **THEN** `manifest.tools.tmux` is `{"latest":"3.8a-hk3","notify":"minor","formula":"tmux"}`

### cli: shell-init

#### R3: Single-line `shll/bin` `PATH` guard with zero `_rk_shims` surgery in `shll shell-init`
`shll shell-init <shell>` MUST remove the 6-line `_shll_bin` + `_rk_shims` `PATH`-surgery preamble and emit `# ── shll ──` followed by the single 1-line idempotent POSIX `PATH` guard (`case ":$PATH:" in *":${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}/bin:"*) ;; *) export PATH="${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}/bin:$PATH" ;; esac`) ahead of installed roster tool blocks, remaining 100% eval-safe in both `zsh` and `bash`.

- **GIVEN** `shll shell-init zsh` or `shll shell-init bash` is invoked
- **WHEN** stdout is captured
- **THEN** stdout begins with `# ── shll ──` and the single 1-line `PATH` guard, contains zero `_rk_shims` references, and evaluates cleanly in `zsh`/`bash`

### cli: setup & doctor

#### R4: Split two-file `shll setup shell` wiring, in-place migration, and clean `--uninstall`
`shll setup shell` SHALL split shell wiring into two distinct sentinel blocks when `--rc-file` is not passed:
1. A 1-line `# >>> shll path >>>` / `# <<< shll path <<<` block containing `shllPathLine` written to `${ZDOTDIR:-$HOME}/.zshenv` (zsh) or `$HOME/.profile` (bash, or `$HOME/.bash_profile` if `$HOME/.bash_profile` exists and does not source `.profile`), creating the PATH file at mode `0644` when absent and preserving symlinks when present.
2. A 1-line `# >>> shll >>>` / `# <<< shll <<<` block containing only `eval "$(shll shell-init <shell>)"` written to the interactive rc file (`~/.zshrc` for zsh; `~/.bashrc` on non-darwin / `~/.bash_profile` on darwin for bash), retaining the "never creates rc files" exit-2 invariant and rewriting any existing verbose multi-line `_shll_bin`/`_rk_shims` or legacy `# >>> shll shell-init >>>` block in place.

`--rc-file <path>` SHALL remain scoped solely to `<path>`. `--print` SHALL emit both blocks when `--rc-file` is omitted and the eval block alone when `--rc-file` is passed, without modifying files. `--uninstall` SHALL cleanly remove both `# >>> shll path >>>` (checking both `.profile` and `.bash_profile` for bash) and `# >>> shll >>>` / legacy blocks. Partial/unclosed sentinel blocks in either file MUST cause refusal with exit code 2 and zero file mutations.

- **GIVEN** a fresh zsh environment with an existing `~/.zshrc` and no `~/.zshenv`
- **WHEN** `shll setup shell zsh` runs
- **THEN** `~/.zshenv` is created with the 1-line `# >>> shll path >>>` block, `~/.zshrc` receives the 1-line `# >>> shll >>>` eval block, and a re-run is a byte-identical no-op on both files

- **GIVEN** an existing `~/.zshrc` containing the legacy 8-line `# >>> shll >>>` block (`_shll_bin` + `_rk_shims` + `eval`) and no `~/.zshenv`
- **WHEN** `shll setup shell zsh` runs
- **THEN** `~/.zshrc`'s block is rewritten in place to the 1-line `eval "$(shll shell-init zsh)"` block and `~/.zshenv` receives the 1-line `# >>> shll path >>>` block

- **GIVEN** both `# >>> shll path >>>` in `~/.zshenv` and `# >>> shll >>>` in `~/.zshrc` are installed
- **WHEN** `shll setup shell --uninstall zsh` runs
- **THEN** both blocks are cleanly removed while surrounding user content and symlinks remain intact

#### R5: Two-file wiring verification in `shll doctor` enabling automatic `shll update` migration
`resolveWiringFact` in `src/cmd/shll/doctor.go` SHALL verify BOTH that the interactive rc file holds the canonical 1-line `# >>> shll >>>` eval block (no leftover `_shll_bin`/`_rk_shims` lines, no legacy sentinel, not corrupt) AND that the login PATH file holds the canonical `# >>> shll path >>>` block (not corrupt). Pre-migration verbose `~/.zshrc` blocks (or rc blocks missing the companion PATH block) MUST report `wired: false, outdatedWiring: true` so `shll doctor` flags them and `shll update`'s existing `ensureUpdateShellWiring` migrates them automatically without editing `update.go`.

- **GIVEN** an rc file with the old verbose multi-line `# >>> shll >>>` block and no `~/.zshenv`
- **WHEN** `resolveWiringFact` evaluates the environment
- **THEN** `wired` is `false`, `outdatedWiring` is `true`, and `shll doctor` reports `WARN` for shell-init wiring

- **GIVEN** both `~/.zshenv` (`# >>> shll path >>>`) and `~/.zshrc` (1-line `# >>> shll >>>` eval) are canonically wired
- **WHEN** `resolveWiringFact` evaluates the environment
- **THEN** `wired` is `true`, `outdatedWiring` is `false`, and `shll doctor` reports `OK`

## Tasks

### Phase 1: Core Implementation

- [x] T001 [P] Add managed `tmux` target, installed/latest resolution (manifest + GitHub redirect fallback), `CompareTmuxVersion`-based `update_available`/`notable` semantics, and unit tests in `src/cmd/shll/check_updates.go` and `src/cmd/shll/check_updates_test.go` <!-- R1 -->
- [x] T002 [P] Add `"tmux": {"notify":"minor"}` to `versions-policy.json`, accept tmux `<major>.<minor><letter>[-hk<N>]` tags alongside semver in `site/lib.mjs`, and add tests in `site/build.test.mjs` <!-- R2 -->
- [x] T003 [P] Replace the 6-line `_shll_bin` + `_rk_shims` preamble with single-line `shllPathLine` in `src/cmd/shll/shell_init.go` and update `src/cmd/shll/shell_init_test.go` <!-- R3 -->

### Phase 2: Shell Wiring & Doctor Integration

- [x] T004 Split `shll setup shell` into `# >>> shll path >>>` (`~/.zshenv` / `~/.profile` / `~/.bash_profile`, auto-created if absent) + 1-line `# >>> shll >>>` eval (`~/.zshrc` / `~/.bashrc`), update `--print`/`--uninstall`/migration/corrupt-sentinel handling and `setupShellLong` help text in `src/cmd/shll/shell_setup.go`, `src/cmd/shll/setup.go`, and `src/cmd/shll/shell_setup_test.go` <!-- R4 -->
- [x] T005 Update `resolveWiringFact` in `src/cmd/shll/doctor.go` and test fixtures/assertions in `src/cmd/shll/doctor_test.go` (and any affected tests in `src/cmd/shll/`) for canonical two-file wiring, then run full Go and Node test suites verifying zero edits to `update.go`/`cycle_tmux.go` <!-- R5 -->

## Execution Order

- T001, T002, and T003 are independent and parallelizable.
- T003 defines `shllPathLine` consumed by T004.
- T004 blocks T005 (`resolveWiringFact` consumes the PATH block/file helpers introduced in `shell_setup.go`).

## Acceptance

### Functional Completeness

- [x] A-001 R1: `shll check-updates` and `shll check-updates --json` emit a `tmux` row (appended after `Roster`, without modifying `Roster`) reporting managed version, system `tmux -V`, or `"none"`, with `update_available: true` and `notable: true` (`released`) when managed `tmux` is absent or behind `latest`, and `false` when current
- [x] A-002 R2: `shll check-updates --source released` checks `manifest.Tools["tmux"]` first and falls back to `versions.LatestGitHubTag(ctx, releases.TmuxRepo)` with `notify: "minor"`; `versions-policy.json` lists `"tmux"` and `site/lib.mjs` builds `versions.json` cleanly with tmux tags
- [x] A-003 R3: `shll shell-init zsh` and `shll shell-init bash` emit `# ── shll ──` followed by the 1-line `shllPathLine` with zero `_rk_shims` surgery and remain eval-safe
- [x] A-004 R4: `shll setup shell` writes the 1-line `# >>> shll path >>>` block to `~/.zshenv` (zsh) or `~/.profile`/`~/.bash_profile` (bash), writes the 1-line `# >>> shll >>>` eval block to `~/.zshrc`/`~/.bashrc`, migrates verbose blocks in place, and `--uninstall` cleanly removes both blocks
- [x] A-005 R5: `resolveWiringFact` in `src/cmd/shll/doctor.go` checks both `# >>> shll path >>>` and canonical 1-line `# >>> shll >>>` eval blocks, flagging pre-migration verbose blocks as `outdatedWiring: true`

### Behavioral Correctness

- [x] A-006 R1: `tmux` version comparison uses `releases.CompareTmuxVersion` (e.g., `3.8a-hk1 < 3.8a-hk3` → `update_available: true`, `3.8a-hk3 == 3.8a-hk3` → `update_available: false`) rather than `changelog.CompareVer`
- [x] A-007 R4: Fresh `shll setup shell` creates missing `~/.zshenv` / `~/.profile` (`0644`) while still refusing with exit 2 when `~/.zshrc` / `~/.bashrc` / `--rc-file` does not exist; re-runs are byte-identical no-ops; `--rc-file` touches only the specified path
- [x] A-008 R5: `src/cmd/shll/update.go` and `src/cmd/shll/cycle_tmux.go` remain untouched (disjoint Wave 1 ownership preserved)

### Removal Verification

- [x] A-009 R3: `shllPathInitLines` and all `_rk_shims` move-to-front string surgery are removed from `src/cmd/shll/shell_init.go` and `src/cmd/shll/shell_setup.go`

### Scenario Coverage

- [x] A-010 R1: Unit tests in `src/cmd/shll/check_updates_test.go` cover managed `tmux` absent (system `3.8a` and `"none"`), managed `tmux` behind (`3.8a-hk1` → `3.8a-hk3`), managed `tmux` current, `--source released` manifest + redirect fallback, `--source github`, and human table output
- [x] A-011 R2: Unit tests in `site/build.test.mjs` cover `"tmux"` with `v3.8a-hk3` / `v3.8a-hk4` tags and fail-closed rejection of invalid non-semver/non-tmux tags
- [x] A-012 R4: Unit tests in `src/cmd/shll/shell_setup_test.go` and `src/cmd/shll/shell_init_test.go` cover fresh zsh/bash installs, idempotent re-run, verbose-block migration, symlink preservation, `--print`, `--uninstall`, and zero `_rk_shims` output

### Edge Cases & Error Handling

- [x] A-013 R2: When `"tmux"` is absent from the manifest AND the GitHub redirect fails on `--source released`, `tmux` degrades per-tool (`unavailable` in table, omitted from `--json`) without failing the command (exit 0)
- [x] A-014 R4: Partial/unclosed sentinel blocks in either the PATH file (`~/.zshenv`/`~/.profile`) or the rc file (`~/.zshrc`/`~/.bashrc`) fail closed with exit 2 and zero file modifications; bash `--uninstall` checks both `~/.profile` and `~/.bash_profile`

### Code Quality

- [x] A-015 Pattern consistency: New code follows naming, named constants (no magic strings), and structural patterns of surrounding `src/cmd/shll/` code; `TestNoProcImports` passes on `shell_setup.go`
- [x] A-016 No unnecessary duplication: Existing utilities (`releases.CompareTmuxVersion`, `releases.ParseTmuxVersion`, `releases.InstalledVersion`, `versions.LatestGitHubTag`, `writeFilePreservingSymlink`) are reused rather than duplicated
- [x] A-017 Subprocess isolation: All subprocess invocations route through `internal/proc` (no direct `os/exec` in command code); `go test ./...` and `node --test site/build.test.mjs` pass cleanly

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `src/cmd/shll/shell_init.go:shllPathInitBlock` — 1-line wrapper returning `shllPathLine + "\n"` after `shllPathInitLines` was collapsed to a single constant; callers can inline `shllPathLine + "\n"` directly.
- `src/cmd/shll/shell_setup.go:wantLines` — 1-line helper taking an unused `_ blockMatch` parameter and returning `[]string{evalLine(shell)}` now that `# >>> shll >>>` holds only the eval line.

## Deferred Findings

- should-fix — `src/cmd/shll/shell_setup.go:207-213` — `sourcesDotProfile` trims only quotes from the sourced token, so bash one-liners like `if [ -f ~/.profile ]; then . ~/.profile; fi` retain a trailing `;` and fail to match `/.profile`.
- should-fix — `src/cmd/shll/check_updates_test.go:153` — `TestCheckUpdates_ReleasedHappyPathTable` checks total line count (`len(Roster)+2`) on the manifest-omits-tmux + failing-redirect path but does not explicitly assert the trailing `tmux` line displays `unavailable`.
- should-fix — `docs/memory/ci/pages-plumbing.md:20` — Memory file (not listed in intake's Affected Memory) still states `versions.json` requires strict semver without noting the `tmux` tag exception (and `docs/memory/cli/standards-content.md:213` still references `shllPathInitLines` + `rk/shims` ordering); update during hydrate.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Append managed `tmux` row after `Roster` in `checkUpdateTargets()` without adding `tmux` to `Roster` | Mirrors `shll doctor` ordering and satisfies Constitution III (`TestShllSelf_NotInRoster` / `TestRosterOrder`) | S:90 R:95 A:95 D:95 |
| 2 | Certain | Use `releases.CompareTmuxVersion` and `rowUpdateAvailable(r) && r.notify != versions.NotifyNever` for `tmux` rows instead of `changelog.CompareVer` / `versions.Notable` | `changelog.CompareVer` ignores `-hk<N>` suffixes and would falsely report behind/stock tmux as up to date | S:95 R:95 A:95 D:95 |
| 3 | Certain | On `--source released`, look up `"tmux"` in `manifest.Tools` first and fall back to `versions.LatestGitHubTag(ctx, releases.TmuxRepo)` with `notify: "minor"`; also add `"tmux"` to `versions-policy.json` and accept tmux version tags in `site/lib.mjs` | Satisfies both S2 and Plan Rule 4 while remaining resilient before `pages.yml` redeploys `versions.json` | S:85 R:85 A:85 D:80 |
| 4 | Certain | Auto-create missing `~/.zshenv` / `~/.profile` (`0644`) for `# >>> shll path >>>` while keeping the "never creates rc files" exit-2 invariant for `~/.zshrc` / `~/.bashrc` / `--rc-file` | Fresh accounts rarely pre-create `~/.zshenv`; rc-file invariant is pinned by existing tests | S:85 R:90 A:90 D:85 |
| 5 | Certain | Derive PATH file from `filepath.Dir(rcPath)` when `--rc-file` is omitted, and scope `--rc-file <path>` solely to `<path>` | Preserves `runShellSetupDefault`'s signature (zero edits to `update.go`, owned by S1) and keeps map-backed `env` tests hermetic | S:80 R:90 A:90 D:85 |
| 6 | Certain | Keep single-line `shllPathLine` under `# ── shll ──` in `shll shell-init`, dropping all `_rk_shims` surgery | Directly matches S2 brief and preserves standalone `eval "$(shll shell-init ...)"` / `--rc-file` usage | S:90 R:90 A:90 D:85 |
| 7 | Certain | Update `resolveWiringFact` in `doctor.go` to require both `# >>> shll path >>>` and canonical 1-line `# >>> shll >>>`, marking old verbose blocks as `outdatedWiring: true` | Keeps `shll doctor` consistent with `shll setup shell` and triggers in-place migration via `update.go`'s `ensureUpdateShellWiring` without editing `update.go` | S:90 R:90 A:95 D:90 |

7 assumptions (7 certain, 0 confident, 0 tentative).
