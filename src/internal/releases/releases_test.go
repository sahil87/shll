package releases

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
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

func TestResolveAndInstall_RedirectAndChecksums(t *testing.T) {
	tarBytes, hexDigest := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "wt", body: "#!/bin/sh\necho wt\n", mode: 0o755},
	})

	var followedTagPage atomic.Bool
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/shllai/wt/releases/latest":
			w.Header().Set("Location", srv.URL+"/shllai/wt/releases/tag/v0.3.15")
			w.WriteHeader(http.StatusFound)
		case "/shllai/wt/releases/tag/v0.3.15":
			followedTagPage.Store(true)
			w.WriteHeader(http.StatusOK)
		case "/shllai/wt/releases/download/v0.3.15/checksums.txt":
			fmt.Fprintf(w, "%s  wt-linux-amd64.tar.gz\n", hexDigest)
		case "/shllai/wt/releases/download/v0.3.15/wt-linux-amd64.tar.gz":
			_, _ = w.Write(tarBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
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
	if followedTagPage.Load() {
		t.Error("LatestTag must NOT follow the redirect to the HTML release tag page")
	}
	ver, ok := InstalledVersion(home, "wt", "wt")
	if !ok || ver != "0.3.15" {
		t.Errorf("InstalledVersion = (%q, %v), want (0.3.15, true)", ver, ok)
	}
}

func TestResolveAndInstall_SHA256SUMSFallback(t *testing.T) {
	tarBytes, hexDigest := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "fab", body: "fab-bin", mode: 0o755},
		{name: "fab-kit", body: "fabkit-bin", mode: 0o755},
	})

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/shllai/fab-kit/releases/latest":
			w.Header().Set("Location", srv.URL+"/shllai/fab-kit/releases/tag/v1.2.3")
			w.WriteHeader(http.StatusFound)
		case "/shllai/fab-kit/releases/download/v1.2.3/checksums.txt":
			http.NotFound(w, r)
		case "/shllai/fab-kit/releases/download/v1.2.3/SHA256SUMS":
			fmt.Fprintf(w, "%s  brew-darwin-arm64.tar.gz\n", hexDigest)
		case "/shllai/fab-kit/releases/download/v1.2.3/brew-darwin-arm64.tar.gz":
			_, _ = w.Write(tarBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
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
		t.Fatalf("InstallAll SHA256SUMS fallback failed: %+v", res)
	}
	if ver, ok := InstalledVersion(home, "fab-kit", "fab-kit"); !ok || ver != "1.2.3" {
		t.Errorf("InstalledVersion = (%q, %v), want (1.2.3, true)", ver, ok)
	}
}

func TestLatestTag_RetriesAndRejectsMalformedResponses(t *testing.T) {
	t.Run("retries on 429 and 503 then succeeds", func(t *testing.T) {
		var attempts atomic.Int32
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := attempts.Add(1)
			switch n {
			case 1:
				http.Error(w, "throttled", http.StatusTooManyRequests)
			case 2:
				http.Error(w, "upstream", http.StatusServiceUnavailable)
			default:
				w.Header().Set("Location", srv.URL+"/shllai/wt/releases/tag/v0.5.0")
				w.WriteHeader(http.StatusFound)
			}
		}))
		defer srv.Close()

		restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
		defer restore()

		tag, err := LatestTag(context.Background(), "wt")
		if err != nil {
			t.Fatalf("LatestTag err = %v", err)
		}
		if tag != "v0.5.0" {
			t.Errorf("tag = %q, want v0.5.0", tag)
		}
		if attempts.Load() != 3 {
			t.Errorf("attempts = %d, want 3", attempts.Load())
		}
	})

	cases := []struct {
		name     string
		status   int
		location func(base string) string
	}{
		{"200 captive portal", http.StatusOK, nil},
		{"404 not found", http.StatusNotFound, nil},
		{"302 missing location", http.StatusFound, nil},
		{"302 empty tag", http.StatusFound, func(base string) string { return base + "/shllai/wt/releases/tag/" }},
		{"302 slash in tag", http.StatusFound, func(base string) string { return base + "/shllai/wt/releases/tag/v1.0.0/extra" }},
		{"302 encoded slash in tag", http.StatusFound, func(base string) string { return base + "/shllai/wt/releases/tag/v1%2F2" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			var srv *httptest.Server
			srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if tc.location != nil {
					w.Header().Set("Location", tc.location(srv.URL))
				}
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()

			restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
			defer restore()

			_, err := LatestTag(context.Background(), "wt")
			if !errors.Is(err, ErrReleaseUnavailable) {
				t.Fatalf("err = %v, want ErrReleaseUnavailable", err)
			}
			if hits.Load() != 1 {
				t.Errorf("hits = %d, want 1 (non-retryable failure must not retry)", hits.Load())
			}
		})
	}
}

