# Intake: Managed tmux in check-updates & Login-Shell PATH Wiring

**Change**: 261217-qneo-check-updates-tmux-login-path-wiring
**Created**: 2026-12-17

## Origin

> Execute step S2 (Add managed tmux row to shll check-updates / --json; split shll setup shell into 1-line PATH block in ~/.zshenv/~/.profile + 1-line eval in ~/.zshrc/~/.bashrc; drop duplicated _rk_shims PATH surgery from shell_setup.go and shell_init.go) of the plan at /home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-17-seamless-v4-upgrade-experience.md. Read the whole plan first (Decisions and Rules bind you), then implement only the S2 Brief.

Initiated as Wave 1 step **S2** of the cross-repo seamless v4 upgrade plan (`26-12-17-seamless-v4-upgrade-experience.md`), which runs in parallel with **S1** (`src/cmd/shll/update.go`) and **S3** (`src/cmd/shll/cycle_tmux.go`) in `shll`, **T1** (`sahil87/tmux` native bare-`kill-server` guard), and **H1**/**H2** in `hexokit`. All high-level design decisions are locked in the plan's "Decisions Already Taken" table and Operator Execution Rules.

## Why

Live walkthroughs upgrading hosts from HexoKit v3.43.4 to v4.0.5 surfaced three concrete failures in `shll`'s update-check and shell-wiring surfaces:

1. **HexoKit UI falsely reports "All tools up to date" while managed `tmux` is missing or behind.** `shll check-updates` / `--json` currently sweeps `shll` plus `Roster` tools only and omits managed `sahil87/tmux`. Immediately after upgrading `hexokit` on `shll 0.3.16`, `POST /api/updates/check` returned `{"tools":[]}` and the UI toasted `"All tools up to date"` while `shll update --dry-run` still wanted to install `tmux 3.8a-hk3`.
2. **Non-interactive and login shells miss `~/.local/share/shll/bin`.** `shll setup shell` writes `# >>> shll >>>` (both `PATH` and `eval "$(shll shell-init ...)"`) only to `~/.zshrc` / `~/.bashrc` (interactive shells), not `~/.zshenv` / `~/.profile`. Non-interactive SSH (`ssh host 'xk ...'`), systemd's `zsh -lc` autostart unit, and long-lived daemons cannot find `shll`, `xk`, or managed `tmux` on `PATH` (causing `POST /api/updates/check` → HTTP `502`: `shll not found on PATH`).
3. **Duplicated, noisy `_rk_shims` `PATH` surgery across rc files and `shell-init`.** Today `shll setup shell` writes an 8-line `# >>> shll >>>` block containing `_shll_bin` + `_rk_shims` move-to-front string surgery into `~/.zshrc` AND `shll shell-init` emits the same 6-line preamble on every shell startup. With `T1` + `H3` moving the bare-`kill-server` guard natively into `sahil87/tmux` and retiring `~/.local/share/rk/shims/tmux`, `shll/bin` and `rk/shims` have zero colliding binaries — eliminating all need for `_rk_shims` `PATH` surgery in `shll`.

Without S2, UI update checks remain blind to managed `tmux`, login/non-interactive shells stay broken without manual rc edits, and every user's `~/.zshrc` carries unnecessary multi-line shell surgery.

## What Changes

### Disjoint Ownership Guardrail (Wave 1 Parallelism)

S2 runs in parallel with S1 (`src/cmd/shll/update.go`) and S3 (`src/cmd/shll/cycle_tmux.go`). S2 **MUST NOT** modify `src/cmd/shll/update.go` or `src/cmd/shll/cycle_tmux.go`. Automatic migration of existing verbose `~/.zshrc` blocks during `shll update` works through `update.go`'s existing calls to `resolveWiringFact` (`doctor.go`) and `runShellSetupDefault` (`shell_setup.go`) with zero edits to `update.go`.

### 1. Managed `tmux` Row in `shll check-updates` & `--json` (`src/cmd/shll/check_updates.go`)

- **Target set (`checkUpdateTargets`)**: Append a managed `tmux` target after `Roster` (preserving `shll`-first → `Roster` order → `tmux`, matching `shll doctor`'s ordering; do **not** add `tmux` to `Roster`, preserving Constitution III and `TestShllSelf_NotInRoster` / `TestRosterOrder`):
  - `name: releases.TmuxBinaryName` (`"tmux"`)
  - `formulaLeaf: releases.TmuxBinaryName` (`"tmux"`)
  - `repo: releases.TmuxRepo` (`"tmux"`)
  - `isTmux: true` (new boolean on `checkTarget` and `checkUpdateRow`).
- **Installed version resolution (`resolveOneTarget` / `probeTmuxCheckInstalled`)**:
  - Check managed `tmux` first via `releases.InstalledVersion(home, releases.TmuxBinaryName, releases.TmuxBinaryName)`:
    - When present: set `row.tmuxManaged = true`, `row.installed = strings.TrimPrefix(strings.TrimSpace(ver), "v")` (e.g. `"3.8a-hk1"`, `"3.8a-hk3"`).
  - When managed `tmux` is absent (`row.tmuxManaged = false`):
    - Probe non-managed system `tmux` on `PATH` (`sysPath := proc.Path(releases.TmuxBinaryName)`, skipping paths under `home` via `isUnderDir(sysPath, home)`): run `proc.Run(subCtx, sysPath, "-V")` under `versionTimeout` and parse via `releases.ParseTmuxVersion(string(out))`.
    - If system `tmux` resolves: set `row.installed = ver` (e.g. `"3.8a"`, `"3.3a"`).
    - If no system `tmux` is present or `-V` fails: set `row.installed = tmuxNoneInstalled` (`"none"`, named constant).
  - **Do NOT call `probeTmuxFeatures`** (never spawn an ephemeral tmux server during fast read-only `check-updates`).
- **Latest version resolution (`resolveOneTarget`)**:
  - `--source github`: call `versions.LatestGitHubTag(ctx, releases.TmuxRepo)`; strip leading `"v"` (`strings.TrimPrefix(strings.TrimSpace(tag), "v")`). On error, set `row.fetchFailed = true` (per-tool degradation, exit 0).
  - `--source released`:
    - First check `manifestEntry(manifest, tgt)` (`manifest.Tools["tmux"]`). When present, set `row.inManifest = true`, `row.latest = strings.TrimPrefix(strings.TrimSpace(mt.Latest), "v")`, and `row.notify = mt.Notify` (defaulting empty `mt.Notify` to `versions.NotifyMinor`).
    - Fallback when `"tmux"` is absent from the fetched manifest (e.g. against an older deployed `shll.ai/versions.json` before `pages.yml` republishes): resolve via `versions.LatestGitHubTag(ctx, releases.TmuxRepo)` with `row.notify = versions.NotifyMinor` and `row.inManifest = true`; if that redirect fetch also fails, set `row.fetchFailed = true` and degrade per-tool (omitted from `--json`, `unavailable` in table, exit 0 — never fail the whole `--source released` check).
- **Update & notable comparison for `tmux` (critical: do NOT use `changelog.CompareVer` / `versions.Notable`)**:
  - `changelog.CompareVer` compares only leading numeric dot-components (`3.8` vs `3.8` → `0`) and ignores letter/`-hk<N>` suffixes (`3.8a-hk1` vs `3.8a-hk3`), and `versions.Notable` delegates to `changelog.CompareVer`/`FirstDiffComponent`.
  - In `rowUpdateAvailable(r)`: when `r.isTmux`:
    - Return `false` if `!rowResolved(r)` (`r.installed == "" || r.latest == ""`).
    - Return `true` if `!r.tmuxManaged` (managed `sahil87/tmux` is absent — whether system `tmux` is `3.8a`, `3.3a`, or `"none"`).
    - Return `releases.CompareTmuxVersion(r.latest, r.installed) > 0` when `r.tmuxManaged`.
  - In `rowNotable(r)` (used on `--source released` for both JSON and human table):
    - When `r.isTmux`: return `rowUpdateAvailable(r) && r.notify != versions.NotifyNever` (so missing or behind managed `tmux` emits `"notify": "minor", "update_available": true, "notable": true`; current managed `tmux` emits `"notify": "minor", "update_available": false, "notable": false`).
    - For all non-`tmux` targets: continue delegating to `versions.Notable(r.notify, r.installed, r.latest)` unchanged.
- **JSON schema 1 & human table compatibility**:
  - Additive under `schema: 1`. Example emitted row when stock system `3.8a` is installed and managed `tmux` is absent (`--source released`):
    ```json
    {
      "name": "tmux",
      "formula": "tmux",
      "installed": "3.8a",
      "latest": "3.8a-hk3",
      "notify": "minor",
      "update_available": true,
      "notable": true
    }
    ```
  - When no `tmux` is installed at all: `"installed": "none", "latest": "3.8a-hk3", "notify": "minor", "update_available": true, "notable": true`.
  - On `--source github`: `"notify"` and `"notable"` remain omitted (`Notable: nil`, `Notify: ""`), consistent with all other rows.
  - Human table renders via `checkUpdateCells` (`none -> 3.8a-hk3   update available (notable)`, `3.8a -> 3.8a-hk3   update available (notable)`, `3.8a-hk1 -> 3.8a-hk3   update available (notable)`, `3.8a-hk3   up to date`).

### 2. Include `tmux` in `versions-policy.json` & `site/lib.mjs`

To satisfy Plan Verification Rule 4 (`https://shll.ai/versions.json` lists `shll`, `hexokit`, `tmux` once `pages.yml` runs):

- Add `"tmux": { "notify": "minor" }` to `versions-policy.json`.
- In `site/lib.mjs`: extend version validation (`isValidManifestVersion` / `buildVersionsManifest`) to accept tmux's `<major>.<minor><letter>[-hk<N>]` tag format (e.g. `3.8a-hk3`, `3.8a-hk4`) in addition to standard 3-part semver (`SEMVER_RE`), while continuing to reject arbitrary garbage strings fail-closed.
- Update `site/build.test.mjs` to cover `tmux` tag acceptance and invalid-tag rejection.

### 3. Split & Simplify `shll setup shell` (`src/cmd/shll/shell_setup.go`, `src/cmd/shll/setup.go`, `src/cmd/shll/doctor.go`)

- **Shared single-line PATH constant (`src/cmd/shll/shell_init.go`)**:
  Replace the 6-line `shllPathInitLines` (`_shll_bin` + `_rk_shims` move-to-front loop) with one single-line POSIX constant:
  ```go
  const shllPathLine = `case ":$PATH:" in *":${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}/bin:"*) ;; *) export PATH="${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}/bin:$PATH" ;; esac`
  ```
- **Two sentinel blocks (`src/cmd/shll/shell_setup.go`)**:
  - **PATH-only block** (`pathOpenSentinel = "# >>> shll path >>>"`, `pathCloseSentinel = "# <<< shll path <<<"`):
    ```sh
    # >>> shll path >>>
    case ":$PATH:" in *":${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}/bin:"*) ;; *) export PATH="${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}/bin:$PATH" ;; esac
    # <<< shll path <<<
    ```
  - **Interactive eval block** (`openSentinel = "# >>> shll >>>"`, `closeSentinel = "# <<< shll <<<"`):
    ```sh
    # >>> shll >>>
    eval "$(shll shell-init <shell>)"
    # <<< shll <<<
    ```
  - Legacy sentinel (`# >>> shll shell-init >>>` / `# <<< shll shell-init <<<`) remains recognized for in-place migration and `--uninstall`.
- **Target file routing**:
  - **zsh**:
    - PATH file: `${ZDOTDIR:-$HOME}/.zshenv`
    - Interactive rc file: `${ZDOTDIR:-$HOME}/.zshrc`
  - **bash**:
    - PATH file (`resolvePathFileFromDir("bash", dir)`): `$HOME/.bash_profile` if `$HOME/.bash_profile` exists on disk AND does not source `.profile` (no uncommented `.profile` reference); otherwise `$HOME/.profile`.
    - Interactive rc file (`resolveRcFile("bash", env)`): `$HOME/.bashrc` on non-darwin, `$HOME/.bash_profile` on darwin (preserving `osGoos` cross-platform abstraction; when PATH file and rc file resolve to the same `$HOME/.bash_profile` on darwin, the two distinct sentinel pairs `# >>> shll path >>>` and `# >>> shll >>>` coexist cleanly without colliding).
  - Derive the PATH file from `filepath.Dir(rcPath)` (`resolvePathFileFromDir(shell, filepath.Dir(rcPath))`) whenever `--rc-file` is **not** passed (`!userProvidedPath`). This keeps `runShellSetupDefault`'s signature unchanged (zero edits to `update.go` or `install.go`) and guarantees map-backed-`env` tests stay hermetic inside `t.TempDir()`.
- **File creation & symlink invariants**:
  - Interactive **rc file** retains the existing "shll never creates rc files" exit-2 invariant (`os.Stat` → exit 2 if missing).
  - Login **PATH file** (`~/.zshenv` / `~/.profile`): **created** (mode `0644`) if missing on a fresh machine (since fresh macOS/Linux setups rarely pre-create `~/.zshenv`); when already present (including dotfile-manager symlinks), uses the same symlink-preserving `O_APPEND` (fresh block) / `EvalSymlinks → O_TRUNC` (in-place rewrite) strategies as the rc file.
  - Partial/unclosed sentinel refusal (exit 2, zero mutation) applies to **both** the PATH file and the rc file.
  - **In-place migration of existing verbose `~/.zshrc` blocks**: `wantLines` returns strictly `[]string{evalLine(shell)}` (1 line). Existing multi-line `# >>> shll >>>` blocks carrying `_shll_bin` + `_rk_shims` (or stale `HOMEBREW_REQUIRE_TAP_TRUST`) are rewritten in place to the 1-line `eval` block while the 1-line `# >>> shll path >>>` block is ensured in `~/.zshenv` / `~/.profile`.
- **`--rc-file <path>` escape hatch**:
  - When `--rc-file <path>` is explicitly passed, modify/inspect **only** `<path>` (write the 1-line `# >>> shll >>>` eval block into `<path>`; do not touch `$HOME/.zshenv` or `$HOME/.profile`).
- **`--print`**:
  - With `--rc-file <path>`: print the exact 1-line `# >>> shll >>>` eval block (`buildBlock(shell)`), matching single-file override semantics.
  - Without `--rc-file`: print the `# >>> shll path >>>` block (`buildPathBlock()`) followed by the `# >>> shll >>>` eval block (`buildBlock(shell)`), modifying no files.
- **`--uninstall`**:
  - Without `--rc-file`: remove `# >>> shll >>>` (and legacy `# >>> shll shell-init >>>`) from `rcPath`, AND remove `# >>> shll path >>>` from `pathFile` (for bash, check both `<dir>/.profile` and `<dir>/.bash_profile` so uninstall cleans up even if `.bash_profile` changed since install). Missing files or absent blocks are benign no-ops (exit 0).
  - With `--rc-file <path>`: remove `# >>> shll >>>`, legacy `# >>> shll shell-init >>>`, and `# >>> shll path >>>` (if present) from `<path>` only.
- **`shll doctor` wiring check & `shll update` auto-migration (`src/cmd/shll/doctor.go`)**:
  - Update `resolveWiringFact(env)` to check BOTH:
    1. `rcPath` contains a canonical 1-line `# >>> shll >>>` block whose trimmed body is exact `evalLine(shell)` (no leftover `_shll_bin`/`_rk_shims` lines, no legacy sentinel, not corrupt), AND
    2. `pathFile` (`resolvePathFileFromDir(shell, filepath.Dir(rcPath))`) contains the canonical `# >>> shll path >>>` block (not corrupt).
  - When `rcPath` still holds an older verbose `# >>> shll >>>` block (with `_shll_bin`/`_rk_shims`) or `pathFile` lacks `# >>> shll path >>>` while `rcPath` has shll wiring, `wired` is `false` and `outdatedWiring` is `true` — so `shll update`'s `ensureUpdateShellWiring` automatically migrates existing users in place without touching `update.go`!
  - Update `setupShellLong` in `src/cmd/shll/setup.go` to document the split `~/.zshenv`/`~/.profile` PATH block + 1-line `~/.zshrc`/`~/.bashrc` eval block.

### 4. Drop `_rk_shims` Surgery from `shll shell-init` (`src/cmd/shll/shell_init.go`)

- Remove `shllPathInitLines` (the 6-line `_shll_bin` + `_rk_shims` move-to-front loop) completely.
- `runShellInit` emits `# ── shll ──\n` followed by `shllPathLine + "\n"` (the same 1-line idempotent `shll/bin` `PATH` guard, zero `_rk_shims` references, zero subshells, 100% eval-safe in `zsh` and `bash`), followed by each installed roster integrator's `# ── <tool> ──` + output as before.

### 5. Tests

- `src/cmd/shll/check_updates_test.go`:
  - Managed `tmux` absent with system `3.8a` present → `installed: "3.8a"`, `update_available: true`, `notable: true`, `notify: "minor"` (`released`) / omitted notify+notable (`github`).
  - Managed `tmux` absent and no system `tmux` → `installed: "none"`, `update_available: true`, `notable: true`.
  - Managed `tmux` behind (`3.8a-hk1` vs `3.8a-hk3`) → `update_available: true`, `notable: true`.
  - Managed `tmux` current (`3.8a-hk3` vs `3.8a-hk3`) → `update_available: false`, `notable: false`.
  - Released backend fallback to `LatestGitHubTag` when manifest omits `"tmux"`, and graceful per-tool degradation when fallback also fails.
  - Human table rendering for all `tmux` states.
- `src/cmd/shll/shell_setup_test.go`:
  - Fresh zsh install creates `~/.zshenv` with 1-line `# >>> shll path >>>` block + writes 1-line `# >>> shll >>>` eval block in `~/.zshrc`.
  - Fresh bash install writes `# >>> shll path >>>` in `~/.profile` (and into `~/.bash_profile` when `~/.bash_profile` exists without sourcing `~/.profile`) + 1-line eval in `~/.bashrc` (Linux) / coexists in `~/.bash_profile` (darwin).
  - Idempotent re-run is byte-identical no-op on both files.
  - In-place migration of existing verbose 8-line `~/.zshrc` block (`_shll_bin` + `_rk_shims`) reduces `~/.zshrc` to 1-line eval and creates `~/.zshenv` PATH block (and `resolveWiringFact` marks the old verbose block `outdatedWiring: true` so `shll update`'s `ensureUpdateShellWiring` triggers migration).
  - Symlink preservation on existing `~/.zshenv` / `~/.profile` and `~/.zshrc` / `~/.bashrc`.
  - Partial/corrupt sentinel refusal on `~/.zshenv` as well as `~/.zshrc`.
  - `--uninstall` cleanly removes both `# >>> shll path >>>` and `# >>> shll >>>` (and legacy `# >>> shll shell-init >>>`).
  - `TestNoProcImports` continues passing (pure file I/O).
- `src/cmd/shll/shell_init_test.go`:
  - Emits 1-line `shllPathLine` under `# ── shll ──`, contains zero `_rk_shims` surgery, and stays eval-safe across zsh and bash.
- `src/cmd/shll/doctor_test.go`:
  - Update `writeWiredRC` to write both `.zshenv` (`# >>> shll path >>>`) and `.zshrc` (1-line `# >>> shll >>>`), and add test coverage that an old verbose `.zshrc` without `.zshenv` reports outdated wiring (`WARN`).
- `site/build.test.mjs`:
  - Cover `"tmux"` in `versions-policy.json` with `v3.8a-hk3` / `v3.8a-hk4` tags and fail-closed rejection of invalid non-semver/non-tmux tags.

## Affected Memory

- `cli/check-updates`: (modify) Document the managed `tmux` row in `check-updates` and `--json` (installed managed vs system/`none`, `CompareTmuxVersion`, `notable: true` when absent/behind, manifest lookup + redirect fallback).
- `cli/setup`: (modify) Document the split two-file `setup shell` wiring (`# >>> shll path >>>` in `~/.zshenv`/`~/.profile`/`~/.bash_profile` + 1-line `# >>> shll >>>` eval in `~/.zshrc`/`~/.bashrc`), PATH-file auto-creation, in-place migration from verbose `_rk_shims` blocks, and two-file `--uninstall`.
- `cli/shell-init`: (modify) Document removal of the 6-line `_shll_bin` + `_rk_shims` PATH-surgery preamble in favor of the 1-line `shll/bin` `PATH` guard.
- `cli/doctor`: (modify) Document `resolveWiringFact` checking both the login PATH file (`# >>> shll path >>>`) and the 1-line interactive eval block (`# >>> shll >>>`).

## Impact

- `src/cmd/shll/check_updates.go` & `src/cmd/shll/check_updates_test.go`
- `src/cmd/shll/shell_setup.go` & `src/cmd/shll/shell_setup_test.go`
- `src/cmd/shll/shell_init.go` & `src/cmd/shll/shell_init_test.go`
- `src/cmd/shll/doctor.go` & `src/cmd/shll/doctor_test.go`
- `src/cmd/shll/setup.go` (help copy for `setupShellLong`)
- `versions-policy.json`, `site/lib.mjs`, `site/build.test.mjs`
- **Explicitly untouched** (Wave 1 disjointness): `src/cmd/shll/update.go` (owned by S1), `src/cmd/shll/cycle_tmux.go` (owned by S3)
- PR evidence: `just demo` transcripts (CLI stdout changes on `check-updates`, `shell-init`, and `setup shell --print`) plus `go test ./...` and `node --test site/build.test.mjs`.

## Open Questions

None — all design decisions are locked in the v4 upgrade plan (`26-12-17-seamless-v4-upgrade-experience.md`).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Append managed `tmux` row after `Roster` in `checkUpdateTargets()` without adding `tmux` to `Roster` | Mirrors `shll doctor` ordering and satisfies Constitution III (`Roster` stays the 8 toolkit tools; guarded by `TestShllSelf_NotInRoster` / `TestRosterOrder`) | S:90 R:95 A:95 D:95 |
| 2 | Certain | Use `releases.CompareTmuxVersion` and `rowUpdateAvailable(r) && r.notify != versions.NotifyNever` for `tmux` rows instead of `changelog.CompareVer` / `versions.Notable` | `changelog.CompareVer` ignores letter/`-hk<N>` suffixes (`3.8a-hk1` vs `3.8a-hk3` returns 0), which would violate the locked S2 requirement that absent/behind managed `tmux` emits `update_available: true, notable: true` | S:95 R:95 A:95 D:95 |
| 3 | Certain | On `--source released`, look up `"tmux"` in `manifest.Tools` first and fall back to `versions.LatestGitHubTag(ctx, releases.TmuxRepo)` with `notify: "minor"` when absent from the manifest; also add `"tmux"` to `versions-policy.json` and accept tmux version strings in `site/lib.mjs` | Plan S2 specifies manifest / GitHub release resolution and Plan Rule 4 requires `shll.ai/versions.json` to list `tmux`; fallback ensures `check-updates` works immediately even before `pages.yml` redeploys `versions.json` | S:85 R:85 A:85 D:80 |
| 4 | Certain | Create missing `~/.zshenv` / `~/.profile` (mode `0644`) when writing `# >>> shll path >>>`, while keeping the "never creates rc files" exit-2 invariant for `~/.zshrc` / `~/.bashrc` / `--rc-file` | Fresh macOS and Linux accounts almost never pre-create `~/.zshenv` (and `scripts/install.sh` only touches `~/.zshrc`), so refusing on missing `~/.zshenv` would fail `shll setup shell` on fresh machines; existing rc-file invariant is pinned by tests | S:85 R:90 A:90 D:85 |
| 5 | Certain | Derive the PATH file from `filepath.Dir(rcPath)` when `--rc-file` is omitted, and keep `--rc-file <path>` scoped strictly to `<path>` | Preserves `runShellSetupDefault`'s signature so `update.go` (owned by S1) needs zero edits while auto-migrating verbose `~/.zshrc` blocks, keeps map-backed `env` tests hermetic, and prevents `--rc-file` from unexpectedly mutating real `$HOME/.zshenv` | S:80 R:90 A:90 D:85 |
| 6 | Certain | Keep a single-line idempotent `shll/bin` `PATH` guard (`shllPathLine`) under `# ── shll ──` in `shll shell-init`, dropping all `_rk_shims` surgery | Directly matches S2 brief ("keep at most a 1-line idempotent `shll/bin` guard if someone calls `eval "$(shll shell-init ...)"` without `~/.zshenv`, and zero `_rk_shims` string surgery") and preserves single-file `--rc-file` usage | S:90 R:90 A:90 D:85 |
| 7 | Certain | Update `resolveWiringFact` in `doctor.go` to check both `# >>> shll path >>>` in the login PATH file and canonical 1-line `# >>> shll >>>` in the rc file, marking old verbose `~/.zshrc` blocks as `outdatedWiring: true` | Required so `shll doctor` stays consistent with `shll setup shell` and so `update.go`'s `ensureUpdateShellWiring` migrates existing verbose `~/.zshrc` blocks in place without modifying `update.go` (owned by S1) | S:90 R:90 A:95 D:90 |

7 assumptions (7 certain, 0 confident, 0 tentative, 0 unresolved).
