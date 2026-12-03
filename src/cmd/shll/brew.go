package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/sahil87/shll/internal/changelog"
	"github.com/sahil87/shll/internal/proc"
)

// brewBinary is the Homebrew CLI name. Named constant so callers do not open-code it.
const brewBinary = "brew"

// runStreamedChild runs one write-phase child (brew
// trust/install/uninstall/update/upgrade/link, delegated <tool> update, rk desktop
// install|update) via the null-stdin streamed-tail transport: output tees live
// to the run's writers, and a still-waiting heartbeat lands on stderr whenever
// the child has been silent for childSilenceHeartbeat (backing off after each
// line — see heartbeat.go), so a slow brew download reads as a wait rather
// than a hang. Exit-code semantics pass through RunStreamedTail unchanged
// (non-zero exit is reported via code, err stays nil). The end-of-run
// agent-skill refresh does NOT use this — it keeps RunForeground (inherited
// stdio). It always runs with --yes, so it is prompt-free all the same.
func runStreamedChild(ctx context.Context, stdout, stderr io.Writer, argv ...string) (int, error) {
	return runStreamedChildWithHeartbeat(ctx, stdout, stderr, childSilenceHeartbeat, heartbeatPollInterval, argv...)
}

// runStreamedChildEnv is runStreamedChild with extra KEY=VALUE pairs appended to
// the child's inherited environment.
func runStreamedChildEnv(ctx context.Context, stdout, stderr io.Writer, env []string, argv ...string) (int, error) {
	return runStreamedChildWithHeartbeatEnv(ctx, stdout, stderr, childSilenceHeartbeat, heartbeatPollInterval, env, argv...)
}

// brewNoAutoUpdateEnv pins a brew child to the tap metadata already on disk:
// `brew upgrade` otherwise auto-updates the tap first whenever
// HOMEBREW_AUTO_UPDATE_SECS has elapsed, which could swap in a newer formula
// whose dependencies were never trusted.
const brewNoAutoUpdateEnv = "HOMEBREW_NO_AUTO_UPDATE=1"

// brewMissingHint is the exact stderr line printed by `shll update` when the
// brew binary is not on PATH. Matches the original spec's required text verbatim
// (260508-kvan scenario asserts this string literally — do not edit without
// also updating that scenario).
const brewMissingHint = "shll update requires Homebrew. Install from https://brew.sh"

// installBrewMissingHint is the install-command counterpart to brewMissingHint.
// `shll install` uses an install-specific message so the error tells the user
// which command they ran; the update spec's verbatim assertion is preserved by
// keeping `brewMissingHint` separate.
const installBrewMissingHint = "shll install requires Homebrew. Install from https://brew.sh"

// uninstallBrewMissingHint is the uninstall-command counterpart to brewMissingHint
// / installBrewMissingHint. Each command uses a command-specific message so the
// error tells the user which command they ran (the update spec's verbatim assertion
// is preserved by keeping brewMissingHint separate).
const uninstallBrewMissingHint = "shll uninstall requires Homebrew. Install from https://brew.sh"

// shllFormula is the brew formula for shll itself. Used by `shll update` to
// self-upgrade alongside the roster (shll is not in Roster — Roster is the
// sub-tool list per Constitution III).
const shllFormula = formulaPrefix + "shll"

// hasBrew reports whether the brew binary is on PATH. It does this by invoking
// `brew --version` via proc.Run (so tests can swap behavior) and checking for
// proc.ErrNotFound. Per Constitution I, no manual PATH parsing — let exec do it.
func hasBrew(ctx context.Context) bool {
	_, err := proc.Run(ctx, brewBinary, "--version")
	if errors.Is(err, proc.ErrNotFound) {
		return false
	}
	// Any other error (e.g. brew exits non-zero for some reason) still implies
	// brew is on PATH — graceful degradation: only ErrNotFound is the "missing"
	// signal.
	return true
}

// brewTrustAvailable reports whether this Homebrew supports the `trust`
// subcommand (it is newer; older brews lack it). It capability-probes via
// `brew trust --help`, mirroring the read-only `<tool> update --help` substring
// probe in update.go — never a version-floor check (the probe is the contract).
//
//   - brew absent (proc.ErrNotFound) → false (the caller degrades).
//   - `trust` unrecognized → brew exits non-zero → false (its usage text and
//     "Unknown command" stay captured, never printed).
//   - `trust` recognized → exit 0, nil error → true.
//
// A captured non-ErrNotFound error means the subcommand is unknown on this brew,
// so any error degrades to "unavailable". Routed through internal/proc per
// Constitution I. Used as the capability gate by install, update, and doctor.
func brewTrustAvailable(ctx context.Context) bool {
	// Both streams are captured: an older brew answers `trust --help` with its
	// full usage text and "Unknown command" on stderr, which must not leak into
	// shll's own output (the probe is a silent read).
	out, _, code, err := proc.RunCaptured(ctx, brewBinary, "trust", "--help")
	if err != nil || code != 0 {
		return false
	}
	// Defensive: a brew that prints help-style output but does not actually carry
	// `trust` would be a contradiction (it exited 0 on `trust --help`), so the
	// exit-0 signal alone is authoritative. The substring guard below is a belt-
	// and-suspenders check that the help text concerns trust, costing nothing.
	return strings.Contains(string(out), "trust")
}

