# Intake: Fallback PATH Augmentation for Agent Setup and Skill Refresh

**Change**: 261217-4k7f-agent-setup-fallback-path
**Created**: 2026-12-17

## Origin

> Ensure shll setup agent / refreshPlacedAgentSkills always sees installed agent CLIs even under minimal PATH (e.g. daemon-triggered UpdateChip / MajorUpdateConfirmDialog under systemd or launchd). Problem: shll setup agent --yes runs hexokit agent teardown --yes (which removes existing hooks regardless of PATH) BEFORE hexokit agent setup --yes (which relies on PATH for gig events install and LookPath("claude")). If shll update is invoked from a daemon with a minimal PATH (missing /opt/homebrew/bin, /home/linuxbrew/.linuxbrew/bin, /usr/local/bin, $HOME/.local/bin), a routine UpdateChip upgrade wipes existing agent hooks and silently skips reinstalling them. Fix: In src/cmd/shll/agent_setup.go (used by both shll setup agent and refreshPlacedAgentSkills), before probing LookPath("claude") and delegating to hexokit agent teardown / hexokit agent setup, append existing standard user/Homebrew bin dirs ($HOME/.local/bin, /opt/homebrew/bin, /usr/local/bin, /home/linuxbrew/.linuxbrew/bin) to PATH when not already present (preserving user PATH precedence and keeping shll/bin + rk/shims ahead). Add unit tests verifying a minimal PATH still finds CLIs in those fallback dirs without reordering existing entries. Run through /fab-fff.

One-shot invocation via `/fab-new` with explicit problem statement, fix specification, target file, ordering invariants, and test requirements, followed by `/fab-fff`.

## Why

When `shll update` is triggered by a background daemon — such as HexoKit's `UpdateChip` or `MajorUpdateConfirmDialog` running under `systemd` or `launchd` — the process inherits a minimal `PATH` (typically `/usr/bin:/bin`) that omits standard user and Homebrew bin directories (`$HOME/.local/bin`, `/opt/homebrew/bin`, `/usr/local/bin`, `/home/linuxbrew/.linuxbrew/bin`) and may also omit `shll/bin` and `rk/shims`.

At the end of `shll update`, `refreshPlacedAgentSkills` invokes `shll setup agent --yes`, which executes three steps in order:

1. `resolveInstallTargets(env)` probes `proc.LookPath("claude")` to decide whether to place `~/.claude/skills/shll-toolkit/SKILL.md`.
2. `delegateHexokitAgentTeardown` runs `hexokit agent teardown --yes`, which removes existing agent hooks unconditionally (it does not depend on `PATH` to delete hook entries from config files).
3. `delegateHexokitAgentSetup` runs `hexokit agent setup --yes`, which relies on `PATH` to locate `gig` (`gig events install`) and installed agent CLIs (`LookPath("claude")`, etc.).

Under a minimal daemon `PATH`, step 2 succeeds and wipes the user's working agent hooks, while step 1 misses `claude` and step 3 silently skips reinstalling hooks because the CLIs live in `$HOME/.local/bin` or a Homebrew prefix that is absent from `PATH`. A routine UI-triggered update therefore destroys existing agent hooks with no error.

Augmenting `PATH` in `src/cmd/shll/agent_setup.go` (covering both `runAgentSetup` and `refreshPlacedAgentSkills`) before `LookPath("claude")` and before every `hexokit` / self-refresh subprocess invocation fixes the root cause in one place while preserving user `PATH` precedence and keeping `rk/shims` + `shll/bin` ahead.

## What Changes

### 1. Fallback PATH construction (`src/cmd/shll/agent_setup.go`)

Add named constants/seams and a pure PATH builder in `src/cmd/shll/agent_setup.go`:

