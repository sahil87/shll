package releases

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	downloadBaseDefault   = "https://github.com"
	githubOwner           = "shllai"
	releasesLatestPathFmt = "%s/%s/%s/releases/latest"
	releaseTagPathSegment = "/releases/tag/"
	userAgent             = "shll"

	defaultConcurrency    = 4
	headerTimeout         = 30 * time.Second
	resolveRequestTimeout = 30 * time.Second
	downloadBodyTimeout   = 5 * time.Minute
	maxRetries            = 3
	maxRedirectHops       = 3
	baseBackoff           = 500 * time.Millisecond
	maxDiscardBodyBytes   = 4096

	checksumsAssetName  = "checksums.txt"
	sha256SumsAssetName = "SHA256SUMS"
	sha256HexLen        = 64
)

var (
	// ErrChecksumMismatch indicates a downloaded tarball's SHA256 digest did
	// not match the release metadata; never retried, fails closed.
	ErrChecksumMismatch = errors.New("releases: sha256 checksum mismatch")
	// ErrMissingDigest indicates no valid SHA256 digest could be obtained from
	// the release's checksum files; fails closed.
	ErrMissingDigest = errors.New("releases: missing sha256 digest")
	// ErrReleaseUnavailable indicates release metadata could not be resolved.
	ErrReleaseUnavailable = errors.New("releases: release unavailable")
)

var (
	downloadBaseURL = downloadBaseDefault
	httpClient      = newDefaultHTTPClient()
	sleepFunc       = defaultSleep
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

// SetTransportForTest swaps the package's download base URL, HTTP client, and
// sleep func for offline testing, returning a restore closure. Not for
// production use.
func SetTransportForTest(
	dlBase string,
	client *http.Client,
	sleep func(context.Context, time.Duration) error,
) (restore func()) {
	prevDL := downloadBaseURL
	prevClient := httpClient
	prevSleep := sleepFunc

	if dlBase != "" {
		downloadBaseURL = strings.TrimRight(dlBase, "/")
	}
	if client != nil {
		httpClient = client
	}
	if sleep != nil {
		sleepFunc = sleep
	}

	return func() {
		downloadBaseURL = prevDL
		httpClient = prevClient
		sleepFunc = prevSleep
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
	Name           string
	Repo           string
	Tag            string // optional pinned tag; empty uses /releases/latest redirect
	Version        string // optional explicit version when Tag is pinned
	TarballPattern string // e.g. "hexokit-{os}-{arch}.tar.gz" or "tmux-{version}-{os}-{arch}.tar.gz"
	Binaries       []string
	Symlinks       []SymlinkSpec
}

// ResolvedRelease carries the resolved release tag, normalized version, asset
// download URL, and checksum asset URLs.
type ResolvedRelease struct {
	Tool          string
	Repo          string
	Tag           string
	Version       string
	TarballName   string
	TarballURL    string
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

// LatestTag resolves the latest release tag for shllai/<repo> by requesting
// GET <downloadBaseURL>/shllai/<repo>/releases/latest with automatic redirect
// following disabled. When a 3xx Location points directly to /releases/tag/<tag>
// on the same host, it extracts <tag> without fetching the HTML tag page. When
// a 3xx Location points elsewhere on the same host (e.g., a GitHub repository
// transfer or rename 301/308 to another /releases/latest URL), it follows up to
// maxRedirectHops same-host HTTP(S) redirects before failing closed. It uses
// zero GitHub REST API quota and fails closed with an error wrapping
// ErrReleaseUnavailable on any non-redirect, cross-host redirect, hop-limit
// exhaustion, or malformed Location.
func LatestTag(ctx context.Context, repo string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return "", fmt.Errorf("%w: empty repo name", ErrReleaseUnavailable)
	}

	noRedirectClient := *httpClient
	noRedirectClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	currentURL := fmt.Sprintf(releasesLatestPathFmt, downloadBaseURL, githubOwner, repo)
	for hop := 0; hop <= maxRedirectHops; hop++ {
		status, location, reqURL, err := fetchRedirectHop(ctx, &noRedirectClient, currentURL)
		if err != nil {
			return "", fmt.Errorf("%w: %s: %v", ErrReleaseUnavailable, repo, err)
		}
		if !isRedirectStatus(status) {
			return "", fmt.Errorf("%w: unexpected status %d for %s", ErrReleaseUnavailable, status, repo)
		}

		nextURL, err := resolveSameHostRedirect(reqURL, location)
		if err != nil {
			return "", fmt.Errorf("%w: %s: %v", ErrReleaseUnavailable, repo, err)
		}
		if strings.Contains(nextURL.Path, releaseTagPathSegment) {
			tag, parseErr := parseReleaseTagFromPath(nextURL.Path, location)
			if parseErr != nil {
				return "", fmt.Errorf("%w: %s: %v", ErrReleaseUnavailable, repo, parseErr)
			}
			return tag, nil
		}
		if hop == maxRedirectHops {
			return "", fmt.Errorf("%w: %s: exceeded %d redirects without reaching a release tag (last Location %q)",
				ErrReleaseUnavailable, repo, maxRedirectHops, location)
		}
		currentURL = nextURL.String()
	}

	return "", fmt.Errorf("%w: %s: redirect resolution exhausted", ErrReleaseUnavailable, repo)
}

func fetchRedirectHop(ctx context.Context, client *http.Client, endpoint string) (status int, location string, reqURL *url.URL, err error) {
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			delay := baseBackoff << (attempt - 1)
			if sleepErr := sleepFunc(ctx, delay); sleepErr != nil {
				return 0, "", nil, sleepErr
			}
		}

		reqCtx, cancel := context.WithTimeout(ctx, resolveRequestTimeout)
		req, reqErr := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
		if reqErr != nil {
			cancel()
			return 0, "", nil, fmt.Errorf("build request: %w", reqErr)
		}
		req.Header.Set("User-Agent", userAgent)

		resp, doErr := client.Do(req)
		if doErr != nil {
			cancel()
			lastErr = doErr
			if ctx.Err() != nil {
				return 0, "", nil, lastErr
			}
			continue
		}

		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDiscardBodyBytes))
		resp.Body.Close()
		cancel()

		if isRetryableStatus(resp.StatusCode) {
			lastErr = fmt.Errorf("http status %d", resp.StatusCode)
			continue
		}
		return resp.StatusCode, resp.Header.Get("Location"), req.URL, nil
	}
	return 0, "", nil, lastErr
}

