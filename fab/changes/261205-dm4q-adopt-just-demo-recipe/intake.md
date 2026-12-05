# Intake: Adopt the `just demo` recipe (pr-evidence conformance)

**Change**: 261205-dm4q-adopt-just-demo-recipe
**Created**: 2026-12-05

## Origin

One-shot `/fab-new` from backlog item `[dm4q]`. Raw input:

> Backlog item dm4q: make shll itself conform to its own pr-evidence standard (docs/site/standards/pr-evidence.md, merged in shll PR #126) by adopting the `just demo <name> [--before [<ref>]]` recipe; see the full item text in fab/backlog.md [dm4q]. shll's surface is text, so the recipe is a transcript runner: committed command lists (e.g. docs/demos/<name>.demo); builds the working tree (After) and, with --before, the merge base with the change's base branch (or <ref>) in a temporary detached worktree; runs each command on an isolated rig (temporary HOME, env -i, restricted PATH with a fake `brew` and fake roster tools so update/install/doctor/setup never touch the real machine) capturing stdout, stderr and exit code separately; writes .demo/<name>-{before,after}.md (gitignore .demo/); prints the files plus a ready-to-paste `### Before (<sha>)` / `### After (working tree)` Markdown block; reports a pass that could not run instead of omitting it. Logic in scripts/demo.sh (Constitution VI) behind a justfile recipe, Go tests that drive the script; reference implementation /home/sahil/code/sahil87/gig/scripts/demo.sh. Ship at least one demo (e.g. `shll standards` listing plus a usage error). Document usage and a 'The diff… → Evidence' table in fab/project/context.md, add a memory file, mark dm4q done, and update the standard page's § Conformance line so shll is no longer listed as lacking a recipe.

Backlog text (`fab/backlog.md` `[dm4q]`, 2026-12-05) says the same, and notes "Until then shll PRs carry hand-made Before/After transcripts."

## Why

1. **Problem**: shll authors the toolkit's `pr-evidence` standard (`docs/site/standards/pr-evidence.md`) and its constitution (§ Toolkit Standards) says this repo MUST itself conform to the standards it publishes. The standard's § The `just demo` interface requires every repo to expose `just demo <name> [--before [<ref>]]`. shll currently has none; the standard's own § Conformance lists shll among repos with "no `just demo` recipe yet", and `docs/memory/cli/standards-conformance.md` records the recipe as deferred to `[dm4q]`.
2. **Consequence of not doing it**: every shll PR that changes CLI output needs a hand-built Before/After transcript (build merge base + PR head, `env -i`, temp `HOME`, restricted `PATH`) — slow, error-prone, and easy to get subtly wrong (e.g. running against the author's real `brew` or real roster tools). The standard's publisher being a non-adopter also weakens the standard. Tooling that wants to drive "any toolkit repo the same way" can't drive shll.
3. **Why this approach**: gig already ships a working transcript runner (`/home/sahil/code/sahil87/gig/scripts/demo.sh`, 338 lines, plus `src/cmd/gig/demo_test.go`). Porting its transcript half (dropping VHS recording — shll has no visual surface) gives an interface-identical recipe with known-good behavior. Logic goes in `scripts/demo.sh` because Constitution VI requires one-line justfile recipes delegating to `scripts/`.

## What Changes

### 1. `justfile` — new one-line recipe

```just
# Generate PR evidence: run docs/demos/<name>.demo on an isolated rig (After = working tree; --before [<ref>] adds the merge base).
demo *args:
    ./scripts/demo.sh {{args}}
```

### 2. `scripts/demo.sh` — the transcript runner (port of gig's, text-only)

Bash, `set -euo pipefail`, `cd "$(dirname "${BASH_SOURCE[0]}")/.."` to the repo root. Named constants at the top (code-quality: no magic strings):

```bash
DEMO_DIR="docs/demos"
OUTPUT_DIR=".demo"
SYSTEM_PATH="/usr/bin:/bin"
DEMO_TERM="xterm-256color"
DEMO_LANG="C.UTF-8"
COMMAND_LIMIT="10s"
FAKE_TOOLS=(brew hexokit rk fab-kit fab gig wt idea tu hop)   # fake brew + every roster binary / legacy name / delegate argv[0]
```

Behavior (mirroring gig's script function-for-function, minus `.tape`/VHS/`gh pr edit --attach`):

- **Argument parsing** (`select_demo`): exactly one `<name>` matching `^[A-Za-z0-9][A-Za-z0-9._-]*$`, optionally followed by `--before` and at most one `<ref>`; a ref starting with `-` is rejected. Any violation → message + `Usage: just demo <name> [--before [<ref>]]` on stderr, **exit 2**, nothing on stdout. Unknown demo name → also prints `Available demos:` and the list of `docs/demos/*.demo` names to stderr, exit 2.
- **Before resolution** (`resolve_before`): with `<ref>` → `git rev-parse --verify --end-of-options "<ref>^{commit}"`. Bare `--before` → if `fab` is on PATH and `fab resolve --base-branch` yields a branch not starting with `-`, `git merge-base HEAD <branch>`; else fall back to `git merge-base HEAD refs/remotes/origin/main`, then `refs/heads/main`. Unresolvable → stderr `Could not resolve the Before commit. Check the base branch or pass a valid --before ref.`, exit 1 (before any build). Short SHA via `git rev-parse --short`.
- **Scratch + cleanup**: `mktemp -d "${TMPDIR:-/tmp}/shll-demo.XXXXXXXX"`; `trap cleanup EXIT` removes the temporary worktree (`git worktree remove --force`) and the scratch dir; INT/TERM/HUP traps exit 130/143/129.
- **Build** (`build_shll <source> <binary>`): in a subshell, `version="$(git describe --tags --always 2>/dev/null || printf 'dev')"`, `cd src`, `go build -ldflags "-X main.version=${version}" -o "$binary" ./cmd/shll`, with `TEST_TELEMETRY_DIR="$scratch/go-telemetry"` so Go telemetry stays in scratch. It builds directly with `go build` rather than invoking the tree's `scripts/build.sh` (which runs `sync-standards.sh` and writes `bin/` — side effects the demo must not have, and the Before tree's script may differ). Go build/module caches under the caller's HOME are reused by design.
- **Before pass** (`prepare_before`): `git worktree add --detach "$scratch/base" -- <commit>`, prepare the rig, build into `$rig/bin/shll`. Any failure sets `before_problem` to one of `the temporary worktree could not be created` / `the rig could not be prepared` / `the base build failed` and the pass is reported, not dropped. Transcript-write failure → `the base transcript could not be written`.
- **After pass**: stderr `Building shll from the working tree`; prepare rig; build from `$REPO_ROOT`; failure → stderr `Could not build the working tree.`, exit 1.
- **Rig** (`prepare_rig <rig>`): `mkdir -p $rig/{home,bin,work}`; write each `FAKE_TOOLS` entry as an executable `#!/bin/sh` script that prints `fake <name>: <args>` on stdout and exits 0 — it performs no action, so `brew update/install/upgrade/uninstall/trust`, `<tool> update`, `rk desktop install`, etc. never touch the real machine. The built shll lives in `$rig/bin/shll` (not under a Homebrew Cellar, so shll's self-upgrade path treats it as not brew-managed).
- **Running a command** (`run_command`): `cd $rig/work`; wrapped in `timeout "$COMMAND_LIMIT"` (or `gtimeout` on macOS if present, else none); `env -i HOME="$rig/home" PATH="$rig/bin:$SYSTEM_PATH" TERM="$DEMO_TERM" LANG="$DEMO_LANG" NO_COLOR=1 bash -c "$command" </dev/null`. stdin is `/dev/null`.
- **Transcript format** (`transcript`): read `docs/demos/<name>.demo` line by line, skipping blank lines and lines whose first non-space char is `#`. For each command, capture stdout and stderr to separate files and the exit code, and emit:

  ```console
  $ shll standards nope
  [stderr]
  shll standards: unknown standard "nope" ...
  [exit 1]
  ```

  i.e. `$ <command>`, stdout (newline-terminated), `[stderr]` + stderr only when stderr is non-empty, `[exit N]`. This is exactly the shape shown in the standard's § Choosing the medium.
- **Outputs**: `.demo/<name>-after.md` always; `.demo/<name>-before.md` with `--before`. `mkdir -p .demo`.
- **Report** (stdout): one line per produced file `./.demo/<name>-<pass>.md (<N> bytes)`, then the paste-ready block:

  ````markdown
  ### Before (<short-sha>)

  ```console
  ...before transcript...
  ```

  ### After (working tree)

  ```console
  ...after transcript...
  ```
  ````

  When Before was requested but failed: `Before was not produced: <problem>.` (or `Before evidence is incomplete: <problem>.` if a transcript exists but a later step failed). Without `--before`: `Before was not produced. Use --before to compare with the base.` No `gh pr edit --attach` line ever (text only — the standard requires it only for binary media).
- Exit 0 when the report printed (even with a failed Before, which is reported in-band); 1 for build/resolve failures; 2 for usage errors. Report on stdout, diagnostics on stderr.

### 3. `docs/demos/` — committed demo inputs

At least one demo, `docs/demos/standards.demo`:

```
# The standards list, one standard's opening lines, and an unknown-name usage error.
shll standards
shll standards pr-evidence | head -n 5
shll standards nope
```

<!-- assumed: a second demo exercising the fake rig (e.g. docs/demos/roster.demo running `shll version` and `shll doctor`) is optional; ship it only if its output is deterministic on the fake rig -->

### 4. `.gitignore`

Add `/.demo/`.

### 5. Go tests driving the script — `src/cmd/shll/demo_test.go`

Port gig's `demo_test.go` pattern: build a throwaway fixture repo in `t.TempDir()` (copy `scripts/demo.sh` in, a minimal `src/go.mod` + `src/cmd/shll/main.go` fixture that prints a marker and honors `var version string`, `docs/demos/*.demo`, `git init -b main` with `GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null`), then run `bash <root>/scripts/demo.sh …` via `exec.CommandContext` with a timeout, an isolated `HOME`, a minimal PATH (go, git, bash, coreutils), and the caller's `GOCACHE`/`GOMODCACHE`, capturing stdout/stderr/exit separately. Cases:

- **Usage**: no name, two names, unknown flag, unknown demo → exit 2, empty stdout, `Usage:` on stderr; unknown demo also lists `Available demos:`.
- **Transcript**: comments/blank lines skipped; a command writing to both streams and exiting 7 renders `[stderr]` and `[exit 7]`; a command reading stdin sees EOF (stdin is `/dev/null`); `env -i` isolation — `HOME` is the rig home, not the caller's; `.demo/<name>-after.md` written; report contains `### After (working tree)` and the `Use --before` notice.
- **Fake rig**: `brew …` and each roster tool print `fake <name>: …` (never the real binary); a drift guard asserts `FAKE_TOOLS` in `scripts/demo.sh` covers every binary shll can invoke from the hardcoded `Roster` (each entry's `Name`, `LegacyNames`, first element of `Update`/`Install`/`Skill`/`ShellInit`/`Probe.Argv`) plus `brew` — run against the **real** `scripts/demo.sh` and the real `Roster` so adding a roster tool without a fake fails the test.
- **Before**: commit, change the fixture, run `--before` → both files, `### Before (<sha>)` with the merge-base short SHA, distinct output in each pass; `--before <ref>` honors the ref; an invalid ref → resolve error exit 1; a base commit that fails to build → exit 0 with `Before was not produced: the base build failed.` and the After section still present; the temporary worktree is gone afterward (`git worktree list` shows only the main tree).
- **Real repo smoke** (optional, skip with `testing.Short()`): `docs/demos/*.demo` files all parse (non-empty command list).

These tests need `go` and `git` on PATH (already true for `just test`).

### 6. `fab/project/context.md` — usage + surface-to-evidence table

Add `scripts/demo.sh` to the Repo shape `scripts/` line and `docs/demos/` to the tree. Add a **PR evidence** section (modeled on gig's context.md § Commands / PR evidence):

> `just demo <name> [--before [<ref>]]` generates PR evidence. Demos are committed `docs/demos/<name>.demo` command lists (one shell command per line, `#` comments). Each pass builds shll (`go build`, version from `git describe`) and runs every command under `env -i` with a temporary `HOME`, `PATH=<rig>/bin:/usr/bin:/bin`, `NO_COLOR=1`, stdin from `/dev/null`, and fake `brew` and roster-tool executables that only print `fake <tool>: <args>` — so `update`, `install`, `uninstall`, `doctor` and `setup` never touch the real machine. With `--before` the same demo runs against the merge-base build in a temporary detached worktree (`--before <ref>` picks another base). Output lands in the gitignored `.demo/`; the recipe prints the files and a paste-ready `### Before (<sha>)` / `### After (working tree)` block. shll's surface is text only, so there are no recordings and no attach line; the only tools needed are `go`, `git` and `just`.

| The diff… | Evidence |
|---|---|
| Changes what a command prints — stdout, stderr, exit codes or help | Add or reuse `docs/demos/<name>.demo` and run `just demo <name> --before`. |
| Changes a standards document or the `shll standards` list | Run `just demo standards --before`. |
| Changes how `update`, `install`, `uninstall`, `doctor` or `setup` drive `brew` or roster tools | Run a demo on the fake rig — its transcript shows the exact `fake brew: …` / `fake <tool>: …` calls shll made. Behavior that depends on real Homebrew state the fakes cannot reproduce takes `No evidence: <reason>` naming that surface, plus how it was verified (tests run). |
| Changes `scripts/install.sh` (the curl \| sh bootstrap) | `No evidence: <reason>` — the bootstrap installs Homebrew and the suite and can't run on the rig; name `scripts/test-install-*.sh` and other validation performed. |
| Has no observable effect (docs, refactor, tests) | `No evidence: <reason>` plus the validation performed. |

<!-- assumed: install.sh bootstrap is named as an unrecordable surface (No evidence + test-install-*.sh) — the rig cannot run a real Homebrew install -->

Also add `just demo …` to wherever context.md lists build commands (it lists them only implicitly under Tech stack/Repo shape today — add a line there).

### 7. Standard page § Conformance — `docs/site/standards/pr-evidence.md`

Replace the shll entry in the lacking-recipe bullet. New shape:

- New bullet: **`shll`'s `just demo`** runs committed `docs/demos/<name>.demo` command lists as text transcripts on a rig with `env -i`, a temporary `HOME` and fake `brew` and roster-tool executables, supports `--before [<ref>]`, writes to a gitignored `.demo/`, and prints the PR block (text only, so no attach line).
- Remaining bullet: **`hop`, `wt`, `tu`, `idea`, `fab-kit`**: no `just demo` recipe yet. Evidence is produced by hand under the rules above.

Keep the `(verified 2026-12-05)` heading date (today). Then run `./scripts/sync-standards.sh` so the embedded copy `src/cmd/shll/standards/pr-evidence.md` matches (drift guard `TestStandardsEmbedMatchesCanonical` fails otherwise).

### 8. Backlog

`fab/backlog.md`: flip `- [ ] [dm4q]` to `- [x] [dm4q]` (text unchanged).

### 9. This change's own PR evidence

The change itself adds a dev recipe and edits a standard document that `shll standards pr-evidence` prints — so its PR should carry `just demo standards --before` output (dogfooding: the Before shows the old Conformance bullet, After the new one).

## Affected Memory

- `ci/demo`: (new) `scripts/demo.sh` + `just demo` — interface, Before resolution, rig isolation (env -i, temp HOME, fake brew/roster tools list and the Roster drift guard), transcript format, output files, report block, failure reporting, exit codes, and why it builds with `go build` instead of `scripts/build.sh`.
- `cli/standards-conformance`: (modify) § The `pr-evidence` standard — `just demo` recipe now adopted (no longer deferred); `[dm4q]` resolved; description and the "one open deferral" sentence updated.
- `cli/standards-content`: (modify) pr-evidence "Conformance receipts" line — shll now has a recipe.

## Impact

- New: `scripts/demo.sh`, `docs/demos/standards.demo`, `src/cmd/shll/demo_test.go`, `docs/memory/ci/demo.md`.
- Modified: `justfile`, `.gitignore`, `fab/project/context.md`, `fab/backlog.md`, `docs/site/standards/pr-evidence.md`, `src/cmd/shll/standards/pr-evidence.md` (synced copy), memory files above, `docs/memory/ci/index.md` (via `fab docs-index`).
- No change to the shipped binary's behavior; the only binary-visible change is the embedded `pr-evidence` standard text (Conformance section). No new subcommand, so Constitution VII is not engaged.
- Test runtime: demo tests run `go build` of a tiny fixture module several times — a few seconds added to `just test`.
- Platform: script must work on macOS bash 3.2? gig's script uses `[[ =~ ]]`, arrays, `local` — all bash 3.2-compatible; avoid `mapfile`/associative arrays. `timeout` is absent on stock macOS → `gtimeout` or no limit, as in gig.

## Open Questions

- Should a second demo (`roster.demo`: `shll version`, `shll doctor`) ship now to exercise the fake rig in a committed demo, or only the `standards` demo? (Defaulted: optional, include if deterministic.)

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Recipe interface is exactly `just demo <name> [--before [<ref>]]`, logic in `scripts/demo.sh`, justfile one-liner `./scripts/demo.sh {{args}}` | Fixed by the standard and Constitution VI; user stated it | S:95 R:85 A:95 D:95 |
| 2 | Certain | Port gig's `scripts/demo.sh` transcript half; drop `.tape`/VHS/attach-line | User named gig as reference; shll's surface is text only | S:90 R:85 A:90 D:90 |
| 3 | Certain | Rig: `env -i`, temp HOME, `PATH=<rig>/bin:/usr/bin:/bin`, `NO_COLOR=1`, stdin `/dev/null`, 10s per-command timeout | User specified env -i/temp HOME/restricted PATH; remaining values from gig | S:85 R:85 A:85 D:85 |
| 4 | Confident | Fake executables print `fake <name>: <args>` on stdout and exit 0; set = brew + every roster argv[0]/name/legacy name | gig's fake shape; covers all binaries shll can invoke | S:70 R:85 A:75 D:70 |
| 5 | Confident | Go drift-guard test asserts `FAKE_TOOLS` covers every binary derivable from `Roster` plus brew | Tool roster is source of truth; prevents a new tool invoking a real binary on the rig | S:55 R:85 A:75 D:70 |
| 6 | Certain | Bare `--before` resolves via `fab resolve --base-branch` → merge-base, falling back to origin/main then main | Standard requires merge base with change's base branch; gig's exact logic | S:85 R:85 A:90 D:85 |
| 7 | Confident | Build via direct `go build -ldflags "-X main.version=…" ./cmd/shll` from `src/`, not `scripts/build.sh` | build.sh runs sync-standards and writes bin/ — side effects; base tree's script may differ | S:60 R:85 A:80 D:75 |
| 8 | Certain | Outputs `.demo/<name>-{before,after}.md`; `/.demo/` gitignored; report on stdout with `### Before (<sha>)` / `### After (working tree)` | User and standard specify | S:95 R:90 A:95 D:95 |
| 9 | Certain | Failed Before pass reported in-band (`Before was not produced: …`), exit 0; usage errors exit 2; build/resolve failures exit 1 | Standard requires reporting; exit codes mirror gig and toolkit usage-exit convention | S:85 R:85 A:85 D:80 |
| 10 | Certain | Ship `docs/demos/standards.demo` (list, `pr-evidence` head, unknown-name error) | User's example | S:90 R:90 A:85 D:85 |
| 11 | Tentative | A second `roster.demo` (`shll version`, `shll doctor`) is optional | User asked for "at least one"; value depends on output determinism on the fake rig | S:40 R:90 A:50 D:40 |
| 12 | Certain | Go tests in `src/cmd/shll/demo_test.go` drive the real script against a fixture git repo (gig's pattern) | User asked for Go tests that drive the script; test-alongside strategy | S:85 R:85 A:85 D:85 |
| 13 | Confident | New memory file at `ci/demo` (repo build/tooling scripts live in the `ci` domain) | `ci` holds install-bootstrap and release-workflow script memories; no better domain | S:55 R:90 A:70 D:65 |
| 14 | Certain | Update standard page § Conformance (new shll bullet, drop shll from lacking list), re-sync embed, update standards-conformance + standards-content memory, flip `[dm4q]` | User specified; drift guard requires the sync | S:90 R:85 A:90 D:85 |
| 15 | Tentative | Context table names `scripts/install.sh` bootstrap as an unrecordable surface (`No evidence:` + test-install scripts) | Rig can't run a real Homebrew install; repo must name unrecordable surfaces, but which ones is a judgment | S:35 R:90 A:55 D:50 |
| 16 | Confident | No new subcommand; Constitution VII not engaged; binary changes only via the embedded standard text | Recipe is repo tooling only | S:75 R:90 A:90 D:85 |

16 assumptions (9 certain, 5 confident, 2 tentative, 0 unresolved).
