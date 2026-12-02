# Plan: shll formula depends on the whole brew-managed suite — release 1 (trust + whole-suite surface)

**Change**: 261202-sk03-shll-formula-suite-dependencies
**Intake**: `intake.md`
**Evidence**: `brew-verification.md` (container results — the source for every trust/uninstall/repair claim below)

## Requirements

> **Scope note — this change is release 1 of a mandatory two-release rollout.** The container verification (`brew-verification.md` test 5) proved that the OLD running binary performs the self-upgrade, so the formula-dependency trust step must already be *released* before any formula carries `depends_on`. This change therefore ships everything EXCEPT the `.github/formula-template.rb` `depends_on` lines and their drift-guard test; those are a follow-up change (release 2), drafted separately after this one ships. See Design Decisions.

### update: trust the latest formula's tap dependencies before the self-upgrade

#### R1: Tap-dependency read helper
shll SHALL provide a read-only helper that runs `brew info --json=v2 sahil87/tap/shll` through `internal/proc` (capture), decodes `.formulae[0].dependencies` with `encoding/json` (never a regex), and returns only the entries prefixed with `formulaPrefix` (`sahil87/tap/`), in the order brew reports them. Any failure (transport error, non-zero exit, decode error, empty `formulae`) SHALL return ok=false, never an error the caller must surface.

- **GIVEN** the tap's `shll.rb` declares `depends_on "sahil87/tap/hexokit"` … `"sahil87/tap/hop"` and brew also reports `gcc`, `glibc`
- **WHEN** the helper runs
- **THEN** it returns exactly the seven `sahil87/tap/*` names and ok=true
- **AND** a formula with no dependencies returns an empty list with ok=true

#### R2: Trust-untrusted helper
shll SHALL provide a helper that, given fully-qualified formula names, reads current trust state via the existing `brewTrustList` and runs `brewTrustFormula` (per-formula `brew trust --formula <name>`, never `--tap`) ONLY for names not already trusted (name absent from `formulae` AND its tap absent from `taps`). It returns whether every required trust succeeded. When `brewTrustList` reports ok=false it SHALL trust every given name (idempotent — `brew trust` re-runs exit 0).

- **GIVEN** `brew trust --json=v1` lists `sahil87/tap/shll` and `sahil87/tap/hexokit`
- **WHEN** the helper is given shll, hexokit, gig
- **THEN** exactly one write runs: `brew trust --formula sahil87/tap/gig`
- **AND** given a fully-trusted set, zero trust writes run (steady state is silent)