func isRedirectStatus(code int) bool {
	switch code {
	case http.StatusMovedPermanently,
		http.StatusFound,
		http.StatusSeeOther,
		http.StatusTemporaryRedirect,
		http.StatusPermanentRedirect:
		return true
	default:
		return false
	}
}

func resolveSameHostRedirect(reqURL *url.URL, location string) (*url.URL, error) {
	loc := strings.TrimSpace(location)
	if loc == "" {
		return nil, errors.New("missing Location header")
	}
	ref, err := url.Parse(loc)
	if err != nil {
		return nil, fmt.Errorf("invalid Location header %q: %w", loc, err)
	}
	nextURL := reqURL.ResolveReference(ref)
	if nextURL.Scheme != "http" && nextURL.Scheme != "https" {
		return nil, fmt.Errorf("unsupported redirect scheme %q in Location %q", nextURL.Scheme, loc)
	}
	if !strings.EqualFold(nextURL.Host, reqURL.Host) {
		return nil, fmt.Errorf("cross-host redirect from %q to %q", reqURL.Host, nextURL.Host)
	}
	return nextURL, nil
}

func parseReleaseTagFromPath(urlPath, rawLocation string) (string, error) {
	idx := strings.LastIndex(urlPath, releaseTagPathSegment)
	if idx < 0 {
		return "", fmt.Errorf("redirect Location %q does not point to a release tag", rawLocation)
	}
	tag := urlPath[idx+len(releaseTagPathSegment):]
	if tag == "" || strings.TrimSpace(tag) != tag || strings.Contains(tag, "/") {
		return "", fmt.Errorf("invalid release tag %q in Location %q", tag, rawLocation)
	}
	return tag, nil
}

// ResolveRelease resolves spec's release tag and direct github.com download
// URLs. Pinned specs (spec.Tag != "") construct direct URLs without network
// I/O; unpinned specs resolve exclusively via LatestTag and fail loudly on
// error.
func ResolveRelease(ctx context.Context, spec ToolSpec) (ResolvedRelease, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(spec.TarballPattern) == "" {
		return ResolvedRelease{}, fmt.Errorf("%w: empty tarball pattern for %s", ErrReleaseUnavailable, spec.Name)
	}

	tag := spec.Tag
	if tag == "" {
		var err error
		tag, err = LatestTag(ctx, spec.Repo)
		if err != nil {
			return ResolvedRelease{}, err
		}
	}

	ver := spec.Version
	if ver == "" {
		ver = strings.TrimPrefix(strings.TrimSpace(tag), "v")
	}
	tarballName := PlatformVersionTarball(spec.TarballPattern, ver)
	return directReleaseURLs(spec, tag, ver, tarballName), nil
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
	var errs []string
	for _, u := range []string{resolved.ChecksumsURL, resolved.SHA256SUMSURL} {
		if u == "" {
			continue
		}
		body, status, err := getBytesWithRetry(ctx, u, resolveRequestTimeout)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", path.Base(u), err))
			continue
		}
		if status != http.StatusOK {
			errs = append(errs, fmt.Sprintf("%s: status %d", path.Base(u), status))
			continue
		}
		digest, found, parseErr := lookupChecksum(string(body), resolved.TarballName)
		if parseErr != nil {
			return "", fmt.Errorf("%w: malformed checksum in %s for %s: %v",
				ErrMissingDigest, path.Base(u), resolved.TarballName, parseErr)
		}
		if found {
			return digest, nil
		}
		errs = append(errs, fmt.Sprintf("%s: missing entry for %s", path.Base(u), resolved.TarballName))
	}

	if len(errs) == 0 {
		return "", fmt.Errorf("%w for %s", ErrMissingDigest, resolved.TarballName)
	}
	return "", fmt.Errorf("%w for %s (%s)", ErrMissingDigest, resolved.TarballName, strings.Join(errs, "; "))
}

func parseHexDigest(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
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
	req.Header.Set("User-Agent", userAgent)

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

func getBytesWithRetry(ctx context.Context, url string, timeout time.Duration) (body []byte, status int, err error) {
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
		req.Header.Set("User-Agent", userAgent)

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
