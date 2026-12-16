package releases

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/sahil87/shll/internal/versions"
)

const (
	apiBaseDefault      = "https://api.github.com"
	downloadBaseDefault = "https://github.com"
	githubOwner         = "sahil87"

	defaultConcurrency  = 4
	headerTimeout       = 30 * time.Second
	apiRequestTimeout   = 30 * time.Second
	downloadBodyTimeout = 5 * time.Minute
	maxRetries          = 3
	baseBackoff         = 500 * time.Millisecond

	checksumsAssetName  = "checksums.txt"
	sha256SumsAssetName = "SHA256SUMS"
	digestPrefix        = "sha256:"
	sha256HexLen        = 64

	envGitHubToken = "GITHUB_TOKEN"
	envGHToken     = "GH_TOKEN"
)

var (
	// ErrChecksumMismatch indicates a downloaded tarball's SHA256 digest did
	// not match the release metadata; never retried, fails closed.
	ErrChecksumMismatch = errors.New("releases: sha256 checksum mismatch")
	// ErrMissingDigest indicates no valid SHA256 digest could be obtained from
	// the GitHub Release asset or checksum files; fails closed.
	ErrMissingDigest = errors.New("releases: missing sha256 digest")
	// ErrReleaseUnavailable indicates release metadata could not be resolved.
	ErrReleaseUnavailable = errors.New("releases: release unavailable")
)

var (
	apiBaseURL      = apiBaseDefault
	downloadBaseURL = downloadBaseDefault
	httpClient      = newDefaultHTTPClient()
	sleepFunc       = defaultSleep
	manifestFetcher = versions.FetchManifest
	goosFunc        = func() string { return runtime.GOOS }
	goarchFunc      = func() string { return runtime.GOARCH }
)

func newDefaultHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: headerTimeout}
	tr := &http.Transport{
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   headerTimeout,
		ResponseHeaderTimeout: headerTimeout,
	}
	return &http.Client{Transport: tr}
}

func defaultSleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// SetTransportForTest swaps the package's HTTP base URLs, client, sleep func,
// and versions.json manifest fetcher for offline testing, returning a restore
// closure. Not for production use.
func SetTransportForTest(
	apiBase, dlBase string,
	client *http.Client,
	sleep func(context.Context, time.Duration) error,
	manifest func(context.Context) (versions.Manifest, error),
) (restore func()) {
	prevAPI, prevDL := apiBaseURL, downloadBaseURL
	prevClient := httpClient
	prevSleep := sleepFunc
	prevManifest := manifestFetcher

	if apiBase != "" {
		apiBaseURL = strings.TrimRight(apiBase, "/")
	}
	if dlBase != "" {
		downloadBaseURL = strings.TrimRight(dlBase, "/")
	}
	if client != nil {
		httpClient = client
	}
	if sleep != nil {
		sleepFunc = sleep
	}
	if manifest != nil {
		manifestFetcher = manifest
	}

	return func() {
		apiBaseURL = prevAPI
		downloadBaseURL = prevDL
		httpClient = prevClient
		sleepFunc = prevSleep
		manifestFetcher = prevManifest
	}
}

// SetPlatformForTest swaps GOOS/GOARCH detection for tests and returns a
// restore closure. Not for production use.
func SetPlatformForTest(goos, goarch string) (restore func()) {
	prevOS, prevArch := goosFunc, goarchFunc
	if goos != "" {
		goosFunc = func() string { return goos }
	}
	if goarch != "" {
		goarchFunc = func() string { return goarch }
	}
	return func() {
		goosFunc = prevOS
		goarchFunc = prevArch
	}
}

// ToolSpec describes how a tool is packaged and linked under <shll-home>.
type ToolSpec struct {
	Name            string
	Repo            string
	Tag             string // optional pinned tag; empty uses /releases/latest
	Version         string // optional explicit version when Tag is pinned
	FallbackTag     string // optional fallback tag when GitHub API fails and manifest lacks entry
	FallbackVersion string // optional explicit version paired with FallbackTag
	TarballPattern  string // e.g. "hexokit-{os}-{arch}.tar.gz" or "tmux-{version}-{os}-{arch}.tar.gz"
	Binaries        []string
	Symlinks        []SymlinkSpec
}

