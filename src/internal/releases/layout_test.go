package releases

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManagedHome_Precedence(t *testing.T) {
	t.Setenv(EnvShllHome, "/tmp/custom-shll")
	t.Setenv(envXDGData, "/tmp/xdg-data")
	t.Setenv(envHome, "/tmp/home")

	got, err := ManagedHome()
	if err != nil {
		t.Fatalf("ManagedHome() err = %v", err)
	}
	if got != "/tmp/custom-shll" {
		t.Errorf("ManagedHome() = %q, want /tmp/custom-shll", got)
	}

	t.Setenv(EnvShllHome, "")
	got, err = ManagedHome()
	if err != nil {
		t.Fatalf("ManagedHome() err = %v", err)
	}
	if got != filepath.Join("/tmp/xdg-data", "shll") {
		t.Errorf("ManagedHome() = %q, want /tmp/xdg-data/shll", got)
	}

	t.Setenv(envXDGData, "")
	got, err = ManagedHome()
	if err != nil {
		t.Fatalf("ManagedHome() err = %v", err)
	}
	if got != filepath.Join("/tmp/home", ".local", "share", "shll") {
		t.Errorf("ManagedHome() = %q, want /tmp/home/.local/share/shll", got)
	}

	customEnv := func(vals map[string]string) func(string) string {
		return func(k string) string { return vals[k] }
	}
	got, err = ManagedHomeWithEnv(customEnv(map[string]string{
		EnvShllHome: "/tmp/env-shll",
		envXDGData:  "/tmp/xdg",
		envHome:     "/tmp/home",
	}))
	if err != nil || got != "/tmp/env-shll" {
		t.Errorf("ManagedHomeWithEnv(SHLL_HOME) = (%q, %v)", got, err)
	}
	got, err = ManagedHomeWithEnv(customEnv(map[string]string{
		envXDGData: "/tmp/env-xdg",
		envHome:    "/tmp/home",
	}))
	if err != nil || got != filepath.Join("/tmp/env-xdg", "shll") {
		t.Errorf("ManagedHomeWithEnv(XDG) = (%q, %v)", got, err)
	}
}

func TestAtomicSwap_And_InstalledVersion(t *testing.T) {
	home := t.TempDir()

	// Install v0.7.0 of tu with multi-file bundle (tu + vendor/ + tu.default.conf).
	stage1, err := StagingDir(home, "tu")
	if err != nil {
		t.Fatalf("StagingDir err = %v", err)
	}
	if err := os.WriteFile(filepath.Join(stage1, "tu"), []byte("v0.7.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stage1, "vendor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage1, "vendor", "dep.txt"), []byte("dep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage1, "tu.default.conf"), []byte("cfg"), 0o644); err != nil {
		t.Fatal(err)
	}

	symlinks := []SymlinkSpec{{LinkName: "tu", TargetBin: "tu"}}
	if err := AtomicSwap(home, "tu", "v0.7.0", stage1, symlinks); err != nil {
		t.Fatalf("AtomicSwap v0.7.0 err = %v", err)
	}

	ver, ok := InstalledVersion(home, "tu", "tu")
	if !ok || ver != "0.7.0" {
		t.Fatalf("InstalledVersion = (%q, %v), want (0.7.0, true)", ver, ok)
	}
	curTarget, err := os.Readlink(ToolCurrentLink(home, "tu"))
	if err != nil || curTarget != "0.7.0" {
		t.Fatalf("current symlink = (%q, %v), want 0.7.0", curTarget, err)
	}
	binTarget, err := os.Readlink(filepath.Join(BinDir(home), "tu"))
	if err != nil || binTarget != "../libexec/tu/current/tu" {
		t.Fatalf("bin/tu symlink = (%q, %v), want ../libexec/tu/current/tu", binTarget, err)
	}

	// Upgrade to v0.8.0 and verify old version dir (0.7.0) is pruned.
	stage2, err := StagingDir(home, "tu")
	if err != nil {
		t.Fatalf("StagingDir 2 err = %v", err)
	}
	if err := os.WriteFile(filepath.Join(stage2, "tu"), []byte("v0.8.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := AtomicSwap(home, "tu", "0.8.0", stage2, symlinks); err != nil {
		t.Fatalf("AtomicSwap 0.8.0 err = %v", err)
	}

	ver, ok = InstalledVersion(home, "tu", "tu")
	if !ok || ver != "0.8.0" {
		t.Fatalf("InstalledVersion after upgrade = (%q, %v), want (0.8.0, true)", ver, ok)
	}
	if _, err := os.Stat(ToolVersionDir(home, "tu", "0.7.0")); !os.IsNotExist(err) {
		t.Errorf("old version dir 0.7.0 was not pruned; stat err = %v", err)
	}

	// Same-version reinstall succeeds cleanly.
	stage3, err := StagingDir(home, "tu")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage3, "tu"), []byte("v0.8.0-re"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := AtomicSwap(home, "tu", "0.8.0", stage3, symlinks); err != nil {
		t.Fatalf("AtomicSwap same-version err = %v", err)
	}
	gotBin, err := os.ReadFile(filepath.Join(BinDir(home), "tu"))
	if err != nil || string(gotBin) != "v0.8.0-re" {
		t.Errorf("reinstalled bin/tu content = (%q, %v), want v0.8.0-re", string(gotBin), err)
	}
}

func TestRemoveManagedTool_PreservesUnrelatedBin(t *testing.T) {
	home := t.TempDir()
	stage, err := StagingDir(home, "hexokit")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "hexokit"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	symlinks := []SymlinkSpec{
		{LinkName: "hexokit", TargetBin: "hexokit"},
		{LinkName: "xk", TargetBin: "hexokit"},
	}
	if err := AtomicSwap(home, "hexokit", "1.0.0", stage, symlinks); err != nil {
		t.Fatal(err)
	}

	// Place an unrelated symlink in bin/ that does NOT point to libexec/hexokit/.
	unrelated := filepath.Join(BinDir(home), "custom")
	if err := os.Symlink("/usr/bin/true", unrelated); err != nil {
		t.Fatal(err)
	}

	if err := RemoveManagedTool(home, "hexokit", []string{"hexokit", "xk", "custom"}); err != nil {
		t.Fatalf("RemoveManagedTool err = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(BinDir(home), "hexokit")); !os.IsNotExist(err) {
		t.Errorf("bin/hexokit should be removed, err = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(BinDir(home), "xk")); !os.IsNotExist(err) {
		t.Errorf("bin/xk should be removed, err = %v", err)
	}
	if _, err := os.Lstat(unrelated); err != nil {
		t.Errorf("unrelated bin/custom should be preserved, err = %v", err)
	}
	if _, err := os.Stat(ToolLibexecDir(home, "hexokit")); !os.IsNotExist(err) {
		t.Errorf("libexec/hexokit should be removed, err = %v", err)
	}
}
