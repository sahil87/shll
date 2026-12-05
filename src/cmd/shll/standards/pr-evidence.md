# Standard: pr-evidence

How every repo in the [HexoKit toolkit](https://hexokit.com/toolkit/) shows a reviewer what a change does. A pull request that changes observable behavior carries labeled **Before** and **After** evidence. Both come from the same scenario, run against the merge base and against the PR build. A change with nothing observable says so in one line. Reviewers should not have to check out the branch to see what changed.

This page is the **producer-facing standard**: what the PR body must carry, how the evidence is produced, and the `just demo` recipe interface each repo exposes. It exists because two repos (`gig`, `hexokit`) independently wrote near-identical evidence rules into their constitutions. Lifting the shared contract here leaves each repo with only its own tools and surfaces.

Scope is **repo**. The obligations are met by the repo's files (the `just demo` recipe, committed demo inputs, the gitignored `.demo/` directory) and by its pull requests. Nothing ships in the binary. It binds every toolkit repo: `shll`, `hop`, `wt`, `tu`, `idea`, `hexokit`, `fab-kit`, and `gig`.

This is a review-process contract, not a runtime one, so it implements none of the [toolkit CLI principles](principles.md) directly. It is how a change to any principle's surface (stdout and stderr, help, exit codes, a UI) is shown to the person reviewing it.

## When evidence is required

- **Any change to observable behavior MUST carry Before/After evidence in the PR body.** Observable means anything a user, an agent, or a calling program can see: stdout, stderr, exit codes, help output, files a command writes, what a UI renders, and how an interaction behaves.
- **CLI output changes need a transcript in every repo.** This includes repos whose main surface is a UI: a change to what any CLI command prints, or how it exits, is evidenced as text. A backend or CLI change whose effect shows up in a UI also needs evidence of that visible effect.
- **A change with no observable effect states `No evidence: <reason>` and the validation performed** — for example documentation, a pure refactor, or a test-only change, with the tests or commands run to confirm nothing changed.
- **The same label covers an observable change on a surface the repo cannot capture at all** — one its constitution or context names as unrecordable (for example behavior specific to a platform the rig cannot run). The reason names that surface, and the validation describes how the behavior was verified instead.
- `No evidence:` is the single escape label for every repo. A run that should have been possible but did not complete is not an escape; it falls under [Incomplete evidence](#incomplete-evidence).

**Failure mode.** A PR that describes its effect in prose asks the reviewer to trust the description or reproduce it by hand. Evidence from a different scenario than the one changed, or from only one side of the change, proves nothing about the difference.

## Before and After

- **Label the evidence Before and After.** **Before** runs the build from the merge base of the change with its base branch. **After** runs the PR build.
- **Both run the same commands or scenario under comparable conditions** — the same inputs, rig setup, terminal or viewport size, and data.
- **For a bug fix, Before shows the reproduction and After shows the fix.**
- **For a feature, Before shows the prior behavior or the absence of the capability** (for example the unknown-command error, or the screen without the new control). After shows the new behavior.
- Each section identifies what it was built from (a short SHA for Before, the PR head or working tree for After) and the scenario it ran.

## Choosing the medium

Prefer the most searchable medium that shows the behavior:

| The behavior | Evidence |
|---|---|
| Text output: stdout, stderr, exit codes, help | A text transcript in a fenced code block, with each command, its stdout, its stderr, and its exit code |
| A static visual change | A screenshot |
| Behavior over time: interaction, animation, timing, a handover between programs | A short recording that shows the outcome |

Text is searchable, diffable, and quotable in review comments, and it survives in the PR body as text. A screenshot of terminal text never substitutes for a transcript. A change that touches both kinds of surface carries both kinds of evidence.

A transcript keeps the streams and the exit code apart, so a reviewer can tell what went where. One shape that does this:

```console
$ tool frobnicate --dry-run
would frobnicate 3 items
[stderr]
warning: 1 item skipped (locked)
[exit 0]
```

The tools that produce each medium are the repo's choice. They are named in the repo's own constitution or context, not here.

## The isolated rig

- **Evidence MUST be produced on a throwaway rig isolated from the author's live setup** — never the author's real config, state, daemons, servers, or sessions. Typical isolation is a temporary `HOME`, private ports and sockets, and fake executables standing in for any external CLI the behavior calls.
- **Evidence MUST NOT contain credentials, tokens, or other secrets.**

**Failure mode.** Evidence taken from a live setup cannot be reproduced by anyone else and depends on whatever the author's config happened to hold. It can also leak secrets into a public PR or mutate the author's real state while recording.

## The `just demo` interface

Every repo MUST expose one recipe that produces its evidence (phased in per repo; see [Adoption](#adoption)):

```
just demo <name> [--before [<ref>]]
```

- **`<name>` selects committed demo inputs.** Their format and location are the repo's choice: a list of commands, a recording script, a browser scenario.
- **Without `--before`**, the recipe runs After only, from the working tree.
- **Bare `--before`** also runs the same inputs against the merge base of the change with its base branch. **`--before <ref>`** runs them against that ref instead.
- **Generated output goes to `.demo/` at the repo root, which is gitignored.**
- **On completion the recipe prints** the files it produced, a ready-to-paste PR-body Markdown block with labeled Before and After sections, and, only when it produced binary media, a single `gh pr edit --attach …` line naming those files.
- **A pass that could not run is reported in the output, never silently omitted** — for example a merge base that fails to build, or a missing prerequisite.
- The report goes to stdout and diagnostics go to stderr.

The interface is shared so tooling can drive any toolkit repo the same way — for example a PR workflow that runs `just demo <name> --before` and pastes the block. The implementation is per-repo.

## Attachments, not commits

- **Images and video MUST be uploaded as GitHub attachments** with `gh pr create --attach` or `gh pr edit --attach`, and MUST NOT be committed.
- **Transcripts are pasted into the PR body as text.**
- **Demo inputs MUST be committed**, so Before and After run from the same inputs and a reviewer can rerun them.

## Incomplete evidence

- **If a required Before or After run could not be completed, the PR body MUST say so and name the missing evidence.** Examples are a merge base that does not build, or a pass that fails on the rig.
- **The PR body MUST report only evidence that was actually produced.** A scenario that was not run is never described as passing.
- A missing tool that the author can install is not a limitation. The author installs it and produces the evidence.

## What each repo adds

Each repo's constitution or context names:

- the tools it uses for each medium, and how to install them;
- which of its surfaces map to which evidence (for example, a table from "the diff changes…" to the demo to run);
- any extra requirements, such as viewport coverage, several recording lanes, or coverage across supported agents;
- any surface it cannot capture at all, which takes `No evidence: <reason>` and the verification performed instead (see [When evidence is required](#when-evidence-is-required)).

A repo's rules may tighten this standard. They may not loosen it.

## Adoption

The evidence obligations bind every toolkit repo's pull requests from publication. The `just demo` recipe is adopted per repo, on its own cadence. Until a repo ships one, its authors produce Before/After evidence by hand under the same rules (same scenario, merge base against PR build, isolated rig) and say in the PR body that `just demo` is not yet available. A repo that has not yet adopted the recipe is not in violation, as long as its pull requests meet the evidence rules by hand. The `No evidence:` label also applies from publication, regardless of the recipe: a repo whose own docs name a different escape label switches to `No evidence:` now.

## Conformance (verified 2026-12-05)

- **`gig` is the reference implementation** for text and recordings. `just demo <name> [--before [<ref>]]` runs committed demo inputs on a rig with a temporary `HOME` and fake agent CLIs, writes to a gitignored `.demo/`, and prints the PR block plus an attach line when it records.
- **`hexokit`'s `just demo`** records its web and desktop-shell surfaces with `--before [<ref>]`, writes to a gitignored `.demo/`, and prints the PR block and a single attach line. Pending: the move from its `No recording:` label to `No evidence:`, and transcript evidence for `rk` CLI output changes.
- **`shll`'s `just demo`** runs committed `docs/demos/<name>.demo` command lists under `env -i` with a temporary `HOME` and fake `brew` and roster-tool executables. It supports `--before [<ref>]`, writes text transcripts to a gitignored `.demo/`, and prints the PR block without an attachment command.
- **`hop`, `wt`, `tu`, `idea`, `fab-kit`** still produce evidence by hand under the rules above while awaiting a `just demo` recipe.

## Verifying conformance

For the repo:

- `just demo <name> [--before [<ref>]]` exists, runs committed inputs, and writes only to the gitignored `.demo/`.
- Bare `--before` resolves the merge base with the change's base branch, and `--before <ref>` honors the ref.
- The recipe prints the produced files, a labeled Before/After Markdown block, and a single `gh pr edit --attach` line whenever it produced binary media.
- A pass that could not run is reported, not silently dropped.
- The repo's constitution or context names its tools per medium and its surface-to-evidence mapping.

For each pull request:

- Observable changes carry **Before** (merge base) and **After** (PR build) evidence from the same scenario.
- A bug fix shows the reproduction and the fix; a feature shows the prior behavior or absence and the new behavior.
- Any CLI output change has a text transcript showing each command, its stdout, its stderr, and its exit code.
- The medium fits the behavior: transcript for text, screenshot for a static visual change, recording for behavior over time.
- The evidence came from an isolated rig and contains no credentials.
- Images and video are attachments, not commits.
- A change with nothing observable, or observable only on a surface the repo cannot capture, states `No evidence: <reason>` and the validation performed.
- Any missing evidence is named, and nothing unrun is reported as passing.