// ResolvedRelease carries the resolved release tag, normalized version, asset
// download URL, and available SHA256 digest / checksum asset URLs.
type ResolvedRelease struct {
	Tool          string
	Repo          string
	Tag           string
	Version       string
	TarballName   string
	TarballURL    string
	Digest        string // lowercase 64-hex if provided by API asset.digest
	ChecksumsURL  string
	SHA256SUMSURL string
}

// ResolveResult holds one entry from ResolveAll in deterministic input order.
type ResolveResult struct {
	Spec     ToolSpec
	Resolved ResolvedRelease
	Err      error
}

// InstallRequest pairs a ToolSpec with an optional pre-resolved release (if
// Resolved.TarballURL is empty, InstallAll resolves it first).
type InstallRequest struct {
	Spec     ToolSpec
	Resolved ResolvedRelease
}

// InstallResult holds the outcome for one tool in InstallAll.
type InstallResult struct {
	Name    string
	Version string
	Err     error
}

// InstallEvent reports progress from InstallAll as tools start/finish.
type InstallEvent struct {
	Name    string
	Version string
	Stage   string // "downloading", "installed", "failed"
	Err     error
}

// PlatformTarball substitutes {os} and {arch} in pattern using the active
// platform values.
func PlatformTarball(pattern string) string {
	r := strings.NewReplacer("{os}", goosFunc(), "{arch}", goarchFunc())
	return r.Replace(pattern)
}

// PlatformVersionTarball substitutes {version}, {os}, and {arch} in pattern
// using version and the active platform values.
func PlatformVersionTarball(pattern, version string) string {
	r := strings.NewReplacer("{version}", version, "{os}", goosFunc(), "{arch}", goarchFunc())
	return r.Replace(pattern)
}

type ghReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Digest             string `json:"digest"`
}

type ghReleaseResponse struct {
	TagName string           `json:"tag_name"`
	Assets  []ghReleaseAsset `json:"assets"`
}

// ResolveRelease queries GitHub Releases API for spec (or falls back to
// versions.FetchManifest + direct github.com release asset URLs on API failure).
func ResolveRelease(ctx context.Context, spec ToolSpec) (ResolvedRelease, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(spec.TarballPattern) == "" {
		return ResolvedRelease{}, fmt.Errorf("%w: empty tarball pattern for %s", ErrReleaseUnavailable, spec.Name)
	}

	rel, apiErr := resolveViaGitHubAPI(ctx, spec)
	if apiErr == nil {
		return rel, nil
	}

	// Pinned tags already know their exact tag/version and do not appear in
	// versions.json, so fall back straight to direct download URLs.
	if spec.Tag != "" {
		ver := spec.Version
		if ver == "" {
			ver = strings.TrimPrefix(spec.Tag, "v")
		}
		tarballName := PlatformVersionTarball(spec.TarballPattern, ver)
		return directReleaseURLs(spec, spec.Tag, ver, tarballName), nil
	}

	m, manErr := manifestFetcher(ctx)
	if manErr == nil {
		entry, ok := m.Tools[spec.Name]
		if !ok && spec.Repo != "" {
			entry, ok = m.Tools[spec.Repo]
		}
		if ok && strings.TrimSpace(entry.Latest) != "" {
			ver := strings.TrimPrefix(strings.TrimSpace(entry.Latest), "v")
			tag := "v" + ver
			tarballName := PlatformVersionTarball(spec.TarballPattern, ver)
			return directReleaseURLs(spec, tag, ver, tarballName), nil
		}
	}

	if spec.FallbackTag != "" {
		ver := spec.FallbackVersion
		if ver == "" {
			ver = strings.TrimPrefix(spec.FallbackTag, "v")
		}
		tarballName := PlatformVersionTarball(spec.TarballPattern, ver)
		return directReleaseURLs(spec, spec.FallbackTag, ver, tarballName), nil
	}

	if manErr != nil {
		return ResolvedRelease{}, fmt.Errorf("%w: github api (%v); manifest (%v)", ErrReleaseUnavailable, apiErr, manErr)
	}
	return ResolvedRelease{}, fmt.Errorf("%w: github api (%v); %s missing from versions manifest", ErrReleaseUnavailable, apiErr, spec.Name)
}