#### R3: `shll update` trusts the formula's tap dependencies before the self-upgrade
When the shll self-upgrade will run (shll brew-installed AND selected) and `brewTrustAvailable` is true, `shll update` SHALL — after the run-wide `brew update --quiet` succeeds and immediately before `brew upgrade sahil87/tap/shll` — trust `sahil87/tap/shll` plus every R1 dependency via R2. The list SHALL come from the freshly-updated formula (R1), never from the running binary's `Roster`. A trust failure or an R1 failure SHALL NOT abort the run: print one stderr warning `shll update: could not trust shll's formula dependencies (continuing)` and proceed to the upgrade (whose own brew error then surfaces). The step never changes the exit code by itself. **Ordering (rework cycle 1):** brew refuses to load an untrusted formula — including shll's own `brew info` — so the step SHALL first read trust state (`brewTrustList`), establish any missing trust for `sahil87/tap/shll` itself, and only THEN run the R1 dependency read and trust the untrusted dependencies. An R1 failure after shll is trusted still warns and continues. Dry-run previews the known shll self-trust row (when untrusted) and, when dependency discovery is unavailable, prints a one-line note saying dependency trust will be resolved at run time.

- **GIVEN** an existing user with only `shll` + `hexokit` trusted and a newly released formula adding `depends_on` for 7 tools
- **WHEN** `shll update` runs
- **THEN** `brew trust --formula` runs for each untrusted dependency before `brew upgrade sahil87/tap/shll`
- **AND** the upgrade installs the missing suite tools (`brew-verification.md` test 5b)
- **GIVEN** a future release adds tool X to the roster and the formula
- **WHEN** an older shll binary (one that ships R3 but predates X) runs `shll update`
- **THEN** X is trusted because the list is read from the new formula

#### R4: Trust step is skipped where it cannot apply
The R3 step SHALL be skipped when shll is not brew-installed (dev build), when shll is excluded by a named subset (`shll update hop`), or when `brewTrustAvailable` is false (pre-6.0 brew). `--dry-run` SHALL list each would-be trust write as a preview row (label `shll (self)`, cmd `brew trust --formula <name>`) ahead of the `brew upgrade sahil87/tap/shll` row, computed from the read-only R1/R2 probes (no `brew update`, no trust write).

- **GIVEN** `shll update --dry-run` with gig untrusted
- **THEN** the preview shows `brew trust --formula sahil87/tap/gig` before `brew upgrade sahil87/tap/shll` and no write is recorded

### install: whole-suite only

#### R5: `shll install` rejects tool names
`shll install` SHALL NOT accept positional tool names. Any positional arg SHALL fail with stderr `shll install: tool names are no longer accepted — the toolkit installs as a whole; run 'shll install'` and exit 1 (`errSilent`), with zero brew side effects and BEFORE the brew-missing guard (mirrors today's unknown-target ordering). `Use:` becomes `install`; help text drops subset wording. Flags `--no-trust`, `--no-shell-setup`, `--no-agent-setup`, `--dry-run` are unchanged. Bare behavior (install every missing brew-managed tool with per-formula trust, delegated rk-desktop, post-install setup auto-run, nothing-to-do short-circuit) is unchanged — this is also the repair path (`brew-verification.md` test 3).

- **GIVEN** `shll install hop wt`
- **THEN** exit 1 with the message above and no `brew` call recorded
- **GIVEN** gig removed out-of-band
- **WHEN** `shll install` runs
- **THEN** it trusts and `brew install`s `sahil87/tap/gig` only

### uninstall: whole-suite single call

#### R6: `shll uninstall` removes the suite in one brew call
Bare `shll uninstall` SHALL remove every installed brew-managed roster formula AND `sahil87/tap/shll` (when brew-installed) in a SINGLE `brew uninstall <formula…>` call, argv in reverse-roster order with shll last (brew orders dependents itself — `brew-verification.md` test 4b). The removal plan, `Proceed? [y/N]` gate, `--yes`/`-y`, non-TTY refusal, `--dry-run` preview (now one row showing the single argv), the rk-desktop skip-with-note, the farewell note when shll is removed, and the print-only daemon/rc-unwire hints are kept. The exit code is the single call's (non-zero → exit 1 via `errSilent`). Nothing installed (and shll not brew-installed) keeps today's nothing-to-do path. **Rework cycle 1 additions:** (a) **Verify after removal** — `brew uninstall` without `--force` removes only the linked keg and can exit 0 while an older keg stays installed; after the call, shll SHALL re-probe every target and report any still-installed formula (`<name>: an older version is still installed — run 'brew uninstall --force <formula>'`), count it as not removed, exit 1, and suppress the shll farewell when shll itself remains. (b) **Cleanup hints before removal** — the daemon-stop and rc-unwire hints reference binaries (`shll`, `hexokit`) that the single call removes, so they SHALL be printed as part of the removal plan BEFORE the `Proceed?` gate (still print-only, opt-in), phrased as steps to run first; after removal, any remaining guidance SHALL be a manual path that works without those binaries (e.g. delete the sentinel-wrapped block from the rc file). (c) **Reinstall guidance** — the farewell's reinstall pointer SHALL be the one-liner `curl -fsSL https://hexokit.com/install | sh` (which re-establishes trust), never a bare `brew install sahil87/tap/shll` (brew drops per-formula trust on uninstall when the tap is untrusted).

- **GIVEN** shll, hexokit, gig, hop brew-installed
- **WHEN** `shll uninstall --yes`
- **THEN** exactly one write runs: `brew uninstall sahil87/tap/hop sahil87/tap/gig sahil87/tap/hexokit sahil87/tap/shll`
- **GIVEN** a dev-build shll (not brew-installed) with hop installed
- **THEN** the single call is `brew uninstall sahil87/tap/hop` (no shll formula)

#### R7: `shll uninstall` rejects tool names
Any positional arg (including `shll` and the `rk`/`run-kit` aliases) SHALL fail with stderr `shll uninstall: tool names are no longer accepted — the toolkit is removed as a whole; run 'shll uninstall'`, exit 1, zero brew side effects, before the brew-missing guard. `Use:` becomes `uninstall`.

- **GIVEN** `shll uninstall tu`
- **THEN** exit 1, message above, no brew call (brew would refuse anyway once shll depends on tu — test 4a)

### doctor

#### R8: Missing brew-managed tool suggests `shll install`
`shll doctor`'s FAIL suggestion for a missing brew-managed roster binary SHALL read `run 'shll install'` (the repair path) instead of `run 'brew install <formula>'`. Delegated-tool suggestions are unchanged.

- **GIVEN** gig absent
- **THEN** the gig row's suggestion is `run 'shll install'` (human and `--json` output)

### bootstrap (`scripts/install.sh`)

#### R9: Bootstrap trusts shll's formula dependencies before install/upgrade
`trust_shll()` SHALL (behind the existing `brew trust --help` capability probe): ensure the tap is present (`"$BREW" tap sahil87/tap`, idempotent), refresh it in the already-installed/upgrade branch (`"$BREW" update --quiet` BEFORE reading deps, so a stale tap clone never hides a newly added dependency), trust `sahil87/tap/shll`, then trust every `sahil87/tap/`-prefixed line of `"$BREW" deps --direct sahil87/tap/shll`. The pipeline MUST be `set -e`-safe when grep matches nothing (formula with no deps today). This makes the one-liner the recovery path for users who jump straight to the first `depends_on` release. **Rework cycle 1:** a failed `brew deps` lookup (non-zero exit) SHALL fail the bootstrap with a clear stderr message (`could not read sahil87/tap/shll dependencies — …`) before any `brew install`/`brew upgrade` of shll; capture the brew command's exit status BEFORE filtering its output. A successful lookup with no `sahil87/tap/` dependencies still proceeds.

