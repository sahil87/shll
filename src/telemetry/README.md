# telemetry

The one sender every shll tool uses to report that it was used on a UTC day. It is a Go module of its
own, with no dependencies outside the standard library, so each tool can import it:

```go
import "github.com/sahil87/shll/src/telemetry"

func main() {
	ping := telemetry.Start("wt", version, os.Args[1:])
	code := run()
	ping.Wait()
	os.Exit(code)
}
```

`Start` returns at once. When a ping is due it runs alongside the command, and `Wait` gives it at most
300 ms before the tool exits. Nothing is printed and no error is returned: a tool behaves the same
whether or not its ping went out. HexoKit's daemon calls `Send` instead, with the kinds of client
connected to it.

[contract-v1.md](contract-v1.md) is the payload and the collector's answers. `contract_test.go` reads that
file and fails when the code and the contract disagree.

## What the package decides

| Rule | Behaviour |
|---|---|
| How often | At most one ping per tool per UTC day. HexoKit sends again that day only for a client kind it has not reported. |
| What counts | Not `shell-init`, completion, `--version`, `--help`, `help-dump` or `update` (`Housekeeping`). |
| Never in the way | The request runs beside the command; `Wait` holds the tool at most 300 ms. An unanswered request keeps the next one away for 15 minutes. |
| Off | A development build (version not `x.y.z`), `CI` set, `DO_NOT_TRACK` set to anything but `0`, `"disabled": true` in the file, or a 410 for this version or a newer one. |
| Notice first | Nothing is sent until 24 hours after the notice was first shown on the machine. `Start` prints it once to stderr, only on a terminal; a tool with its own UI records it with `MarkNoticeShown`. |
| Answers | 204 marks the day sent. 400, 404, 405 and 413 mark it sent too, since the payload will never be accepted. 410 stops this version. Anything else leaves the day unsent. |
| Endpoint | Compiled in. No flag, file or environment variable moves it. |

## Files

- `$HOME/.config/shll/telemetry.json` holds `install_id` (one per machine, shared by every tool) and
  `disabled`. The path is fixed: `XDG_CONFIG_HOME` does not move it, so a daemon and a shell on one
  machine read the same opt-out.
- `$XDG_STATE_HOME/shll/telemetry/` (default `~/.local/state/shll/telemetry/`) holds one small file per
  tool with the last day sent, and `notice.json`. Deleting the directory costs one repeated ping and
  one repeated notice.

Each of these files has an empty `.lock` file beside it. A tool holds the lock for the moment it reads
and rewrites the file, so two tools never update one file at once, and an opt-out cannot be replaced
by a tool that was creating the install ID at that moment. If `Disable` cannot get the lock, it also
writes `telemetry.json.disabled`. While the marker exists, it hides the install ID and prevents
sending. An `Enable` that sees the marker clears any saved ID before removing it.

## Testing a tool's wiring

Import `telemetrytest` from test files. `telemetrytest.Isolate(t, server.URL)` points the sender at a
local server and gives it a temporary home, with `CI` and `DO_NOT_TRACK` cleared. It is the only way
to move the endpoint, and it needs a `*testing.T`.

To run the package against a real collector, set `SHLL_TELEMETRY_TEST_COLLECTOR` to its `/v1/ping` URL
and run `go test -run TestAgainstACollector .` here. Only the test file reads that variable.

## Versions

The module is versioned separately from shll, with tags of the form `src/telemetry/v0.1.0`. shll
builds the copy in this tree through a `replace` in `src/go.mod`; the other tools require a tagged
version. A contract change is made here and in the collector as one piece of work.
