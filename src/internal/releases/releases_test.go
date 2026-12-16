package releases

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sahil87/shll/internal/versions"
)

func buildTestTarGzBytes(t *testing.T, entries []tarEntrySpec) ([]byte, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "test.tar.gz")
	writeTestTarGz(t, p, entries)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:])
}

func noSleep(_ context.Context, _ time.Duration) error { return nil }

func TestResolveAndInstall_GitHubAPIWithDigestAndToken(t *testing.T) {
	tarBytes, hexDigest := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "wt", body: "#!/bin/sh\necho wt\n", mode: 0o755},
	})

	var gotAuth string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/sahil87/wt/releases/latest":
			gotAuth = r.Header.Get("Authorization")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.4.2",
				"assets": []map[string]any{
					{
						"name":                 "wt-linux-amd64.tar.gz",
						"browser_download_url": srv.URL + "/download/wt-linux-amd64.tar.gz",
						"digest":               "sha256:" + hexDigest,
					},
				},
			})
		case "/download/wt-linux-amd64.tar.gz":
			_, _ = w.Write(tarBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv(envGitHubToken, "secret-tok")
	restore := SetTransportForTest(srv.URL, srv.URL, srv.Client(), noSleep, func(context.Context) (versions.Manifest, error) {
		return versions.Manifest{}, errors.New("should not call manifest")
	})
	defer restore()
	restorePlat := SetPlatformForTest("linux", "amd64")
	defer restorePlat()

	spec := ToolSpec{
		Name:           "wt",
		Repo:           "wt",
		TarballPattern: "wt-{os}-{arch}.tar.gz",
		Binaries:       []string{"wt"},
		Symlinks:       []SymlinkSpec{{LinkName: "wt", TargetBin: "wt"}},
	}

	home := t.TempDir()
	res := InstallAll(context.Background(), home, []InstallRequest{{Spec: spec}}, nil)
	if len(res) != 1 || res[0].Err != nil {
		t.Fatalf("InstallAll failed: %+v", res)
	}
	if gotAuth != "Bearer secret-tok" {
		t.Errorf("Authorization = %q, want Bearer secret-tok", gotAuth)
	}
	ver, ok := InstalledVersion(home, "wt", "wt")
	if !ok || ver != "0.4.2" {
		t.Errorf("InstalledVersion = (%q, %v), want (0.4.2, true)", ver, ok)
	}
}

func TestResolveAndInstall_FallbackVersionsManifestAndSHA256SUMS(t *testing.T) {
	tarBytes, hexDigest := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "fab", body: "fab-bin", mode: 0o755},
		{name: "fab-kit", body: "fabkit-bin", mode: 0o755},
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/sahil87/fab-kit/releases/latest":
			http.Error(w, "rate limit", http.StatusForbidden)
		case "/sahil87/fab-kit/releases/download/v1.2.3/checksums.txt":
			http.NotFound(w, r)
		case "/sahil87/fab-kit/releases/download/v1.2.3/SHA256SUMS":
			fmt.Fprintf(w, "%s  brew-darwin-arm64.tar.gz\n", hexDigest)
		case "/sahil87/fab-kit/releases/download/v1.2.3/brew-darwin-arm64.tar.gz":
			_, _ = w.Write(tarBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	restore := SetTransportForTest(srv.URL, srv.URL, srv.Client(), noSleep, func(context.Context) (versions.Manifest, error) {
		return versions.Manifest{
			Schema: 1,
			Tools: map[string]versions.ManifestTool{
				"fab-kit": {Latest: "1.2.3"},
			},
		}, nil
	})
	defer restore()
	restorePlat := SetPlatformForTest("darwin", "arm64")
	defer restorePlat()

	spec := ToolSpec{
		Name:           "fab-kit",
		Repo:           "fab-kit",
		TarballPattern: "brew-{os}-{arch}.tar.gz",
		Binaries:       []string{"fab", "fab-kit"},
		Symlinks: []SymlinkSpec{
			{LinkName: "fab", TargetBin: "fab"},
			{LinkName: "fab-kit", TargetBin: "fab-kit"},
		},
	}

	home := t.TempDir()
	res := InstallAll(context.Background(), home, []InstallRequest{{Spec: spec}}, nil)
	if len(res) != 1 || res[0].Err != nil {
		t.Fatalf("InstallAll fallback failed: %+v", res)
	}
	if ver, ok := InstalledVersion(home, "fab-kit", "fab-kit"); !ok || ver != "1.2.3" {
		t.Errorf("InstalledVersion = (%q, %v), want (1.2.3, true)", ver, ok)
	}
}

