---
type: memory
description: "Canonical toolkit standards and their layout. Covers the statelessness carve-out for telemetry, skill placement, help-dump aliases, producer CLI contracts, config-home, installation, PR evidence, and the HexoKit docs site."
---
# cli/standards-content

**Domain**: cli

The toolkit-wide standards *documents* — the canonical `docs/site/standards/*.md` pages the shll repo hosts, and which `shll standards` embeds and serves. This file covers the **content and structure** of those documents: the `docs/site/standards/` directory restructure (i70w), the `skill` standard's contract, the three producer-surface standards (`update`, `version`, `shell-init`), the `install-composition` standard, the `config-home` standard, and the `pr-evidence` standard. The **command** that reads them — its roster, embed mechanism, drift guard, and output shapes — is [cli/standards](/cli/standards.md).

> Placement note: these are toolkit-wide documents, not shll-CLI behavior, but the shll repo is where their canonical source lives and where the reader command consumes them, so the memory lives beside [cli/standards](/cli/standards.md) rather than in a separate single-file domain.

## The `docs/site/standards/` restructure

The ten producer-facing standards pages live in the `docs/site/standards/` subdirectory (i70w established the layout):

```
docs/site/
├── install.md          # shll's OWN tool docs — stay flat
├── workflows.md        # shll's OWN tool docs — stay flat
└── standards/          # toolkit-wide standards — genre boundary made structural
    ├── principles.md
    ├── help-dump.md
    ├── readme-extraction.md
    ├── skill.md
    ├── update.md               # producer-surface standard (y367)
    ├── version.md              # producer-surface standard (y367)
    ├── shell-init.md           # producer-surface standard (y367)
    ├── install-composition.md  # install-time composition standard (w6ay)
    ├── config-home.md          # config location + override-cascade standard (km8t)
    └── pr-evidence.md          # PR Before/After evidence standard (4y1h)
```

### Why the subdirectory

**Decision**: toolkit-wide standards live under `docs/site/standards/`; shll's own tool docs (`install.md`, `workflows.md`) stay flat.

**Why** (three reasons):

