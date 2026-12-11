# Standard: install-composition

How the [HexoKit toolkit](https://hexokit.com/toolkit/) composes at install time. [`shll install`](https://hexokit.com/shll/install/) installs the whole roster and repairs missing tools. The shll formula is the designated Homebrew bundle for the brew-managed roster.

**Policy A** governs formula dependencies and runtime probes. **Policy B** centralizes install documentation on hexokit.com. They implement principles №7 (composition) and №8 (graceful degradation) of the [toolkit CLI principles](principles.md).

Policy A binds all toolkit tap formulas and binaries that invoke a sibling. Policy B binds the roster tool repos and the tap README. The shll README and hexokit.com provide the centralized install documentation.

## Formula dependencies (Policy A)

- **The shll suite formula may declare `depends_on` on brew-managed roster formulas.** Ship support for trusting the formula's tap dependencies before enabling the dependency edges.
- **Roster tool formulas MUST remain independent of other toolkit formulas, including shll.** HexoKit calls shll at runtime, so requiring shll from the HexoKit formula would create a cycle once shll depends on HexoKit.

**Precedent.** `fab-kit` and `hop` previously declared `depends_on` on `wt`/`idea`; those edges are removed, and the `all` meta-formula is retired in favor of `shll install`.

## Probe siblings at runtime, degrade gracefully (Policy A, binary half)

A tool MAY invoke a sibling at runtime. The same checks apply when Homebrew installed the whole suite:

- **MUST probe before invoking**: `command -v <tool>` in shell and skill code, `exec.LookPath` in Go. Never assume a sibling is installed.
- **MUST degrade gracefully when the sibling is missing**: skip the sibling-dependent behavior and emit an actionable install hint — never crash. Example message, verbatim:

```
wt is not installed. Install it: brew install sahil87/tap/wt
```

**Failure mode.** An unprobed sibling call turns one tool's absence into another tool's crash — the whole toolkit becomes only as reliable as its least-installed member (№8's exact failure mode, at the inter-tool seam).

## Install documentation is centralized (Policy B)

- **Per-tool READMEs and the tap README MUST NOT carry per-formula `brew install` instructions.** They link to [https://hexokit.com](https://hexokit.com) for install steps — the curl bootstrap or `shll install`.

## Install runs the machine wiring in-process (the shll half)

`shll install` does not stop at brew: it ends by running the machine setup **in-process** (Go function calls into the same internals the CLI faces wrap — no subprocesses) at the end of every non-`--dry-run` install:

1. **The shell half** — the `eval "$(shll shell-init <shell>)"` block is appended to the rc file (sentinel-managed, idempotent).
2. **The agent half** — the `shll-toolkit` Agent Skill is placed at the harnesses' global skill paths, and HexoKit's dashboard-hook wiring is delegated to `hexokit agent teardown --yes` (when the installed hexokit has it) followed by `hexokit agent setup --yes` (`--yes` forwarded so nothing can prompt on an unattended `curl | sh` bootstrap).

Both steps are **best-effort**: a failure warns on stderr and prints the step's manual nudge, and never changes the install's exit code — a setup failure must not fail an install. Opt-outs: `--no-shell-setup` (dotfile-manager users) and `--no-agent-setup`.

**`shll setup` is the consolidated, re-runnable entry point** — the recovery path when a shell or an agent harness is added later, without re-running a brew-touching install. Bare `shll setup` runs both halves (both always run; the exit code is the worst of the two — unlike install's warn-and-continue), and `shll setup shell [shell]` / `shll setup agent` run one half each with the halves' full flag surfaces. All three are thin faces over the same internals `shll install` calls in-process. The pre-consolidation spellings `shll shell-setup` (alias `shll shell-install`) and `shll agent-setup` remain registered — hidden and silent — for one release cycle, because an older binary's end-of-`shll update` agent-skill refresh executes `shll agent-setup --yes` against the freshly upgraded binary across the release boundary.

This half documents shll's own behavior as the manager; it imposes no obligation on the six roster tools.

## Verifying conformance

Before shipping a change that touches your tap formula, a sibling invocation, or a README install section:

- Any dependencies between toolkit formulas originate in the shll suite formula.
- Every runtime sibling invocation sits behind a probe (`command -v` in shell/skill code, `exec.LookPath` in Go).
- Every missing-sibling path skips with an actionable install hint (`<tool> is not installed. Install it: brew install sahil87/tap/<tool>`), never a crash.
- The README's install section (and, for the tap, the tap README) links to https://hexokit.com instead of carrying per-formula `brew install` lines.
