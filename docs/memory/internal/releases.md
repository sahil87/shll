---
type: memory
description: "`internal/releases` — shll's isolated direct GitHub Release engine: managed directory layout (`SHLL_HOME` / XDG), GitHub API release resolution with `versions.json` and fallback-tag support, fail-closed SHA256 verification, bounded retries, pure-Go tar.gz extraction, atomic symlink swaps, concurrency-4 worker pool, and `sahil87/tmux` metadata."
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

- **Resolution (`ResolveRelease`, `ResolveAll`)**:
  - Primary: GitHub Releases API (`GET /repos/sahil87/<repo>/releases/latest`, or `/releases/tags/<tag>` when `Tag` is pinned), sending `Accept: application/vnd.github+json` and `Authorization: Bearer <token>` when `GITHUB_TOKEN` or `GH_TOKEN` is set. `PlatformVersionTarball(pattern, version)` substitutes `{version}`, `{os}`, and `{arch}` (while `PlatformTarball` substitutes `{os}` and `{arch}`).
  - Fallback on API error: pinned-tag specs resolve directly to `<downloadBaseURL>/sahil87/<repo>/releases/download/<tag>/...`; unpinned specs consult [`versions.FetchManifest`](/internal/versions.md) and construct direct release asset URLs under `v<latest>`; when the manifest fails or lacks an entry and `FallbackTag` is set (such as `TmuxSpec()`), `ResolveRelease` falls back to `<downloadBaseURL>/sahil87/<repo>/releases/download/<FallbackTag>/...` using `FallbackVersion`.
- **Fail-closed SHA256 verification (`VerifyAndInstall`)**: checks GitHub Release asset `digest` (`sha256:<hex>`), then `checksums.txt`, then `SHA256SUMS`. Missing digests, malformed lines, or constant-time digest mismatches fail closed without touching `libexec/` or `bin/` (checksum mismatches are never retried).
- **Timeouts & retries**: custom `http.Transport` enforces 30s dial/TLS/response-header timeouts; API/checksum fetches use 30s per-attempt timeouts; tarball downloads use 5m per-attempt body timeouts. Transient network errors, HTTP 429, and HTTP 5xx retry up to 3 times with exponential backoff (`500ms`, `1s`, `2s`); 4xx responses (other than 429) never retry.
- **Worker pool**: `ResolveAll` and `InstallAll` execute with bounded concurrency (`defaultConcurrency = 4`) and return results indexed in deterministic input order.
- **Test seams**: `SetTransportForTest` (API base, download base, HTTP client, sleep function, manifest fetcher) and `SetPlatformForTest` (`GOOS`, `GOARCH`).

## Managed `tmux >= 3.8` (`tmux.go`)

- Constants: `TmuxMinMajor = 3`, `TmuxMinMinor = 8`, `TmuxRepo = "tmux"`, `TmuxReleaseTag = "v3.8a-hk1"`, `TmuxReleaseVersion = "3.8a-hk1"`, `TmuxTarballPattern = "tmux-{version}-{os}-{arch}.tar.gz"`, `TmuxBinaryName = "tmux"`, `TmuxSourceSystem = "system"`, `TmuxSourceManaged = "shll-managed"`.
- `TmuxSpec()` returns the `ToolSpec` targeting `sahil87/tmux` `/releases/latest` (`Tag: ""`) with `FallbackTag: "v3.8a-hk1"`, `FallbackVersion: "3.8a-hk1"`, and dynamic `TarballPattern: "tmux-{version}-{os}-{arch}.tar.gz"`.
- `ParseTmuxVersion`, `MeetsTmuxFloor`, `TmuxVersionMeetsFloor`, and `TmuxSocketVersionMeetsFloor` parse `tmux -V` (`tmux 3.8a`, `tmux 3.8a-hk1`) and `display-message -p '#{version}'` (`3.5a`, `3.8a-hk1`, `next-3.9`) outputs against the `>= 3.8` floor.
- `CompareTmuxVersion(a, b)` compares `<major>.<minor><letter>[-hk<N>]` (stripping optional leading `v` or `next-`) numerically by major, minor, letter suffix, and optional `-hkN` patch integer (`0` when absent), ordering `3.8 < 3.8a < 3.8a-hk1 < 3.8a-hk2 < 3.8a-hk10 < 3.8b-hk1 < 3.9-hk1`.

## Design Decisions

### Source managed `tmux` from `sahil87/tmux` `/releases/latest` with `v3.8a-hk1` fallback

**Decision**: Configure `TmuxSpec()` with `Repo: "tmux"`, `Tag: ""`, `FallbackTag: "v3.8a-hk1"`, `FallbackVersion: "3.8a-hk1"`, and `TarballPattern: "tmux-{version}-{os}-{arch}.tar.gz"`.
**Why**: Allows `shll update` to pick up newer `sahil87/tmux` patch releases (`v3.8a-hk2`, `v3.9-hk1`) automatically while still installing `v3.8a-hk1` with fail-closed `checksums.txt` SHA256 verification when GitHub API is rate-limited and `versions.json` does not list `tmux`.
**Rejected**: Pinning `Tag: "v3.8a-hk1"` (prevents automatic `shll update` upgrades when `sahil87/tmux` cuts newer releases) or hosting `tmux-v*` builds inside `sahil87/shll` (duplicates the fork's release CI and pollutes `sahil87/shll` releases).
*Introduced by*: 261216-ey4d-shll-managed-custom-tmux

### Isolate direct-release HTTP, extraction, and atomic layout in `internal/releases`

**Decision**: Keep all GitHub Release API calls, `versions.json` fallback, HTTP retries, SHA256 verification, pure-Go tar extraction, atomic symlink swaps, and the concurrency-4 pool inside `src/internal/releases/`.
**Why**: Preserves `TestCmdShllNoNetHTTP` (zero `net/http` imports in non-test `src/cmd/shll/*.go`), enforces Constitution I subprocess isolation, and enables offline `httptest.Server` + `t.TempDir()` unit testing.
**Rejected**: Placing HTTP/download logic inside `src/cmd/shll/` (violates `TestCmdShllNoNetHTTP`) or shelling out to `curl`/`tar` from Go (adds external runtime tool dependencies and weakens checksum/atomic-swap control).
*Introduced by*: 261216-tc6j-direct-github-release-installer
