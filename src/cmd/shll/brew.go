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

// hasBrew reports whether the brew binary is on PATH.
func hasBrew(ctx context.Context) bool {
	_, err := proc.Run(ctx, brewBinary, "--version")
	return !errors.Is(err, proc.ErrNotFound)
}

// brewTrustAvailable reports whether this Homebrew supports `brew trust`.
func brewTrustAvailable(ctx context.Context) bool {
	out, _, code, err := proc.RunCaptured(ctx, brewBinary, "trust", "--help")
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

const (
	brewInventoryCommandErrorFmt = "%s: %w"
	brewInventoryExitFmt         = "%s exited %d"
	brewInventoryDiagnosticFmt   = "%w: %s"
)

// installedTapFormulae maps each installed formula among formulas to its newest
// keg version via `brew list --formula --versions`.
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

// probeInstalledVersion returns whether formula is installed in Homebrew and its
// newest keg version.
func probeInstalledVersion(ctx context.Context, formula string) (installed bool, version string) {
	out, err := proc.Run(ctx, brewBinary, "list", "--formula", "--versions", formula)
	if err != nil {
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