func TestVerifyAndInstall_FailClosedOnChecksumMismatch(t *testing.T) {
	tarBytes, _ := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "gig", body: "gig-v1", mode: 0o755},
	})

	var downloadHits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download/gig.tar.gz":
			downloadHits.Add(1)
			_, _ = w.Write(tarBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	restore := SetTransportForTest(srv.URL, srv.URL, srv.Client(), noSleep, nil)
	defer restore()

	home := t.TempDir()
	// Pre-seed existing v0.1.0 to verify mismatch leaves it completely untouched.
	stage, err := StagingDir(home, "gig")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "gig"), []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	spec := ToolSpec{
		Name:           "gig",
		Repo:           "gig",
		TarballPattern: "gig-{os}-{arch}.tar.gz",
		Binaries:       []string{"gig"},
		Symlinks:       []SymlinkSpec{{LinkName: "gig", TargetBin: "gig"}},
	}
	if err := AtomicSwap(home, "gig", "0.1.0", stage, spec.Symlinks); err != nil {
		t.Fatal(err)
	}

	badResolved := ResolvedRelease{
		Tool:        "gig",
		Repo:        "gig",
		Tag:         "v0.2.0",
		Version:     "0.2.0",
		TarballName: "gig.tar.gz",
		TarballURL:  srv.URL + "/download/gig.tar.gz",
		Digest:      "sha256:0000000000000000000000000000000000000000000000000000000000000000",
	}
	_, err = VerifyAndInstall(context.Background(), home, spec, badResolved)
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("err = %v, want ErrChecksumMismatch", err)
	}
	if downloadHits.Load() != 1 {
		t.Errorf("downloadHits = %d, want 1 (checksum mismatch must NOT retry)", downloadHits.Load())
	}
	if ver, ok := InstalledVersion(home, "gig", "gig"); !ok || ver != "0.1.0" {
		t.Errorf("existing install altered after mismatch: (%q, %v)", ver, ok)
	}
}

func TestVerifyAndInstall_FailClosedOnMissingDigest(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	restore := SetTransportForTest(srv.URL, srv.URL, srv.Client(), noSleep, nil)
	defer restore()

	home := t.TempDir()
	spec := ToolSpec{Name: "hop", Repo: "hop", Binaries: []string{"hop"}}
	_, err := VerifyAndInstall(context.Background(), home, spec, ResolvedRelease{
		Tool:          "hop",
		Tag:           "v0.1.0",
		Version:       "0.1.0",
		TarballName:   "hop-linux-amd64.tar.gz",
		TarballURL:    srv.URL + "/hop.tar.gz",
		ChecksumsURL:  srv.URL + "/checksums.txt",
		SHA256SUMSURL: srv.URL + "/SHA256SUMS",
	})
	if !errors.Is(err, ErrMissingDigest) {
		t.Fatalf("err = %v, want ErrMissingDigest", err)
	}
}

