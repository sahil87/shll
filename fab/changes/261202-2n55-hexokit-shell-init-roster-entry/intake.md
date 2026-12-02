# Intake: Roster gives hexokit a ShellInit entry

**Change**: 261202-2n55-hexokit-shell-init-roster-entry
**Created**: 2026-12-03

## Origin

> Execute step X3 (Roster gives hexokit a ShellInit entry) of the plan at
> /Users/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-02-install-preflight-and-socket-dir.md. Read the
> whole plan first (Decisions and Rules bind you), then implement only the X3 Brief.

One-shot `/fab-new`. The plan lives in the hexokit checkout (`fab/plans/sahil/26-12-02-install-preflight-and-socket-dir.md`,
on hexokit `main` at a014b499). Its **Decisions** table and **Rules** bind this change. The X3 Brief, verbatim:

> - `src/cmd/shll/tools.go`: add `ShellInit: {"hexokit", "shell-init", shellPlaceholder}` to the hexokit
>   row. Update the roster tests, the `doctor.go` wiring check and its comment that lists hexokit among the
>   tools without shell integration, and any doc or standard that lists which tools have shell-init.
> - An `rk` older than v3.24.6 prints completions only; that must stay harmless.
> - Report the change in shell start-up time (`shll shell-init zsh` before and after) in the PR.
> - **Verify on the macOS VM**, where a fresh install fails `rk doctor` today with
>   `tmux-guard shim — … PATH resolves tmux to /opt/homebrew/bin/tmux` (earlier plan, row M6): install with
>   the one-liner, put the branch's `shll` build ahead of brew's, open a new login shell, and confirm
>   `command -v tmux` is the shim and `rk doctor` passes. Shut the VM down.

Binding decision from the plan (do not reopen): **"How the shim re-assert reaches shells — Through shll: the
roster gives hexokit a `ShellInit` entry, so `shll shell-init` evals `rk shell-init`. The `rk agent setup`
block stays as it is."** (Earlier plan, H6 / X3.)

Binding rules relevant here: Rule 3 (one agent per VM; start the macOS VM from its snapshot, or — macOS
exception — check `xcode-select -p` first and ask the user rather than waiting on a CLT download; never
delete/retake the snapshot; shut the VM down when done); Rule 4 (never change anything on the host or a
fleet machine — no rc-file edits, no daemon restarts; reading is fine); Rule 7 (update the memory/spec files
the step touches in the same change; docs describing toolkit behavior are checked against `shll standards`);
Rule 8 (merge mode isn't set by the plan — resolve it the usual way and confirm with the user).

Out of scope (other plan steps): X2 (Linux install preflight in `scripts/install.sh`), H7 (hexokit socket
dir), T1, R1 (releases), Z1.

## Why

**Problem (todo item 8).** `rk doctor`'s tmux-guard check depends on rc-file order. `rk agent setup`
prepends the guard-shim folder `~/.local/share/rk/shims` to PATH in `.zshenv`/`.bashrc`, but zsh reads
`.zprofile` afterwards, where `brew shellenv` re-prepends `/opt/homebrew/bin` ahead of it. So on a fresh Mac
`command -v tmux` resolves to `/opt/homebrew/bin/tmux` instead of the shim, and `rk doctor` fails with
`tmux-guard shim — … PATH resolves tmux to /opt/homebrew/bin/tmux` (earlier plan, row M6).

hexokit v3.24.6 fixed the producer half: `rk shell-init zsh|bash` now ends with `shimPathReassert`, a POSIX
snippet that — when `~/.local/share/rk/shims` exists — drops every occurrence of it from PATH and prepends it
once (idempotent). shell-init is eval'd from `.zshrc`/`.bashrc`, i.e. after `.zprofile`, so it is the later
assertion and wins. **But nothing evals it**: shll's roster row for hexokit has no `ShellInit`, so
`shll shell-init` never calls `hexokit shell-init`, and the shll installer only wires the shll block. The
fix is half-done.

**If not fixed:** every fresh macOS install (and any machine whose login files prepend brew after
`.zshenv`) keeps failing `rk doctor`'s tmux-guard row, and agents in those shells bypass the tmux guard shim.

**Why this approach:** decided in the plan (Decisions table, row "How the shim re-assert reaches shells").
shll is already the one eval line every toolkit install writes; adding hexokit to the composition reuses
that wiring (Constitution III/IV — wrap, compose the tool's own `shell-init`, don't reimplement the shim
logic in shll). The alternative — another rc-file block written by `rk agent setup` — was rejected by the
plan; the `rk agent setup` block stays as it is.

## What Changes

### 1. Roster: hexokit gets a ShellInit argv (`src/cmd/shll/tools.go`)

Add the field to the existing hexokit row (first row of `Roster`), matching the wt/tu/hop form exactly:

```go
{Name: "hexokit", Formula: formulaPrefix + "hexokit",
    ShellInit: []string{"hexokit", "shell-init", shellPlaceholder},
    Update: []string{"hexokit", "update"}, Repo: "hexokit", LegacyNames: []string{"rk", "run-kit"}, ...}
```

- argv[0] is `hexokit` (the canonical binary the `hexokit` formula installs; `rk`/`xk`/`run-kit` are symlinks
  to the same binary). This matches the row's `Update: {"hexokit", "update"}`.
- Roster order is unchanged (hexokit stays first), so `TestRosterOrder` is unaffected. Consequence: in the
  composed blob hexokit's block is now emitted **first**, before `wt`, `tu`, `hop` (roster order is the single
  order every surface inherits — no surface hardcodes a second order).
