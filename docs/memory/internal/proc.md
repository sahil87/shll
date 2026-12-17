---
type: memory
description: "Subprocess wrapper with capture, foreground, streamed-tail, detached, and in-place ExecSelf transports, child environment, ErrNotFound/ErrExecUnsupported sentinels, and the Runner, LookPath, and Path test seams."
---
# internal/proc

The centralized subprocess-execution wrapper used by every command in `src/cmd/shll/`. Constitution Principle I (Security First) requires this routing — **no package outside `src/internal/proc` may import `os/exec`**. Verified by `src/cmd/shll/` having zero `os/exec` imports today (acceptance A-029, A-044).

Source: `src/internal/proc/proc.go`, `src/internal/proc/detach_unix.go`, `src/internal/proc/detach_other.go`, `src/internal/proc/exec.go`, `src/internal/proc/exec_unix.go`, `src/internal/proc/exec_other.go`.

## Public API

```go
package proc

// Sentinel: returned by Run/RunForeground when the named binary is not on PATH.
var ErrNotFound = errors.New("binary not found on PATH")

// Run captures stdout from name+args. stderr passes through to the parent.
// Returns ErrNotFound (matchable via errors.Is) if the binary is missing.
func Run(ctx context.Context, name string, args ...string) ([]byte, error)

// RunEnv is Run with extra KEY=VALUE pairs appended to the child's inherited
// environment (see Request.Env).
func RunEnv(ctx context.Context, env []string, name string, args ...string) ([]byte, error)

// RunForeground inherits stdin/stdout/stderr from the parent and reports the
// child's exit code. (code, nil) on completion (any exit code); (-1, err) when
// exec fails before the subprocess starts.
func RunForeground(ctx context.Context, name string, args ...string) (int, error)

// RunForegroundEnv is RunForeground with extra KEY=VALUE pairs appended to the
// child's inherited environment (see Request.Env).
func RunForegroundEnv(ctx context.Context, env []string, name string, args ...string) (int, error)

// RunStreamedTail streams the child's stdout/stderr LIVE to the given writers
// (tee'd, never buffered-until-exit) while capturing a bounded interleaved
// tail (last ~4KB), and runs the child with stdin from the null device
// (cmd.Stdin = nil) so an attempted interactive prompt reads EOF and fails
// fast. Exit-code semantics mirror RunForeground: (code, tail, nil) on
// completion (a non-zero exit is NOT an error); (-1, tail, err) when exec
// fails before the subprocess starts (binary missing → ErrNotFound).
func RunStreamedTail(ctx context.Context, stdout, stderr io.Writer, name string, args ...string) (code int, tail []byte, err error)

// RunStreamedTailEnv adds extra KEY=VALUE pairs to the inherited environment.
func RunStreamedTailEnv(ctx context.Context, stdout, stderr io.Writer, env []string, name string, args ...string) (code int, tail []byte, err error)

// RunCaptured captures BOTH stdout and stderr into separate buffers and reports
// the child's exit code, passing NEITHER stream through to the parent. (agst)
// ErrNotFound (code -1) when the binary is missing; (err == nil, code) when the
// child ran to completion (a non-zero code > 0 surfaced, NOT an error); (err, -1)
// on a pre-start I/O failure. A ctx deadline/signal kill also surfaces as code -1
// with a nil err (Go's *exec.ExitError.ExitCode() sentinel) — NOT a mirrorable child
// exit status; a caller that must distinguish it treats a negative code as "no
// usable exit status".
func RunCaptured(ctx context.Context, name string, args ...string) (stdout, stderr []byte, code int, err error)

// RunCapturedEnv is RunCaptured with extra KEY=VALUE pairs appended to the
// child's inherited environment (see Request.Env).
func RunCapturedEnv(ctx context.Context, env []string, name string, args ...string) (stdout, stderr []byte, code int, err error)

// Sentinel: returned by ExecSelf on non-Unix platforms that do not support
// in-place process replacement.
var ErrExecUnsupported = errors.New("in-place exec unsupported on this platform")

// ExecSelf replaces the current process image with argv0 using argv and envv
// via syscall.Exec on Unix (//go:build unix) and returns ErrExecUnsupported on
// non-Unix platforms (//go:build !unix). Used by `shll update` for SHLL_REEXEC=1
// self-update handoff.
func ExecSelf(argv0 string, argv []string, envv []string) error

// StartDetached starts name with args in a detached session (SysProcAttr{Setsid:
// true} on Unix) with null stdio and returns without waiting. Used by
// `shll telemetry flush --detach` and `shll _cycle-tmux`.
func StartDetached(name string, args ...string) error

// LookPath reports whether name resolves to an executable on PATH — a pure
// lookup (exec.LookPath); NO subprocess is spawned. The sanctioned presence
// probe for gating an optional surface on a sibling or brand CLI (missing →
// silent skip, Constitution V). A package-level variable (like Runner) so
// tests can force the answer without touching the real PATH.
var LookPath = func(name string) bool

// Path returns the executable path from exec.LookPath, or "" on lookup failure.
var Path = func(name string) string
```