// brewTrustFormula runs the per-formula trust ceremony — `brew trust --formula
// sahil87/tap/<formula>` — and returns its exit code and any transport error.
// The granularity is per-formula (NOT whole-tap):
// shll scopes trust to the formulas it installs or upgrades and the tap
// dependencies reported for its self-upgrade. Brew's own "Trusted formula:" /
// "Already trusted formula:" output streams there live via the streamed-tail
// transport.
//
// `brew trust` is idempotent (re-running an already-trusted formula exits 0 with
// an "Already trusted formula:" line), so callers invoke this unconditionally
// before each install — no pre-check for existing trust is needed. Routed through
// internal/proc per Constitution I.
func brewTrustFormula(ctx context.Context, stdout, stderr io.Writer, formula string) (int, error) {
	return runStreamedChild(ctx, stdout, stderr, brewTrustArgv(formula)...)
}

// brewTrustArgv is shared by trust execution and the update preview.
func brewTrustArgv(formula string) []string {
	return []string{brewBinary, "trust", "--formula", formula}
}

type brewTrustState struct {
	Taps     []string `json:"taps"`
	Formulae []string `json:"formulae"`
}

// trusts checks for a qualified formula or a trust record for its whole tap.
func (state brewTrustState) trusts(formula string) bool {
	if slices.Contains(state.Formulae, formula) {
		return true
	}
	i := strings.LastIndexByte(formula, '/')
	return i >= 0 && slices.Contains(state.Taps, formula[:i])
}

// brewTrustList reads Homebrew's current tap and formula trust records. On
// failure it returns an empty state with ok=false, which lets update attempt
// idempotent trust writes while doctor skips the trust check.
func brewTrustList(ctx context.Context) (brewTrustState, bool) {
	out, _, code, err := proc.RunCaptured(ctx, brewBinary, "trust", "--json=v1")
	if err != nil || code != 0 {
		return brewTrustState{}, false
	}
	var state brewTrustState
	if err := json.Unmarshal(out, &state); err != nil {
		return brewTrustState{}, false
	}
	return state, true
}