func TestLatestTag_Redirects(t *testing.T) {
	t.Run("direct 302 to release tag", func(t *testing.T) {
		var hits atomic.Int32
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			if r.URL.Path != "/shllai/wt/releases/latest" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Location", srv.URL+"/shllai/wt/releases/tag/v1.2.3")
			w.WriteHeader(http.StatusFound)
		}))
		defer srv.Close()

		restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
		defer restore()

		tag, err := LatestTag(context.Background(), "wt")
		if err != nil {
			t.Fatalf("LatestTag err = %v", err)
		}
		if tag != "v1.2.3" {
			t.Errorf("tag = %q, want v1.2.3", tag)
		}
		if hits.Load() != 1 {
			t.Errorf("hits = %d, want 1", hits.Load())
		}
	})

	t.Run("follows 301 repo-rename hop then 302 to release tag", func(t *testing.T) {
		var hits atomic.Int32
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			switch r.URL.Path {
			case "/shllai/shll/releases/latest":
				w.Header().Set("Location", srv.URL+"/shllai/shll-cli/releases/latest")
				w.WriteHeader(http.StatusMovedPermanently)
			case "/shllai/shll-cli/releases/latest":
				w.Header().Set("Location", srv.URL+"/shllai/shll-cli/releases/tag/v0.3.19")
				w.WriteHeader(http.StatusFound)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
		defer restore()

		tag, err := LatestTag(context.Background(), "shll")
		if err != nil {
			t.Fatalf("LatestTag err = %v", err)
		}
		if tag != "v0.3.19" {
			t.Errorf("tag = %q, want v0.3.19", tag)
		}
		if hits.Load() != 2 {
			t.Errorf("hits = %d, want 2", hits.Load())
		}
	})

	t.Run("follows up to 3 same-host redirects including relative path", func(t *testing.T) {
		var hits atomic.Int32
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			switch r.URL.Path {
			case "/shllai/old/releases/latest":
				w.Header().Set("Location", "/shllai/mid1/releases/latest")
				w.WriteHeader(http.StatusMovedPermanently)
			case "/shllai/mid1/releases/latest":
				w.Header().Set("Location", srv.URL+"/shllai/mid2/releases/latest")
				w.WriteHeader(http.StatusPermanentRedirect)
			case "/shllai/mid2/releases/latest":
				w.Header().Set("Location", "/shllai/final/releases/latest")
				w.WriteHeader(http.StatusMovedPermanently)
			case "/shllai/final/releases/latest":
				w.Header().Set("Location", "/shllai/final/releases/tag/v2.0.0")
				w.WriteHeader(http.StatusFound)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
		defer restore()

		tag, err := LatestTag(context.Background(), "old")
		if err != nil {
			t.Fatalf("LatestTag err = %v", err)
		}
		if tag != "v2.0.0" {
			t.Errorf("tag = %q, want v2.0.0", tag)
		}
		if hits.Load() != 4 {
			t.Errorf("hits = %d, want 4", hits.Load())
		}
	})

	t.Run("same-host redirect to non-redirect releases page fails closed", func(t *testing.T) {
		var hits atomic.Int32
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			switch r.URL.Path {
			case "/shllai/wt/releases/latest":
				w.Header().Set("Location", srv.URL+"/shllai/wt/releases")
				w.WriteHeader(http.StatusFound)
			case "/shllai/wt/releases":
				w.WriteHeader(http.StatusOK)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
		defer restore()

		_, err := LatestTag(context.Background(), "wt")
		if !errors.Is(err, ErrReleaseUnavailable) {
			t.Fatalf("err = %v, want ErrReleaseUnavailable", err)
		}
		if hits.Load() != 2 {
			t.Errorf("hits = %d, want 2", hits.Load())
		}
	})

	t.Run("rejects cross-host redirect", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			status   int
			location string
		}{
			{"301 rename to foreign host", http.StatusMovedPermanently, "https://evil.example/shllai/wt/releases/latest"},
			{"302 tag on foreign host", http.StatusFound, "https://evil.example/shllai/wt/releases/tag/v9.9.9"},
			{"non-http scheme", http.StatusFound, "file:///etc/passwd"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var hits atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					hits.Add(1)
					w.Header().Set("Location", tc.location)
					w.WriteHeader(tc.status)
				}))
				defer srv.Close()

				restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
				defer restore()

				_, err := LatestTag(context.Background(), "wt")
				if !errors.Is(err, ErrReleaseUnavailable) {
					t.Fatalf("err = %v, want ErrReleaseUnavailable", err)
				}
				if hits.Load() != 1 {
					t.Errorf("hits = %d, want 1", hits.Load())
				}
			})
		}
	})

	t.Run("rejects redirect loop and hop-limit exhaustion", func(t *testing.T) {
		var hits atomic.Int32
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			if r.URL.Path == "/shllai/loop/releases/latest" {
				w.Header().Set("Location", srv.URL+"/shllai/loop-b/releases/latest")
			} else {
				w.Header().Set("Location", srv.URL+"/shllai/loop/releases/latest")
			}
			w.WriteHeader(http.StatusMovedPermanently)
		}))
		defer srv.Close()

		restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
		defer restore()

		_, err := LatestTag(context.Background(), "loop")
		if !errors.Is(err, ErrReleaseUnavailable) {
			t.Fatalf("err = %v, want ErrReleaseUnavailable", err)
		}
		if hits.Load() != maxRedirectHops+1 {
			t.Errorf("hits = %d, want %d", hits.Load(), maxRedirectHops+1)
		}
	})
}