Children inherit the parent environment. `Request.Env` can add or override variables for a single subprocess. `LookPath` and `Path` are pure lookups and swappable package-level variables. `LookPath` answers presence checks such as the Claude CLI gate in `shll setup agent`. `Path` returns the executable path for the name that answered a version probe, allowing [telemetry status](/cli/telemetry.md#status-text-and-version-probes) to identify the install channel without spawning another process.


## Internal types

```go
type Result struct {
    Stdout   []byte
    Stderr   []byte // populated ONLY by TransportCaptureAll (nil otherwise); agst
    Tail     []byte // populated ONLY by TransportStreamTail (nil otherwise); yud0
    ExitCode int
    Err      error
}

type Transport int
const (
    TransportCapture    Transport = iota // buffer stdout; pass stderr THROUGH to parent
    TransportForeground                  // inherit stdin/stdout/stderr
    TransportCaptureAll                  // buffer BOTH streams; pass NEITHER through (agst)
    TransportStreamTail                  // null stdin; tee BOTH streams live to caller writers + a bounded tail ring (yud0)
)

type Request struct {
    Name      string
    Args      []string
    Transport Transport
    Dir       string     // optional working dir; "" inherits parent cwd
    Stdout    io.Writer // live-tee destination, TransportStreamTail ONLY (both must be non-nil)
    Stderr    io.Writer
    Env       []string  // extra KEY=VALUE entries appended to the inherited environment
}

type RunnerFunc func(ctx context.Context, req Request) Result

// The package-level test seam — defaults to defaultRunner, swappable in tests.
var Runner RunnerFunc = defaultRunner
```

The `Result/Request/Transport` triple is internal — command code never constructs a `Request`. It exists so the test seam can inspect what `Run`/`RunForeground`/`RunCaptured` would have done without spawning a real process.

## Test seam: `Runner`

Per Design Decision #7 (spec): the simplest, most-Go-idiomatic seam — a package-level function-typed variable. Tests swap it for a recording fake:

```go
// In tests (src/cmd/shll/update_test.go:33):
func installFakeRunner(t *testing.T, f *fakeRunner) {
    prev := proc.Runner
    t.Cleanup(func() { proc.Runner = prev })
    proc.Runner = f.Runner
}
```

The fake records every `Request` it receives and returns canned `Result` values (matched by binary name + args). This is how the `src/cmd/shll/*_test.go` files avoid spawning real `brew` or per-tool subprocesses — including `skill_test.go` (fakes `<tool> skill` via `TransportCaptureAll`) and `agent_setup_test.go` (fakes the `hexokit agent setup` delegation), both agst.

The proc package's own `proc_test.go` uses the same pattern (`withFakeRunner`) — default-runner tests use small local subprocesses to check the production transport and environment behavior.

## Constitution I conformance

Every external-tool invocation:

- Routes through this package (verified by no `os/exec` imports outside `src/internal/proc`).
- Uses `exec.CommandContext(ctx, name, args...)` in `defaultRunner` — never `exec.Command` (no context).
- Passes binary name + explicit `[]string` arguments — never a shell-interpreted command string. There is no `sh -c "..."` anywhere in shll's call sites.

These properties are tested at the source level (acceptance A-029, A-044, A-049, A-050) and are required for any future addition to the wrapper.

## Transport semantics

### `TransportCapture` (used by `proc.Run`)

- `cmd.Stdout = &buf` (captured into `Result.Stdout`).
- `cmd.Stderr = os.Stderr` (passes through to user — subprocess error messages reach the user even when stdout is captured).
- `cmd.Run()` blocks until completion.
- On `exec.ErrNotFound` → return `Result{Err: ErrNotFound}` (mapped to package sentinel).
- On any other error → return `Result{Stdout: buf.Bytes(), Err: err}` (callers get the partial stdout plus the error).
- On success → return `Result{Stdout: buf.Bytes()}`.

### `TransportForeground` (used by `proc.RunForeground`)

- `cmd.Stdin = os.Stdin`, `cmd.Stdout = os.Stdout`, `cmd.Stderr = os.Stderr` — full inherit.
- On `exec.ErrNotFound` → return `Result{ExitCode: -1, Err: ErrNotFound}`.
- On `*exec.ExitError` (subprocess ran and exited non-zero) → return `Result{ExitCode: <code>}` (no Err — the public wrapper translates to `(code, nil)`). Callers branch on the code.
- On any other error (I/O failure pre-spawn) → return `Result{ExitCode: -1, Err: err}`.
- On success → return `Result{ExitCode: 0}`.

`exitCode(err) (int, bool)` (`src/internal/proc/proc.go`) is the small helper that unwraps `*exec.ExitError` to its `ExitCode()` — shared by the `TransportForeground`, `TransportCaptureAll`, and `TransportStreamTail` branches.

### `TransportCaptureAll` (used by `proc.RunCaptured`)

- `cmd.Stdout = &stdout`, `cmd.Stderr = &stderr` — **both** captured into `Result.Stdout` / `Result.Stderr`; **neither** passed through to the parent (unlike `TransportCapture`, which passes stderr through).
- On `exec.ErrNotFound` → `Result{ExitCode: -1, Err: ErrNotFound}`.
- On `*exec.ExitError` → `Result{Stdout, Stderr, ExitCode: <code>}` with **`Err == nil`** — the caller branches on the code, not on an error (same contract as `TransportForeground`, but with the captured output attached). This one `*exec.ExitError` branch covers **two** cases the caller must distinguish by sign: a **clean non-zero exit** (the child ran to completion; `ExitCode()` is its own status, `> 0`) **and a signal kill** — including the `ctx` deadline/cancel, which SIGKILLs the child so `ExitCode()` is **`-1`**. A caller that must tell a real failure from a deadline kill treats a **negative code (nil err)** as "no usable exit status", not a mirrorable child code.
- On any other (non-`ExitError`) error (I/O failure pre-spawn) → `Result{Stdout, Stderr, ExitCode: -1, Err: err}`. The process never started, so there is no child exit status at all.
- On success → `Result{Stdout, Stderr, ExitCode: 0}`.

**Why a third transport, not `TransportCapture` + a stderr tweak.** The two existing transports both leak the child's stderr to the parent (Capture passes it through; Foreground inherits it). `shll skill` needs the opposite: it must stream the child's stdout **byte-identical on success** while capturing the child's stderr so the caller can **decide per-invocation** what to do with it on failure. Capturing both streams and passing neither through is the only combination that lets the caller fully own presentation. The two `shll skill` forms then diverge on that captured stderr: the one-arg bundle form **suppresses** it in favor of one clean notice (a tool that predates `skill` prints an unknown-command error the user should never see), while the two-arg topic form **propagates** it verbatim (the `skill` standard's unknown-topic contract must survive the composer). `RunCaptured` is the sole consumer today (see [cli/skill §the byte-identical passthrough](/cli/skill.md#the-byte-identical-passthrough-procruncaptured) and [§a topic page](/cli/skill.md#shll-skill-tool-topic--a-topic-page-verbatim-passthrough)).

### `RunCaptured` / `TransportCaptureAll`

`RunCaptured(ctx, name, args...) (stdout, stderr []byte, code int, err error)` is the public helper over `TransportCaptureAll` (agst). It returns four values (not `([]byte, error)` like `Run`, nor `(int, error)` like `RunForeground`) because its callers need all of: the captured stdout to stream on success, the captured stderr (to suppress *or* propagate per caller), the exit code to classify a completed child (and to detect the `< 0` deadline-kill sentinel), and the error to distinguish `ErrNotFound`. The `Result.Stderr` field was added to the struct specifically for this transport — it is `nil` for `Run`/`RunForeground`. The two `shll skill` callers use the captured stderr differently: the one-arg bundle form **discards** it (`out, _, code, err := proc.RunCaptured(...)` — it suppresses the child's stderr in favor of its own notice), while the two-arg topic form **binds** it (`out, childErr, code, err := ...`) so it can write the child's bytes through verbatim on a `code > 0` failure.

### `TransportStreamTail` (used by `proc.RunStreamedTail`)

- `cmd.Stdin` is left **nil** — Go documents a nil `Stdin` as reading from the null device, so a child that attempts an interactive prompt reads EOF and fails fast instead of hanging. This enforces the toolkit's prompt-free standard for the install/update write phases; no interactive accommodation is added.
- `cmd.Stdout = io.MultiWriter(req.Stdout, ring)`, `cmd.Stderr = io.MultiWriter(req.Stderr, ring)` — both streams tee **live** to the caller-supplied writers (never buffered-until-exit) AND into one shared bounded ring, so the captured tail preserves the stdout/stderr interleaving the user saw.
- The ring is `tailRing`, a fixed-capacity (`tailRingSize = 4096`) byte ring keeping the most recent writes in order; its `Write` is mutex-guarded (the two exec copy goroutines race) and never blocks or fails, and `Bytes()` copies the tail out oldest-first. The bound is deliberate: a chatty child cannot grow memory unbounded. The tail lands in `Result.Tail` (`nil` for every other transport); no caller consumes it today — it is kept for API stability (see [Keep the tail API intact](#keep-runstreamedchild-as-the-transport-seam-keep-the-tail-api-intact) below).
- Exit-code semantics mirror `TransportForeground` exactly: on `exec.ErrNotFound` → `Result{Tail, ExitCode: -1, Err: ErrNotFound}`; on `*exec.ExitError` → `Result{Tail, ExitCode: <code>}` with **`Err == nil`** (the caller branches on the code); on any other pre-spawn error → `Result{Tail, ExitCode: -1, Err: err}`; on success → `Result{Tail, ExitCode: 0}`.
- The `Request.Stdout`/`Request.Stderr` writer fields exist solely for this transport (ignored by all others; both must be non-nil for it). Its consumers are the `shll install`/`shll update` write phases via the shared `runStreamedChild` helper in `brew.go` (yud0).

## Per-request environment

When `Request.Env` contains extra `KEY=VALUE` pairs, `defaultRunner` sets `cmd.Env` to `append(os.Environ(), req.Env...)`. The last value wins for duplicate keys. An empty slice leaves `cmd.Env` nil so the child inherits its environment. The override is local to that child.

`RunEnv`, `RunForegroundEnv`, `RunCapturedEnv`, and `RunStreamedTailEnv` pass `Env` through the `Runner` seam for all four transports; their base functions delegate with a `nil` environment slice. `RunEnv` and `RunForegroundEnv` carry the augmented `PATH` in `shll setup agent` and `refreshPlacedAgentSkills` ([cli/setup §Fallback PATH augmentation](/cli/setup.md#fallback-path-augmentation)). `RunStreamedTailEnv` backs the live streamed-child heartbeat, and [shll self-upgrade](/cli/update.md#trust-posture-and-the-homebrew-604-floor) supplies `HOMEBREW_NO_AUTO_UPDATE=1` for its brew child.

## ErrNotFound contract

The package sentinel `ErrNotFound` is the only "binary missing" signal callers need to match:

```go
// from src/cmd/shll/brew.go:20
if errors.Is(err, proc.ErrNotFound) {
    return false  // brew not installed
}
```

`defaultRunner` translates `exec.ErrNotFound` (the stdlib sentinel) into `proc.ErrNotFound` so callers do not need to import `os/exec`. Tests assert this in `TestRun_ErrNotFound` and `TestDefaultRunner_RealBinary` (the latter using a deliberately-not-real binary name `shll-nonesuch-binary-xyz`).

## API divergence from hop's proc

shll's wrapper is intentionally lighter than hop's:

- **No `dir` argument** in the public `RunForeground` signature. hop has `RunForeground(ctx, dir, name, args...)` because hop spawns subprocesses scoped to git worktree directories. shll has no cwd-scoped subprocesses today — every brew/tool invocation runs in the parent cwd. The `Request.Dir` field exists internally for forward compatibility, but no public API takes it.

If a future shll subcommand needs cwd scoping, the path forward is to either (a) add a `RunIn(ctx, dir, name, args...)` overload, or (b) thread `Dir` via a small option struct. Do not introduce silent cwd changes.

## Test coverage

`src/internal/proc/proc_test.go`:

- `TestRun_CaptureHappyPath` — fake records the Request, Run returns its Stdout.
- `TestRun_ErrNotFound` — fake returns `ErrNotFound` → `errors.Is(err, ErrNotFound)` matches.
- `TestRunEnv_ForwardsEnv` / `TestRunForegroundEnv_ForwardsEnv` (4k7f) — verify `RunEnv` and `RunForegroundEnv` forward `Request.Env` with `TransportCapture` and `TransportForeground`.
- `TestRunForeground_ExitCode` — fake returns `ExitCode: 7` → `RunForeground` returns `(7, nil)`.
- `TestRunForeground_ErrNotFound` — fake returns `ErrNotFound` → `(-1, ErrNotFound)`.
- `TestRunner_RecordsTransportSelection` — `Run` records `TransportCapture`, `RunForeground` records `TransportForeground`.
- `TestRunStreamedTail_Seams` / `TestRunStreamedTail_ErrNotFound` (yud0) — the fake records `TransportStreamTail` plus the writer fields; `ErrNotFound` maps to `(-1, tail, ErrNotFound)`.
- `TestDefaultRunner_StreamTail*` (yud0) — the production path: `…StdinReadsEOF` (a `sh -c 'read x'` child fails fast instead of hanging), `…LiveTee` (the caller's writer receives bytes as the child runs), `…Bounded` (a chatty child's tail never exceeds `tailRingSize` and interleaves both streams), `…ExitCodeMapping` (non-zero exit → `(code, tail, nil)`, mirroring Foreground).
- `TestDefaultRunner_RealBinary` — exercises the production path with `true`, `false`, and a missing binary; none of these binaries are project tools.
- `TestDefaultRunnerAppendsEnv` verifies that a child inherits existing environment variables and receives the request override.
- `TestLookPath_ReflectsPATH` / `TestLookPath_SwappableSeam` — the probe tracks the real PATH (a tempdir binary) and the package-level var swaps cleanly.
- `TestExecSelf_MissingBinaryReturnsError` (yh04) — verifies `ExecSelf` returns a non-`ErrExecUnsupported` error on Unix when the target path does not exist.


## Design Decisions

### Platform-isolated `proc.ExecSelf` for in-place self-re-exec

**Decision**: Isolate `syscall.Exec` behind `proc.ExecSelf(argv0 string, argv []string, envv []string) error` in `src/internal/proc/exec_unix.go` (`//go:build unix`) and `src/internal/proc/exec_other.go` (`//go:build !unix`, returning `proc.ErrExecUnsupported`), wired via a package-level `reexecSelfFn` test seam in `src/cmd/shll/update.go`.
**Why**: Satisfies Constitution Principle I (all process execution through `internal/proc`) and Cross-Platform Behavior (mirroring `detach_unix.go`/`detach_other.go`) while allowing unit tests to verify exact `argv0`, `argv`, and `envv` without replacing the test process.
**Rejected**: Calling `syscall.Exec` directly from `src/cmd/shll/update.go` (leaks platform-specific `syscall` details into command code and breaks non-Unix compilation).
*Introduced by*: 261217-yh04-update-self-reexec-scoped-agent-setup

### Keep `runStreamedChild` as the transport seam; keep the tail API intact

> **Decision**: `runStreamedChild(ctx, stdout, stderr, argv...)` (`src/cmd/shll/brew.go`) provides the shared install, uninstall, and update transport through the heartbeat wrapper and `proc.RunStreamedTailEnv`, and `RunStreamedTail` keeps capturing and returning the bounded tail even though no caller consumes it.
> **Why**: The helper is the single place documenting the null-stdin write-phase transport decision (one source of truth); leaving proc's API intact is lower-risk than an API amputation touching `proc_test.go` for zero behavior gain.
> **Rejected**: Inlining `proc.RunStreamedTail` at the 6+ call sites (scatters the transport decision); removing the tail return from proc (a larger diff in the Constitution-I-critical wrapper for no gain).
> *Introduced by*: 260821-0ia2-revert-two-region-linear-output

## Cross-references

- All consumers in `src/cmd/shll/*.go` — see [cli/commands](/cli/commands.md), [cli/update](/cli/update.md), [cli/shell-init](/cli/shell-init.md), [cli/version](/cli/version.md). The install, update, and uninstall write phases stream through the shared heartbeat and `RunStreamedTailEnv`. See [cli/update §null-stdin streamed children](/cli/update.md#null-stdin-streamed-children), [cli/install §determinate OSC 9;4](/cli/install.md#determinate-osc-94-tty-write-phase).
- `shll skill` uses `RunCaptured`/`TransportCaptureAll` for byte-identical stdout passthrough, with the one-arg form suppressing the child's stderr ([cli/skill §the byte-identical passthrough](/cli/skill.md#the-byte-identical-passthrough-procruncaptured)) and the two-arg topic form propagating it + mirroring the child's exit code ([cli/skill §a topic page](/cli/skill.md#shll-skill-tool-topic--a-topic-page-verbatim-passthrough)). The `hexokit agent setup` delegation uses `RunForeground`: [cli/setup §hexokit delegation](/cli/setup.md#hexokit-delegation).
- Constitution I (Security First) — the principle this package enforces.
- spec.md Design Decision #7 — package-level `Runner` is the chosen test seam.