- **GIVEN** a formula with `depends_on` and nothing trusted
- **WHEN** the one-liner runs
- **THEN** all seven deps are trusted before `brew install sahil87/tap/shll` (no refusal — test 1 vs test 2)
- **GIVEN** today's formula (no deps)
- **THEN** only shll is trusted and the script continues (grep no-match does not abort)

#### R10: Bootstrap stops forwarding tool names
`install.sh` SHALL forward only dash-prefixed args (flags) to `shll install`, and run `exec shll update` with no args. If any non-flag arg was given, it SHALL print once to stderr `note: tool names are ignored — the toolkit installs as a whole` and continue (graceful: old copy-pasted `sh -s -- hexokit` one-liners still install).

- **GIVEN** `curl … | sh -s -- hop --no-agent-setup`
- **THEN** the note prints, `shll install --no-agent-setup` runs, then `exec shll update`

### governance & docs

#### R11: Constitution and context reflect whole-suite install/uninstall
Constitution Principle V SHALL be amended: the toolkit is installed and removed as a whole (`shll install` installs every roster tool; `shll uninstall` removes the suite); a missing sub-tool is a repair condition fixed by `shll install`. The degradation invariants that still bind stay verbatim in substance: `shll shell-init` output MUST be eval-safe regardless of which sub-tools are present; `shll version` reports `not installed`; `shll update` skips a missing tool without erroring. Version → 1.2.0 (MINOR), Last Amended → 2026-12-02. `fab/project/context.md` SHALL describe the formula-dependency trust step and the whole-suite surface.

- **GIVEN** the amended constitution
- **THEN** no text still describes subset installs as supported, and the eval-safety invariant is intact

#### R12: User docs drop subset installs
`README.md`, `docs/site/workflows.md`, `docs/site/install.md`, `docs/site/skill.md`, the embedded self-skill `src/cmd/shll/skill/skill.md`, and command help text SHALL no longer document `sh -s -- <tools>`, `shll install <tool>`, or `shll uninstall <tool>`. Per the constitution's Toolkit Standards clause, `docs/site/standards/install-composition.md` (and `principles.md` if relevant) SHALL be checked; if a standard changes, re-sync the embedded copy via `scripts/sync-standards.sh` so `TestStandardsEmbedMatchesCanonical` passes. The committed help-dump artifact (if any references the old `Use:` strings) SHALL be regenerated.

- **GIVEN** `grep -rn "sh -s --\|shll install hop\|install \[tool" README.md docs/site src/cmd/shll`
- **THEN** no match describes a supported subset install

### Non-Goals

- **The `.github/formula-template.rb` `depends_on` lines and the template↔Roster drift-guard test** — release 2 (follow-up change). Shipping them here would put `depends_on` in the same release as the trust step, which test 5 proves strands every existing user.
- Per-tool `depends_on` on `hexokit.rb`/`fab-kit.rb` — discussed and rejected (redundant with the shll bundle).
- `shll update <tool>` subset targeting of installed tools — kept unchanged.
- A `--no-trust` flag on `shll update` — not requested; brew's own refusal message remains the fallback.
- Tap ownership of installed kegs — **user decision after the fifth review**: presence is name-based (`brew list --formula --versions sahil87/tap/<name>`, main's behavior for `shll update` and the bootstrap). Out of scope: a same-named formula from another tap (brew's own `brew uninstall` refuses it loudly), a damaged or deleted install receipt, and a removed tap with its keg still installed. Homebrew offers no CLI that reports an untrusted keg's tap on 6.0.x (`brew list --full-name` and `brew info --json=v2 --installed` both omit untrusted kegs there), so each heuristic surfaced a new brew-version quirk.

### Design Decisions