func resolveViaGitHubAPI(ctx context.Context, spec ToolSpec) (ResolvedRelease, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/%s/releases/latest", apiBaseURL, githubOwner, spec.Repo)
	if spec.Tag != "" {
		endpoint = fmt.Sprintf("%s/repos/%s/%s/releases/tags/%s", apiBaseURL, githubOwner, spec.Repo, spec.Tag)
	}

	body, status, err := getBytesWithRetry(ctx, endpoint, apiRequestTimeout, true)
	if err != nil {
		return ResolvedRelease{}, err
	}
	if status != http.StatusOK {
		return ResolvedRelease{}, fmt.Errorf("github api status %d", status)
	}

	var gh ghReleaseResponse
	if err := json.Unmarshal(body, &gh); err != nil {
		return ResolvedRelease{}, fmt.Errorf("decode github release: %w", err)
	}
	if strings.TrimSpace(gh.TagName) == "" {
		return ResolvedRelease{}, errors.New("github release missing tag_name")
	}

	ver := spec.Version
	if ver == "" {
		ver = strings.TrimPrefix(strings.TrimSpace(gh.TagName), "v")
	}
	tarballName := PlatformVersionTarball(spec.TarballPattern, ver)
	out := directReleaseURLs(spec, gh.TagName, ver, tarballName)
	var matchedAsset bool
	for _, a := range gh.Assets {
		switch a.Name {
		case tarballName:
			matchedAsset = true
			if a.BrowserDownloadURL != "" {
				out.TarballURL = a.BrowserDownloadURL
			}
			if a.Digest != "" {
				out.Digest = a.Digest
			}
		case checksumsAssetName:
			if a.BrowserDownloadURL != "" {
				out.ChecksumsURL = a.BrowserDownloadURL
			}
		case sha256SumsAssetName:
			if a.BrowserDownloadURL != "" {
				out.SHA256SUMSURL = a.BrowserDownloadURL
			}
		}
	}
	if !matchedAsset {
		return ResolvedRelease{}, fmt.Errorf("release %s missing asset %s", gh.TagName, tarballName)
	}
	return out, nil
}

func directReleaseURLs(spec ToolSpec, tag, ver, tarballName string) ResolvedRelease {
	base := fmt.Sprintf("%s/%s/%s/releases/download/%s", downloadBaseURL, githubOwner, spec.Repo, tag)
	return ResolvedRelease{
		Tool:          spec.Name,
		Repo:          spec.Repo,
		Tag:           tag,
		Version:       ver,
		TarballName:   tarballName,
		TarballURL:    base + "/" + tarballName,
		ChecksumsURL:  base + "/" + checksumsAssetName,
		SHA256SUMSURL: base + "/" + sha256SumsAssetName,
	}
}

// ResolveAll resolves specs concurrently with bounded concurrency (4), returning
// results in the exact input order of specs.
func ResolveAll(ctx context.Context, specs []ToolSpec) []ResolveResult {
	results := make([]ResolveResult, len(specs))
	if len(specs) == 0 {
		return results
	}
	runPool(len(specs), defaultConcurrency, func(i int) {
		rel, err := ResolveRelease(ctx, specs[i])
		results[i] = ResolveResult{Spec: specs[i], Resolved: rel, Err: err}
	})
	return results
}

// InstallAll resolves (if needed), downloads, SHA256-verifies, extracts, and
// atomically installs reqs with bounded concurrency (4), returning results in
// deterministic input order.
func InstallAll(ctx context.Context, home string, reqs []InstallRequest, onEvent func(InstallEvent)) []InstallResult {
	results := make([]InstallResult, len(reqs))
	if len(reqs) == 0 {
		return results
	}
	runPool(len(reqs), defaultConcurrency, func(i int) {
		req := reqs[i]
		rel := req.Resolved
		if rel.TarballURL == "" {
			var err error
			rel, err = ResolveRelease(ctx, req.Spec)
			if err != nil {
				results[i] = InstallResult{Name: req.Spec.Name, Err: err}
				emitEvent(onEvent, InstallEvent{Name: req.Spec.Name, Stage: "failed", Err: err})
				return
			}
		}
		emitEvent(onEvent, InstallEvent{Name: req.Spec.Name, Version: rel.Version, Stage: "downloading"})
		res, err := VerifyAndInstall(ctx, home, req.Spec, rel)
		if err != nil {
			results[i] = InstallResult{Name: req.Spec.Name, Version: rel.Version, Err: err}
			emitEvent(onEvent, InstallEvent{Name: req.Spec.Name, Version: rel.Version, Stage: "failed", Err: err})
			return
		}
		results[i] = res
		emitEvent(onEvent, InstallEvent{Name: req.Spec.Name, Version: res.Version, Stage: "installed"})
	})
	return results
}

