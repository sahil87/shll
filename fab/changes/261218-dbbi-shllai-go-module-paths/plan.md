# Plan: Migrate Go Module Paths to `github.com/shllai/shll-cli` (G-S1)

**Change**: 261218-dbbi-shllai-go-module-paths
**Intake**: `intake.md`

## Requirements

### Telemetry Module: Module Path & Imports

#### R1: Telemetry `go.mod` Declaration
`src/telemetry/go.mod` MUST declare `module github.com/shllai/shll-cli/src/telemetry`, retain `go 1.21`, and carry zero external dependencies.

- **GIVEN** `src/telemetry/go.mod` in the repository
- **WHEN** `go mod tidy`, `go list -m`, and `go test -run TestThisPackageLinksNoNetworkCode ./...` run inside `src/telemetry/`
- **THEN** `go list -m` outputs `github.com/shllai/shll-cli/src/telemetry`
- **AND** `src/telemetry/go.mod` retains `go 1.21` with no `require` directives and `TestThisPackageLinksNoNetworkCode` passes.

#### R2: Telemetry Go Imports & README
All Go imports across `src/telemetry/**/*.go` (15 files across root, `telemetrytest/`, and `upload/`) MUST use `github.com/shllai/shll-cli/src/telemetry...` instead of `github.com/sahil87/shll/src/telemetry...`, and `src/telemetry/README.md` MUST update its import example to `import "github.com/shllai/shll-cli/src/telemetry"`.

- **GIVEN** all `.go` files and `README.md` under `src/telemetry/`
- **WHEN** `rg "github\.com/sahil87/" src/telemetry/` is executed and `(cd src/telemetry && go vet ./... && go test -race ./...)` runs
- **THEN** `rg` returns zero matches
- **AND** `go vet ./...` and `go test -race ./...` exit 0.

### CLI Module: Module Path, Replace Directive & Imports

#### R3: Root CLI `go.mod` Declaration & Local Replace
`src/go.mod` MUST declare `module github.com/shllai/shll-cli`, require `github.com/shllai/shll-cli/src/telemetry v0.0.0`, and replace `github.com/shllai/shll-cli/src/telemetry => ./telemetry`.

- **GIVEN** `src/go.mod` and `src/go.sum`
- **WHEN** `(cd src && go mod tidy && go list -m && go list -m github.com/shllai/shll-cli/src/telemetry)` runs
- **THEN** the main module resolves to `github.com/shllai/shll-cli`, the telemetry module resolves to `./telemetry`
- **AND** zero `github.com/sahil87/` lines exist in `src/go.mod` or `src/go.sum`.

#### R4: CLI Go Imports & Full Verification
All Go imports across `src/**/*.go` outside `src/telemetry/` (33 files in `src/cmd/shll/` and 2 files in `src/internal/versions/`) MUST use `github.com/shllai/shll-cli/...` instead of `github.com/sahil87/shll/...`, leaving zero `github.com/sahil87/` matches under `src/` while all test suites pass.

- **GIVEN** all source and test files under `src/`
- **WHEN** `rg "github\.com/sahil87/" src/`, `just test`, `(cd src/telemetry && go vet ./... && go test -race ./...)`, and `(cd src && go vet ./... && go test -race ./...)` run
- **THEN** `rg` returns zero matches
- **AND** every vet and test command exits 0 without modifying legacy `sahil87/tap/*` Homebrew formula strings.

### Non-Goals

- Tagging or pushing `src/telemetry/v0.3.0` (`RTEL`) — post-merge user action outside `G-S1`.
- Migrating the 7 downstream consumer Go repos (`hexokit`, `fab-kit`, `gig`, `wt`, `hop`, `idea`, `tu`) — Wave 2 after `RTEL`.
- Altering legacy Homebrew formula strings (`sahil87/tap/*`) in `src/cmd/shll/` — intentionally frozen per `ci/release-workflow`.

## Tasks

### Phase 1: Telemetry Module

