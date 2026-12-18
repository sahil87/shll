# Intake: Migrate Go Module Paths to `github.com/shllai/shll-cli` (G-S1)

**Change**: 261218-dbbi-shllai-go-module-paths
**Created**: 2026-12-18

## Origin

> Execute step G-S1 (Migrate src/telemetry/go.mod (github.com/shllai/shll-cli/src/telemetry), src/go.mod (github.com/shllai/shll-cli), replace directive, and all Go imports) of the plan at /home/sahil/code/shllai/hexokit/fab/plans/sahil/26-12-18-shllai-go-module-migration.md. Read the whole plan first (Decisions and Rules bind you), then implement only the G-S1 Brief.

Initiated as a one-shot invocation executing **Wave 1 (step G-S1)** of the cross-toolkit Go module migration plan (`/home/sahil/code/shllai/hexokit/fab/plans/sahil/26-12-18-shllai-go-module-migration.md`), the Phase 2 follow-up to the org migration (`261218-6sn4-shllai-org-migration`). All binding Decisions, Rules, and G-S1 Brief requirements from that plan are reproduced verbatim below.

## Why

After the GitHub org transfer (`sahil87` → `shllai`, plus `shll` → `shll-cli`), both Go modules in `shll-cli` still declare their legacy `github.com/sahil87/shll` module paths:

- `src/telemetry/go.mod`: `github.com/sahil87/shll/src/telemetry`
- `src/go.mod`: `github.com/sahil87/shll`

Leaving these paths unmigrated causes two concrete failures:

1. **Shared telemetry module release blocker**: `shll-cli/src/telemetry` is imported by all 8 Go repos in the HexoKit toolkit (`shll-cli`, `hexokit`, `fab-kit`, `gig`, `wt`, `hop`, `idea`, `tu`). Future telemetry releases (`src/telemetry/v0.3.0+`) tagged on `shllai/shll-cli` must declare `module github.com/shllai/shll-cli/src/telemetry` so `proxy.golang.org` and `go get` resolve them cleanly without module-path mismatch errors.
2. **Broken `go install` under the new org**: `go install github.com/shllai/shll-cli/...@latest` fails today with a module-path mismatch (`module declares its path as: github.com/sahil87/shll but was required as: github.com/shllai/shll-cli`).

Migrating `shll-cli` first (Wave 1, `G-S1`) is strictly additive and causes zero breakage for existing consumers: prior tags `src/telemetry/v0.1.0`, `v0.2.0`, and `v0.2.1` remain permanently cached on `proxy.golang.org` under `github.com/sahil87/shll/src/telemetry`. Once `G-S1` merges, the operator runs the `RTEL` release gate (tagging `src/telemetry/v0.3.0` and confirming HTTP 200 on `proxy.golang.org`), unblocking Wave 2 across all 7 downstream Go consumer repos in parallel.

## What Changes

Implement **only the G-S1 Brief** for `/home/sahil/code/shllai/shll-cli`.

### 1. Telemetry Module (`src/telemetry/`)

1. Update `src/telemetry/go.mod` module declaration (keep `go 1.21` and zero external dependencies):
   ```go
   module github.com/shllai/shll-cli/src/telemetry

   go 1.21
   ```
2. Rewrite all Go imports across `src/telemetry/**/*.go` from `github.com/sahil87/shll/src/telemetry...` to `github.com/shllai/shll-cli/src/telemetry...` across all 15 affected `.go` files:
   - `src/telemetry/concurrency_test.go`
   - `src/telemetry/contract_test.go`
   - `src/telemetry/control.go`
   - `src/telemetry/engine_test.go`
   - `src/telemetry/notice.go`
   - `src/telemetry/record_test.go`
   - `src/telemetry/state.go`
   - `src/telemetry/telemetry.go`
   - `src/telemetry/telemetry_test.go`
   - `src/telemetry/telemetrytest/telemetrytest.go`
   - `src/telemetry/telemetrytest/telemetrytest_test.go`
   - `src/telemetry/upload/collector_test.go`
   - `src/telemetry/upload/process_test.go`
   - `src/telemetry/upload/upload.go`
   - `src/telemetry/upload/upload_test.go`
3. Update the import example in `src/telemetry/README.md` (line 14):
   ```go
   import "github.com/shllai/shll-cli/src/telemetry"
   ```

### 2. CLI Module (`src/`)

1. Update `src/go.mod` module declaration, telemetry `require`, and local `replace` directive:
   ```go
   module github.com/shllai/shll-cli

   go 1.22

   require (
   	github.com/shllai/shll-cli/src/telemetry v0.0.0
   	github.com/spf13/cobra v1.10.2
   	golang.org/x/term v0.27.0
   )

   require (
   	github.com/inconshreveable/mousetrap v1.1.0 // indirect
   	github.com/spf13/pflag v1.0.9 // indirect
   	golang.org/x/sys v0.28.0 // indirect
   )

   // The sender is a module of its own so the other tools can import it. shll
   // always builds the copy in this tree.
   replace github.com/shllai/shll-cli/src/telemetry => ./telemetry
   ```
