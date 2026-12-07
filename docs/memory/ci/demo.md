---
type: memory
description: "`just demo` produces text PR evidence from committed command lists. Covers Before commit selection, isolated shll builds with fake tools, transcript and report formats, exit codes, and the roster drift guard."
---
# ci/demo

**Domain**: ci

## Usage

`just demo <name> [--before [<ref>]]` delegates to `scripts/demo.sh`. It requires `just`, Bash, `git`, and `go`. Each `docs/demos/<name>.demo` file supplies one shell command per line. The runner skips blank lines and lines whose first non-whitespace character is `#`.

- `just demo standards` runs the standards list, excerpts the `pr-evidence` document and its Conformance section, and records an unknown-name error.
- `just demo telemetry` shows fresh status, disables telemetry and reads the config, enables it, and exercises `DO_NOT_TRACK`, JSON status, help, an unknown verb, and `shll telemetry flush`.

The runner accepts one name matching `^[A-Za-z0-9][A-Za-z0-9._-]*$` and an optional `--before` with at most one ref. A ref starting with `-` is a usage error. Usage errors exit `2` with a diagnostic and `Usage: just demo <name> [--before [<ref>]]` on stderr and empty stdout. An unknown name also prints `Available demos:` with the names of the `.demo` files in `docs/demos/`.

## Commit selection and build

After builds the working tree. Before runs the same command list against a separate build from the selected commit.

- `--before <ref>` selects the commit that `git rev-parse --verify --end-of-options '<ref>^{commit}'` resolves.
- Bare `--before` first tries `git merge-base HEAD <branch>` with the nonempty, non-option branch name from `fab resolve --base-branch`, when `fab` is available. If that path fails, it tries the merge base with `refs/remotes/origin/main`, then with `refs/heads/main`.
- A bare `main` from Fab resolves to the local branch when it exists. A stale local `main` can therefore select an older Before. `--before refs/remotes/origin/main` selects the remote-tracking tip directly, which is the merge base when that tip is an ancestor of `HEAD`. For a diverged base and change branch, pass the commit from `git merge-base HEAD refs/remotes/origin/main`.

The runner creates `shll-demo.XXXXXXXX` scratch space under `${TMPDIR:-/tmp}`. Before checks out the selected commit in a temporary detached worktree under `base/` with checkout hooks disabled. An exit trap force-removes the temporary worktree and deletes scratch. Signal traps exit with `130`, `143`, and `129` for INT, TERM, and HUP respectively and run the same cleanup.

Each pass runs `go build -ldflags "-X main.version=<version>" -o <rig>/bin/shll ./cmd/shll` from that tree's `src/`. `scripts/demo.sh` stamps the version with `git describe --tags --match 'v*' --always` and falls back to `dev`. `TEST_TELEMETRY_DIR` points into scratch. Builds reuse the caller's Go build and module caches.

## Command isolation

Each pass has separate `home`, `bin`, and `work` directories. Every command starts in `<rig>/work` under `env -i` with `HOME=<rig>/home`, `PATH=<rig>/bin:/usr/bin:/bin`, `TERM=xterm-256color`, `LANG=C.UTF-8`, `NO_COLOR=1`, and stdin from `/dev/null`. The runner uses `timeout 10s` when available and `gtimeout 10s` as the fallback. If both are absent, the command runs without a time limit.

`<rig>/bin` contains the built `shll` and the `FAKE_TOOLS` executables `brew`, `hexokit`, `rk`, `run-kit`, `rk-desktop`, `fab-kit`, `fab`, `gig`, `wt`, `idea`, `tu`, and `hop`. Each fake is a `#!/bin/sh` script whose only action is printing `fake <name>: <args>` to stdout before exiting `0`.

The command shell uses `bash -c` with `pipefail` off by default. A pipeline records its final stage's exit status, so a failed `shll` upstream of a successful `head` can produce `[exit 0]` alongside an error under `[stderr]`.

## Transcripts and report

For each command, the transcript prints `$ <command>`, captured stdout, `[stderr]` followed by captured stderr when nonempty, and `[exit N]`. Each nonempty stream ends in a newline. The runner captures the full transcript before publishing `.demo/<name>-after.md` and, when produced, `.demo/<name>-before.md`. `.demo/` is gitignored.

Stdout lists each produced file as `./.demo/<name>-<pass>.md (<N> bytes)` and prints the Markdown sections `### Before (<short-sha>)` and `### After (working tree)` with fenced `console` transcripts. The PR block is text only and requires no attachment command. Progress and diagnostics go to stderr.

An After-only run prints `Before was not produced. Use --before to compare with the base.` When Before resolves but its worktree, rig, build, or transcript fails, the report prints `Before was not produced: <problem>.` and includes the After section. The runner exits `0` when it prints the report, including when an individual command exits nonzero or Before fails after resolution. An unresolvable Before commit exits `1` before building. Failure to prepare, build, or write the After pass also exits `1`.

## Verification

`src/cmd/shll/demo_test.go` runs the real script with Bash in temporary Git fixture repositories. It checks usage errors, stream and exit-code formatting, stdin and environment isolation, fake executables, explicit and default Before selection, build and resolution failures, and worktree and scratch cleanup. `TestDemoFakeToolsCoverRoster` parses the actual `FAKE_TOOLS` array and checks it against `brew`, brew-managed roster names, legacy names, and executable names from update, install, skill, shell-init, and probe invocations.

## Design Decisions

### Build each pass with Go

**Decision**: Build each pass directly from its `src/` directory with `go build` and inject the version through `-ldflags`.
**Why**: Build artifacts stay in scratch and the demo can build historical commits independently of their build scripts.
**Rejected**: Calling each tree's `scripts/build.sh`, which writes `bin/`, re-syncs embedded standards, and couples the demo to the checked-out build script.
*Introduced by*: `261205-dm4q-adopt-just-demo-recipe`

### Guard fake executable coverage with the roster

**Decision**: Keep `brew` and the roster-derived executable names in `FAKE_TOOLS` and verify coverage with a Go test against the live `Roster`.
**Why**: A missing fake can fall through to a real system executable or fail because a tool is absent. The drift guard catches missing fakes when the roster changes.
**Rejected**: Building the fake list from `shll list --json` at runtime, which couples rig setup to the binary under test and can give Before and After different stubs.
*Introduced by*: `261205-dm4q-adopt-just-demo-recipe`

## Cross-references

- The runner and scenarios are in [scripts/demo.sh](../../../scripts/demo.sh), [standards.demo](../../demos/standards.demo), and [telemetry.demo](../../demos/telemetry.demo).
- The repo's evidence requirements and recipe adoption are in [standards conformance](/cli/standards-conformance.md#the-pr-evidence-standard).
- The per-surface evidence table is in [project context](../../../fab/project/context.md#pr-evidence).
