# Intake: Install prose — one command installs everything

**Change**: 261202-6xhb-install-prose-one-command
**Created**: 2026-12-02

## Origin

> Execute step X1 (Install prose: drop the product-first default and the then-run-shll-install step) of the plan at /Users/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-02-install-and-autostart-fixes.md. Read the whole plan first (Decisions and Rules bind you), then implement only the X1 Brief.

One-shot `/fab-new`. The source plan (hexokit `fab/plans/sahil/26-12-02-install-and-autostart-fixes.md`) is a cross-repo plan written 2026-12-02 from machine-setup pain on four Linux boxes. Its **X1 Brief** is, verbatim:

> - `scripts/install.sh` header: it no longer describes a product-first default on hexokit.com (after S1 the served script behaves like the raw one). Keep the subset examples.
> - `src/cmd/shll/install.go` help text, README and any docs that teach "bootstrap, then `shll install`": one command installs everything.
> - If `shll standards` requires the two-step wording, update the standard in the same change.

Binding plan decisions/rules relevant to X1 (not reopened here):

- **Decision — What the bare one-liner installs**: "The full shll roster (hexokit, rk-desktop, fab-kit, wt, idea, tu, hop) plus shell and agent setup. `sh -s -- hexokit` stays as the way to install less." Why: "Users miss the second `shll install` step."
- **Rule 6**: "Each step updates the memory and spec files it touches, in the same change. Docs that describe toolkit behavior are checked against `shll standards`."
- **Rule 7**: CLI-only and docs-only steps say `No recording: <reason>` in the PR.
- X1 has no dependency; X2 (Linux install preflight, also in `scripts/install.sh`) depends on X1 — so X1 must stay prose-only and not touch install.sh's logic.
- The companion step **S1** (hexokit-site) changes the hexokit.com composition so the bare served one-liner installs the full roster (either serve shll's script as-is, or keep an epilogue that defaults to everything). X1 documents the post-S1 behavior.

## Why

1. **Problem**: The one-liner served at hexokit.com today installs shll + HexoKit only (a "product-first" default appended by hexokit-site at deploy time), and every shll install doc teaches a second step — `shll install` — for the rest of the toolkit. On four real machine setups, people skipped that second step, so `wt` was missing and `rk riff` failed.
2. **Consequence if not fixed**: Once S1 ships, hexokit.com's bare one-liner installs everything, and shll's docs would then be wrong: they'd still claim the served script is product-first and still tell users to run a now-redundant `shll install`. Docs that disagree with behavior are worse than either alone, and the memory files would encode a contract that no longer holds.
3. **Why this approach**: The plan already decided the behavior (full roster by default, `sh -s -- hexokit` for less). shll owns the bootstrap script and the canonical install docs, so shll's prose has to say "one command installs everything" and stop describing hexokit-site's product-first composition. The raw script already converges the whole roster, so no code change is needed in shll — this is prose plus memory.

## What Changes

Prose-only. No change to `scripts/install.sh` logic (only its header comment), no Go behavior change. Standards do **not** need changing (verified below).

### 1. `scripts/install.sh` — header comment (lines 1–8)

Current:

```sh
#!/bin/sh
# HexoKit toolkit bootstrap — served at https://hexokit.com/install
# (shll.ai/install is a byte copy). hexokit.com appends a product-first
# default at deploy time: with no tool arguments it converges shll + HexoKit
# only; this raw script alone converges everything.
#
#   curl -fsSL https://hexokit.com/install | sh                # shll + HexoKit (raw script: everything)
#   curl -fsSL https://hexokit.com/install | sh -s -- hop wt   # converge a subset
```

Target (drop the product-first sentences; the bare line converges the whole toolkit; keep the subset example and add `hexokit` as the minimal-install example per the plan decision):

```sh
#!/bin/sh
# HexoKit toolkit bootstrap — served at https://hexokit.com/install
# (shll.ai/install is a byte copy). With no tool arguments it converges the
# whole toolkit; name tools to converge only those.
#
#   curl -fsSL https://hexokit.com/install | sh                  # the whole toolkit
#   curl -fsSL https://hexokit.com/install | sh -s -- hexokit    # minimal: shll + HexoKit
#   curl -fsSL https://hexokit.com/install | sh -s -- hop wt     # converge a subset
```

Everything below line 8 (the long rationale comment and all code) stays byte-identical — X2 edits this file next.

### 2. `README.md` § Install (lines 10–24)

Current block:

```sh
curl -fsSL https://hexokit.com/install | sh      # install shll + HexoKit (hexokit), then auto-wire shell + agent harnesses
shll install                                     # the rest of the toolkit: rk-desktop, fab-kit, wt, idea, tu, hop
exec $SHELL                                      # reload so the shell integration takes effect
```

Target: one install command plus the reload; the second `shll install` line is removed. The comment says it installs the whole toolkit (shll, hexokit, rk-desktop, fab-kit, wt, idea, tu, hop) and auto-wires shell + agent harnesses. The "Install a subset by naming tools after `sh -s --`" paragraph keeps `hop wt` and mentions `sh -s -- hexokit` once as the minimal install (shll + HexoKit only). The rest of § Install (preflight paragraph, exit-0 pitfall, auto-wiring paragraph, pointer to the install guide) stays. The `### shll install — bootstrap missing tools` command section stays — `shll install` is still a real verb (for filling gaps / subsets), it just isn't a required second step.

### 3. `docs/site/install.md` § Bootstrap via Homebrew (lines 10–22)

- Line 11 paragraph: remove "hexokit.com's copy is **product-first**: with no tool arguments it installs `shll` and HexoKit (`hexokit`) and prints the one command for the rest of the toolkit;". Replace with: with no tool arguments it installs the whole toolkit; name tools after `sh -s --` to pick exactly what you want (`sh -s -- hexokit` for just shll + HexoKit).
- Code block (lines 13–16): drop the `shll install   # the rest of the toolkit` line; the bare one-liner's comment becomes `# the whole toolkit`.
- Subset block: keep `hop wt`; optionally add a `hexokit` minimal line.
- **Keep** the § "The fix — bootstrap, then let `shll install` handle the rest" (lines ~179–186): that's the *manual* `brew trust … && brew install sahil87/tap/shll` path in tap-trust troubleshooting, where `shll install` genuinely is the second step. It is not the one-liner and is out of X1's scope.

### 4. `docs/site/workflows.md` § fresh machine (lines 8–14)

Current:

```sh
curl -fsSL https://hexokit.com/install | sh                              # bootstrap: trust + install shll, then HexoKit (hexokit)
shll install                                                             # the rest of the toolkit
shll setup shell                                                         # pure rc wiring — no trust flag
exec $SHELL                                                              # reload so the shell integration takes effect
```

Target: the one-liner (comment: bootstrap shll, then install + wire the whole toolkit) followed by `exec $SHELL`. Drop the `shll install` line and the `shll setup shell` line (the latter is already auto-run by `shll install` at the end of every bootstrap, so listing it is also a redundant manual step). The numbered step-by-step list below (steps 1–5: preflight, brew bootstrap, shll trust/install, `shll install` walk, `shll setup shell`) describes what the one-liner does internally — keep it, but make sure its wording frames steps 4–5 as things the script runs, not things the user types (adjust a lead-in sentence if needed).

### 5. `src/cmd/shll/install.go` help text

Checked: the `Long` text does not teach the two-step install or mention hexokit.com — no change needed. Re-verify at apply; if the `shll help-dump`/README help mirror references the two-step anywhere, fix it there.

### 6. Standards — verified, no change

`docs/site/standards/install-composition.md` names "the curl bootstrap or `shll install`" as install steps (line 31) and `shll install` as the composition point; nothing requires a two-step wording. No other standard prescribes it. `docs/site/standards/` and `src/cmd/shll/standards/` are mirrors (verified identical) — untouched. `docs/site/skill.md` / `src/cmd/shll/skill/skill.md` (mirrors) mention only the manual `brew trust … && brew install sahil87/tap/shll` bootstrap — out of scope, untouched.

### 7. Memory updates (Rule 6)

- `docs/memory/ci/install-bootstrap.md`:
  - Line 10 code block comment: `# shll + HexoKit (hexokit.com's product-first default; the raw script alone converges everything)` → `# the whole toolkit`; add the `sh -s -- hexokit` minimal line.
  - § "The hexokit.com raw-fetch URL contract" (line ~119): it currently says the site deploy appends a **product-first composition block** (no-args → `main hexokit`). Rewrite to state that the served script's no-args behavior matches the raw script (converges the whole roster); keep the raw-fetch path contract (fail-hard `curl -f`, path is load-bearing) intact. Do not assert hexokit-site implementation details X1 can't see (whether S1 kept an epilogue at all) — describe the behavioral contract, and point to hexokit-site's `docs/memory/build-deploy/install-endpoint.md` for the composition mechanics.
  - Add a Design Decisions entry (four-field shape): **Decision** the bare one-liner installs the full roster on hexokit.com too; product-first default dropped. **Why** users missed the second `shll install` step (four machine setups, wt missing, `rk riff` failing). **Rejected** keeping product-first + a louder "now run `shll install`" hint — the hint was already printed and still missed. *Introduced by* 6xhb.
- `docs/memory/cli/install.md` line 16: comment `# → shll + HexoKit only (hexokit.com appends its product-first default target at deploy time; …)` → `# → the whole roster (shll install; shll update)`. Add a `sh -s -- hexokit` minimal example if it fits the block.
- `docs/memory/cli/standards-conformance.md` line ~103 (Policy B row): replace "the product-first bootstrap block — `curl -fsSL https://hexokit.com/install | sh` installs shll + HexoKit, then `shll install` the rest" with "the one-command bootstrap block — `curl -fsSL https://hexokit.com/install | sh` installs the whole toolkit".
- Grep `docs/memory` and `docs/specs` once more at apply for "product-first", "the rest of the toolkit", "shll + HexoKit" and fix any stragglers that describe the bare one-liner.

### Out of scope (other plan steps)

- hexokit-site's composition (S1), hexokit's install docs / recover page (H1).
- `scripts/install.sh` logic — preflight, sudo check, apt tmux hint (X2).
- `ShellInit` roster entry (X3).

## Affected Memory

- `ci/install-bootstrap`: (modify) bare one-liner converges the whole toolkit on hexokit.com too; product-first composition removed from the URL-contract description; new Design Decision
- `cli/install`: (modify) the `curl | sh` upstream-entry example comment no longer says "shll + HexoKit only"
- `cli/standards-conformance`: (modify) Policy B row describes the one-command bootstrap block, not the product-first two-step

## Impact

- Files: `scripts/install.sh` (header comment only), `README.md`, `docs/site/install.md`, `docs/site/workflows.md`, plus the three memory files above.
- No Go code, no tests, no CLI surface change. `docs/site/` is rendered on hexokit.com, so the site picks up the new prose on its next deploy.
- Timing: if X1 merges before S1 deploys, hexokit.com briefly serves product-first while shll's docs say "whole toolkit". The plan accepts this (X1 has no dependency on S1).
- PR evidence: `No recording: documentation`.

## Open Questions

- None blocking. (Whether S1 keeps an epilogue or serves shll's script as-is doesn't change shll's prose — the memory describes the behavioral contract only.)

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Bare one-liner documented as installing the full roster; `sh -s -- hexokit` documented as the minimal option | Plan Decisions table, verbatim; not reopened | S:95 R:85 A:95 D:95 |
| 2 | Certain | `scripts/install.sh` changes are header-comment only; code untouched | X1 Brief scopes the header; X2 edits the logic next and depends on X1 | S:90 R:90 A:90 D:90 |
| 3 | Certain | No standards change needed | Read `docs/site/standards/` — install-composition names "curl bootstrap or `shll install`", nothing mandates two steps | S:85 R:85 A:90 D:90 |
| 4 | Certain | `install.go` help text needs no change | Its Long text never mentions the bootstrap or a second step; re-verify at apply | S:75 R:90 A:85 D:85 |
| 5 | Confident | Keep the manual-brew "bootstrap, then let `shll install` handle the rest" troubleshooting section and the skill bundle's manual bootstrap line | Those describe the manual `brew trust && brew install shll` path, where `shll install` is genuinely step two — not the one-liner | S:70 R:85 A:80 D:75 |
| 6 | Confident | Also drop `shll setup shell` from workflows.md's fresh-machine block | It's auto-run at the end of every bootstrap; leaving it keeps a redundant manual step in the "one command" story | S:60 R:90 A:80 D:70 |
| 7 | Confident | Memory describes the served script's behavioral contract (no-args = whole roster), not hexokit-site's composition mechanics | X1 can't see S1's implementation choice; pointing to hexokit-site's install-endpoint memory avoids encoding a guess | S:65 R:85 A:75 D:70 |
| 8 | Certain | Add a Design Decision to `ci/install-bootstrap` recording why product-first was dropped | Plan Rule 6 (memory in the same change) + the reversal is a decision worth keeping; rejected alternative from plan's Why column | S:70 R:90 A:80 D:80 |

8 assumptions (5 certain, 3 confident, 0 tentative, 0 unresolved).