- Update the `ShellInit` field doc comment in `Tool` ("Every current integrator (`tu`, `hop`, `wt`) takes a
  shell argument") to include hexokit.

**Resulting `shll shell-init zsh` output shape** (when hexokit is installed):

```sh
# ── hexokit ──
# hexokit(1) zsh completion
# ... banner comments ...
(( $+functions[compdef] )) || { autoload -Uz compinit && compinit -i }
#compdef hexokit ... (cobra zsh completion)
compdef _hexokit rk
compdef _hexokit xk
compdef _hexokit run-kit

# Keep the rk tmux guard shim first on PATH (idempotent: ...)
if [ -d "$HOME/.local/share/rk/shims" ]; then
  ... prepend once ...
fi
# ── wt ──
...
```

### 2. Old hexokit must stay harmless (no code change expected — verify + test)

Verified in the hexokit repo: `rk shell-init` has existed since v2.0.1 (commit c9b11937, 2026-05-12) and
exits 0 with completion-only output for zsh/bash before v3.24.6; v3.24.6 adds `shimPathReassert`. So:

- `hexokit` binary present, any version with `shell-init` → completion (± shim re-assert), exit 0, composed.
- Binary named `hexokit` absent (e.g. an old pre-rename install with only `rk`/`run-kit` on PATH) →
  `proc.ErrNotFound` → silently skipped by `runShellInit` (Constitution V). No fallback to `LegacyNames` in
  `runShellInit` — keep the existing composition logic unchanged.
- A hexokit whose `shell-init` exits non-zero → existing behavior: its block and separator are dropped,
  one `shll shell-init: hexokit: …` line on stderr, shll exits non-zero (stdout stays eval-safe).

No new code path is needed; add/adjust tests so the hexokit row is exercised (see §5).

### 3. `shll doctor` (`src/cmd/shll/doctor.go`)

The wiring check is already derived from `len(tool.ShellInit) > 0`, so hexokit automatically gets
`shell_init: true` and the "wired" check (WARN + `suggestNotWired` when shll's block is absent from the rc
file; OK + "wired" when present). Update the prose that hardcodes the list:

- `newDoctorCmd` Long: `(4) — for tools that ship shell integration (wt, tu, hop) —` → include hexokit
  (e.g. `(hexokit, wt, tu, hop)`).
- `runDoctor` comment near the shll-first row: `like idea/rk/fab-kit — no wiring check applies` → drop
  hexokit/rk from that list (e.g. `like idea/fab-kit/gig`).
- Any other comment in doctor.go naming hexokit/rk as a non-shell-init tool.

`uninstall.go`'s `shellUnwireHint` gating (`len(a.tool.ShellInit) > 0`) now also fires when hexokit is
removed roster-wide — intended, derived behavior; update comments/tests that enumerate `tu`/`hop`/`wt` there.

### 4. `shll shell-init` help (`src/cmd/shll/shell_init.go`)

Long text: `Today, tu, hop, and wt are the roster tools with shell integration.` → list hexokit too, in
roster order (e.g. `Today, hexokit, wt, tu, and hop are the roster tools with shell integration.`). Check
the change against the help-output standard under `docs/site/standards/` (Constitution: Toolkit Standards).

### 5. Tests (`src/cmd/shll/*_test.go`)

- `shell_init_test.go`: add `hexokit shell-init zsh` to the all-integrators fixture
  (`TestShellInit_ZshAllIntegratorsInstalled`, `TestShellInit_DeterministicOrder`) with hexokit's block
  first; keep the "only X installed" cases passing (hexokit not on PATH → skipped); add a case where only
  hexokit is installed and its output is completion-only (old rk < v3.24.6) → composed verbatim, exit 0.
- `doctor_test.go`: `TestDoctor_UnwiredShellInitWarnsExitZero` and related cases currently assert
  hexokit/`run-kit` is OK with no wiring check — flip hexokit to the shell-init set (WARN when unwired,
  `wired:true` when wired, `shell_init:true` in `--json`).
- Roster tests (`tools_test.go` / `TestRosterOrder` and any test asserting which tools have ShellInit).
- `uninstall_test.go` if it enumerates the shell-integrated set.
- Run scoped `go test ./src/cmd/shll/ -run 'ShellInit|Doctor|Roster|Uninstall'` first, then the package.

### 6. Docs and standards that list which tools have shell-init

- `docs/site/standards/shell-init.md` — "Scope is the toolkit tools that expose shell integration — today
  `tu`, `hop`, and `wt`" → add `hexokit`; then run `scripts/sync-standards.sh` so the embedded copy
  `src/cmd/shll/standards/shell-init.md` matches (it is `//go:embed`-ed by `standards.go`).
- `README.md` § shell-init table (~line 156–164): hexokit row "completion" → "completion; keeps the tmux
  guard shim (`~/.local/share/rk/shims`) first on PATH". Also the line-36 bullet ("wires up `hop`, `wt`, and
  any future toolkit shell-init") if it should name hexokit.
- `docs/site/install.md` table (~line 155–166): same hexokit row update.
- Any other `docs/site/` page that enumerates shell-init tools.

### 7. PR evidence (apply/ship, not code)

- **Start-up time**: measure `shll shell-init zsh` wall time before (main build) and after (branch build)
  on the same machine, e.g. `hyperfine -w3 'shll shell-init zsh'` or a `time` loop of ~20 runs, and report
  both numbers in the PR body. Optionally also `zsh -i -c exit` timing.
- **macOS VM verification** (per the Brief + Rule 3): from the `macOS` Parallels snapshot (check
  `xcode-select -p` first; if CLT are missing, ask the user rather than waiting), install with the
  hexokit.com one-liner, put the branch's `shll` build ahead of brew's on PATH, open a new **login** shell,
  confirm `command -v tmux` → `~/.local/share/rk/shims/tmux` and `rk doctor` passes its tmux-guard row. Shut
  the VM down; never delete/retake the snapshot. Never touch the host's own rc files or daemon (Rule 4).

## Affected Memory

- `cli/commands`: (modify) Roster listing / `Tool.ShellInit` — hexokit row now carries `ShellInit`
- `cli/shell-init`: (modify) integrators are now hexokit, wt, tu, hop; composition order hexokit first; old-rk harmlessness; test list
- `cli/doctor`: (modify) hexokit gets the wiring check; `shell_init` true for hexokit; test descriptions
- `cli/uninstall`: (modify) shell-integrated set for `shellUnwireHint` now includes hexokit
- `cli/standards-content`: (modify) shell-init standard scope lists hexokit

## Impact

- Code: `src/cmd/shll/tools.go` (one field + comment), `doctor.go` and `shell_init.go` (prose only),
  possibly `uninstall.go` comments. No new subcommand (Constitution VII untouched).
- Tests: `shell_init_test.go`, `doctor_test.go`, roster/uninstall tests.
- Docs: `README.md`, `docs/site/install.md`, `docs/site/standards/shell-init.md` + synced embed copy.
- Runtime: every shell that evals `shll shell-init` now also runs `hexokit shell-init <shell>` (one extra
  subprocess + cobra completion generation + possibly `compinit -i` if the user's rc hasn't run compinit
  yet) — hence the start-up-time measurement in the PR.
- User-visible: `shll doctor` now WARNs on hexokit when the shll block is not wired (previously OK).
- Downstream: R1 (shll release) ships this; Z1 checks `rk doctor`'s tmux-guard row on the fleet.

## Open Questions

- Merge mode for the PR (plan Rule 8): resolve the usual way and confirm with the user at ship time.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Deliver the shim re-assert by adding `ShellInit: {"hexokit", "shell-init", shellPlaceholder}` to the hexokit roster row; `rk agent setup` block untouched | Binding plan decision (Decisions table, H6/X3) and verbatim X3 Brief | S:95 R:85 A:95 D:95 |
| 2 | Certain | argv[0] is `hexokit`, not `rk` | Brief specifies it verbatim; matches the row's `Update: {"hexokit","update"}`; formula installs the canonical `hexokit` binary | S:90 R:90 A:90 D:85 |
| 3 | Certain | Old rk (< v3.24.6) is harmless without new code: `shell-init` exists since v2.0.1 and exits 0 with completion-only output; a missing `hexokit` binary is skipped via ErrNotFound | Verified in hexokit git history (c9b11937, first tag v2.0.1) and shll's `runShellInit` | S:85 R:85 A:90 D:90 |
| 4 | Confident | No LegacyNames fallback in `runShellInit` (an install with only `rk`/`run-kit` on PATH gets no hexokit block) | Keeps composition logic unchanged and scope to the Brief; `shll update` moves such installs to `hexokit` | S:60 R:85 A:70 D:70 |
| 5 | Certain | Keep roster order; hexokit's block is emitted first in the composed blob | Roster order is the single source for every surface (TestRosterOrder); shim re-assert position within the shll block is immaterial to the `.zprofile` race it fixes | S:75 R:90 A:85 D:85 |
| 6 | Certain | `shll doctor` hexokit row gains the wiring check (WARN when unwired) with no doctor logic change | Wiring check is derived from `len(ShellInit) > 0`; Brief asks only to update doctor's wiring-check comment/prose | S:85 R:90 A:90 D:90 |
| 7 | Certain | Update `docs/site/standards/shell-init.md` and re-sync the embedded copy via `scripts/sync-standards.sh`; update README and docs/site/install.md hexokit rows | Brief: "any doc or standard that lists which tools have shell-init"; sync script exists for the embed copy | S:75 R:90 A:80 D:75 |
| 8 | Confident | Leave the README/install-table claims that `idea`/`fab-kit` add completion untouched | Pre-existing inaccuracy unrelated to X3; plan says implement only the X3 Brief | S:60 R:90 A:65 D:65 |
| 9 | Confident | No mitigation for hexokit's lazy `compinit -i` in this change; just measure and report start-up time | Brief asks to report the timing, not to change hexokit's output; hexokit is a separate repo | S:65 R:85 A:70 D:70 |
| 10 | Confident | macOS VM verification and timing are PR evidence gathered at apply/ship under plan Rules 3–4, not code | Brief lists them as verification/reporting steps | S:80 R:80 A:75 D:80 |

10 assumptions (6 certain, 4 confident, 0 tentative, 0 unresolved).