// shllTapDependencies reads direct dependencies from the current shll formula.
// Homebrew reports qualified tap dependencies even before they are trusted.
func shllTapDependencies(ctx context.Context) ([]string, bool) {
	out, _, code, err := proc.RunCaptured(ctx, brewBinary, "info", "--json=v2", shllFormula)
	if err != nil || code != 0 {
		return nil, false
	}
	var parsed struct {
		Formulae []struct {
			Dependencies []string `json:"dependencies"`
		} `json:"formulae"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil || len(parsed.Formulae) == 0 {
		return nil, false
	}
	var deps []string
	for _, name := range parsed.Formulae[0].Dependencies {
		if strings.HasPrefix(name, formulaPrefix) {
			deps = append(deps, name)
		}
	}
	return deps, true
}

// untrustedFormulae selects the trust writes for a set of qualified formulae.
// If the trust list is unavailable, each distinct name gets an idempotent write.
func (state brewTrustState) untrustedFormulae(names []string) []string {
	var untrusted []string
	for _, name := range names {
		if !state.trusts(name) && !slices.Contains(untrusted, name) {
			untrusted = append(untrusted, name)
		}
	}
	return untrusted
}

// trustUntrustedFormulae attempts every required write and reports whether all
// succeeded. The preview shares the read-only selection via untrustedFormulae.
func trustUntrustedFormulae(ctx context.Context, stdout, stderr io.Writer, state brewTrustState, names []string) bool {
	ok := true
	for _, name := range state.untrustedFormulae(names) {
		if code, err := brewTrustFormula(ctx, stdout, stderr, name); err != nil || code != 0 {
			ok = false
		}
	}
	return ok
}

// isInstalled reports whether the named formula is installed, discarding the
// version returned by the same Homebrew probe.
func isInstalled(ctx context.Context, formula string) bool {
	installed, _ := probeInstalledVersion(ctx, formula)
	return installed
}

const (
	brewInventoryCommandErrorFmt = "%s: %w"
	brewInventoryExitFmt         = "%s exited %d"
	brewInventoryDiagnosticFmt   = "%w: %s"
)

// installedTapFormulae maps each installed formula among formulas (the suite —
// suiteFormulae — before removal; just the removed targets when verifying) to its
// newest keg version, from the per-formula
// `brew list --formula --versions` probe — the same name-based read `shll
// update` and the bootstrap use. It works for untrusted kegs on every supported
// brew (6.0.4 and 7.x). Any read failure is an error, never a silent "absent".
//
// Deliberately name-based: a same-named formula from another tap, a damaged or
// deleted install receipt, and a removed tap with its keg still installed are
// out of scope — Homebrew offers no CLI that reports an untrusted keg's tap on
// 6.0.x, and an uninstall of a namesake fails loudly in brew itself.
func installedTapFormulae(ctx context.Context, formulas []string) (map[string]string, error) {
	versions := make(map[string]string)
	for _, formula := range formulas {
		installed, version, err := probeSuiteFormula(ctx, formula)
		if err != nil {
			return nil, err
		}
		if installed {
			versions[formula] = version
		}
	}
	return versions, nil
}

// suiteFormulae lists shll's own formula followed by every brew-managed Roster
// formula — the formulas shll's bundle covers.
func suiteFormulae() []string {
	formulas := []string{shllFormula}
	for _, t := range Roster {
		if t.brewManaged() {
			formulas = append(formulas, t.Formula)
		}
	}
	return formulas
}

// probeSuiteFormula is the tri-state per-formula presence read: exit 0 →
// installed (newest keg version), exit 1 → absent (also what an untapped tap
// returns), anything else → error.
func probeSuiteFormula(ctx context.Context, formula string) (installed bool, version string, err error) {
	args := []string{"list", "--formula", "--versions", formula}
	out, diagnostic, code, runErr := proc.RunCaptured(ctx, brewBinary, args...)
	switch {
	case runErr != nil:
		return false, "", fmt.Errorf(brewInventoryCommandErrorFmt, brewBinary+" "+argvString(args...), runErr)
	case code == 0:
		return true, parseBrewVersion(string(out)), nil
	case code == 1:
		return false, "", nil
	}
	return false, "", inventoryExitError(args, code, diagnostic)
}

func inventoryExitError(args []string, code int, diagnostic []byte) error {
	err := fmt.Errorf(brewInventoryExitFmt, brewBinary+" "+argvString(args...), code)
	if detail := strings.TrimSpace(string(diagnostic)); detail != "" {
		err = fmt.Errorf(brewInventoryDiagnosticFmt, err, detail)
	}
	return err
}

// probeInstalledVersion returns the exit-code install fact (installed = the
// command exited 0 — empty stdout still counts as installed) and the parsed
// version string.
//
// `brew list --versions <formula>` exits 0 with `<name> <version...>` on stdout
// when installed, and exits 1 with empty stdout when not. Any non-nil
// captured-error is treated as "not installed" — covering both the exit-1 path and
// the rare ErrNotFound path (brew itself missing — the caller should have checked).
// The version is parseBrewVersion's max across kegs, "" on an empty/unexpected
// shape (best-effort; an unknown version suppresses only a digest entry, never an
// upgrade). One brew call powers both facts (Constitution I — proc, not raw exec;
// code-quality.md — never parse streamed foreground output, and split on
// whitespace rather than a regex). Callers that need only the boolean or the
// version use the thin isInstalled/installedVersion wrappers.
func probeInstalledVersion(ctx context.Context, formula string) (installed bool, version string) {
	out, err := proc.Run(ctx, brewBinary, "list", "--formula", "--versions", formula)
	if err != nil {
		return false, ""
	}
	return true, parseBrewVersion(string(out))
}

// installedVersion returns just the parsed installed version for a formula (""
// when not installed or unparseable). A thin wrapper over probeInstalledVersion
// for callers (the changelog no-range forms, the post-upgrade re-query) that only
// need the version and treat "" as "unknown".
func installedVersion(ctx context.Context, formula string) string {
	_, v := probeInstalledVersion(ctx, formula)
	return v
}

// parseBrewVersion extracts the installed version from `brew list --formula
// --versions` stdout (`<leaf> <version...>` on the first non-empty line). Returns
// "" when the output is empty or carries no version field. Whitespace split,
// never a regex (code-quality.md anti-pattern).
//
// A formula with multiple kegs installed lists every version on the line
// (`tu 0.6.2 0.6.4`) in ARBITRARY order, so fields[1] can be the oldest keg, not
// the current one. We pick the MAX across fields[1:] by the toolkit's numeric
// version compare (changelog.CompareVer) so a multi-keg host reports the version
// an upgrade would land on, never a stale/suppressed transition.
func parseBrewVersion(out string) string {
	line := strings.TrimSpace(out)
	if line == "" {
		return ""
	}
	if nl := strings.IndexByte(line, '\n'); nl >= 0 {
		line = strings.TrimSpace(line[:nl])
	}
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return ""
	}
	max := fields[1]
	for _, v := range fields[2:] {
		if changelog.CompareVer(v, max) > 0 {
			max = v
		}
	}
	return max
}