- [x] T001 Update `src/telemetry/go.mod` module path to `github.com/shllai/shll-cli/src/telemetry` <!-- R1 -->
- [x] T002 Rewrite Go imports across all 15 files in `src/telemetry/**/*.go` (`concurrency_test.go`, `contract_test.go`, `control.go`, `engine_test.go`, `notice.go`, `record_test.go`, `state.go`, `telemetry.go`, `telemetry_test.go`, `telemetrytest/telemetrytest.go`, `telemetrytest/telemetrytest_test.go`, `upload/collector_test.go`, `upload/process_test.go`, `upload/upload.go`, `upload/upload_test.go`) and update import example in `src/telemetry/README.md` <!-- R2 -->

### Phase 2: CLI Module

- [x] T003 Update `src/go.mod` module path (`github.com/shllai/shll-cli`), `require`, and `replace` directive for `github.com/shllai/shll-cli/src/telemetry` <!-- R3 -->
- [x] T004 Rewrite Go imports across all 33 files in `src/cmd/shll/*.go` and 2 files in `src/internal/versions/*.go` from `github.com/sahil87/shll` to `github.com/shllai/shll-cli` <!-- R4 -->

### Phase 3: Tidy & Verification

- [x] T005 Run `go mod tidy` and `go vet ./...` in `src/telemetry/` and `src/`, verify `rg "github\.com/sahil87/" src/` returns zero matches, and run `just test` plus `go test -race ./...` in both modules <!-- R4 -->

## Acceptance

### Functional Completeness

- [ ] A-001 R1: `src/telemetry/go.mod` declares `module github.com/shllai/shll-cli/src/telemetry` with `go 1.21` and zero external dependencies
- [ ] A-002 R2: All 15 `.go` files under `src/telemetry/` import `github.com/shllai/shll-cli/src/telemetry...` and `src/telemetry/README.md` shows `import "github.com/shllai/shll-cli/src/telemetry"`
- [ ] A-003 R3: `src/go.mod` declares `module github.com/shllai/shll-cli`, requires `github.com/shllai/shll-cli/src/telemetry v0.0.0`, and replaces `github.com/shllai/shll-cli/src/telemetry => ./telemetry`
- [ ] A-004 R4: All 35 `.go` files under `src/cmd/shll/` and `src/internal/versions/` import `github.com/shllai/shll-cli/...`

### Behavioral Correctness

- [ ] A-005 R1: `TestThisPackageLinksNoNetworkCode` passes in `src/telemetry/`, confirming no network or non-stdlib dependencies were introduced
- [ ] A-006 R3: `go list -m` in `src/` outputs `github.com/shllai/shll-cli` and resolves `github.com/shllai/shll-cli/src/telemetry` to `./telemetry`

### Removal Verification

- [ ] A-007 R2: `rg "github\.com/sahil87/" src/telemetry/` returns zero matches across `go.mod`, `*.go`, and `README.md`
- [ ] A-008 R4: `rg "github\.com/sahil87/" src/` returns zero matches across `go.mod`, `go.sum`, and all `*.go` files

### Scenario Coverage

- [ ] A-009 R4: `just test`, `(cd src/telemetry && go vet ./... && go test -race ./...)`, and `(cd src && go vet ./... && go test -race ./...)` all exit 0

### Edge Cases & Error Handling

- [ ] A-010 R3: Legacy Homebrew formula strings (`sahil87/tap/*`) in `src/cmd/shll/` remain intact and unaffected by the module path rewrite

### Code Quality

- [ ] A-011 Pattern consistency: Go import blocks remain `gofmt`-formatted and grouped consistently with surrounding files
- [ ] A-012 No unnecessary duplication: Only module paths, imports, `go.mod`/`go.sum`, and `src/telemetry/README.md` are modified; no unrelated refactors or duplicated helpers introduced
- [ ] A-013 Subprocess & CLI boundaries: No direct `os/exec` calls added outside `internal/proc` and no magic strings introduced (`fab/project/code-quality.md`)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Rewrite only `github.com/sahil87/shll` module/import paths under `src/` and `src/telemetry/README.md`, leaving `sahil87/tap/*` Homebrew constants untouched | Directly specified in `intake.md` and plan G-S1 Brief | S:95 R:95 A:95 D:100 |
| 2 | Certain | Run `go mod tidy` in both `src/telemetry/` and `src/` to guarantee clean `go.mod`/`go.sum` without dual-module entries | Required by plan Decisions (`go.mod` / `go.sum` hygiene) and `intake.md` § 3 | S:95 R:95 A:95 D:100 |

2 assumptions (2 certain, 0 confident, 0 tentative).
