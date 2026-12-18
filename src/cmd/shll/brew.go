package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/shllai/shll-cli/internal/changelog"
	"github.com/shllai/shll-cli/internal/proc"
)

// brewBinary is the Homebrew CLI name. Named constant so callers do not open-code it.
const brewBinary = "brew"

// brewQuietEnv suppresses Homebrew's automatic update check on read-only probes
// and legacy cleanup calls. Intentionally omits HOMEBREW_NO_INSTALL_FROM_API=1
// because modern Homebrew reacts to that variable by git-cloning homebrew/core (~1.5GB).
var brewQuietEnv = []string{"HOMEBREW_NO_AUTO_UPDATE=1"}

// runStreamedChild runs one write-phase child via the null-stdin streamed-tail
// transport: output tees live to the run's writers, and a still-waiting
// heartbeat lands on stderr whenever the child has been silent for
// childSilenceHeartbeat.
func runStreamedChild(ctx context.Context, stdout, stderr io.Writer, argv ...string) (int, error) {
	return runStreamedChildWithHeartbeat(ctx, stdout, stderr, childSilenceHeartbeat, heartbeatPollInterval, argv...)
}

func runStreamedChildEnv(ctx context.Context, stdout, stderr io.Writer, env []string, argv ...string) (int, error) {
	return runStreamedChildWithHeartbeatEnv(ctx, stdout, stderr, childSilenceHeartbeat, heartbeatPollInterval, env, argv...)
}

// shllFormula is the legacy Homebrew formula for shll itself, used for legacy
// migration cleanup and uninstall.
const shllFormula = formulaPrefix + "shll"

// checkLegacyBrewTap runs a single quiet `brew tap` check (stderr captured,
// HOMEBREW_NO_AUTO_UPDATE=1) to report whether the legacy sahil87/tap is
// tapped. Returns (false, nil) when brew is absent on PATH or sahil87/tap is
// not tapped, (true, nil) when sahil87/tap is tapped, and (false, err) on a
// non-zero exit or non-ErrNotFound transport error.
func checkLegacyBrewTap(ctx context.Context) (bool, error) {
	args := []string{"tap"}
	out, diagnostic, code, runErr := proc.RunCapturedEnv(ctx, brewQuietEnv, brewBinary, args...)
	if errors.Is(runErr, proc.ErrNotFound) {
		return false, nil
	}
	if runErr != nil {
		return false, fmt.Errorf(brewInventoryCommandErrorFmt, brewBinary+" "+argvString(args...), runErr)
	}
	if code != 0 {
		return false, inventoryExitError(args, code, diagnostic)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(line) == tapName {
			return true, nil
		}
	}
	return false, nil
}

// hasLegacyBrewTap reports whether Homebrew is present and sahil87/tap is
// tapped, degrading to false on any error.
func hasLegacyBrewTap(ctx context.Context) bool {
	tapped, err := checkLegacyBrewTap(ctx)
	return err == nil && tapped
}

// newLegacyBrewTapChecker returns a per-invocation, concurrency-safe predicate
// that invokes `brew tap` at most once (lazily, on first call). Scoped to one
// command invocation so no state persists between invocations (Constitution II).
func newLegacyBrewTapChecker(ctx context.Context) func() bool {
	var once sync.Once
	var tapped bool
	return func() bool {
		once.Do(func() {
			tapped = hasLegacyBrewTap(ctx)
		})
		return tapped
	}
}

// brewTrustAvailable reports whether this Homebrew supports `brew trust`.
func brewTrustAvailable(ctx context.Context) bool {
	out, _, code, err := proc.RunCapturedEnv(ctx, brewQuietEnv, brewBinary, "trust", "--help")
	if err != nil || code != 0 {
		return false
	}
	return strings.Contains(string(out), "trust")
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

// brewTrustList reads Homebrew's current tap and formula trust records.
func brewTrustList(ctx context.Context) (brewTrustState, bool) {
	out, _, code, err := proc.RunCapturedEnv(ctx, brewQuietEnv, brewBinary, "trust", "--json=v1")
	if err != nil || code != 0 {
		return brewTrustState{}, false
	}
	var state brewTrustState
	if err := json.Unmarshal(out, &state); err != nil {
		return brewTrustState{}, false
	}
	return state, true
}

const (
	brewInventoryCommandErrorFmt = "%s: %w"
	brewInventoryExitFmt         = "%s exited %d"
	brewInventoryDiagnosticFmt   = "%w: %s"
)

// installedTapFormulae maps each installed formula among formulas to its newest
// keg version via `brew list --formula --versions`, gated on checkLegacyBrewTap
// so non-tap hosts execute zero per-formula probes.
func installedTapFormulae(ctx context.Context, formulas []string) (map[string]string, error) {
	tapped, err := checkLegacyBrewTap(ctx)
	if err != nil {
		return nil, err
	}
	versions := make(map[string]string)
	if !tapped {
		return versions, nil
	}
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

// suiteFormulae lists shll's own formula followed by every brew-managed Roster formula.
func suiteFormulae() []string {
	formulas := []string{shllFormula}
	for _, t := range Roster {
		if t.brewManaged() {
			formulas = append(formulas, t.Formula)
		}
	}
	return formulas
}

func probeSuiteFormula(ctx context.Context, formula string) (installed bool, version string, err error) {
	args := []string{"list", "--formula", "--versions", formula}
	out, diagnostic, code, runErr := proc.RunCapturedEnv(ctx, brewQuietEnv, brewBinary, args...)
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

// probeInstalledVersion returns whether formula is installed in Homebrew and its
// newest keg version. Uses TransportCaptureAll with brewQuietEnv so brew stderr
// never leaks to the user terminal.
func probeInstalledVersion(ctx context.Context, formula string) (installed bool, version string) {
	out, _, code, runErr := proc.RunCapturedEnv(ctx, brewQuietEnv, brewBinary, "list", "--formula", "--versions", formula)
	if runErr != nil || code != 0 {
		return false, ""
	}
	return true, parseBrewVersion(string(out))
}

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