func TestResolveRelease_PinnedTagSkipsNetwork(t *testing.T) {
	restore := SetTransportForTest("http://127.0.0.1:1", nil, noSleep)
	defer restore()
	restorePlat := SetPlatformForTest("linux", "amd64")
	defer restorePlat()

	rel, err := ResolveRelease(context.Background(), ToolSpec{
		Name:           "wt",
		Repo:           "wt",
		Tag:            "v0.9.0",
		TarballPattern: "wt-{os}-{arch}.tar.gz",
	})
	if err != nil {
		t.Fatalf("ResolveRelease pinned tag err = %v", err)
	}
	if rel.Tag != "v0.9.0" || rel.Version != "0.9.0" {
		t.Errorf("resolved = %+v, want Tag=v0.9.0 Version=0.9.0", rel)
	}
	wantURL := "http://127.0.0.1:1/shllai/wt/releases/download/v0.9.0/wt-linux-amd64.tar.gz"
	if rel.TarballURL != wantURL {
		t.Errorf("TarballURL = %q, want %q", rel.TarballURL, wantURL)
	}
}

func TestResolveRelease_FailsLoudlyOnRedirectFailure(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
	defer restore()
	restorePlat := SetPlatformForTest("linux", "amd64")
	defer restorePlat()

	_, err := ResolveRelease(context.Background(), TmuxSpec())
	if !errors.Is(err, ErrReleaseUnavailable) {
		t.Fatalf("err = %v, want ErrReleaseUnavailable", err)
	}
}