#### Two-release rollout: trust step first, formula dependencies second
**Decision**: Release 1 (this change) ships the formula-dependency trust step in `shll update` and `install.sh` plus the whole-suite install/uninstall surface; release 2 adds the `depends_on` lines to the formula template.
**Why**: The running (old) binary performs `brew upgrade sahil87/tap/shll`; brew refuses to load untrusted dependency formulas and does not auto-trust dependencies (`brew-verification.md` tests 1, 5), so a binary without the trust step cannot upgrade into a formula with `depends_on`. Users who skip release 1 recover by re-running the one-liner (R9).
**Rejected**: Shipping both together (the intake's "before or together") — strands every existing user on the old binary.
*Introduced by*: 261202-sk03-shll-formula-suite-dependencies

#### Trust list comes from the latest formula, not the running binary's Roster
**Decision**: Read `brew info --json=v2 sahil87/tap/shll` dependencies after `brew update` and trust those.
**Why**: Reading the formula does not require the deps to be trusted (test 6), and it is forward-compatible: a future roster addition reaches users whose binary predates it. A Roster-derived list would re-trigger the test-5 refusal on every roster addition.
**Rejected**: Trusting the running binary's brew-managed `Roster` (stale by construction); `brew trust --tap sahil87/tap` (whole-tap trust contradicts the per-formula policy).
*Introduced by*: 261202-sk03-shll-formula-suite-dependencies

#### Uninstall is one brew call over the whole suite
**Decision**: A single `brew uninstall` naming every installed roster formula and shll.
**Why**: Once shll depends on the suite, brew refuses per-tool removal (test 4a); one call succeeds regardless of argv order (test 4b), and also works before release 2.
**Rejected**: Per-tool loop with `--ignore-dependencies` (leaves shll's dependency graph broken).
*Introduced by*: 261202-sk03-shll-formula-suite-dependencies

### Deprecated Requirements

#### Subset installs (`shll install <tool…>`, bootstrap `sh -s -- <tools>`)
**Reason**: The toolkit is a bundle; user accepted losing subset installs.
**Migration**: `shll install` (bare) / the bare one-liner; old one-liners with tool names still work (names ignored with a note).

#### Per-tool uninstall (`shll uninstall <tool…>`, `shll uninstall shll`)
**Reason**: brew refuses removing a dependency of installed shll; the suite is removed as a whole.
**Migration**: `shll uninstall` (bare) removes everything including shll.

## Tasks

### Phase 1: Setup

- [x] T001 Add the R1 tap-dependency read helper (e.g. `shllTapDependencies(ctx) ([]string, bool)`) and the R2 trust-untrusted helper (e.g. `trustUntrustedFormulae(ctx, stdout, stderr, names) bool`) to `src/cmd/shll/brew.go`, reusing `brewTrustList`/`brewTrustFormula`/`formulaPrefix`; table tests in `src/cmd/shll/brew_test.go` covering prefix filtering, empty deps, decode failure, already-trusted (zero writes), tap-level trust, trust-list failure (trust all) <!-- R1 R2 -->

### Phase 2: Core Implementation

- [x] T002 Wire the R3 trust step into `runUpdate` in `src/cmd/shll/update.go` after the successful `brew update --quiet` and before the shll self-upgrade, gated per R4; add the dry-run preview rows; warn-and-continue on failure; tests in `src/cmd/shll/update_test.go` (trust-before-upgrade ordering, steady-state no writes, dev-build skip, subset-excludes-shll skip, trust-unavailable skip, failure warns and upgrade still runs, dry-run rows with no writes); update the command's `Long` help to mention the trust step <!-- R3 R4 -->
- [x] T003 [P] Make `shll install` reject positional args per R5 in `src/cmd/shll/install.go` (`Use: "install"`, custom error before brew guard, help text without subsets; remove now-dead subset plumbing such as the `resolveTargets(args, false)` subset path and alias notices if unused elsewhere); update `src/cmd/shll/install_test.go` (subset tests become rejection tests; repair-of-one-missing test) <!-- R5 -->
- [x] T004 [P] Rework `src/cmd/shll/uninstall.go` per R6/R7: reject positional args; bare sweep builds one argv (reverse-roster installed brew-managed formulas, then `shllFormula` when brew-installed) via a single-source argv builder; one streamed call; keep plan/confirm/dry-run/rk-desktop note/farewell/hints; remove the per-tool loop and dead subset code; update `src/cmd/shll/uninstall_test.go` <!-- R6 R7 -->
- [x] T005 [P] Change the missing-brew-tool suggestion in `src/cmd/shll/doctor.go` to `run 'shll install'` per R8 and update `src/cmd/shll/doctor_test.go` goldens (human + `--json`) <!-- R8 -->

### Phase 3: Integration & Edge Cases

- [x] T006 Update `scripts/install.sh` per R9/R10: extend `trust_shll()` (tap ensure, `brew update --quiet` in the upgrade branch before reading deps, trust shll + `brew deps --direct` `sahil87/tap/` lines with a `set -e`-safe `|| true`), flags-only forwarding to `shll install` with the one-time ignored-names note, `exec shll update` with no args; update header comments; check `scripts/test-install-rc.sh` and `.github/workflows/installer.yml` for subset-arg usage and adjust; `sh -n scripts/install.sh` must pass <!-- R9 R10 -->
- [x] T007 Run `cd src && go build ./... && go test ./...` and `go vet ./...`; regenerate any committed help-dump artifact whose `install`/`uninstall` `Use:` changed <!-- R5 R6 R7 R12 -->

### Phase 4: Polish

- [x] T008 [P] Amend `fab/project/constitution.md` Principle V per R11 (version 1.2.0, Last Amended 2026-12-02) and update `fab/project/context.md` (trust step, whole-suite install/uninstall; keep the "never depend on shll" note for release 2) <!-- R11 -->
- [x] T009 [P] Remove subset-install/uninstall docs per R12 from `README.md`, `docs/site/workflows.md`, `docs/site/install.md`, `docs/site/skill.md`, `src/cmd/shll/skill/skill.md`; check `docs/site/standards/install-composition.md` + `principles.md` and, if changed, run `scripts/sync-standards.sh`; final `go test ./...` <!-- R12 --> <!-- rework: cycle 2 — README.md:74 and docs/site/workflows.md:32 still describe reading the shll formula before trusting shll; document the implemented order (trust shll → read deps → trust untrusted deps → upgrade, update.go:495) -->

### Phase 5: Rework (cycle 1 — review findings)

- [x] T010 Reorder the R3 trust step in `src/cmd/shll/update.go` (and helpers in `src/cmd/shll/brew.go`): read trust state, trust `sahil87/tap/shll` first when untrusted, then read deps and trust the untrusted ones; dry-run previews the shll self-trust row and notes unavailable dependency discovery; tests in `update_test.go` for empty-trust-store ordering (shll trust write precedes `brew info`) and dry-run note <!-- R3 R4 -->
- [x] T011 [P] Compute the update tool count once after subset filtering in `src/cmd/shll/update.go` (zero on the nothing-to-do early return) and pass it to both the dry-run preview and the live progress/header paths; remove the duplicated counting <!-- R3 R4 -->
- [x] T012 [P] Extract the trust-membership predicate (formula listed OR its tap listed) into one shared helper used by both the R2 trust helper in `src/cmd/shll/brew.go` and `src/cmd/shll/doctor.go`, keeping each caller's handling of an unavailable trust list; adjust tests <!-- R2 R8 -->
- [x] T013 Uninstall verify-after-removal per R6(a) in `src/cmd/shll/uninstall.go`: re-probe targets after the single call, report retained kegs with the `brew uninstall --force` hint, exit 1, suppress the farewell when shll remains; tests in `uninstall_test.go` <!-- R6 --> <!-- rework: cycle 2 — the post-removal (and pre-removal) probe treats every brew read error as absence (brew.go:221 isInstalled); a failed inventory read reported 'hop: not installed', removed only shll, exited 0. Distinguish confirmed absence from unreadable inventory; STOP before removal when any target's state is unknown; tests for a roster formula and shll -->
- [x] T014 Uninstall hints and reinstall guidance per R6(b)(c) in `src/cmd/shll/uninstall.go`: print daemon/rc cleanup steps in the plan before `Proceed?`, post-removal manual rc cleanup path only, farewell points at `curl -fsSL https://hexokit.com/install | sh`; update the command `Long` help (`uninstall.go:98` area) and tests <!-- R6 --> <!-- rework: cycle 2 — daemon hint must be 'hexokit daemon stop' (hexokit rejects 'serve --stop', exit 2; fix uninstall_test.go expectations); rk-desktop guidance: Linux → run 'rk desktop uninstall' BEFORE suite removal (rk is removed with hexokit), macOS → quit the app and move HexoKit.app to the Trash; keep runtime skip note (uninstall.go:54), Long help (uninstall.go:86), README.md:63, docs/site/skill.md:23, embedded src/cmd/shll/skill/skill.md in sync -->
- [x] T015 [P] `scripts/install.sh` per R9 rework: capture `brew deps --direct` exit status before filtering; non-zero → stderr message and exit before installing/upgrading shll; empty successful list proceeds; `sh -n` passes; adjust installer smoke tests if they stub `brew deps` <!-- R9 --> <!-- rework: cycle 2 — add a shell regression test (scripts/test-install-rc.sh or a sibling run by .github/workflows/installer.yml) distinguishing a successful empty dependency list from a failed `brew deps` lookup, asserting the failure prevents both install and upgrade of shll -->
- [x] T016 [P] Fix the stale alias example comment at `src/cmd/shll/tools.go:173-176` (`shll install run-kit` no longer valid; alias still valid for `shll update`); final `cd src && go build ./... && go vet ./... && go test ./...` <!-- R5 -->

### Phase 6: Rework (cycle 3 — review findings)

- [x] T017 Replace the name-based per-formula version probe used by `shll uninstall` (pre-batch target selection AND post-removal verification; `src/cmd/shll/brew.go` ~:217, `src/cmd/shll/uninstall.go` ~:211/~:222) with ONE installed-inventory read that identifies the owning tap — `brew info --json=v2 --installed` decoded with encoding/json (match on `full_name`/`tap`, so `other/tap/shll` or a core `hop` never counts as `sahil87/tap/…`; an empty inventory with no toolkit tap is a clean "nothing installed", never an error). A genuine inventory read error stays fatal (stop before removal; post-removal → unverified, exit 1). Retained older kegs are still detected from the inventory's per-formula installed versions. Tests: empty inventory + no tap (dev binary) exits 0 nothing-to-do; only `other/tap/shll` installed → not proposed; read error → stop; retained keg → exit 1 <!-- R6 -->
- [x] T018 [P] `scripts/install.sh` `trust_shll`: whenever the tap already existed before this run (both the shll-absent reinstall path and the upgrade path), run `"$BREW" update --quiet` BEFORE dependency discovery, and run the subsequent `brew install`/`brew upgrade` of shll with `HOMEBREW_NO_AUTO_UPDATE=1` so it uses the same metadata the trust step read (a freshly cloned tap needs no refresh). Extend `scripts/test-install-trust.sh` with a previously-tapped-machine reinstall case asserting update-before-deps and the pinned install <!-- R9 -->
- [x] T019 [P] Extend `scripts/test-install-trust.sh`: a successful mixed-tap `brew deps` response (assert only `sahil87/tap/` deps trusted, in order) and legacy tool names interleaved with install flags (assert the ignored-names note appears once, flags reach `shll install` in order, `shll update` gets no args); final `cd src && go build ./... && go vet ./... && go test ./...`, `sh -n scripts/install.sh`, both installer test scripts <!-- R9 R10 -->

### Phase 7: Rework (manual, user-directed after exhaustion)

- [x] T020 Gate the shll self-path on tap ownership: `brewOwnsFormula` (`src/cmd/shll/brew.go`, shared `brewListFullNameArgs` receipt list, also used by `installedTapFormulae`) in `runUpdate` (`src/cmd/shll/update.go`) so a same-named formula from another tap is never treated as brew-managed shll (no sahil87/tap trust, dependency read, or self-upgrade); `install.sh` `brew_owns_shll` replaces the bare-name `brew list --versions` check for the upgrade branch; regressions `TestUpdate_ForeignTapShllIsNotSelfManaged` and the `foreign` case in `scripts/test-install-trust.sh` (both verified to fail on the old check). Test fakes derive the receipt list from their per-formula answers unless they set `modelsFullNames` <!-- R4 R9 -->
- [x] T021 Point the missing-tool skill gotcha at `shll install` (whole-roster `shll update` skips missing tools) and keep `shll update <tool>` for a tool predating `skill`, in `docs/site/skill.md` and the embedded `src/cmd/shll/skill/skill.md` (identical); drop the stray tracked `.status.yaml.4036230614` temp file <!-- R12 -->

- [x] T022 Replace receipt-list-only ownership with positive-evidence ownership (verified in containers on Homebrew 6.0.4 and 7.0.19): presence from the tri-state per-formula `brew list --formula --versions` probe (works for untrusted kegs; exit 1 = absent incl. an untapped tap), ownership from the full-name list only when it names a tap — `sahil87/tap/X` ours, `other/X` or a warning-free bare core name elsewhere, a bare name brew warns about (damaged receipt) indeterminate → uninstall error, not listed (6.0.x hides untrusted kegs) ours. `installedTapFormulae` (uninstall targets + verification, retained kegs via probe versions), `formulaInstalledElsewhere` (update self-path, read only when shll is selected), `shll_from_other_tap` in `install.sh`. Removed the info-JSON read and dead `readBrewInventory`; uninstall fake rewritten to model brew (name-matched probe, hidden/damaged/retained kegs); new tests for hidden untrusted kegs, damaged receipt, probe failures, 6.0.x retained keg, update omitted/damaged/unreadable/foreign, subset skip, bootstrap `untrusted` mode <!-- R4 R6 R9 -->
- [x] T023 Drop tap-ownership logic per user decision: `installedTapFormulae` (`src/cmd/shll/brew.go`) is the tri-state per-formula probe only (removed the full-name inventory, ownership classifier, `formulaInstalledElsewhere`, info-JSON read); `runUpdate` and `scripts/install.sh` return to main's name-based self-path check; removed ownership-only tests and the test fake's receipt-list synthesis; uninstall fake models the per-formula probe + retained kegs <!-- R4 R6 R9 -->
- [x] T024 Quote the empty `HOMEBREW_NO_AUTO_UPDATE=""` in `scripts/test-install-trust.sh` (ShellCheck SC1007 failed the installer workflow's lint step; verified clean with koalaman/shellcheck v0.10.0 using the workflow's exact command); `TestUninstall_BatchFailureExitsOne` now asserts a failed batch reports each still-installed tool on stderr and never suggests `--force`; flattened the retained-keg test's redundant blocks <!-- R6 R9 -->
- [x] T025 Pin shll's self-upgrade to the tap metadata whose dependencies were just trusted: `proc.Request.Env` + `proc.RunStreamedTailEnv` (`src/internal/proc/proc.go`, extra KEY=VALUE pairs on the inherited environment), `runStreamedChildEnv` + `brewNoAutoUpdateEnv` (`src/cmd/shll/brew.go`, `heartbeat.go`); `runUpdate` runs `brew upgrade sahil87/tap/shll` with `HOMEBREW_NO_AUTO_UPDATE=1` (only that child); `install.sh` pins its install/upgrade only when `trust_shll` actually refreshed and trusted (a brew without `brew trust` keeps normal auto-update, `brew_shll`); `shll standards` glossary names the shll-suite exception; tests `TestDefaultRunnerAppendsEnv`, `TestUpdate_SelfUpgradePinsTapMetadata` (verified failing without the pin), bootstrap `legacy` cases. The `printAliasNotices` dedupe nice-to-have is pre-existing on main and deliberately tested — left out of scope <!-- R3 R9 R12 -->
- [x] T026 Post-pass should-fixes: uninstall verification probes only the removed targets (`installedTapFormulae(ctx, formulas)`; pre-removal scan still covers `suiteFormulae()`); `brewTrustAvailable` captures both streams (`proc.RunCaptured`) so an older brew's usage text and "Unknown command" never leak; README dry-run wording; tests `TestUninstall_VerificationProbesOnlyRemovedTargets`, `TestBrewTrustAvailable_CapturesOlderBrewUsage` <!-- R2 R6 -->
## Execution Order

- T001 blocks T002
- T003, T004, T005 are independent of each other and of T001–T002
- T007 runs after T002–T005 (and again implicitly in T009)

## Acceptance

### Functional Completeness

- [x] A-001 R1: The dependency helper returns only `sahil87/tap/`-prefixed names from `brew info --json=v2 sahil87/tap/shll`, decoded via encoding/json, ok=false on any failure
- [x] A-002 R2: The trust helper writes `brew trust --formula` only for untrusted names (formula- and tap-level trust both honored) and trusts all when the trust list is unreadable
- [x] A-003 R3: `shll update` trusts shll + formula deps after `brew update --quiet` and before `brew upgrade sahil87/tap/shll`, list sourced from the formula, never `Roster`. The self-upgrade runs with `HOMEBREW_NO_AUTO_UPDATE=1` so it uses the metadata checked by the trust step.
- [x] A-004 R5: `shll install <anything>` exits 1 with the specified message and no brew call; bare install unchanged
- [x] A-005 R6: Bare `shll uninstall` performs exactly one `brew uninstall` with installed roster formulas in reverse-roster order and shll last when brew-installed
- [x] A-006 R7: `shll uninstall <anything>` exits 1 with the specified message and no brew call
- [x] A-007 R8: doctor suggests `run 'shll install'` for a missing brew-managed tool in human and JSON output
- [x] A-008 R9: `install.sh` trusts shll and every `sahil87/tap/` direct dep before installing/upgrading shll, refreshing the tap first in the upgrade branch
- [x] A-009 R10: `install.sh` forwards only flags to `shll install`, prints the ignored-names note once when names are given, and runs `exec shll update` with no args
- [x] A-010 R11: Constitution V amended (1.2.0, 2026-12-02) with the eval-safety, `not installed`, and update-skip invariants intact; context.md updated
- [x] A-011 R12: No user doc, help text, or embedded skill describes subset install/uninstall; standards embed in sync

### Behavioral Correctness

- [x] A-012 R3: A trust/read failure prints the single warning and the self-upgrade still runs; exit code unaffected by the trust step itself
- [x] A-013 R6: Dry-run uninstall preview shows the single argv and records no write

### Removal Verification

- [x] A-014 R5: No dead subset plumbing remains in install.go (no unused alias/subset branches)
- [x] A-015 R7: The per-tool uninstall loop and subset branches are gone from uninstall.go

### Scenario Coverage

- [x] A-016 R2: Tests cover steady-state (all trusted → zero trust writes)
- [x] A-017 R4: Tests cover dev-build skip, subset-excludes-shll skip, trust-unavailable skip, and dry-run preview rows.
- [x] A-018 R6: Tests cover dev-build uninstall (no shll formula in the argv)

### Edge Cases & Error Handling

- [x] A-019 R9: `install.sh` does not abort under `set -e` when the formula has no `sahil87/tap/` deps; `sh -n` passes
- [x] A-020 R1: A formula whose dependencies include non-tap formulas (gcc, glibc) is filtered to tap formulas only

### Code Quality

- [x] A-021 Pattern consistency: New helpers follow brew.go's documented-helper style and the update/install/uninstall test-seam patterns
- [x] A-022 No unnecessary duplication: trust writes reuse `brewTrustFormula`; trust reads reuse `brewTrustList`; uninstall argv stays single-sourced
- [x] A-023: All new subprocess calls route through `internal/proc` (Constitution I), argv slices only
- [x] A-024: Formula prefix and user-facing messages are named constants, not inline magic strings
- [x] A-025: brew JSON is decoded with encoding/json, never regex over brew output
- [x] A-026: `go build`, `go vet`, and `go test ./...` pass

### Security

- [x] A-027 R9: install.sh quotes `$BREW` and dependency names; no unquoted expansion or eval of brew output

### Rework cycle 1

- [x] A-028 R3: With an empty trust store, `shll update` trusts `sahil87/tap/shll` BEFORE running `brew info --json=v2 sahil87/tap/shll`, then trusts untrusted deps, then upgrades
- [x] A-029 R4: Dry-run previews the shll self-trust row when untrusted and notes when dependency discovery is unavailable; no writes
- [x] A-030 R6: After the single uninstall call, retained kegs are detected, reported with a `brew uninstall --force` hint, exit 1, and the farewell is suppressed when shll remains
- [x] A-031 R6: Daemon/rc cleanup hints appear in the plan before `Proceed?`; nothing after removal tells the user to run a removed binary; the farewell points at the one-liner
- [x] A-032 R9: A failing `brew deps --direct` aborts the bootstrap with a clear message before any shll install/upgrade; an empty successful list proceeds
- [x] A-033: The update tool count is computed once and shared by the preview and live paths
- [x] A-034: Trust membership (formula OR tap listed) is one shared predicate used by brew.go and doctor.go

### Rework cycle 3

- [x] A-035 **N/A**: superseded — tap-aware ownership was dropped by user decision (see Non-Goals); target selection and verification use the tri-state per-formula probe (A-040)
- [x] A-036 R9: On a machine where the tap already existed, the bootstrap refreshes before dependency discovery and installs/upgrades shll with auto-update disabled, so trust and install use the same formula metadata
- [x] A-037 R10: Installer regression tests cover mixed-tap dependency trust order and interleaved legacy names + flags

### Rework (manual)

- [x] A-038 **N/A**: superseded — foreign-tap namesakes are a Non-Goal by user decision; `shll update` and the bootstrap keep main's name-based self-path check
- [x] A-039 R12: The skill gotcha sends a missing tool to `shll install`; both skill copies are identical; no stray state-file copy is tracked

- [x] A-040 R6: Uninstall targets and post-removal verification come from the tri-state per-formula probe (exit 0 installed, exit 1 absent, anything else stops before removal / reports unverified); an untrusted keg is still targeted; a retained older keg is reported with exit 1
- [x] A-041 R4: `shll update`'s self-path detection is main's name-based probe (no extra ownership read); `install.sh` uses main's `brew list --versions` check for its upgrade branch
## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `src/internal/proc/proc.go:211` — Only tests still call the no-environment `RunStreamedTail` wrapper. The heartbeat path calls `RunStreamedTailEnv` for every streamed child.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Trust before install/upgrade is required; deps are not auto-trusted | Container-verified (brew-verification.md tests 1, 5) | S:95 R:80 A:95 D:95 |
| 2 | Certain | Split into two releases; formula-template `depends_on` + drift test deferred to a follow-up change | Test 5 proves "ship together" strands existing users; intake already required trust to precede depends_on | S:85 R:70 A:90 D:85 |
| 3 | Confident | Trust list read from `brew info --json=v2` of the updated formula, filtered to `sahil87/tap/` | Test 6 shows deps readable while untrusted; forward-compatible for future roster additions | S:80 R:75 A:80 D:75 |
| 4 | Confident | Trust only untrusted names (steady state silent) via brewTrustList; trust all if unreadable | Avoids 8 "Already trusted" lines per update; idempotent fallback | S:70 R:85 A:75 D:70 |
| 5 | Confident | Trust-step failure warns and continues; never changes exit code by itself | Brew's own refusal surfaces as the self-upgrade failure; mirrors the agent-skill refresh's best-effort pattern | S:65 R:85 A:70 D:65 |
| 6 | Confident | Bare uninstall now includes shll (single call); per-tool and `shll uninstall shll` rejected | brew refuses per-tool removal once shll depends on tools; single call verified (test 4b) | S:70 R:70 A:75 D:70 |
| 7 | Confident | install.sh ignores tool names with a note rather than failing | Public one-liner; old copy-pasted subset commands should still converge to the full suite | S:60 R:85 A:65 D:60 |
| 8 | Confident | install.sh runs `brew update --quiet` before reading deps in the upgrade branch | A stale tap clone would hide newly added deps; brew upgrade's own auto-update runs too late | S:70 R:85 A:75 D:70 |
| 9 | Confident | Constitution V amendment is MINOR (1.2.0) and lands in release 1 | Whole-suite install/uninstall is true after release 1; the formula-bundle sentence is added with release 2 | S:60 R:80 A:65 D:60 |
| 10 | Certain | Trust/dependency behavior verified on Homebrew 7.0.19 (brew-verification.md); listing behavior verified on both 6.0.4 and 7.0.19 in containers: the per-formula `brew list --formula --versions` probe sees untrusted kegs on both, exits 1 when absent or the tap is untapped; `brew list --full-name` omits untrusted kegs on 6.0.4 | Container-verified during manual rework | S:90 R:85 A:90 D:85 |
| 11 | Certain | Update the install standard in release 1 to allow toolkit dependency edges only from the shll suite formula | The old blanket prohibition conflicts with the approved bundle design. The standard requires trust support to ship before any formula edges are enabled | S:85 R:90 A:90 D:80 |
| 12 | Certain | Uninstall inventory = tri-state per-formula probe for shll + brew-managed Roster formulas (versions parsed from its output; newest keg planned); no full-name list, no info JSON | Works for untrusted kegs on 6.0.4 and 7.x; tap ownership dropped by user decision (Non-Goals) | S:90 R:85 A:90 D:85 |

12 assumptions (5 certain, 7 confident, 0 tentative).