func TestDownloadRetryAndNoRetryOn404(t *testing.T) {
	tarBytes, hexDigest := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "idea", body: "idea-bin", mode: 0o755},
	})

	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/flaky.tar.gz":
			n := attempts.Add(1)
			if n < 3 {
				http.Error(w, "upstream 503", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write(tarBytes)
		case "/notfound.tar.gz":
			attempts.Add(1)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	restore := SetTransportForTest(srv.URL, srv.URL, srv.Client(), noSleep, nil)
	defer restore()

	home := t.TempDir()
	spec := ToolSpec{
		Name:     "idea",
		Repo:     "idea",
		Binaries: []string{"idea"},
		Symlinks: []SymlinkSpec{{LinkName: "idea", TargetBin: "idea"}},
	}
	res, err := VerifyAndInstall(context.Background(), home, spec, ResolvedRelease{
		Tool:        "idea",
		Tag:         "v0.3.0",
		Version:     "0.3.0",
		TarballName: "idea-linux-amd64.tar.gz",
		TarballURL:  srv.URL + "/flaky.tar.gz",
		Digest:      hexDigest,
	})
	if err != nil || res.Version != "0.3.0" {
		t.Fatalf("retry install failed: (%+v, %v)", res, err)
	}
	if attempts.Load() != 3 {
		t.Errorf("attempts = %d, want 3", attempts.Load())
	}

	attempts.Store(0)
	_, err = VerifyAndInstall(context.Background(), home, spec, ResolvedRelease{
		Tool:        "idea",
		Tag:         "v0.3.0",
		Version:     "0.3.0",
		TarballName: "idea-linux-amd64.tar.gz",
		TarballURL:  srv.URL + "/notfound.tar.gz",
		Digest:      hexDigest,
	})
	if err == nil {
		t.Fatal("expected 404 error")
	}
	if attempts.Load() != 1 {
		t.Errorf("404 attempts = %d, want 1 (404 must not retry)", attempts.Load())
	}
}

func TestInstallAll_ParallelConcurrencyBoundAndOrder(t *testing.T) {
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
		inFlight.Add(-1)

		name := r.URL.Path[1:]
		tarBytes, _ := buildTestTarGzBytes(t, []tarEntrySpec{{name: name, body: name, mode: 0o755}})
		_, _ = w.Write(tarBytes)
	}))
	defer srv.Close()

	restore := SetTransportForTest(srv.URL, srv.URL, srv.Client(), noSleep, nil)
	defer restore()

	var reqs []InstallRequest
	tools := []string{"t1", "t2", "t3", "t4", "t5", "t6", "t7"}
	for _, name := range tools {
		tarBytes, _ := buildTestTarGzBytes(t, []tarEntrySpec{{name: name, body: name, mode: 0o755}})
		sum := sha256.Sum256(tarBytes)
		reqs = append(reqs, InstallRequest{
			Spec: ToolSpec{
				Name:     name,
				Repo:     name,
				Binaries: []string{name},
				Symlinks: []SymlinkSpec{{LinkName: name, TargetBin: name}},
			},
			Resolved: ResolvedRelease{
				Tool:        name,
				Tag:         "v1.0.0",
				Version:     "1.0.0",
				TarballName: name + ".tar.gz",
				TarballURL:  srv.URL + "/" + name,
				Digest:      hex.EncodeToString(sum[:]),
			},
		})
	}

	home := t.TempDir()
	results := InstallAll(context.Background(), home, reqs, nil)
	if len(results) != len(tools) {
		t.Fatalf("len(results) = %d, want %d", len(results), len(tools))
	}
	for i, name := range tools {
		if results[i].Name != name || results[i].Err != nil {
			t.Errorf("results[%d] = %+v, want Name=%s Err=nil", i, results[i], name)
		}
	}
	if maxInFlight.Load() > defaultConcurrency {
		t.Errorf("maxInFlight = %d, exceeded bound %d", maxInFlight.Load(), defaultConcurrency)
	}
}