- **Fallback system bin dirs** (package-level var so unit tests can substitute temp dirs with `t.Cleanup`, matching `osGoos` in `shell_setup.go`):
  ```go
  var agentFallbackSystemBinDirs = []string{
      "/opt/homebrew/bin",
      "/usr/local/bin",
      "/home/linuxbrew/.linuxbrew/bin",
  }
  ```
  *(Note: these are NOT used to detect whether `shll` itself is Homebrew-installed — they locate third-party agent CLIs such as `claude` when invoked under a minimal daemon `PATH`, where `os.Executable()` points to `shll/bin` and cannot derive third-party install prefixes.)*
- **User fallback bin dir**: `filepath.Join(home, ".local", "bin")` when `home := strings.TrimSpace(env("HOME"))` is non-empty. Ordered ahead of the system fallback dirs: `$HOME/.local/bin`, `/opt/homebrew/bin`, `/usr/local/bin`, `/home/linuxbrew/.linuxbrew/bin`.
- **Managed toolkit dirs**:
  - `shllBin`: `releases.BinDir(managedHome)` from `releases.ManagedHomeWithEnv(env)` (`${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}/bin`).
  - `rkShims`: `filepath.Join(xdgDataHome, "rk", "shims")` where `xdgDataHome` is `strings.TrimSpace(env("XDG_DATA_HOME"))` or `filepath.Join(home, ".local", "share")` when `home != ""` (matching `shell_init.go`'s `_rk_shims`).
- **Directory-existence check**: `isExistingDir(dir string) bool` checks `info, err := os.Stat(dir); err == nil && info.IsDir()`. Only directories that actually exist on disk are added.
- **Pure builder `buildAgentSetupPath(env func(string) string) string`**:
  1. Parse `env("PATH")` with `filepath.SplitList`, keeping non-empty entries in their exact original order and indexing their `filepath.Clean` forms for duplicate detection.
  2. **Keep `rk/shims` and `shll/bin` ahead without reordering existing entries**:
     - Check whether `rkShims` and `shllBin` exist on disk (`isExistingDir`) and whether each is already present in the parsed entries (by `filepath.Clean` match).
     - Neither present in `PATH`: prepend `[rkShims (if exists), shllBin (if exists)]` at index 0 so `rk/shims` precedes `shll/bin` and both precede existing entries.
     - `rkShims` present at index `k`, `shllBin` exists and absent: insert `shllBin` at index `k+1` (immediately after `rk/shims`), keeping `rk/shims` ahead of `shll/bin` and leaving all existing entries in their exact relative order.
     - `shllBin` present at index `k`, `rkShims` exists and absent: insert `rkShims` at index `k` (immediately before `shll/bin`), keeping `rk/shims` ahead of `shll/bin` and leaving all existing entries in their exact relative order.
     - Both already present in `PATH`: leave all existing entries untouched in their exact original order.
  3. **Append existing missing fallback dirs** in canonical order (`$HOME/.local/bin`, `/opt/homebrew/bin`, `/usr/local/bin`, `/home/linuxbrew/.linuxbrew/bin`): for each dir, if `isExistingDir(dir)` and its `filepath.Clean` form is not already present, append it to the end.
  4. Join the final slice with `string(os.PathListSeparator)`.

### 2. Scoped PATH application and subprocess env plumbing (`src/cmd/shll/agent_setup.go`)

- Add a scoped helper `applyAgentSetupPath(pathVal string) func()`:
  - Captures `orig, hadOrig := os.LookupEnv("PATH")`.
  - When `pathVal != ""` and (!`hadOrig` || `pathVal != orig`), calls `os.Setenv("PATH", pathVal)`.
  - Returns a `defer`-able cleanup closure that restores `orig` (or calls `os.Unsetenv("PATH")` if `!hadOrig`).
  - This ensures `proc.LookPath("claude")` (which uses `exec.LookPath` against process `PATH`) AND `exec.CommandContext` binary lookup (which resolves `hexokit` / `shll` against parent `PATH`) both see the augmented `PATH` while never leaking mutations past the call.
- Also build `childEnv := agentPathEnv(agentPath)` (`[]string{"PATH=" + agentPath}` when non-empty, `nil` otherwise) and pass it explicitly to every delegated subprocess via `proc.RunEnv` / `proc.RunForegroundEnv`:
  - `runAgentSetup`: computes `agentPath := buildAgentSetupPath(env)`, defers `applyAgentSetupPath(agentPath)()` right after the `--print && --uninstall` mutual-exclusion check (before `resolveInstallTargets(env)` in both `--print` and install modes, and before `runAgentInstall` / `runAgentUninstall`), and threads `childEnv` into `runAgentInstall`, `runAgentUninstall`, `hexokitSupportsAgentTeardown`, `delegateHexokitAgentTeardown`, and `delegateHexokitAgentSetup`.
  - `refreshPlacedAgentSkills`: after the `agentSkillPlacementState(env)` opt-in check, computes `agentPath := buildAgentSetupPath(env)`, defers `applyAgentSetupPath(agentPath)()`, and invokes `proc.RunForegroundEnv(ctx, agentPathEnv(agentPath), argv[0], argv[1:]...)`.

### 3. Symmetric `Env` helpers in `internal/proc` (`src/internal/proc/proc.go`)

`Request.Env` and `defaultRunner` already apply `req.Env` across all four transports, and `RunCapturedEnv` / `RunStreamedTailEnv` already exist. Add the two missing symmetric helpers:

- `RunEnv(ctx context.Context, env []string, name string, args ...string) ([]byte, error)` — `Run` delegates to `RunEnv(ctx, nil, name, args...)`.
- `RunForegroundEnv(ctx context.Context, env []string, name string, args ...string) (int, error)` — `RunForeground` delegates to `RunForegroundEnv(ctx, nil, name, args...)`.

No `os/exec` imports outside `src/internal/proc` (Constitution I).

### 4. Unit tests (`src/cmd/shll/agent_setup_test.go`, `src/internal/proc/proc_test.go`)

- **`src/internal/proc/proc_test.go`**:
  - Verify `RunEnv` and `RunForegroundEnv` forward `env` into `Request.Env` with `TransportCapture` / `TransportForeground`, and `Run` / `RunForeground` leave `Request.Env` nil.
- **`src/cmd/shll/agent_setup_test.go`**:
  - `buildAgentSetupPath` unit tests:
    - Minimal `PATH` (`/usr/bin:/bin`) with existing `$HOME/.local/bin` and simulated system fallback dirs: appends only existing fallback dirs in order, skips missing dirs, preserves existing entries ahead of fallbacks.
    - Deduplication & no-reordering: fallback dir already present in `PATH` (including with a trailing `/`) stays in its original position and is not appended again; user-ordered custom entries remain untouched.
    - `rk/shims` + `shll/bin` ordering: all four presence combinations (neither in `PATH`, `rk/shims` only in `PATH`, `shll/bin` only in `PATH`, both in `PATH`), asserting `rk/shims` stays ahead of `shll/bin` and existing entries are never reordered.
    - Default `agentFallbackSystemBinDirs` equals `[]string{"/opt/homebrew/bin", "/usr/local/bin", "/home/linuxbrew/.linuxbrew/bin"}`.
  - End-to-end minimal-`PATH` CLI discovery test for `runAgentSetup` (using real `proc.LookPath`, no `forceClaudeGate`):
    - Set `PATH` to a minimal dir with no `claude`, place an executable `claude` in `$HOME/.local/bin` (and another subtest with `claude` in a swapped system fallback dir), run `runAgentSetup`, verify `~/.claude/skills/shll-toolkit/SKILL.md` IS written, verify `hexokit agent --help`, `hexokit agent teardown`, and `hexokit agent setup` requests all carry `PATH=` in `Request.Env` containing the fallback dir (with user `PATH` entries ahead and `shll/bin`/`rk/shims` ahead), and verify process `PATH` is restored after `runAgentSetup` returns.
  - `refreshPlacedAgentSkills` minimal-`PATH` test:
    - Verify the spawned `shll setup agent --yes` `Request.Env` includes `PATH=` with `rk/shims` + `shll/bin` ahead, minimal `PATH` entries preserved in order, and existing fallback dirs appended at the end.

## Affected Memory

- `cli/setup`: (modify) Document fallback PATH augmentation in `shll setup agent` (`runAgentSetup`) and `refreshPlacedAgentSkills` — ordering (`rk/shims`, `shll/bin`, existing `PATH`, existing missing fallback dirs `$HOME/.local/bin`, `/opt/homebrew/bin`, `/usr/local/bin`, `/home/linuxbrew/.linuxbrew/bin`), scoped process `PATH` restore, and explicit `PATH` forwarding to `hexokit` and self-refresh subprocesses.
- `cli/update`: (modify) Note that `refreshPlacedAgentSkills` augments `PATH` for the `shll setup agent --yes` subprocess so daemon-triggered updates under minimal `PATH` preserve agent hooks.
- `internal/proc`: (modify) Document the new `RunEnv` and `RunForegroundEnv` public wrappers alongside `RunCapturedEnv` and `RunStreamedTailEnv`.

## Impact

- `src/internal/proc/proc.go` and `src/internal/proc/proc_test.go`: additive `RunEnv` / `RunForegroundEnv` helpers; zero breaking changes to existing callers.
- `src/cmd/shll/agent_setup.go` and `src/cmd/shll/agent_setup_test.go`: PATH builder, scoped `PATH` application, and `Env` forwarding across `runAgentSetup`, `hexokitSupportsAgentTeardown`, `delegateHexokitAgentTeardown`, `delegateHexokitAgentSetup`, and `refreshPlacedAgentSkills`.
- All callers of `runAgentSetup` (`shll setup agent`, hidden `shll agent-setup`, bare `shll setup`, `shll install` post-install auto-run, `shll update --setup`) and `refreshPlacedAgentSkills` (`shll update`) inherit the fix automatically with no signature changes to exported or cross-file entry points.

## Open Questions

None — all requirements, fallback directories, ordering invariants, target files, and test expectations are fully specified.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Append existing missing dirs from `[$HOME/.local/bin, /opt/homebrew/bin, /usr/local/bin, /home/linuxbrew/.linuxbrew/bin]` after user `PATH` | Explicitly specified in the user prompt; only existing directories are added and duplicates (by `filepath.Clean`) are skipped | S:95 R:95 A:95 D:95 |
| 2 | Certain | Keep `rk/shims` ahead of `shll/bin` and both ahead of user `PATH` when missing, without reordering any existing `PATH` entries | Prompt explicitly specifies keeping `shll/bin + rk/shims` ahead without reordering existing entries; `rk/shims` ahead of `shll/bin` matches `shell_init.go`'s documented invariant | S:90 R:90 A:95 D:90 |
| 3 | Confident | Add `proc.RunEnv` and `proc.RunForegroundEnv` in `internal/proc` and pass `PATH=<augmented>` via `Request.Env` alongside scoped `os.Setenv("PATH", ...)` restore | Mirrors existing `proc.RunCapturedEnv` / `proc.RunStreamedTailEnv`; scoped `os.Setenv` ensures `proc.LookPath("claude")` and `exec.CommandContext` lookup see augmented `PATH` while keeping existing `forceClaudeGate` tests intact and avoiding env leakage; explicit `Request.Env` makes subprocess `PATH` directly assertable via `fakeRunner` | S:80 R:85 A:90 D:80 |
| 4 | Confident | Apply augmented `PATH` in `--print` mode as well as default install and `--uninstall` modes | `--print` reports the exact target paths a real install would write (`resolveInstallTargets`); using the same augmented `PATH` keeps `--print` and install consistent under minimal `PATH` | S:75 R:95 A:90 D:85 |
| 5 | Confident | Expose `agentFallbackSystemBinDirs` as a package-level var for deterministic unit tests (restored via `t.Cleanup`) | Matches `osGoos` (`shell_setup.go`) and `evalSymlinksFunc` (`direct.go`), allowing unit tests to exercise system fallback dirs on any Linux/macOS host regardless of host filesystem state | S:80 R:95 A:95 D:90 |

5 assumptions (2 certain, 3 confident, 0 tentative, 0 unresolved).