func emitEvent(fn func(InstallEvent), ev InstallEvent) {
	if fn != nil {
		fn(ev)
	}
}

func runPool(n, concurrency int, fn func(int)) {
	if concurrency < 1 {
		concurrency = 1
	}
	if n < concurrency {
		concurrency = n
	}
	jobs := make(chan int, n)
	for i := 0; i < n; i++ {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for w := 0; w < concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				fn(idx)
			}
		}()
	}
	wg.Wait()
}

// VerifyAndInstall fetches the expected SHA256 digest (fail closed if missing
// or malformed), downloads resolved.TarballURL to a temp file while computing
// SHA256, verifies the digest before extraction, extracts into a same-FS
// staging directory, and atomically swaps current + bin symlinks.
func VerifyAndInstall(ctx context.Context, home string, spec ToolSpec, resolved ResolvedRelease) (InstallResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	expectedHex, err := resolveExpectedSHA256(ctx, resolved)
	if err != nil {
		return InstallResult{}, err
	}

	stagingDir, err := StagingDir(home, spec.Name)
	if err != nil {
		return InstallResult{}, err
	}
	swapped := false
	defer func() {
		if !swapped {
			_ = os.RemoveAll(stagingDir)
		}
	}()

	toolDir := ToolLibexecDir(home, spec.Name)
	dlFile, err := os.CreateTemp(toolDir, ".download-*.tar.gz")
	if err != nil {
		return InstallResult{}, fmt.Errorf("create temp download file: %w", err)
	}
	dlPath := dlFile.Name()
	_ = dlFile.Close()
	defer os.Remove(dlPath)

	actualHex, err := downloadWithRetryAndHash(ctx, resolved.TarballURL, dlPath)
	if err != nil {
		return InstallResult{}, err
	}

	if subtle.ConstantTimeCompare([]byte(actualHex), []byte(expectedHex)) != 1 {
		return InstallResult{}, fmt.Errorf("%w for %s (%s): got %s, want %s",
			ErrChecksumMismatch, spec.Name, resolved.TarballName, actualHex, expectedHex)
	}

	if err := ExtractTarGz(dlPath, stagingDir, spec.Binaries); err != nil {
		return InstallResult{}, fmt.Errorf("extract %s: %w", spec.Name, err)
	}

	if err := AtomicSwap(home, spec.Name, resolved.Version, stagingDir, spec.Symlinks); err != nil {
		return InstallResult{}, fmt.Errorf("swap %s: %w", spec.Name, err)
	}
	swapped = true
	return InstallResult{Name: spec.Name, Version: resolved.Version}, nil
}

func resolveExpectedSHA256(ctx context.Context, resolved ResolvedRelease) (string, error) {
	if strings.TrimSpace(resolved.Digest) != "" {
		d, err := parseHexDigest(resolved.Digest)
		if err != nil {
			return "", fmt.Errorf("%w: invalid asset digest for %s: %v", ErrMissingDigest, resolved.TarballName, err)
		}
		return d, nil
	}

	var errs []string
	for _, url := range []string{resolved.ChecksumsURL, resolved.SHA256SUMSURL} {
		if url == "" {
			continue
		}
		body, status, err := getBytesWithRetry(ctx, url, apiRequestTimeout, false)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", path.Base(url), err))
			continue
		}
		if status != http.StatusOK {
			errs = append(errs, fmt.Sprintf("%s: status %d", path.Base(url), status))
			continue
		}
		digest, found, parseErr := lookupChecksum(string(body), resolved.TarballName)
		if parseErr != nil {
			return "", fmt.Errorf("%w: malformed checksum in %s for %s: %v",
				ErrMissingDigest, path.Base(url), resolved.TarballName, parseErr)
		}
		if found {
			return digest, nil
		}
		errs = append(errs, fmt.Sprintf("%s: missing entry for %s", path.Base(url), resolved.TarballName))
	}

	if len(errs) == 0 {
		return "", fmt.Errorf("%w for %s", ErrMissingDigest, resolved.TarballName)
	}
	return "", fmt.Errorf("%w for %s (%s)", ErrMissingDigest, resolved.TarballName, strings.Join(errs, "; "))
}

