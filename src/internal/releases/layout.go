// Package releases implements shll's direct GitHub Release installation
// engine: managed directory layout, GitHub Releases API resolution with
// versions.json fallback, fail-closed SHA256 verification, pure-Go tarball
// extraction, atomic symlink swaps, bounded parallel downloads, and managed
// tmux >= 3.8 metadata.
//
// All net/http usage for direct installs stays isolated in this package so
// src/cmd/shll never imports net/http directly (Constitution I / TestCmdShllNoNetHTTP).
// No database or persistent state file is created (Constitution II): installed
// state is derived directly from <shll-home>/libexec/<tool>/current symlinks.
package releases

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

const (
	// EnvShllHome overrides the managed shll root directory (test/custom seam).
	EnvShllHome = "SHLL_HOME"
	envXDGData  = "XDG_DATA_HOME"
	envHome     = "HOME"

	dirBin      = "bin"
	dirLibexec  = "libexec"
	linkCurrent = "current"

	dirPerm = 0o755
)

var symlinkSeq atomic.Uint64

// SymlinkSpec describes one user-facing symlink inside <shll-home>/bin/ pointing
// into ../libexec/<tool>/current/<TargetBin>.
type SymlinkSpec struct {
	LinkName  string
	TargetBin string
}

// ManagedHome resolves the managed shll root directory:
//  1. $SHLL_HOME if set and non-empty
//  2. $XDG_DATA_HOME/shll if $XDG_DATA_HOME is set and non-empty
//  3. $HOME/.local/share/shll
func ManagedHome() (string, error) {
	if v := strings.TrimSpace(os.Getenv(EnvShllHome)); v != "" {
		return filepath.Clean(v), nil
	}
	if xdg := strings.TrimSpace(os.Getenv(envXDGData)); xdg != "" {
		return filepath.Join(filepath.Clean(xdg), "shll"), nil
	}
	home := strings.TrimSpace(os.Getenv(envHome))
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
	}
	return filepath.Join(filepath.Clean(home), ".local", "share", "shll"), nil
}

// BinDir returns <home>/bin.
func BinDir(home string) string {
	return filepath.Join(home, dirBin)
}

// LibexecDir returns <home>/libexec.
func LibexecDir(home string) string {
	return filepath.Join(home, dirLibexec)
}

// ToolLibexecDir returns <home>/libexec/<tool>.
func ToolLibexecDir(home, tool string) string {
	return filepath.Join(home, dirLibexec, tool)
}

// ToolVersionDir returns <home>/libexec/<tool>/<version> (with leading v stripped).
func ToolVersionDir(home, tool, version string) string {
	return filepath.Join(home, dirLibexec, tool, normalizeVersionDir(version))
}

// ToolCurrentLink returns <home>/libexec/<tool>/current.
func ToolCurrentLink(home, tool string) string {
	return filepath.Join(home, dirLibexec, tool, linkCurrent)
}

// normalizeVersionDir normalizes a version string into a clean directory name
// under libexec/<tool>/ by stripping a leading 'v' and rejecting path separators.
func normalizeVersionDir(version string) string {
	v := strings.TrimSpace(version)
	v = strings.TrimPrefix(v, "v")
	return v
}