2. Rewrite all Go imports across `src/**/*.go` (outside `src/telemetry/`) from `github.com/sahil87/shll...` to `github.com/shllai/shll-cli...` across all 35 affected `.go` files:
   - `src/cmd/shll/` (33 files): `agent_setup.go`, `agent_setup_test.go`, `brew.go`, `brew_test.go`, `changelog.go`, `changelog_test.go`, `check_updates.go`, `check_updates_test.go`, `cycle_tmux.go`, `cycle_tmux_test.go`, `direct.go`, `direct_test.go`, `doctor.go`, `doctor_test.go`, `heartbeat.go`, `heartbeat_test.go`, `install.go`, `install_test.go`, `list_test.go`, `setup_test.go`, `shell_init.go`, `shell_init_test.go`, `skill.go`, `skill_test.go`, `telemetry.go`, `telemetry_test.go`, `tools.go`, `uninstall.go`, `uninstall_test.go`, `update.go`, `update_test.go`, `version.go`, `version_test.go` (importing `internal/changelog`, `internal/proc`, `internal/releases`, `internal/versions`, `src/telemetry`, `src/telemetry/upload`, `src/telemetry/telemetrytest`).
   - `src/internal/versions/` (2 files): `versions.go`, `versions_test.go` (importing `internal/changelog`, `internal/releases`).

### 3. Tidy, Hygiene & Verification

1. Run `go mod tidy` in both `src/telemetry/` and `src/`:
   ```bash
   (cd src/telemetry && go mod tidy)
   (cd src && go mod tidy)
   ```
2. Verify zero leftover `github.com/sahil87/` references in `go.mod`, `go.sum`, `*.go`, and `src/telemetry/README.md` under `src/`:
   ```bash
   rg "github\.com/sahil87/" src/
   ```
   (Must return zero matches.)
3. Run `go vet ./...` in both `src/telemetry/` and `src/`.
4. Run the full test suites:
   ```bash
   just test
   (cd src/telemetry && go test -race ./...)
   (cd src && go test -race ./...)
   ```
   Confirm `TestThisPackageLinksNoNetworkCode` in `src/telemetry/record_test.go` continues to pass (zero non-stdlib imports in the `telemetry` recorder package).

### 4. Explicitly Out of Scope

- **Release gate (`RTEL`)**: Tagging/pushing `src/telemetry/v0.3.0` and verifying `proxy.golang.org` is a post-merge user action outside `G-S1`.
- **Wave 2 consumer repos**: `hexokit`, `fab-kit`, `gig`, `wt`, `hop`, `idea`, `tu` are separate per-repo changes queued after `RTEL`.
- **Legacy Homebrew tap references**: `sahil87/tap/*` strings in `src/cmd/shll/` (used for legacy Homebrew cleanup/detection) remain unchanged.

## Affected Memory

- `telemetry/sender`: (modify) Update the documented Go module path from `github.com/sahil87/shll/src/telemetry` to `github.com/shllai/shll-cli/src/telemetry` in Overview.
- `cli/commands`: (modify) Update the `src/go.mod` telemetry requirement and local replace path from `github.com/sahil87/shll/src/telemetry v0.0.0` to `github.com/shllai/shll-cli/src/telemetry v0.0.0` in Binary entry point.

## Impact

- **Touched files**: 53 files under `src/` (`src/telemetry/go.mod`, `src/telemetry/README.md`, 15 `.go` files in `src/telemetry/`, `src/go.mod`, 33 `.go` files in `src/cmd/shll/`, 2 `.go` files in `src/internal/versions/`), plus `src/go.sum` if updated by `go mod tidy`, and 2 memory files during hydrate (`docs/memory/telemetry/sender.md`, `docs/memory/cli/commands.md`).
- **Runtime behavior**: Zero change to CLI commands, flags, exit codes, stdout/stderr, or telemetry wire contract.
- **PR evidence**: Per `fab/project/context.md`, this change has no observable runtime CLI effect — PR evidence uses `No evidence: <reason>` citing `just test`, `go test -race ./...` (both modules), `go vet ./...`, and the zero-match `rg "github\.com/sahil87/" src/` verification.

## Open Questions

None. All decisions and target paths are fixed by the binding plan (`26-12-18-shllai-go-module-migration.md`).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Migrate `src/telemetry/go.mod` to `module github.com/shllai/shll-cli/src/telemetry` while keeping `go 1.21` and stdlib-only dependencies | Explicitly specified in plan doc G-S1 Brief; matches existing `src/telemetry/go.mod` and `TestThisPackageLinksNoNetworkCode` | S:95 R:90 A:95 D:100 |
| 2 | Certain | Migrate `src/go.mod` to `module github.com/shllai/shll-cli`, `require github.com/shllai/shll-cli/src/telemetry v0.0.0`, and `replace github.com/shllai/shll-cli/src/telemetry => ./telemetry` | Explicitly specified in plan doc G-S1 Brief; preserves local `./telemetry` build semantics | S:95 R:90 A:95 D:100 |
| 3 | Certain | Exclude `RTEL` (`src/telemetry/v0.3.0` tagging) and all 7 Wave 2 consumer repos from this change | Plan doc Rules and user prompt bind this change strictly to the G-S1 Brief; `RTEL` is a post-merge user action | S:95 R:95 A:100 D:100 |
| 4 | Certain | Leave legacy Homebrew formula strings (`sahil87/tap/*`) untouched | Plan doc scopes migration strictly to Go module paths and imports; legacy Homebrew tap references are intentionally frozen per `ci/release-workflow` | S:90 R:95 A:95 D:95 |
| 5 | Certain | Verify with `go mod tidy`, `go vet ./...`, `just test`, `go test -race ./...` in both modules, and zero-match `rg "github\.com/sahil87/" src/`; use `No evidence: <reason>` for PR body | Explicitly specified in plan doc Decisions/G-S1 Brief and `fab/project/context.md` PR evidence rules for non-observable diffs | S:90 R:95 A:95 D:95 |

5 assumptions (5 certain, 0 confident, 0 tentative, 0 unresolved).
