---
type: memory
description: "`internal/releases` — shll's isolated direct GitHub Release engine: managed directory layout (`SHLL_HOME` / XDG), redirect-only `/releases/latest` resolution (`LatestTag`), fail-closed SHA256 verification via `checksums.txt`/`SHA256SUMS`, bounded retries, pure-Go tar.gz extraction, atomic symlink swaps, concurrency-4 worker pool, and `sahil87/tmux` metadata."
---
# internal/releases

**Domain**: internal

Direct GitHub Release installation engine in `src/internal/releases/` (`layout.go`, `extract.go`, `releases.go`, `tmux.go`). Isolates all direct-download `net/http` usage out of `src/cmd/shll/` (Constitution I / `TestCmdShllNoNetHTTP`) and derives installed state directly from on-disk symlinks with zero database or state cache (Constitution II).

## Managed layout (`layout.go`)

- **Root resolution**: `ManagedHomeWithEnv(env)` (with `ManagedHome()` delegating with `os.Getenv`) resolves `SHLL_HOME` if set and non-empty, else `${XDG_DATA_HOME}/shll`, else `${HOME}/.local/share/shll` (falling back to `os.UserHomeDir()`).
- **Directory structure**:
  - `bin/<cmd>` — relative symlinks pointing to `../libexec/<tool>/current/<bin>`.
  - `libexec/<tool>/<version>/` — extracted release bundle (`ToolVersionDir`, preserving multi-file bundles such as `tu`'s `vendor/` and `tu.default.conf`).
  - `libexec/<tool>/current` — relative symlink pointing to `<version>`.
- **Installed state**: `InstalledVersion(home, tool, primaryBin)` reads `libexec/<tool>/current` via `os.Readlink`, validates the version directory name, and verifies `primaryBin` exists inside it.
- **Atomic swap & cleanup**: `StagingDir` creates a `.staging-*` temp directory inside `libexec/<tool>/` (same filesystem as `current`, guaranteeing atomic `os.Rename` with zero `EXDEV`). `AtomicSwap` moves the staging dir to `ToolVersionDir`, atomically flips `libexec/<tool>/current` and every `bin/<cmd>` symlink via temp-symlink + `os.Rename`, and prunes older version directories. `RemoveManagedTool` removes `bin/` symlinks pointing into `libexec/<tool>/` and removes `libexec/<tool>/`; `RemoveEmptyManagedDirs` prunes empty `bin/`, `libexec/`, and `<home>` directories.

## Safe tarball extraction (`extract.go`)

`ExtractTarGz(tarGzPath, destDir, execBins)` extracts `.tar.gz` archives in pure Go (`compress/gzip` + `archive/tar`):

- Rejects absolute paths, `..` traversal segments, symlinks/hardlinks escaping `destDir`, symlink parent traversal, and unsupported device/FIFO entries.
- Caps individual extracted members (`maxExtractFileSize = 512 MiB`).
- Preserves nested bundle trees (`vendor/`, config files) and strips a single outer wrapper directory automatically when none of `execBins` appear at archive root.
- Ensures every declared executable in `execBins` is present and executable (`0o755`).

## Release resolution, verification, retries & pool (`releases.go`)

- **Redirect-only resolution (`LatestTag`, `ResolveRelease`, `ResolveAll`)**:
  - `LatestTag(ctx, repo)` sends `GET <downloadBaseURL>/sahil87/<repo>/releases/latest` with `CheckRedirect` returning `http.ErrUseLastResponse` and `User-Agent: shll` (zero GitHub REST API quota). Strictly requires a `3xx` status (`301`, `302`, `303`, `307`, `308`) with a `Location` header whose parsed path ends in `/releases/tag/<tag>` (non-empty, no `/`); rejects `200`, `404`, missing `Location`, or redirects to `/releases` without `/tag/` with an error wrapping `ErrReleaseUnavailable`.
  - `ResolveRelease(ctx, spec)` builds direct download URLs (`<downloadBaseURL>/sahil87/<repo>/releases/download/<tag>/...`) immediately for pinned specs (`spec.Tag != ""`) and resolves unpinned specs exclusively via `LatestTag(ctx, spec.Repo)`, failing loudly with `ErrReleaseUnavailable` on error (no `api.github.com` lookup, no `versions.json` fallback, no `internal/versions` import). `PlatformVersionTarball(pattern, version)` substitutes `{version}`, `{os}`, and `{arch}` (while `PlatformTarball` substitutes `{os}` and `{arch}`).
- **Fail-closed SHA256 verification (`VerifyAndInstall`)**: fetches `checksums.txt` (falling back to `SHA256SUMS`) from the release download URL. Missing digests, malformed lines, or constant-time digest mismatches fail closed without touching `libexec/` or `bin/` (checksum mismatches are never retried).
- **Timeouts & retries**: custom `http.Transport` enforces 30s dial/TLS/response-header timeouts; redirect/checksum fetches use 30s per-attempt timeouts; tarball downloads use 5m per-attempt body timeouts. Transient network errors, HTTP 429, and HTTP 5xx retry up to 3 times with exponential backoff (`500ms`, `1s`, `2s`); non-retryable responses (such as 404 or 200 on `/releases/latest`) never retry.
- **Worker pool**: `ResolveAll` and `InstallAll` execute with bounded concurrency (`defaultConcurrency = 4`) and return results indexed in deterministic input order.
- **Test seams**: `SetTransportForTest(dlBase, client, sleep)` and `SetPlatformForTest(goos, goarch)`.

## Managed `tmux >= 3.8` (`tmux.go`)

- Constants: `TmuxMinMajor = 3`, `TmuxMinMinor = 8`, `TmuxRepo = "tmux"`, `TmuxTarballPattern = "tmux-{version}-{os}-{arch}.tar.gz"`, `TmuxBinaryName = "tmux"`, `TmuxSourceSystem = "system"`, `TmuxSourceManaged = "shll-managed"`.
- `TmuxSpec()` returns the `ToolSpec` targeting `sahil87/tmux` `/releases/latest` (`Tag: ""`) with dynamic `TarballPattern: "tmux-{version}-{os}-{arch}.tar.gz"` and no hardcoded fallback tag.
- `ParseTmuxVersion`, `MeetsTmuxFloor`, `TmuxVersionMeetsFloor`, and `TmuxSocketVersionMeetsFloor` parse `tmux -V` (`tmux 3.8a`, `tmux 3.8a-hk1`) and `display-message -p '#{version}'` (`3.5a`, `3.8a-hk1`, `next-3.9`) outputs against the `>= 3.8` floor.
- `CompareTmuxVersion(a, b)` compares `<major>.<minor><letter>[-hk<N>]` (stripping optional leading `v` or `next-`) numerically by major, minor, letter suffix, and optional `-hkN` patch integer (`0` when absent), ordering `3.8 < 3.8a < 3.8a-hk1 < 3.8a-hk2 < 3.8a-hk10 < 3.8b-hk1 < 3.9-hk1`.

## Design Decisions

### Redirect-only release resolution via GitHub `/releases/latest`

**Decision**: Resolve latest release tags exclusively via `GET https://github.com/sahil87/<repo>/releases/latest` with `http.ErrUseLastResponse` and strict `/releases/tag/<tag>` parsing, verifying downloads fail-closed against `checksums.txt` / `SHA256SUMS` and failing loudly on redirect errors.
**Why**: Eliminates the 60 req/hr unauthenticated GitHub REST API rate limit and silent fallbacks to stale `shll.ai/versions.json` or hardcoded `tmux` versions; tarballs and `checksums.txt` live on `github.com`, so a manifest fallback cannot complete downloads when `github.com` is unreachable. GitHub's `prerelease` / `latest` release flag handles staged `sahil87/tmux` promotions natively with zero shll special-casing.
**Rejected**: Falling back to `shll.ai/versions.json` with a warning (risks stale versions and requires adding `tmux` plus a non-semver exception to `site/lib.mjs`); keeping `api.github.com` as a secondary fallback (unnecessary code surface); pinning `tmux` in the `shll` binary (forces two `shll update` runs per tmux bump).
*Introduced by*: 261217-wno2-redirect-only-release-resolution

### Source managed `tmux` from `sahil87/tmux` `/releases/latest`

**Decision**: Configure `TmuxSpec()` with `Repo: "tmux"`, `Tag: ""`, and `TarballPattern: "tmux-{version}-{os}-{arch}.tar.gz"`.
**Why**: Allows `shll update` to pick up promoted `sahil87/tmux` releases (`v3.8a-hk2`, `v3.9-hk1`) automatically via the same `/releases/latest` redirect path as every roster tool while pre-releases stay gated in `sahil87/tmux`.
**Rejected**: Pinning `Tag` in the `shll` binary (prevents single-pass upgrades) or hosting `tmux-v*` builds inside `sahil87/shll` (duplicates the fork's release CI and pollutes `sahil87/shll` releases).
*Introduced by*: 261216-ey4d-shll-managed-custom-tmux

### Isolate direct-release HTTP, extraction, and atomic layout in `internal/releases`

**Decision**: Keep all GitHub Release redirect resolution, HTTP retries, SHA256 verification, pure-Go tar extraction, atomic symlink swaps, and the concurrency-4 pool inside `src/internal/releases/`.
**Why**: Preserves `TestCmdShllNoNetHTTP` (zero `net/http` imports in non-test `src/cmd/shll/*.go`), enforces Constitution I subprocess isolation, and enables offline `httptest.Server` + `t.TempDir()` unit testing.
**Rejected**: Placing HTTP/download logic inside `src/cmd/shll/` (violates `TestCmdShllNoNetHTTP`) or shelling out to `curl`/`tar` from Go (adds external runtime tool dependencies and weakens checksum/atomic-swap control).
*Introduced by*: 261216-tc6j-direct-github-release-installer