func validateVersionDir(ver string) error {
	if ver == "" || ver == "." || ver == ".." || strings.ContainsAny(ver, `/\`) {
		return fmt.Errorf("invalid version directory name %q", ver)
	}
	return nil
}

// InstalledVersion derives a tool's installed version directly from the
// <home>/libexec/<tool>/current symlink target and verifies that primaryBin
// exists under that target directory. Returns ("", false) when absent or broken.
func InstalledVersion(home, tool, primaryBin string) (string, bool) {
	if home == "" || tool == "" || primaryBin == "" {
		return "", false
	}
	curLink := ToolCurrentLink(home, tool)
	target, err := os.Readlink(curLink)
	if err != nil {
		return "", false
	}
	ver := strings.TrimSpace(target)
	if err := validateVersionDir(ver); err != nil {
		return "", false
	}
	binPath := filepath.Join(ToolLibexecDir(home, tool), ver, primaryBin)
	info, err := os.Stat(binPath)
	if err != nil || info.IsDir() {
		return "", false
	}
	return ver, true
}

// StagingDir creates a fresh temporary staging directory inside
// <home>/libexec/<tool>/ so os.Rename into the final version directory stays on
// the same filesystem (no EXDEV).
func StagingDir(home, tool string) (string, error) {
	toolDir := ToolLibexecDir(home, tool)
	if err := os.MkdirAll(toolDir, dirPerm); err != nil {
		return "", fmt.Errorf("create tool libexec dir: %w", err)
	}
	dir, err := os.MkdirTemp(toolDir, ".staging-*")
	if err != nil {
		return "", fmt.Errorf("create staging dir: %w", err)
	}
	return dir, nil
}

// AtomicSwap moves stagingDir into <home>/libexec/<tool>/<ver>/, atomically
// flips <home>/libexec/<tool>/current -> <ver>, atomically creates/updates each
// <home>/bin/<LinkName> -> ../libexec/<tool>/current/<TargetBin> symlink, and
// prunes older version directories under <home>/libexec/<tool>/.
func AtomicSwap(home, tool, version, stagingDir string, symlinks []SymlinkSpec) error {
	ver := normalizeVersionDir(version)
	if err := validateVersionDir(ver); err != nil {
		return err
	}
	toolDir := ToolLibexecDir(home, tool)
	if err := os.MkdirAll(toolDir, dirPerm); err != nil {
		return fmt.Errorf("create tool dir: %w", err)
	}
	binDir := BinDir(home)
	if err := os.MkdirAll(binDir, dirPerm); err != nil {
		return fmt.Errorf("create bin dir: %w", err)
	}

	versionDir := filepath.Join(toolDir, ver)
	var backupDir string
	if _, err := os.Lstat(versionDir); err == nil {
		backupDir = filepath.Join(toolDir, fmt.Sprintf(".replacing-%s-%d", ver, symlinkSeq.Add(1)))
		if err := os.Rename(versionDir, backupDir); err != nil {
			return fmt.Errorf("move existing version dir aside: %w", err)
		}
	}

	if err := os.Rename(stagingDir, versionDir); err != nil {
		if backupDir != "" {
			_ = os.Rename(backupDir, versionDir)
		}
		return fmt.Errorf("install version dir %s: %w", versionDir, err)
	}

	curLink := ToolCurrentLink(home, tool)
	if err := atomicSymlink(ver, curLink); err != nil {
		return fmt.Errorf("flip current symlink for %s: %w", tool, err)
	}

	for _, s := range symlinks {
		if s.LinkName == "" || s.TargetBin == "" {
			continue
		}
		relTarget := filepath.ToSlash(filepath.Join("..", dirLibexec, tool, linkCurrent, s.TargetBin))
		linkPath := filepath.Join(binDir, s.LinkName)
		if err := atomicSymlink(relTarget, linkPath); err != nil {
			return fmt.Errorf("link %s: %w", s.LinkName, err)
		}
	}

	pruneOldVersions(toolDir, ver)
	return nil
}

// atomicSymlink creates a temporary symlink next to linkPath and renames it over
// linkPath, making the swap atomic via rename(2).
func atomicSymlink(target, linkPath string) error {
	dir := filepath.Dir(linkPath)
	base := filepath.Base(linkPath)
	tmpLink := filepath.Join(dir, fmt.Sprintf(".tmp-%s-%d-%d", base, os.Getpid(), symlinkSeq.Add(1)))
	if err := os.Symlink(target, tmpLink); err != nil {
		return err
	}
	if err := os.Rename(tmpLink, linkPath); err != nil {
		_ = os.Remove(tmpLink)
		return err
	}
	return nil
}

// pruneOldVersions removes every entry under toolDir except linkCurrent and
// activeVer (including stale staging dirs and prior version directories).
func pruneOldVersions(toolDir, activeVer string) {
	entries, err := os.ReadDir(toolDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == linkCurrent || name == activeVer {
			continue
		}
		_ = os.RemoveAll(filepath.Join(toolDir, name))
	}
}

// ListManagedTools returns the tool names present under <home>/libexec/
// (ignoring hidden temporary directories). Returns nil, nil when libexec/ does
// not exist.
func ListManagedTools(home string) ([]string, error) {
	entries, err := os.ReadDir(LibexecDir(home))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var tools []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || !e.IsDir() {
			continue
		}
		tools = append(tools, name)
	}
	return tools, nil
}

// RemoveManagedTool removes <home>/bin/<name> symlinks that point into
// libexec/<tool>/ and removes <home>/libexec/<tool>/.
func RemoveManagedTool(home, tool string, binNames []string) error {
	binDir := BinDir(home)
	marker := filepath.ToSlash(filepath.Join(dirLibexec, tool)) + "/"
	for _, name := range binNames {
		if name == "" {
			continue
		}
		linkPath := filepath.Join(binDir, name)
		target, err := os.Readlink(linkPath)
		if err != nil {
			continue
		}
		if strings.Contains(filepath.ToSlash(target), marker) {
			if err := os.Remove(linkPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("remove %s: %w", linkPath, err)
			}
		}
	}
	toolDir := ToolLibexecDir(home, tool)
	if err := os.RemoveAll(toolDir); err != nil {
		return fmt.Errorf("remove %s: %w", toolDir, err)
	}
	return nil
}

// RemoveEmptyManagedDirs prunes empty bin/, libexec/, and <home> directories
// after uninstall. Errors are ignored because a directory with user-added files
// is intentionally preserved.
func RemoveEmptyManagedDirs(home string) {
	_ = os.Remove(BinDir(home))
	_ = os.Remove(LibexecDir(home))
	_ = os.Remove(home)
}
