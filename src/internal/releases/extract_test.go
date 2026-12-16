package releases

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type tarEntrySpec struct {
	name     string
	typeflag byte
	body     string
	mode     int64
	linkname string
}

func writeTestTarGz(t *testing.T, path string, entries []tarEntrySpec) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	defer gz.Close()
	tw := tar.NewWriter(gz)
	defer tw.Close()

	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		mode := e.mode
		if mode == 0 {
			if tf == tar.TypeDir {
				mode = 0o755
			} else {
				mode = 0o644
			}
		}
		hdr := &tar.Header{
			Name:     e.name,
			Typeflag: tf,
			Mode:     mode,
			Size:     int64(len(e.body)),
			Linkname: e.linkname,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if tf == tar.TypeReg && len(e.body) > 0 {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestExtractTarGz_MultiFileBundleAndExecPerms(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "tu.tar.gz")
	writeTestTarGz(t, archive, []tarEntrySpec{
		{name: "tu", body: "#!/bin/sh\necho tu\n", mode: 0o644}, // verify exec perm forced
		{name: "vendor/", typeflag: tar.TypeDir},
		{name: "vendor/script.sh", body: "echo dep\n", mode: 0o755},
		{name: "tu.default.conf", body: "key=val\n", mode: 0o644},
	})

	dest := filepath.Join(dir, "out")
	if err := ExtractTarGz(archive, dest, []string{"tu"}); err != nil {
		t.Fatalf("ExtractTarGz err = %v", err)
	}

	info, err := os.Stat(filepath.Join(dest, "tu"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&0o111 == 0 {
		t.Errorf("tu mode = %v, expected executable bit", info.Mode())
	}
	vendorData, err := os.ReadFile(filepath.Join(dest, "vendor", "script.sh"))
	if err != nil || string(vendorData) != "echo dep\n" {
		t.Errorf("vendor/script.sh = (%q, %v)", string(vendorData), err)
	}
	confData, err := os.ReadFile(filepath.Join(dest, "tu.default.conf"))
	if err != nil || string(confData) != "key=val\n" {
		t.Errorf("tu.default.conf = (%q, %v)", string(confData), err)
	}
}

func TestExtractTarGz_SingleWrapperDir(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "fab.tar.gz")
	writeTestTarGz(t, archive, []tarEntrySpec{
		{name: "fab-kit-0.5.0/", typeflag: tar.TypeDir},
		{name: "fab-kit-0.5.0/fab", body: "fab-bin", mode: 0o755},
		{name: "fab-kit-0.5.0/fab-kit", body: "fabkit-bin", mode: 0o755},
	})

	dest := filepath.Join(dir, "out")
	if err := ExtractTarGz(archive, dest, []string{"fab", "fab-kit"}); err != nil {
		t.Fatalf("ExtractTarGz wrapper err = %v", err)
	}
	for _, bin := range []string{"fab", "fab-kit"} {
		if _, err := os.Stat(filepath.Join(dest, bin)); err != nil {
			t.Errorf("missing %s at root after stripping wrapper: %v", bin, err)
		}
	}
}

func TestExtractTarGz_SecurityRejections(t *testing.T) {
	cases := []struct {
		name    string
		entries []tarEntrySpec
	}{
		{
			name:    "dotdot traversal",
			entries: []tarEntrySpec{{name: "../evil", body: "bad"}},
		},
		{
			name:    "nested dotdot traversal",
			entries: []tarEntrySpec{{name: "sub/../../evil", body: "bad"}},
		},
		{
			name:    "absolute path",
			entries: []tarEntrySpec{{name: "/tmp/evil", body: "bad"}},
		},
		{
			name:    "escaping symlink",
			entries: []tarEntrySpec{{name: "escape", typeflag: tar.TypeSymlink, linkname: "../../etc/passwd"}},
		},
		{
			name:    "absolute symlink",
			entries: []tarEntrySpec{{name: "abs", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"}},
		},
		{
			name: "symlink parent attack",
			entries: []tarEntrySpec{
				{name: "sub", typeflag: tar.TypeSymlink, linkname: "."},
				{name: "sub/file", body: "x"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			archive := filepath.Join(dir, "bad.tar.gz")
			writeTestTarGz(t, archive, tc.entries)
			err := ExtractTarGz(archive, filepath.Join(dir, "dest"), nil)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestExtractTarGz_MissingDeclaredBinary(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "empty.tar.gz")
	writeTestTarGz(t, archive, []tarEntrySpec{{name: "other", body: "x"}})
	err := ExtractTarGz(archive, filepath.Join(dir, "dest"), []string{"wt"})
	if err == nil || !strings.Contains(err.Error(), `"wt"`) {
		t.Fatalf("expected missing binary error for wt, got %v", err)
	}
}