func TestResolveAndInstall_TmuxLatestDynamicVersion(t *testing.T) {
	tarBytes, hexDigest := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "tmux", body: "tmux-3.8a-hk2", mode: 0o755},
	})

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/sahil87/tmux/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v3.8a-hk2",
				"assets": []map[string]any{
					{
						"name":                 "tmux-3.8a-hk2-linux-amd64.tar.gz",
						"browser_download_url": srv.URL + "/download/tmux-3.8a-hk2-linux-amd64.tar.gz",
						"digest":               "sha256:" + hexDigest,
					},
				},
			})
		case "/download/tmux-3.8a-hk2-linux-amd64.tar.gz":
			_, _ = w.Write(tarBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	restore := SetTransportForTest(srv.URL, srv.URL, srv.Client(), noSleep, func(context.Context) (versions.Manifest, error) {
		return versions.Manifest{}, errors.New("manifest unused")
	})
	defer restore()
	restorePlat := SetPlatformForTest("linux", "amd64")
	defer restorePlat()

	rel, err := ResolveRelease(context.Background(), TmuxSpec())
	if err != nil {
		t.Fatalf("ResolveRelease err = %v", err)
	}
	if rel.Version != "3.8a-hk2" || rel.Tag != "v3.8a-hk2" || rel.TarballName != "tmux-3.8a-hk2-linux-amd64.tar.gz" {
		t.Fatalf("unexpected resolved release: %+v", rel)
	}

	home := t.TempDir()
	res := InstallAll(context.Background(), home, []InstallRequest{{Spec: TmuxSpec(), Resolved: rel}}, nil)
	if len(res) != 1 || res[0].Err != nil {
		t.Fatalf("InstallAll failed: %+v", res)
	}
	if ver, ok := InstalledVersion(home, "tmux", "tmux"); !ok || ver != "3.8a-hk2" {
		t.Errorf("InstalledVersion = (%q, %v), want (3.8a-hk2, true)", ver, ok)
	}
}

func TestResolveAndInstall_TmuxFallbackOnRateLimit(t *testing.T) {
	tarBytes, hexDigest := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "tmux", body: "tmux-3.8a-hk1", mode: 0o755},
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/sahil87/tmux/releases/latest":
			http.Error(w, "rate limit", http.StatusForbidden)
		case "/sahil87/tmux/releases/download/v3.8a-hk1/checksums.txt":
			fmt.Fprintf(w, "%s  tmux-3.8a-hk1-linux-amd64.tar.gz\n", hexDigest)
		case "/sahil87/tmux/releases/download/v3.8a-hk1/tmux-3.8a-hk1-linux-amd64.tar.gz":
			_, _ = w.Write(tarBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// versions.json succeeds but does NOT list tmux.
	restore := SetTransportForTest(srv.URL, srv.URL, srv.Client(), noSleep, func(context.Context) (versions.Manifest, error) {
		return versions.Manifest{
			Schema: 1,
			Tools: map[string]versions.ManifestTool{
				"wt": {Latest: "0.5.0"},
			},
		}, nil
	})
	defer restore()
	restorePlat := SetPlatformForTest("linux", "amd64")
	defer restorePlat()

	rel, err := ResolveRelease(context.Background(), TmuxSpec())
	if err != nil {
		t.Fatalf("ResolveRelease fallback err = %v", err)
	}
	if rel.Tag != "v3.8a-hk1" || rel.Version != "3.8a-hk1" || rel.TarballName != "tmux-3.8a-hk1-linux-amd64.tar.gz" {
		t.Fatalf("unexpected fallback resolved release: %+v", rel)
	}

	home := t.TempDir()
	res := InstallAll(context.Background(), home, []InstallRequest{{Spec: TmuxSpec(), Resolved: rel}}, nil)
	if len(res) != 1 || res[0].Err != nil {
		t.Fatalf("InstallAll fallback failed: %+v", res)
	}
	if ver, ok := InstalledVersion(home, "tmux", "tmux"); !ok || ver != "3.8a-hk1" {
		t.Errorf("InstalledVersion = (%q, %v), want (3.8a-hk1, true)", ver, ok)
	}
}