func parseHexDigest(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, digestPrefix)
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) != sha256HexLen {
		return "", fmt.Errorf("expected %d hex chars, got %d", sha256HexLen, len(s))
	}
	if _, err := hex.DecodeString(s); err != nil {
		return "", fmt.Errorf("invalid hex: %w", err)
	}
	return s, nil
}

// lookupChecksum parses a sha256sum / shasum output file for filename.
// Supports `<hex>  <name>`, `<hex> <name>`, `<hex> *<name>`, and `./<name>`.
func lookupChecksum(content, filename string) (digest string, found bool, err error) {
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		name = strings.TrimPrefix(name, "./")
		if name == filename || path.Base(name) == filename {
			d, parseErr := parseHexDigest(fields[0])
			if parseErr != nil {
				return "", true, parseErr
			}
			return d, true, nil
		}
	}
	return "", false, nil
}

func downloadWithRetryAndHash(ctx context.Context, url, destPath string) (string, error) {
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			delay := baseBackoff << (attempt - 1)
			if err := sleepFunc(ctx, delay); err != nil {
				return "", err
			}
		}

		hexDigest, retryable, err := downloadOnceAndHash(ctx, url, destPath)
		if err == nil {
			return hexDigest, nil
		}
		lastErr = err
		if !retryable {
			return "", err
		}
	}
	return "", lastErr
}

func downloadOnceAndHash(ctx context.Context, url, destPath string) (digestHex string, retryable bool, err error) {
	reqCtx, cancel := context.WithTimeout(ctx, downloadBodyTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return "", false, fmt.Errorf("build download request: %w", err)
	}
	req.Header.Set("User-Agent", "shll")

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", ctx.Err() == nil, fmt.Errorf("download %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", isRetryableStatus(resp.StatusCode), fmt.Errorf("download %s: status %d", url, resp.StatusCode)
	}

	f, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, regularFilePerm)
	if err != nil {
		return "", false, fmt.Errorf("open temp download file: %w", err)
	}
	h := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(f, h), resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		return "", ctx.Err() == nil, fmt.Errorf("read download %s: %w", url, copyErr)
	}
	if closeErr != nil {
		return "", false, fmt.Errorf("close download file: %w", closeErr)
	}
	return hex.EncodeToString(h.Sum(nil)), false, nil
}

func getBytesWithRetry(ctx context.Context, url string, timeout time.Duration, withGitHubHeaders bool) (body []byte, status int, err error) {
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			delay := baseBackoff << (attempt - 1)
			if sleepErr := sleepFunc(ctx, delay); sleepErr != nil {
				return nil, 0, sleepErr
			}
		}

		reqCtx, cancel := context.WithTimeout(ctx, timeout)
		req, reqErr := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
		if reqErr != nil {
			cancel()
			return nil, 0, reqErr
		}
		req.Header.Set("User-Agent", "shll")
		if withGitHubHeaders {
			req.Header.Set("Accept", "application/vnd.github+json")
			if tok := githubToken(); tok != "" {
				req.Header.Set("Authorization", "Bearer "+tok)
			}
		}

		resp, doErr := httpClient.Do(req)
		if doErr != nil {
			cancel()
			lastErr = doErr
			if ctx.Err() != nil {
				return nil, 0, lastErr
			}
			continue
		}

		data, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		cancel()
		if readErr != nil {
			lastErr = readErr
			if ctx.Err() != nil {
				return nil, 0, lastErr
			}
			continue
		}

		if isRetryableStatus(resp.StatusCode) {
			lastErr = fmt.Errorf("http status %d", resp.StatusCode)
			status = resp.StatusCode
			continue
		}
		return data, resp.StatusCode, nil
	}
	return nil, status, lastErr
}

func isRetryableStatus(code int) bool {
	return code == http.StatusTooManyRequests || (code >= 500 && code <= 599)
}

func githubToken() string {
	if tok := strings.TrimSpace(os.Getenv(envGitHubToken)); tok != "" {
		return tok
	}
	return strings.TrimSpace(os.Getenv(envGHToken))
}
