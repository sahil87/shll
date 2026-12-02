# Intake: shll formula depends on the whole brew-managed suite

**Change**: 261202-sk03-shll-formula-suite-dependencies
**Created**: 2026-12-02

## Origin

Conversational — a `/fab-discuss` session that converged on a design, then `/fab-draft`.

> Right now, shll update doesn't automatically install the linked tools. The problem with this is that folks who don't know about gig won't get it, and an update will silently break hexokit and fab-kit. Should shll update pull the whole suite?

How the decision was reached:

1. **Rejected: make `shll update` install missing tools.** That reverses `shll uninstall` on every run (a deliberately removed `tu` comes back), shll is stateless (Constitution II) so it cannot remember an opt-out, it over-solves (only hexokit/fab-kit need gig), and it leaves plain-brew users (`brew upgrade sahil87/tap/fab-kit`) still broken. It also directly contradicts Constitution V's "`shll update` skips uninstalled formulas".
2. **Considered: honest per-tool `depends_on`** — `hexokit.rb` → fab-kit, wt, gig (verified: hexokit's backend invokes `fab` in `autopilot/spawn.go`, `cron/dir.go`, `fabsysconfig`; `wt` in `internal/wt`, `riff/wtversion.go`; `gig` in `riff/gig.go`, `gigsettings/exec.go`) and `fab-kit.rb` → gig. hop/idea/tu are not used by hexokit, so making hexokit depend on the whole suite was rejected as a dishonest meta-package on the wrong formula.
3. **Chosen: shll's own formula is the suite bundle** — `depends_on` every brew-managed roster formula. shll is *the* suite meta-CLI, its one-liner is the supported install path, and `shll update` already self-upgrades shll **first** (`brew upgrade sahil87/tap/shll`), so brew pulls any newly added suite member before the per-tool update loop runs — this also covers future roster additions, not just gig.
4. **User confirmed: per-tool `depends_on` on hexokit.rb / fab-kit.rb are NOT needed** — shll's bundle already guarantees them for every supported install path. Revisit only if fab-kit is ever promoted as a standalone brew install.
5. **User confirmed: shll loses the ability to install subsets.** Explicitly accepted.
6. **User confirmed: the "clean machine" verification runs in a throwaway container on this machine.**

## Why

**Problem.** `shll update` upgrades only already-installed tools (Constitution V). No `sahil87/tap` formula declares any inter-tool `depends_on` (`hexokit.rb` depends only on `tmux`; `fab-kit.rb` and `gig.rb` declare nothing). So when a tool gains a runtime dependency on a newer suite member — today: gig — users who never installed that member never get it:

- **fab-kit without gig**: `fab/internal/gig/gig.go` prints `MissingNotice` ("fab: gig is not installed; every agent role falls back to Claude Code with its default model …") and some commands fail with `ErrNotInstalled`. Configured per-role agents are quietly lost.
- **hexokit without gig**: `riff/gig.go` returns `ErrGigMissing` on riff paths that resolve roles.

**Consequence if unfixed.** Every future roster addition repeats this: existing users silently miss the new tool, and the tools that depend on it degrade. Users who don't read release notes never learn gig exists.

**Why this approach.** Homebrew is the dependency manager (Constitution III — Wrap, Don't Reinvent); expressing "the suite" as `depends_on` on shll's formula makes brew do the installation, for both `shll install` and `shll update`, with zero new install logic in shll. The roster stays hardcoded and versioned (Constitution — Tool Roster Source of Truth): a tool added to `Roster` ships, in the same shll release, as a new `depends_on` line, and reaches every user at their next `shll update` self-upgrade.

## What Changes

### 0. BLOCKING pre-requisite — verify brew behavior in a throwaway container

Before any formula change ships, verify three Homebrew behaviors empirically in a disposable **Linux container on this machine** (Docker 29.10.1 is available locally; local brew is 7.0.18; shll's documented floor is Homebrew ≥ 6.0.4). Use a **non-root** user (Homebrew refuses to run as root) — e.g. the `homebrew/brew` image, which runs as `linuxbrew`. Test against a scratch tap (a local git tap or a fork of `sahil87/homebrew-tap` with a modified `shll.rb` carrying `depends_on` lines) so nothing is published.

Questions to answer, each recorded in the change (plan/apply notes) with the exact brew output:

1. **Trust on dependencies.** With only `sahil87/tap/shll` trusted (`brew trust --formula sahil87/tap/shll` — what `scripts/install.sh`'s `trust_shll()` does today), does `brew install sahil87/tap/shll` (and `brew upgrade sahil87/tap/shll` when a new release adds a `depends_on`) **refuse** to install an untrusted dependency formula from the same tap? Test on both the 6.0.4 floor (if obtainable) and current 7.x.
2. **Missing-dependency repair.** If a dependency is removed out-of-band (`brew uninstall --ignore-dependencies sahil87/tap/gig`) and shll is already current, does `brew upgrade sahil87/tap/shll` reinstall it? (Expected: no — `brew upgrade` on an up-to-date formula is a no-op; confirm. `brew missing` / `brew install sahil87/tap/gig` are the alternatives.)
3. **Multi-formula uninstall ordering.** Does a single `brew uninstall sahil87/tap/shll sahil87/tap/hexokit … sahil87/tap/hop` succeed (brew ordering dependents before dependencies when all are named in one call), or does it refuse? And confirm that `brew uninstall sahil87/tap/tu` alone refuses while shll is installed ("required by shll").

**Outcome-dependent work:** if (1) refuses, then `scripts/install.sh` and `shll update`'s self-upgrade step MUST trust every roster formula (`brew trust --formula sahil87/tap/<formula>` per brew-managed `Roster` entry — per-formula, never `--tap`, matching `shll install`'s existing trust policy) **before** installing/upgrading shll, and that trust fix MUST ship in a shll release **before or together with** the first release whose formula carries `depends_on`. Otherwise every existing user's next `shll update` fails at the self-upgrade.

### 1. Formula template + drift guard

`.github/formula-template.rb` (rendered by `.github/workflows/release.yml` into `Formula/shll.rb` in `sahil87/homebrew-tap`) gains one line per brew-managed `Roster` entry, in roster order:

```ruby
  license "MIT"

  depends_on "sahil87/tap/hexokit"
  depends_on "sahil87/tap/fab-kit"
  depends_on "sahil87/tap/gig"
  depends_on "sahil87/tap/wt"
  depends_on "sahil87/tap/idea"
  depends_on "sahil87/tap/tu"
  depends_on "sahil87/tap/hop"
```

- `rk-desktop` is **not** brew-managed (no `Formula`) and gets no `depends_on`; it stays installed via `shll install`'s delegated path (`rk desktop install`).
- A Go test (alongside `tools_test.go`) reads `.github/formula-template.rb`, extracts the `depends_on "sahil87/tap/…"` lines, and asserts they equal exactly the set of `Formula` values of brew-managed `Roster` entries (`t.brewManaged()`), in roster order. A tool added to `Roster` without its `depends_on` line (or vice versa) fails CI — mirroring the existing `TestStandardsEmbedMatchesCanonical` drift-guard pattern.
- **Never** add `depends_on "sahil87/tap/shll"` to any tool formula: hexokit's backend invokes shll (`app/backend/api/update.go`, `internal/updatecheck`), so it would be a cycle. Note this in `docs/memory/cli/commands.md` near the roster.

### 2. `shll install` — drop subset targeting

- Positional tool-name args are removed from `shll install`. Passing one is a hard error with a message explaining the suite installs as a whole (exit 1 via `errSilent`, no brew side effects). Flags (`--no-trust`, `--no-shell-setup`, `--no-agent-setup`, `--dry-run`) stay.
- `shll install`'s role shrinks to: (a) **repair** — `brew install` any brew-managed roster formula found missing (out-of-band removal; question 0.2), with per-formula trust as today; (b) the delegated rk-desktop install behind its existing platform/prereq gate; (c) the post-install `shll setup shell` + `shll setup agent --yes` auto-run. On a healthy machine this is the existing "All shll tools already installed." short-circuit path.
- `scripts/install.sh`: stop forwarding positional tool names (only flags pass to `shll install`; the `exec shll update` pass gets no tool names). Bootstrap remains install-then-update.

### 3. `shll uninstall` — rework for dependency refusals

Today `shll uninstall` removes tools in reverse roster order with shll-self last, one `brew uninstall <formula>` per tool (`uninstallOne`, `brewUninstallArgv` in `src/cmd/shll/uninstall.go`). With shll depending on every tool, each per-tool removal is refused by brew ("required by shll").

- **Whole-suite uninstall**: replace the per-tool loop with a single `brew uninstall sahil87/tap/shll <every installed brew-managed formula>` call (exact form decided by question 0.3's result — if brew refuses even the single call, fall back to uninstalling shll first then the rest). Keep the `Proceed? [y/N]` gate, `--yes`/`-y`, non-TTY refusal, `--dry-run` preview, the rk-desktop skip-with-note, and the print-only daemon/rc-unwire hints.
- **Per-tool uninstall** (`shll uninstall tu`): removed — positional args become a hard error explaining that suite tools can't be removed individually while shll is installed.

### 4. `shll update` — self-upgrade ordering stays, trust may be added

No change to the update loop itself (subset `shll update <tool>` targeting of *installed* tools stays). The self-upgrade already runs first, which is what makes newly added `depends_on` members land before the roster loop. If question 0.1 shows trust is required, the self-upgrade step trusts all brew-managed roster formulas first. Update-step memory and the dry-run preview should reflect that the self-upgrade may install new suite members.

### 5. `shll doctor` — missing-dependency suggestion

`shll doctor` already FAILs a missing roster binary (`versionMissing`). Change only the suggestion for a missing **brew-managed** tool to point at `shll install` (the repair path) rather than a per-formula `brew install`, and confirm the wording makes sense now that a missing suite member means a broken bundle rather than an optional tool.

### 6. Constitution, context, docs

- **Constitution V (Graceful Degradation)** — amend: shll's formula bundles the brew-managed suite, so a missing sub-tool is an out-of-band/repair condition rather than a supported configuration. Keep the hard invariants that still matter: `shll shell-init` output MUST stay eval-safe regardless of which sub-tools are present; `shll version` still reports `not installed`; `shll update` still skips a missing tool without erroring. Remove/reword "`shll update` skips uninstalled formulas" as the *mechanism for supporting subsets*. Bump the constitution version (MINOR — a principle's scope changed) and Last Amended date.
- `fab/project/context.md` — tool-roster section: shll's formula `depends_on` the brew-managed roster; per-tool formulas declare no inter-tool deps; never depend on shll.
- `README.md` — remove "To install less, name tools after `sh -s --`" and the `sh -s -- hexokit` / `sh -s -- hop wt` examples (lines ~18–22), `shll install hop wt` (line ~50) and its explanatory paragraph (line ~63); document `shll uninstall` as whole-suite only.
- `docs/site/workflows.md` line ~14 — remove the subset/minimal-install sentence.
- Check `docs/site/standards/install-composition.md` (and `principles.md`) per the constitution's Toolkit Standards clause; update if it describes subset installs.

## Affected Memory

- `cli/install`: (modify) subset targeting removed; install = repair + rk-desktop + setup auto-run; trust-all-roster if required
- `cli/uninstall`: (modify) whole-suite single-call uninstall; per-tool uninstall removed
- `cli/update`: (modify) self-upgrade pulls new suite members via `depends_on`; possible trust-all step before self-upgrade
- `cli/doctor`: (modify) missing brew-managed tool suggests `shll install`
- `cli/commands`: (modify) roster ↔ formula `depends_on` contract, drift-guard test, never-depend-on-shll rule
- `ci/release-workflow`: (modify) formula template now carries roster `depends_on` lines
- `ci/install-bootstrap`: (modify) no positional tool-name passthrough; trust-all-roster if required

## Impact

- `.github/formula-template.rb`, new drift-guard test in `src/cmd/shll/` (`tools_test.go` or a sibling)
- `src/cmd/shll/install.go` (+ `install_test.go`), `uninstall.go` (+ test), `doctor.go` (+ test), possibly `update.go`/`brew.go` (trust-all helper)
- `scripts/install.sh` (positional passthrough; possibly `trust_shll` → trust all roster formulas)
- `fab/project/constitution.md`, `fab/project/context.md`, `README.md`, `docs/site/workflows.md`, possibly `docs/site/standards/install-composition.md`
- **User-visible rollout effect**: every existing user who installed a subset (e.g. `sh -s -- hexokit`) gets the full brew-managed suite at their first `shll update` after the release. Intended — but call it out in the release notes.
- Cross-repo: `sahil87/homebrew-tap` changes only via the release workflow's rendered `shll.rb`. No hexokit/fab-kit formula changes.
- Rollout order: the trust fix (if needed) ships before or with the first `depends_on` release.

## Open Questions

- Does Homebrew (6.0.4 floor and current 7.x) refuse an untrusted same-tap dependency during `brew install`/`brew upgrade` of a trusted formula? (Container test 0.1 — determines whether the trust-all step is required.)
- Does a single multi-formula `brew uninstall` succeed when every dependent is named in the same call? (Container test 0.3 — determines the uninstall argv.)
- Is the 6.0.4 Homebrew floor reproducible in a container, or do we test only current brew and document the result as "verified on 7.x"?

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | `shll update` does NOT gain install-missing behavior; the suite is expressed as `depends_on` on shll's formula | Discussed — user chose the shll bundle after the update-installs and hexokit-bundle alternatives were rejected | S:95 R:70 A:90 D:95 |
| 2 | Certain | No per-tool `depends_on` on hexokit.rb / fab-kit.rb | Discussed — user confirmed they're redundant given the shll bundle | S:90 R:85 A:90 D:90 |
| 3 | Certain | Subset installs are dropped (`shll install <tool>`, bootstrap `sh -s -- <tools>`) | Discussed — user explicitly accepted losing subset installs | S:95 R:60 A:95 D:90 |
| 4 | Certain | Brew verification runs in a throwaway non-root Linux container on this machine before any formula change ships | Discussed — user confirmed a local container; Docker is available locally | S:90 R:90 A:90 D:85 |
| 5 | Certain | `depends_on` list covers exactly the brew-managed Roster formulas (rk-desktop excluded), guarded by a Go test against the template | rk-desktop has no Formula; drift-guard mirrors existing TestStandardsEmbedMatchesCanonical pattern | S:80 R:85 A:80 D:80 |
| 6 | Certain | No tool formula may ever depend on shll | hexokit backend invokes shll (api/update.go, updatecheck) — would be a cycle | S:80 R:75 A:85 D:85 |
| 7 | Confident | `shll update <tool>` subset targeting of installed tools is kept | Only *install* subsets were given up; update subsets are harmless with all tools installed | S:65 R:85 A:70 D:70 |
| 8 | Confident | `shll install` remains as repair + rk-desktop + setup auto-run, with existing flags | rk-desktop is non-brew and setup steps aren't brew's job; repair covers out-of-band removal | S:70 R:80 A:75 D:70 |
| 9 | Confident | If dependency trust is required, trust is per-formula for every brew-managed roster formula (never `--tap`), in install.sh and before the update self-upgrade | Matches shll install's existing per-formula policy; whether it's needed at all hinges on container test 0.1 | S:55 R:60 A:50 D:55 |
| 10 | Confident | Whole-suite uninstall uses a single `brew uninstall` call naming shll + every installed formula; per-tool uninstall becomes a hard error | Brew refuses removing a dependency of an installed formula; single-call ordering is unverified (container test 0.3) | S:55 R:65 A:45 D:50 |
| 11 | Confident | Positional tool names to `shll install` become a hard error rather than being silently ignored | Fail-loud matches unknown-target handling; silently ignoring could mislead scripts still passing names | S:50 R:80 A:55 D:45 |
| 12 | Confident | Constitution V is amended (MINOR version bump), keeping shell-init eval-safety, version `not installed`, and update skip-without-error as invariants | Bundle makes missing tools a repair condition, but those degradations still matter for out-of-band removal | S:55 R:75 A:55 D:50 |
| 13 | Confident | Doctor only changes its missing-brew-tool suggestion to `shll install` | doctor already FAILs missing binaries; only the remediation text is stale | S:70 R:90 A:75 D:70 |

13 assumptions (6 certain, 7 confident, 0 tentative, 0 unresolved).