func TestVerifyAndInstall_FailClosedOnChecksumMismatch(t *testing.T) {
	tarBytes, _ := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "gig", body: "gig-v1", mode: 0o755},
	})

	var downloadHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download/checksums.txt":
			fmt.Fprintln(w, "0000000000000000000000000000000000000000000000000000000000000000  gig.tar.gz")
		case "/download/gig.tar.gz":
			downloadHits.Add(1)
			_, _ = w.Write(tarBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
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
		Tool:         "gig",
		Repo:         "gig",
		Tag:          "v0.2.0",
		Version:      "0.2.0",
		TarballName:  "gig.tar.gz",
		TarballURL:   srv.URL + "/download/gig.tar.gz",
		ChecksumsURL: srv.URL + "/download/checksums.txt",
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

	restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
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
		case "/checksums.txt":
			fmt.Fprintf(w, "%s  idea-linux-amd64.tar.gz\n", hexDigest)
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

	restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
	defer restore()

	home := t.TempDir()
	spec := ToolSpec{
		Name:     "idea",
		Repo:     "idea",
		Binaries: []string{"idea"},
		Symlinks: []SymlinkSpec{{LinkName: "idea", TargetBin: "idea"}},
	}
	res, err := VerifyAndInstall(context.Background(), home, spec, ResolvedRelease{
		Tool:         "idea",
		Tag:          "v0.3.0",
		Version:      "0.3.0",
		TarballName:  "idea-linux-amd64.tar.gz",
		TarballURL:   srv.URL + "/flaky.tar.gz",
		ChecksumsURL: srv.URL + "/checksums.txt",
	})
	if err != nil || res.Version != "0.3.0" {
		t.Fatalf("retry install failed: (%+v, %v)", res, err)
	}
	if attempts.Load() != 3 {
		t.Errorf("attempts = %d, want 3", attempts.Load())
	}

	attempts.Store(0)
	_, err = VerifyAndInstall(context.Background(), home, spec, ResolvedRelease{
		Tool:         "idea",
		Tag:          "v0.3.0",
		Version:      "0.3.0",
		TarballName:  "idea-linux-amd64.tar.gz",
		TarballURL:   srv.URL + "/notfound.tar.gz",
		ChecksumsURL: srv.URL + "/checksums.txt",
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

	tools := []string{"t1", "t2", "t3", "t4", "t5", "t6", "t7"}
	tarByTool := make(map[string][]byte, len(tools))
	checksumByTool := make(map[string]string, len(tools))
	for _, name := range tools {
		tb, sum := buildTestTarGzBytes(t, []tarEntrySpec{{name: name, body: name, mode: 0o755}})
		tarByTool[name] = tb
		checksumByTool[name] = sum
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path[1:]
		if filepath.Ext(p) == ".txt" {
			name := p[:len(p)-len("-checksums.txt")]
			fmt.Fprintf(w, "%s  %s.tar.gz\n", checksumByTool[name], name)
			return
		}
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
		inFlight.Add(-1)

		_, _ = w.Write(tarByTool[p])
	}))
	defer srv.Close()

	restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
	defer restore()

	var reqs []InstallRequest
	for _, name := range tools {
		reqs = append(reqs, InstallRequest{
			Spec: ToolSpec{
				Name:     name,
				Repo:     name,
				Binaries: []string{name},
				Symlinks: []SymlinkSpec{{LinkName: name, TargetBin: name}},
			},
			Resolved: ResolvedRelease{
				Tool:         name,
				Tag:          "v1.0.0",
				Version:      "1.0.0",
				TarballName:  name + ".tar.gz",
				TarballURL:   srv.URL + "/" + name,
				ChecksumsURL: srv.URL + "/" + name + "-checksums.txt",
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
		case "/shllai/tmux/releases/latest":
			w.Header().Set("Location", srv.URL+"/shllai/tmux/releases/tag/v3.8a-hk2")
			w.WriteHeader(http.StatusFound)
		case "/shllai/tmux/releases/download/v3.8a-hk2/checksums.txt":
			fmt.Fprintf(w, "%s  tmux-3.8a-hk2-linux-amd64.tar.gz\n", hexDigest)
		case "/shllai/tmux/releases/download/v3.8a-hk2/tmux-3.8a-hk2-linux-amd64.tar.gz":
			_, _ = w.Write(tarBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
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
