# telemetry

How every shll tool reports that it was used on a UTC day. It is a Go module of its own, with no
dependencies outside the standard library, in two halves:

- **`telemetry`** is what a command-line tool imports. It records the use in a small local file and
  starts `shll telemetry flush` in the background. It links no network code, so it adds almost nothing
  to a tool's binary, and a test fails if that ever changes.
- **`telemetry/upload`** talks to the collector. Only programs that already carry a network stack
  import it: shll, which sends what the tools recorded, and the HexoKit daemon, which sends that and
  its own ping.

```go
import "github.com/shllai/shll-cli/src/telemetry"

func main() {
	ping := telemetry.Start("wt", version, os.Args[1:])
	code := run()
	ping.Wait()
	os.Exit(code)
}
```

`Start` returns at once and makes no request. `Wait` has nothing to wait for outside tests, and stays
so a tool has one call to make before it exits. Nothing is printed and no error is returned: a tool
behaves the same whether or not its use was recorded or sent.

The HexoKit daemon calls `upload.Send` with the kinds of client connected to it, and `upload.Flush` to
send the uses the tools recorded.

[contract-v1.md](contract-v1.md) is the payload and the collector's answers. `contract_test.go` reads that
file and fails when the code and the contract disagree.

## What the package decides

| Rule | Behaviour |
|---|---|
| How often | At most one ping per tool per UTC day. HexoKit sends again that day only for a client kind it has not reported. |
| What counts | Not `shell-init`, completion, `--version`, a leading `-v`, `--help`, `help-dump`, `skill` or `update` (`Housekeeping`). |
| Who sends | The tool records; `shll telemetry flush`, started by the tool in the background, sends. The HexoKit daemon sends recorded uses too. A tool on a machine with neither, or with an shll too old to know `flush`, is not counted. |
| Never in the way | A tool makes no request and does not wait for the upload. The uploader is started at most once per tool per day, and again only after 15 minutes when a use is still unsent. |
| Nothing left behind | The tool runs `shll telemetry flush --detach` and waits the few milliseconds that takes: shll starts the upload as a process of its own and returns, so the tool has no child left to collect. That matters for a tool that replaces itself with another program straight away (`gig` starting an agent). An shll that predates `--detach` refuses it, and the tool then starts the upload itself as before. |
| Never late | A use recorded on an earlier UTC day is dropped, because the collector stamps the day on receipt. |
| Off | A development build (version not `x.y.z`), `CI` set, `DO_NOT_TRACK` set to anything but `0`, `"disabled": true` in the file, or a 410 for this version or a newer one. Each applies when the tool records and again when the uploader sends. |
| Notice first | Nothing is recorded or sent until 24 hours after the notice was first shown on the machine. `Start` prints it once to stderr, only on a terminal; a tool with its own UI records it with `MarkNoticeShown`. |
| Answers | 204 marks the day sent. 400, 404, 405 and 413 mark it sent too, since the payload will never be accepted. 410 stops this version. Anything else leaves the day unsent. |
| Endpoint | Compiled in. No flag, file or environment variable moves it. |
| Install channel | Read from the path of the running binary. A tool whose running binary is not the installed one (fab-kit's runtime) passes the installed entry point to `StartFrom`. |

## Files

- `$HOME/.config/shll/telemetry.json` holds `install_id` (one per machine, shared by every tool) and
  `disabled`. The path is fixed: `XDG_CONFIG_HOME` does not move it, so a daemon and a shell on one
  machine read the same opt-out.
- `$XDG_STATE_HOME/shll/telemetry/` (default `~/.local/state/shll/telemetry/`) holds one small file per
  tool with the last day sent and, until it is sent, the use recorded today (the UTC day, the tool's
  version and its install channel), and `notice.json`. Deleting the directory costs one repeated ping
  and one repeated notice.

Each of these files has an empty `.lock` file beside it. A tool holds the lock for the moment it reads
and rewrites the file, so two tools never update one file at once, and an opt-out cannot be replaced
by a tool that was creating the install ID at that moment. If `Disable` cannot get the lock, it also
writes `telemetry.json.disabled`. While the marker exists, it hides the install ID and prevents
sending. An `Enable` that sees the marker clears any saved ID before removing it.

## Testing a tool's wiring

Import `telemetrytest` from test files. `telemetrytest.Isolate(t, server.URL)` points the sender at a
local server and gives it a temporary home, with `CI` and `DO_NOT_TRACK` cleared. Under it the upload
runs inside the test's own process, so the server sees the ping without a shll binary on `PATH`, and
`Wait` gives that upload up to 300 ms. It is the only way to move the endpoint, and it needs a
`*testing.T`.

To run the whole path against a real collector, set `SHLL_TELEMETRY_TEST_COLLECTOR` to its `/v1/ping`
URL and run `go test -run TestAgainstACollector ./upload` here. Only the test file reads that variable.

## Versions

The module is versioned separately from shll, with tags of the form `src/telemetry/v0.2.0`. shll
builds the copy in this tree through a `replace` in `src/go.mod`; the other tools require a tagged
version. A contract change is made here and in the collector as one piece of work.