1. **Genre separation.** A flat `docs/site/` would mix shll's *own* tool docs with *toolkit-wide* standards — a browser (human or agent) could not tell that `help-dump.md` is a 7-repo standard rather than a shll feature doc. The subdirectory makes the genre boundary structural.
2. **URL mirrors the command.** hexokit.com renders nested `docs/site` trees, so the pages land at `hexokit.com/shll/standards/<name>` — mirroring `shll standards <name>` exactly. The web URL and the CLI invocation become the same name.
3. **Resolves a filename collision.** Each tool's own `skill` bundle lives at `docs/site/skill.md` in that tool's repo (see the [skill standard](#the-skill-standard) below) — including shll's own (served by `shll skill shll`, agst) — which would collide with the `skill` standard *document* in a flat layout. The two coexist as `docs/site/skill.md` (shll's bundle) and `docs/site/standards/skill.md` (the standard). See [cli/skill](/cli/skill.md).

**Rejected**: keeping the standards flat and disambiguating by filename prefix (`principle-*`, `subcommand-*`/`repo-*`, `contract-*`). Filenames should be the artifact name; taxonomy is expressed via **location** (the `standards/` dir) + **list metadata** (the `scope` column — see [cli/standards §the scope field](/cli/standards.md#the-scope-field)), not baked into the filename.

*Introduced by*: `260717-i70w-standards-dir-skill-contract`.

### docs/site closure

Intra-family relative links (principles ↔ help-dump ↔ readme-extraction ↔ skill ↔ update ↔ version ↔ shell-init ↔ install-composition ↔ config-home ↔ pr-evidence) all resolve inside `docs/site/standards/` with no `..` escape (readme-extraction standard, closure rule 1) — the ten files share one directory. The three producer-surface pages cross-link each other (`version` ↔ `update` on the one-string binary/formula identity; `shell-init` → `principles` for the exit-2 usage convention) and back to `principles.md`, all same-directory; `install-composition` links to `principles.md` and to `update.md` (whose shll-out-of-producer-scope carve-out it mirrors), same-directory; `config-home` links to `principles.md` and to `update.md` (the one-string tool-name identity its directory-naming rule reuses), same-directory; `pr-evidence` links only to `principles.md` plus in-page anchors. Links leaving the published set are absolute `https://…` URLs; there are no images. `principles.md` carries a "The contracts" section and same-directory companion links to all nine companion standards; its "Consuming these standards" URLs point at `/shll/standards/…`.

## The principles standard

Principle 6 sets the statelessness rule. Its shll enforcement clause reserves one carve-out for the install ID, opt-out, recorded uses, and send markers. Other command behavior derives its inputs at invocation time. This matches Constitution 1.5.0, Principle II. See [telemetry files](/telemetry/sender.md#config-state-and-locking).

## The `help-dump` standard defines the optional `aliases` field

`docs/site/standards/help-dump.md`'s **Output shape** documents an optional `aliases` node field: producers SHOULD emit it when the framework exposes alias metadata (e.g. Cobra `cmd.Aliases`) and MUST omit the key entirely — never `[]` or `null` — for a command with no aliases; consumers MUST treat an alias-form invocation (the `path` with its `name` replaced by any listed alias) as a valid command. The Node example carries an `"aliases": ["mk"]` line with an `omitted when none` comment, and a normative sentence beside it cross-links [Schema evolution](https://hexokit.com/shll/standards/help-dump#schema-evolution).

`aliases` is the **first field defined under the standard's § Schema evolution clause** — its rule that new fields MUST be optional so each tool adopts on its own release cadence (no seven-repo flag-day, no `schema_version` bump, older captures keep validating). shll implements the field on its `shell-setup` command's `shell-install` alias — but that command is `Hidden`, so the filter prunes it from shll's own dump and the emitted field is pinned by the synthetic-tree contract test (see [cli/help-dump-contract](/cli/help-dump-contract.md)); the other six tools adopt on their own cadence.

*Introduced by*: `260718-whd7-help-dump-emit-aliases`.

## The `skill` standard

`docs/site/standards/skill.md` (i70w) is the fourth producer-facing standard: the **agent skill-bundle contract** for every toolkit CLI. It specifies that each tool exposes a `<tool> skill` subcommand printing a stable, one-page markdown **skill bundle** for the agent *using* the tool — embedded in the binary, versioned with it, byte-identical to that tool repo's canonical `docs/site/skill.md`. It mirrors the [help-dump standard](https://hexokit.com/shll/standards/help-dump)'s register/structure (single `#` H1, invocation contract, rules with teeth, verification section) and implements toolkit principles №3 + №10 at **scope `binary+repo`**.

### The gap it fills

Nothing today serves an agent *operating* an installed tool from any repo, offline:

- **`-h` / help-dump** is flag reference — command shape, not when-to-reach-for-which or how the tool composes.
- **README / `docs/site`** needs the repo checked out or a network round-trip to hexokit.com.
- **`fab/project` context** is repo-*development*-scoped — it orients a contributor, not a caller.

A `<tool> skill` bundle is offline (embedded), present on every machine with the tool, and **version-locked by construction**: the prose ships inside the same binary as the flags it describes, so it can never document a capability the installed binary lacks.

### The contract (rules with teeth)

- **Command name exactly `skill`.** Prints raw markdown to stdout, byte-identical to the repo's canonical `docs/site/skill.md`; stderr empty; exit 0; no rendering, pager, or added framing.
- **Static-only bundle.** The bytes are identical on every invocation, on every machine, for a given release — no timestamps, no environment lookups, no session state. This is the load the standard draws vs. its precedent (below).
- **≤200-line core / ≤250-line topic hard budgets** (principle №9). Agents pull a core bundle into a paying context at use time via `shll skill <tool>` (see [Landed design](#landed-design-shll-setup-agent-skills-placement-not-context-aggregation)), and the bare `shll skill` glossary lists one line per installed tool — so a bloated bundle taxes every conversation that pulls it. Over budget means it is trying to be a README (or depth that belongs in topic pages, each capped at ≤250 lines).
- **Genre discipline.** A usage briefing — when-to-use, capabilities map, composition patterns, output/exit-code contracts, gotchas. NOT a second README, NOT flag reference (defer to `-h` and the tool's hexokit.com commands page).
- **Sync + drift-guard embed.** Content is embedded at build via committed copies + a sync script + a drift-guard test — the exact mechanism `shll standards` established (see [cli/standards §the build-time embed mechanism](/cli/standards.md#the-build-time-embed-mechanism)); each adopting repo reuses it.
- **Mechanically enforced, not checklist-only.** The line budgets (≤200 lines for the core bundle and ≤250 lines for every topic page except a named operating-manual exemption, e.g. hexokit `operator`) and the reserved `skill topics` contract are pinned in each adopting repo by a test that fails on violation — extending the drift-guard test or adding a small conformance test both conform; the outcome (a failing test) is mandated, the mechanism is the repo's choice. (q8i5)
- **Renders on the site for free** at `/<tool>/skill` (part of the pulled `docs/site/**` tree).

### Precedent: `run-kit context` (and the static/dynamic line)

The toolkit's prior art is `run-kit context` (a.k.a. `rk context`) — roughly 102 lines of agent-optimized markdown a harness loads to learn what run-kit can do. It proves the shape works. The `skill` genre draws one explicit line on it: `run-kit context` mixes **static** capability prose with a small **dynamic** Environment header (current session, pane, server URL) computed at invocation, whereas a `skill` bundle is **static-only**. Dynamic, environment-derived state stays in separate commands like `run-kit context`; a `skill` bundle never varies with where or when it runs.

### Topic-page discoverability (two mandates)

A large-scope tool splits depth into **topic pages** (`<tool> skill <topic>`, canonical at `docs/site/skill/<topic>.md`, each ≤250 lines, except a single named operating-manual exemption such as hexokit `operator`). Their discoverability is served on four surfaces:

- **Core-bundle topic index** — one line per topic naming what it covers and the command that serves it.
- **Help-text enumeration (MUST)** — a tool shipping ≥1 topic page names its topics in the `skill` subcommand's help text (e.g. a `Topics: code, display, mux, tutorial` line — the names are the mandate, the format illustrative). Static by construction (topics are embedded at build time); a core-bundle-only tool's help is unaffected. This covers the surface a caller consults *before* paying the core bundle's context cost.
- **Reserved topic `topics` (binds every adopting tool)** — `<tool> skill topics` prints the content-topic names, one per line, raw stdout, stderr empty, exit 0; a topic-less tool prints **empty stdout + exit 0**. The name is reserved in every tool's topic namespace (no content topic may be named `topics`); ordering is tool-chosen; the reserved name is a machine affordance not listed in the `Topics:` help line or the topic index (those enumerate content topics only), and it is not itself a topic page (no canonical file, no budget).
- **Unknown-topic error** — non-zero exit with the valid topics on stderr, never silent empty stdout.

#### Reserved positional `topics` topic, not a `--list` flag
**Decision**: The machine-readable enumeration is the reserved positional topic `<tool> skill topics`, mandated for all adopting tools.
**Why**: The shll composer (`shll skill <tool> <topic>`) forwards two positional args verbatim, so `shll skill <tool> topics` composes with zero composer changes; empty-output-exit-0 for topic-less tools keeps "what topics do you have?" uniformly scriptable.
**Rejected**: A `--list` flag (intercepted by the composer's own cobra flag parsing — would need `DisableFlagParsing`/whitelisting in shll); topic names in shll's hardcoded roster (version skew — a tool's topics change on its own release cadence); annotating the bare `shll skill` glossary with per-tool topics (a subprocess per installed tool at glossary time, breaking the glossary's PATH-probe-only cost contract).
*Introduced by*: `260902-cxhe-skill-topic-discoverability`.

### Deliberately not absorbed (agentskills.io)

**Decision**: The standard carries a "Deliberately not absorbed" section recording that it and the [agentskills.io Agent Skills specification](https://agentskills.io/specification) are complementary, not converging — the open spec governs the *placed* harness-side `SKILL.md` format (which the bootstrap skill conforms to, above), while bundles stay binary-embedded, version-locked stdout payloads. Four open-spec features are recorded as not absorbed for bundles: the ~500-line budget (ours is tighter at ≤200 lines for core bundles and ≤250 lines for topic pages because bundles are pulled per-conversation), frontmatter on bundles (no loader reads a stdout payload), the experimental `allowed-tools` field, and the `scripts/`/`references/`/`assets/` folder conventions (the binary is the "script").

**Why**: Version-locking is the answer to the staleness problem placed files have; recording the rejections stops future audits from re-proposing convergence.

**Rejected**: Converging the bundle format onto the open spec (frontmatter'd bundles, their budget, their folder layout).

*Introduced by*: `260905-q8i5-absorb-agentskills-skill-standard`.

### The `skill`-not-`agent` name decision

**Decision**: the subcommand is `skill`, deliberately not `agent`.

**Why**: `agent` was rejected — it collides with `fab agent` (which launches an agent *session*), reads as an imperative ("run an agent") rather than "the tool's skill bundle", and run-kit's `agent-*` family already means harness wiring. `skill` is collision-free across all seven command trees and is the [anc.dev](https://anc.dev) P8 vocabulary (SKILL.md skill bundles) that agents already recognize.

*Introduced by*: `260717-i70w-standards-dir-skill-contract`.

### Adoption is phased

Rollout is per-repo, like help-dump's. A tool without a `skill` subcommand is not yet in violation — principle №10 is a SHOULD, and the bundle is its most forward-leaning obligation.

> **shll ships `skill`** — the `shll skill` composer AND shll's own `docs/site/skill.md` bundle (served by `shll skill shll`) (agst). The **six other tools' `<tool> skill` bundles remain the per-repo waves' work.** (The `shll standards` roster's `skill` entry is the *reader-side* row for the standard document; `shll skill` is the *producer-side* command.) See [cli/skill](/cli/skill.md) and [cli/standards-conformance §the skill standard](/cli/standards-conformance.md#the-skill-standard-adopted).

### Landed design: `shll setup agent` (skills placement, not context aggregation)

*(Recorded here because it is why bundles must stay small and static; the standard document's own `` ## Landed design: `shll setup agent` `` section describes the skills-placement design + the runtime two-step.)*

`shll setup agent` + `shll skill` realize the design (agst). Two load-bearing clarifications:

- **The mechanism is skills PLACEMENT, not context aggregation.** `shll setup agent` places ONE thin bootstrap Agent Skill (`shll-toolkit`) that *points at* a runtime **two-step** (`shll skill` glossary → `shll skill <tool>` bundle on demand); the aggregation/glossary role belongs to the separate `shll skill` composer. **Rejected**: aggregating every installed tool's `<tool> skill` output into the agent's context, and placing per-tool bundles as skill files (they go stale between updates and multiply listing lines) — the thin bootstrap + runtime two-step keeps bundles version-locked by construction. See [cli/setup](/cli/setup.md) and [cli/skill](/cli/skill.md).
- **The line budgets (≤200 core / ≤250 topic) and static-only rule hold.** Bundles are fetched on demand by the two-step into a paying context, so a bloated bundle is paid repeatedly. The bare `shll skill` glossary is deliberately one line per tool, never a dump of all bundles, precisely so N bundles are never concatenated at once (toolkit principle №9).
- **hexokit hook delegation:** `shll setup agent` delegates HexoKit's dashboard hooks to `hexokit agent setup` (Constitution III/IV). The coordinated HexoKit slim (removing its own context-injection stanza, moving that guidance into `hexokit skill`) is external run-kit-repo work.
- **The placed bootstrap skill conforms to agentskills.io, test-enforced.** The standard's Landed-design section requires the placed skill (the one artifact this design writes into harness skills directories) to satisfy the open Agent Skills spec: valid YAML frontmatter with portable `name` + `description`; name 1–64 chars matching `^[a-z0-9]+(-[a-z0-9]+)*$` and equal to the directory name; description ≤1024 chars, strictly. Its "Verifying conformance" checklist names `skills-ref validate` (github.com/agentskills/agentskills) as the reference method, with equivalent in-repo tests acceptable where the validator is not practically installable in CI. (q8i5)
- **Description-writing rules are codified in the standard.** A § Description-writing rules subsection states the activation contract for the roster-driven description: tool names front-loaded (legacy aliases included), task-shaped trigger phrases per tool (not just nouns), what + when structure, the ≤1024 cap, and the triggers-vs-operations split — activation vocabulary in the description, operational/recipe prose in the skill body, which is read at activation. (q8i5)

*Introduced by*: `260718-agst-agent-setup-skill-commands`; the standard document's § reflects it (fw9d).

### Placement directories (the two-tier rule)

The standard's **§ Placement directories** codifies where toolkit skills are deployed as a RULE binding every placement surface, not a snapshot folder list — two tiers:

- **Unconditional tier** — the portable [agentskills.io](https://agentskills.io/specification) open-standard directory (`.agents/skills/`): ALWAYS deployed, guaranteed present, the canonical harness-neutral read channel.
- **Gated tier** — brand-specific surfaces, each deployed ONLY when its brand CLI is on PATH: `.claude/skills/` gates on `claude`, `.opencode/commands/` gates on `opencode`. An absent brand CLI is a silent skip (never an error, never an empty brand tree); the gate suppresses new writes only and never deletes an existing placement.

The rule binds BOTH deployment scopes: **repo-level** (fab-kit's `fab sync` — `.agents` always, `.claude` on `claude`, `.opencode/commands` on `opencode`) and **global/machine-level** (`shll setup agent` — `~/.agents/skills/` unconditional, `~/.claude/skills/` when `claude` is on PATH). The recorded rationale: de-branded internals (Claude Code does NOT read `.agents/skills/` — verified against Claude Code's docs and a live probe — which is the only reason the gated `.claude` channel exists at all); gate fit ("if you run Claude Code, `claude` is on PATH" — a pure PATH probe, no subprocess); taxonomy purity; fab-kit's **one-target-per-skill-set invariant** (per-brand copies for CLIs that already read `.agents/skills/` produced duplicate-skill conflict warnings — a skill set deploys to exactly ONE directory a given client reads); and the retirement stepping stone (a brand client adopting the open standard retires its gated directory by removing one tier entry). The standard's § Landed design and § placed-skill-conformance passages state the same gated contract for the global pair (`~/.agents/skills/` always; `~/.claude/skills/` when `claude` is on PATH). shll's own conformance instance of the rule is [cli/setup §the placement set](/cli/setup.md#the-placement-set-two-candidate-paths-cover-four-harnesses-the-claude-write-is-gated).

*Introduced by*: 260908-hb0j-skill-placement-tiers-gate-claude.

## The three producer-surface standards (`update`, `version`, `shell-init`)

`update.md`, `version.md`, and `shell-init.md` are the producer-facing standards for the three per-tool surfaces `shll` composes by shelling out (Constitution III/IV). Each **codifies shll's already-implemented probe behavior as the written contract** — the standards did not redesign anything; shll's probes, timeouts, and regexes are byte-unchanged (y367). Each page follows the house register: single `#` H1 `Standard: <name>`, an implements-principle line, "rules with teeth", and a "Verifying conformance" checklist. They document *what a tool author must uphold*; the shll-side consumer machinery (probe-first ordering, roster order, digest rendering, the composer's concatenation) stays in [cli/update](/cli/update.md), [cli/version](/cli/version.md), and [cli/shell-init](/cli/shell-init.md), not in the standards.

### `update` — the in-place upgrade contract (scope `binary`)

Binds the **six roster tools** (`wt`, `idea`, `tu`, `hexokit`, `hop`, `fab-kit`); `shll` is explicitly **out of producer scope** — inside its own delegation loop shll self-upgrades via a direct `brew upgrade sahil87/tap/shll`, so it is the *consumer* here, not an `update`-subcommand producer. Implements principle №7 (compose, don't reinvent); its brew-handling clause serves principle №6 (stateless → retry-safe) and its prompt-free clause tightens principle №1 (non-interactive by default) for this one subcommand — so the `update` row of principles.md's contract table reads №7, №6, №1. The obligations:

- **MUST expose an `update` subcommand** that upgrades the tool in place and runs its own post-upgrade side effects (e.g. hexokit's daemon restart) — the reason `shll update` delegates instead of running `brew upgrade` itself.
- **MUST be prompt-free unconditionally** — no interactive prompt in *any* environment, **TTY included**: no confirmation question, no pager, no "press enter to continue", and none surfacing from a wrapped subprocess (a wrapped `brew` call is invoked non-interactively). The clause is deliberately stricter than №1, whose reconciliation blesses `Proceed? [y/N]` on a TTY — `shll update` delegates with **inherited stdio** in the user's own terminal, so stdin typically *is* a TTY mid-compose and a №1-conformant prompt stalls the delegation loop at tool *k* of 6. There is nothing to confirm: an in-place upgrade is not a destructive write in the №5 sense — invoking `update` *is* the consent, and a tool that wants a guard offers `--dry-run`, never a prompt. The clause's **Failure mode** paragraph names the two breakages precisely: on a real TTY with nobody watching (an agent driving `shll update` in a tmux/HexoKit pane) the prompt hangs invisibly until the harness times out; when stdin is *not* a TTY the tool refuses fast exactly as №1 requires, and because the delegated argv is fixed (`<tool> update [--skip-brew-update]` — no way to thread `--yes`) the compose hard-fails with no recourse for the caller. A matching `Verifying conformance` bullet requires that no code path reads stdin for a confirmation, in any environment.
- **MUST advertise `--skip-brew-update` as a literal substring** in `<tool> update --help` and honor it (skip the tool's internal `brew update`). Discovery is a substring presence check (`strings.Contains`), never a regex — the flag string is a frozen textual contract, exactly like the help-dump JSON shape.
- **Exit `0` on success including already-up-to-date**; non-zero only on genuine failure. shll's summary tail reads this exit code for pass/fail; the post-upgrade digest is driven separately off the brew-read version transition, not off the exit code.
- **Brew-handling safety** — MUST NOT `SIGKILL` a package-manager subprocess mid-transaction; MUST NOT impose a short hard timeout on `brew upgrade` (brew can legitimately block for minutes on the network); any bound SHOULD be generous and terminate via `SIGTERM` + grace, never `SIGKILL`. The clause cites the concrete failure it exists to prevent: a stalled `api.github.com` call inside `brew upgrade` (Homebrew 6 makes an un-timed GitHub API call per tap-formula upgrade) exceeded a wrapper's 120-second hard kill, landing `SIGKILL` mid-swap between `unlink` and `link` and corrupting the keg (observed 2026-07-19). The page also points at `HOMEBREW_NO_GITHUB_API=1` as the sidestep.
- **SHOULD self-update via brew only when brew-installed** — detected via `os.Executable()` symlink resolution containing `/Cellar/` (the hop/fab-kit convention); a non-brew install degrades with a clear message rather than erroring.

### `version` — the `--version` shape (scope `binary`)

Binds **all seven binaries** — the six roster tools **plus shll itself** (shll is a producer here too: `shll version` prints its own ldflags-injected row through the same first-line parse). Implements principle №4 (fail fast); its stdout discipline serves principle №2. The obligations: `--version` MUST exit `0` and write to stdout; MUST respond **within 2 seconds** (consumers run it under `versionTimeout`), which implies no network I/O on the version path; the version token MUST appear on the **first non-empty line**, matching `versionTokenRE` (`v?\d+(\.\d+)*([.-][\w.+-]+)?`) or the `<word> version <rest>` prefix (`versionPrefixRE`) — the parser never scans past line 1, so a banner-first layout is non-conformant (shll falls back to the trimmed first line verbatim, printing the banner where the version belongs); RECOMMENDED canonical shape `<tool> version vX.Y.Z`; and the **binary name on PATH MUST equal the tool name** (the version probe doubles as shll's install-mechanism-agnostic install probe — a differently-named binary reads as "not installed"). The page names the one sanctioned exception: a rename in flight, where shll retries under each legacy binary name in turn (the `rk` → `run-kit` → `hexokit` precedent).

### `shell-init` — eval-safe shell-integration output (scope `binary`)

Binds the tools that expose shell integration — today `hexokit`, `wt`, `tu`, `hop`; `shll shell-init` is the **consumer/composer that conforms by construction** (it drops any tool that exits non-zero and re-emits the rest). Implements principle №2 (stdout is data) in its strictest form — "data" means eval-safe shell source; its usage-error handling serves principle №4. The obligations: `<tool> shell-init <shell>` for `zsh`/`bash` MUST emit eval-safe shell source on stdout (ONLY shell source — no prompts, colors, banners, warnings) and exit `0`; diagnostics go to stderr only; on any failure the tool MUST exit non-zero, because the composer drops a tool's stdout **only when the exit code signals failure** — printing junk to stdout while exiting `0` sails straight into `eval "$(shll shell-init …)"` on every machine (the single most damaging failure mode, precisely because the exit-code gate cannot catch it); and an unsupported/missing shell argument MUST exit non-zero (convention: **exit 2** for usage errors) with a usage message on stderr and an empty stdout.

### Design Decisions

#### Fold naming/release alignment into `update.md`, not a fourth standard
**Decision**: The one-name-four-places identity (GitHub repo == roster/tool name == tap formula leaf == binary on PATH), the `v{semver}` release-tag rule, and the `formula_renames.json` rename obligation live as a section of `update.md`.
**Why**: The update path is where a tool's brew/formula identity is load-bearing (`shll update` composes `brew upgrade sahil87/tap/<formula>` and the digest consumes `v{semver}` tags), so the alignment rules bite exactly there; the intake recommended folding "into whichever comes first"; cheap to relocate to a standalone standard later.
**Rejected**: Minting a fourth `naming`/`release` standard now — premature; adds a roster entry and a page for rules that only bite on the update/brew path.
*Introduced by*: `260719-y367-update-version-shell-init-standards`.

#### Scope `binary` for all three producer-surface standards
**Decision**: `update`, `version`, and `shell-init` each carry `Scope: "binary"` in the roster.
**Why**: Their obligations are satisfied by the compiled tool at runtime (the `update` / `--version` / `shell-init` subcommand behavior), exactly like help-dump's `binary` scope — not by repo file structure.
**Rejected**: `binary+repo` (nothing in these three lives canonically as a repo file the way the `skill` bundle does); a new scope value (the four-value `foundation`/`binary`/`repo`/`binary+repo` vocabulary already fits, and `TestStandardsRosterIntegrity` pins that set).
*Introduced by*: `260719-y367-update-version-shell-init-standards`.

#### Standards codify shll's existing probe behavior verbatim
**Decision**: The three pages restate shll's implemented probe/timeout/regex behavior as the producer contract; no shll behavior changed.
**Why**: These per-tool surfaces were load-bearing frozen contracts existing nowhere as written obligations (only as shll-side implementation plus graceful degradation) — a tool author who reworded a help line or added a `--version` banner silently degraded shll with nothing telling them a contract was broken. Standard-from-implementation avoids coupling a contract change with its own rollout.
**Rejected**: Redesigning the probes alongside standardizing them (would couple two risks and force a shll behavior change in a docs change); moving the shll-side consumer machinery into the standards (they are producer-facing — consumer machinery stays in `docs/memory/cli/`).
*Introduced by*: `260719-y367-update-version-shell-init-standards`.

#### The unconditional prompt-free rule lives on `update.md`, not in principle №1
**Decision**: `update`'s prompt-free obligation is a section of `update.md` that tightens №1 for that one subcommand. №1's own clause text carries no part of the rule; `principles.md` names it only in the contract-table `update` row (Implements: №7, №6, №1) and the companion page summary.
**Why**: №1 protects the headless/agent case and deliberately blesses a TTY-gated `Proceed? [y/N]`, with `shll uninstall` as its reference implementation — right for genuinely destructive commands, wrong for a composed one. Because `shll update` delegates with inherited stdio, a fully №1-conformant `update` stalls the delegation loop while passing every written rule *and* the standard's own conformance checklist, so the loophole closes on the surface where composition makes any prompt unacceptable rather than toolkit-wide. A surface-specific page is where such a tightening belongs — the same shape as this page's brew-handling clause refining №6.
**Rejected**: Tightening №1 toolkit-wide (invalidates the `shll uninstall` reference pattern for commands that genuinely are destructive writes); threading a `--yes`/`--non-interactive` flag through `shll update`'s delegated argv (papers over prompts rather than banning them, and turns a fixed argv into another per-tool capability probe).
*Introduced by*: `260812-igh5-update-standard-prompt-free`.

## The `install-composition` standard

`docs/site/standards/install-composition.md` (w6ay) is the standard for **how the toolkit composes at install time**: every tool installs as an independent tap formula, and `shll install` is the single composition point (it installs the full roster and accepts a subset). It implements principles №7 (compose, don't reinvent — sibling capability is probed, never assumed via a package edge) and №8 (graceful degradation — a missing sibling is a skip with a hint, not a crash), at scope `binary+repo`. It carries two policies:

- **Policy A — no inter-tool formula dependencies (and probe at runtime).** Toolkit formulas MUST NOT declare `depends_on` on sibling toolkit formulas — a formula edge duplicates the roster knowledge `shll install` already owns and forces lockstep installs/uninstalls. Its binary half: a tool that invokes a sibling at runtime MUST probe first (`command -v <tool>` in shell/skill code, `exec.LookPath` in Go) and degrade gracefully on a missing sibling with an actionable install hint — never crash. The hint format is verbatim: `wt is not installed. Install it: brew install sahil87/tap/wt`. The page carries the precedent receipt: `fab-kit` and `hop` previously declared `depends_on` on `wt`/`idea`; those edges are removed, and the `all` meta-formula is retired in favor of `shll install`.
- **Policy B — install documentation is centralized on hexokit.com.** Per-tool READMEs and the tap README MUST NOT carry per-formula `brew install` instructions; they link to https://hexokit.com (the curl bootstrap / `shll install`). The supported-vs-unsupported line is explicit: individual formula installs remain **supported** (`brew install sahil87/tap/<tool>` works, `shll install` accepts a subset) — what is unsupported is **documenting** them per-repo, which drifts (seven copies of the install dance, each chased on every install-story change).

A third, shll-half section — **Install runs the machine wiring in-process** — documents the install→setup composition: `shll install` ends every non-`--dry-run` install by running the setup halves in-process (the sentinel-managed rc block, then the skill placement + `hexokit agent setup --yes` delegation), best-effort with `--no-shell-setup`/`--no-agent-setup` opt-outs, and **`shll setup` is the consolidated, re-runnable entry point** — bare `shll setup` runs both halves (both always run; worst-wins exit), `shll setup shell [shell]` / `shll setup agent` run one half each — the recovery path when a shell or an agent harness is added later. The section binds shll's own manager behavior only, imposing no obligation on the six roster tools. (`principles.md`'s idempotency line likewise names the pair: "`shll install` and `shll setup` are idempotent by contract".) The hidden pre-consolidation spellings (`shll shell-setup`, alias `shll shell-install`; `shll agent-setup`) get a one-paragraph compat note there — see [cli/setup](/cli/setup.md).

The page follows the house register (single `#` H1 `Standard: install-composition`, implements-principle line, per-policy MUST sections, closing `## Verifying conformance` checklist), staying at or under `update.md`'s length.

### Design Decisions

#### Scope asymmetry: Policy A binds all seven formulas, Policy B excludes shll's own README
**Decision**: Policy A binds all **seven tap formulas** (including `shll`'s — its formula must equally avoid sibling edges) and every binary that invokes a sibling. Policy B binds the **six roster-tool repos plus the tap README** but explicitly **not** shll's own README.
**Why**: shll's README, together with hexokit.com, *is* the centralized install documentation Policy B points at — binding shll to "link to hexokit.com instead" would be circular (shll is the consumer here). Policy A has no such asymmetry: a sibling formula edge is a defect regardless of which formula declares it, shll's included.
**Rejected**: Binding shll's README under Policy B (circular); exempting shll from Policy A too (unjustified — the anti-lockstep reason applies to every formula). The carve-out mirrors `update.md`'s established shll-out-of-producer-scope phrasing.
*Introduced by*: `260720-w6ay-install-composition-standard`.

#### Filename/standard name `install-composition`, scope `binary+repo`
**Decision**: The standard is named `install-composition` (plain hyphenated noun) at roster scope `binary+repo`.
**Why**: The name matches the plain-filename convention (`help-dump`, `readme-extraction`) — taxonomy lives in location + the `scope` column, not a filename prefix; `install` alone would read as a per-tool subcommand surface and collide conceptually with `docs/site/install.md`. `binary+repo` reuses the pinned scope vocabulary (`TestStandardsRosterIntegrity`) — the formula-edge/README half is a repo-file obligation, the runtime-probe half a binary one — spanning both like `skill`.
**Rejected**: A dedicated `tap` scope value (churn for one row; the tap formula is a repo-file obligation in spirit and `binary+repo` already fits); `install` as the filename (subcommand-surface / collision ambiguity).
*Introduced by*: `260720-w6ay-install-composition-standard`.

## The `config-home` standard

`docs/site/standards/config-home.md` (km8t) is the standard for **where a toolkit tool's configuration lives and how override layers stack**. It implements principles №6 (stateless, therefore retry-safe — a config path the environment cannot move is the config-side face of "same invocation, same behavior") and №4 (fail fast — the unset-`$HOME` error path), at scope `binary`. Its obligations:

- **One fixed config root (MUST)**: `$HOME/.config/<tool-name>/`, built with `filepath.Join` from `$HOME` (the only environment input); `<tool-name>` is the full tool name (`hexokit`, not `rk` — the same one-string identity the `update` standard requires across repo/formula/binary); no `$XDG_CONFIG_HOME` honor, no `os.UserConfigDir` (macOS would give `~/Library/Application Support`) — the path is identical on every platform and in every process context by construction. Unset `$HOME` → actionable error. SHOULD pin the path with a test asserting env vars cannot move it. The page's stated rationale is determinism: a daemon, a CLI, and an agent-in-a-pane can each see a different `$XDG_CONFIG_HOME` and silently read different configs; dotfiles users symlink the directory instead.
- **One override order (MUST)**: code defaults < config file < env < CLI flag — one cascade, no per-key exceptions.
- **Env is deployment bootstrap only (MUST)**: env forms exist only for keys needed at/before process start, per-deployment (e.g. hexokit's `RK_PORT`/`RK_HOST`); env is never an override channel for preference keys (the page names hexokit's RK_AUTO_NAME misstep as the banned failure mode).
- **State is not config (MAY, bounded)**: XDG-honoring state dirs (`$XDG_STATE_HOME/<tool-name>/`) are allowed only for droppable, never-authoritative files — the asymmetry is deliberate (an env mismatch on a droppable cache cannot fork behavior).
- **The fab-kit exception**: `~/.fab-kit/` is the documented, closed exception (config co-located with its version cache, per fab-kit's own decision record). New tools get no exception.
- **Conformance receipts** list `hop` as the reference implementation, `idea` and shll as conforming, and `hexokit` as adopting the standard. `wt` and `tu` fall under the rule when they gain a config file. shll's receipt covers the fixed `$HOME/.config/shll/telemetry.json` and its path test, with droppable recorded uses and send markers under `$XDG_STATE_HOME/shll/telemetry/`. The documented environment exception lets `DO_NOT_TRACK` and `CI` suppress recording and sending. See [shll's config-home conformance](/cli/standards-conformance.md#the-config-home-standard).

The page follows the house register (single `#` H1 `Standard: config-home`, implements-principle line, MUST/SHOULD sections, closing `## Verifying conformance` checklist).

### Design Decisions

#### config-home implements №6 + №4
**Decision**: The `config-home` standard's Implements cell is №6 (stateless/deterministic) and №4 (fail fast).
**Why**: №6's failure mode — acting on a world that no longer exists — is exactly what an env-movable config path causes across process contexts; №4 covers the unset-`$HOME` error the standard mandates.
**Rejected**: №8 (a missing config file is each tool's own concern, not this standard's); minting an eleventh principle (the ten are stable; contracts implement them).
*Introduced by*: `260823-km8t-config-home-standard`.

#### config-home scope `binary`
**Decision**: Roster scope `binary`.
**Why**: The obligations are satisfied by the compiled tool's runtime path resolution, exactly like `update`/`version`/`shell-init`; the SHOULD-level pin test does not create a repo half (those three also imply tests and stay `binary`).
**Rejected**: `binary+repo` (nothing lives canonically as a repo file the way the `skill` bundle does); a new scope value (`TestStandardsRosterIntegrity` pins the four-value vocabulary).
*Introduced by*: `260823-km8t-config-home-standard`.

## The `pr-evidence` standard

`docs/site/standards/pr-evidence.md` (4y1h) is the standard for **how every toolkit repo shows a reviewer what a change does**. It is the shared contract lifted out of gig's and hexokit's constitutions (§ PR Evidence), which had converged on near-identical rules; each repo's constitution keeps only its tools, surfaces and extra requirements. Scope `repo`: the obligations are met by the repo's files (the `just demo` recipe, committed demo inputs, the gitignored `.demo/`) and by its pull requests. It binds all eight toolkit repos (`shll`, `hop`, `wt`, `tu`, `idea`, `hexokit`, `fab-kit`, `gig`). Its obligations:

- **When evidence is required (MUST)**: any change to observable behavior (stdout, stderr, exit codes, help, files written, UI rendering, interaction). CLI output changes need a transcript in **every** repo, UI-first repos included; a backend/CLI change with a UI-visible effect also needs evidence of that effect.
- **The single escape label `No evidence: <reason>`** plus the validation performed, for two cases only: no observable effect (docs, pure refactor, test-only), or an observable change on a surface the repo names as uncapturable. A run that should have been possible but did not complete is not an escape — it falls under the incomplete-evidence rule.
- **Before and After (MUST)**: labeled **Before** (merge-base build — merge base of the change with its base branch) and **After** (PR build), same commands/scenario under comparable conditions; bug fix → reproduction vs fix; feature → prior behavior or absence vs new behavior.
- **Medium selection**: prefer the most searchable medium that shows the behavior — text output → a fenced transcript keeping each command, stdout, stderr and exit code apart; static visual change → screenshot; behavior over time → short recording. The page names no capture tool.
- **Isolated rig (MUST)**: never the author's live config, state, daemons or sessions; no credentials in evidence.
- **The `just demo` interface (MUST, phased in)**: `just demo <name> [--before [<ref>]]` — committed inputs selected by `<name>`; no flag = After only; bare `--before` = also the merge base with the change's base branch; `--before <ref>` = that ref; output to the gitignored `.demo/`; prints the produced files, a paste-ready labeled Before/After Markdown block, and — only when binary media were produced — a single `gh pr edit --attach …` line; a pass that could not run is reported, never silently omitted; report on stdout, diagnostics on stderr. Implementation is per-repo.
- **Attachments, not commits (MUST)**: images/video via `gh pr create/edit --attach`, never committed; transcripts pasted as text; demo inputs committed.
- **Incomplete evidence (MUST)**: a missing Before/After run is explained and named; only produced evidence is reported; an installable missing tool is not a limitation.
- **What each repo adds**: tools per medium, surface → evidence mapping, extras (viewports, lanes, agent coverage), uncapturable surfaces. Repo rules may tighten the standard, never loosen it.
- **Adoption**: the evidence obligations bind every repo's PRs from publication; the recipe is adopted per repo, and a repo without one is not in violation while its PRs meet the evidence rules by hand. The `No evidence:` label also binds from publication, independent of the recipe — a repo using another label (hexokit's `No recording:`) switches now.
- **Conformance receipts** (2026-12-05). `gig` is the reference for transcripts and recordings. `hexokit` has `just demo` recording lanes with `--before` and an attachment command, and the audit lists its evidence label and `rk` CLI transcripts as gaps. `shll` runs `just demo` with fake `brew` and roster executables and prints a text-only PR block without an attachment command. `hop`, `wt`, `tu`, `idea`, and `fab-kit` produce evidence by hand without a recipe. [shll's demo runner](/ci/demo.md)

`principles.md` lists it as the ninth companion in a "how changes are reviewed" clause, with a contracts-table row whose Implements cell reads `— (review process)`, and its Scope definition widens **repo** to "the repo itself — its file structure, its recipes, and (for pr-evidence) its pull requests". There is no automated conformance probe; the page's "Verifying conformance" checklist (repo half + per-PR half) is the check.

### Design Decisions

#### Medium-neutral standard
**Decision**: The standard states a medium-selection rule and names no recording or capture tool; each repo's constitution/context names its tools.
**Why**: Tools differ per surface (terminal, browser, desktop shell) and change faster than the contract; the shared obligation is the evidence, not the tool.
**Rejected**: Naming each repo's current tools (binds every repo to tools that fit one surface and churns the standard on every tool swap).
*Introduced by*: `261205-4y1h-pr-evidence-standard`

#### One escape label with two cases
**Decision**: `No evidence: <reason>` is the only escape label toolkit-wide, covering no-observable-effect changes and changes observable only on a surface the repo names as uncapturable; an attempted-but-failed run is reported under incomplete evidence instead.
**Why**: Two repos had already diverged (`No evidence:` vs `No recording:`); separating "cannot be captured anywhere" from "should have been captured but failed" keeps the escape from absorbing failed runs.
**Rejected**: Per-repo labels (drift, and tooling cannot recognize them); reusing the incomplete-evidence rule for uncapturable surfaces (an author cannot tell which rule applies).
*Introduced by*: `261205-4y1h-pr-evidence-standard`

#### CLI transcripts in every repo
**Decision**: A change to any CLI command's output or exit needs a text transcript, including in repos whose main surface is a UI.
**Why**: Every toolkit repo ships a CLI (hexokit ships `rk`); a UI-first repo's evidence rules otherwise leave CLI output unevidenced.
**Rejected**: Exempting "internal" CLI behavior in UI-first repos (the exemption hexokit's constitution carried).
*Introduced by*: `261205-4y1h-pr-evidence-standard`

#### Interface in the contract, implementation per repo, adoption phased
**Decision**: `just demo <name> [--before [<ref>]]` and its output contract are part of the standard; each repo implements it, on its own cadence, with hand-produced evidence under the same rules until then.
**Why**: A fixed interface lets cross-repo tooling (e.g. a PR workflow) drive any repo the same way; six of eight repos had no recipe, and the `skill` standard set the phased-adoption precedent.
**Rejected**: Requiring the recipe immediately (most of the toolkit non-conformant on publication with nothing changed in practice); leaving the recipe optional (tooling could never rely on it).
*Introduced by*: `261205-4y1h-pr-evidence-standard`

#### Implements no single principle; scope `repo`
**Decision**: The contracts-table Implements cell records `— (review process)`; roster scope is `repo`.
**Why**: Every other contract makes a runtime principle concrete; pr-evidence governs how a change to any principle's surface is shown in review. Its obligations live in repo files and pull requests, nothing in the binary.
**Rejected**: Mapping to №2/№3/№4 (overclaims); minting an eleventh principle (the ten are runtime contracts); `binary+repo` or a new scope value (nothing ships in the binary; `TestStandardsRosterIntegrity` pins the four-value vocabulary).
*Introduced by*: `261205-4y1h-pr-evidence-standard`

## The `readme-extraction` standard's mandated blockquote

`docs/site/standards/readme-extraction.md` rule 1 fixes the head order of every toolkit README (`#` H1 → the canonical toolkit blockquote → a contiguous badge run → prose) and gives the blockquote as one exact line for all seven repos:

```markdown
> Part of [HexoKit](https://hexokit.com) — see all projects there.
```

The blockquote is the toolkit's most visible cross-repo brand surface (the first line under the H1 on every repo page); the consuming site's extractor matches any leading blockquote, so its text is a pure content decision with no pipeline coupling. shll's own `README.md` carries the same line ([cli/standards-conformance](/cli/standards-conformance.md)).

### Design Decisions

#### Brand surfaces change as standards *content*; the standards themselves are not renamed
**Decision**: The HexoKit rebrand reaches the standards only as content edits — the mandated blockquote names HexoKit, `install-composition` Policy B's centralized location is hexokit.com, `config-home`'s example path is `$HOME/.config/hexokit/config.yaml`, every intro phrase names the family as `[HexoKit toolkit](https://hexokit.com/toolkit/)`, and every consuming-site role (pulls, renders, validates, vendors no images, owns `captured_at`) is hexokit.com, with the machine-anchor contract links pointing at the `sahil87/hexokit-site` specs — while `shll standards` stays the command, the nine documents keep their names and `docs/site/standards/` location, and the `shll-toolkit` skill directory, its frontmatter `name:`, and the rc sentinel keep their names. The standards contain no `shll.ai` mention; elsewhere in this repo shll.ai is named only as the `versions.json` / `/install` byte-copy fallback host (the binary, the install docs, and the check-updates and versions memory) and as the redirect host in the project context.
**Why**: `shll` is the toolkit manager — a tool name like `hop`, not a brand — so renaming its command or its documents buys nothing; the blockquote and the install-docs location are the lines whose staleness would reintroduce a two-brand split on every repo page, the consuming-site mentions are a correctness fix once shll.ai is a redirect host, and the roster's `Name`/`Formula`/`Repo` are runtime-coupled to the tap formula and GitHub repo, so they move only with those renames.
**Rejected**: Renaming the standards or the `shll standards` command (no reader benefit, churn in every consumer); keeping `shll.ai` as the named consuming site after the cutover (every producer repo would be told to link a redirect host, and the two contract links would dead-end on tombstoned specs).
*Introduced by*: `260911-ttoa-hexokit-banner-and-policy` (blockquote, Policy B, config-home example); `260912-dk8f-standards-consumer-site-sweep` (intros, consuming-site roles, contract links).

## Cross-references

- The command that ADOPTS this `skill` standard — the `shll skill` composer + shll's own `docs/site/skill.md` bundle (agst): [cli/skill](/cli/skill.md). The harness-wiring command: [cli/setup](/cli/setup.md) (`shll setup agent`).
- shll's audited conformance against these standards documents (per-standard PASS/gap disposition): [cli/standards-conformance](/cli/standards-conformance.md).
- The **command** that reads/serves these documents (roster, embed mechanism, drift guard, output shapes, the `scope` field): [cli/standards](/cli/standards.md).
- The `standards.go` file-layout row and where `standards` sits in the subcommand surface: [cli/commands](/cli/commands.md).
- The shll-side consumer machinery these three standards codify (probe-first ordering, digest, timeout, composer concatenation): [cli/update](/cli/update.md), [cli/version](/cli/version.md), [cli/shell-init](/cli/shell-init.md).
- Live canonical documents (rendered): [principles](https://hexokit.com/shll/standards/principles), [help-dump](https://hexokit.com/shll/standards/help-dump), [readme-extraction](https://hexokit.com/shll/standards/readme-extraction), [skill](https://hexokit.com/shll/standards/skill), [update](https://hexokit.com/shll/standards/update), [version](https://hexokit.com/shll/standards/version), [shell-init](https://hexokit.com/shll/standards/shell-init), [install-composition](https://hexokit.com/shll/standards/install-composition), [config-home](https://hexokit.com/shll/standards/config-home), [pr-evidence](https://hexokit.com/shll/standards/pr-evidence).
