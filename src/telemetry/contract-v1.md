# shll telemetry contract v1

> The public copy of the contract between every shll tool and the collector behind
> https://telemetry.hexokit.com. The sender in this directory implements it, and `contract_test.go` pins
> the sender to this file. The collector is built and tested against its own copy. The two must match:
> change both in one piece of work.

**Request.** `POST https://telemetry.shll.ai/v1/ping`, body is JSON, at most 2048 bytes. One ping is sent
per tool. The HexoKit daemon sends its own. A command-line tool makes no request: it records its use in a
local file, and `shll` or the HexoKit daemon sends the ping for it. The example is HexoKit's; the other
tools' pings carry the same fields without `clients`.

```json
{
  "schema": 1,
  "tool": "hexokit",
  "install_id": "3f2b8c1e-9a4d-4c7b-8e21-5d6f7a8b9c0d",
  "version": "2.14.0",
  "os": "linux",
  "arch": "amd64",
  "channel": "brew",
  "clients": [
    { "surface": "browser", "os": "macos", "browser": "chrome", "form": "desktop" },
    { "surface": "shell",   "os": "macos", "browser": "electron", "form": "desktop" }
  ]
}
```

| Field | Rule | On violation |
|---|---|---|
| `schema` | integer `1` | 400 `unsupported_schema` |
| `tool` | allowlist: `hexokit` `shll` `fab-kit` `gig` `wt` `idea` `tu` `hop` | 400 `unknown_tool` |
| `install_id` | one per machine, shared by every shll tool; lowercase UUID v4: `^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$` | 400 `bad_install_id` |
| `version` | `^\d{1,4}\.\d{1,4}\.\d{1,4}$` (dev builds never send) | 400 `bad_version` |
| `os` (the machine running the tool) | enum: `linux` `darwin` `windows` `freebsd` `other` | see enum rule |
| `arch` | enum: `amd64` `arm64` `other` | see enum rule |
| `channel` | enum: `brew` `other` | see enum rule |
| `clients` | optional; if present, an array of 0–12 objects, duplicates collapsed. HexoKit sends it; other tools omit it | 400 `bad_clients` |
| `clients[].surface` | enum: `browser` `shell` `pwa` `other` | see enum rule |
| `clients[].os` | enum: `macos` `windows` `linux` `ios` `android` `chromeos` `other` | see enum rule |
| `clients[].browser` | enum: `chrome` `safari` `firefox` `edge` `electron` `other` | see enum rule |
| `clients[].form` | enum: `desktop` `mobile` `other` | see enum rule |

**Enum rule.** A value that is a string matching `^[a-z0-9_-]{1,24}$` but is not in the enum is stored
as `other`. Anything else (wrong type, wrong shape, missing) is 400 `bad_field`. This means a newer
tool that knows a bucket the collector doesn't still gets counted, and no free text is ever stored.

**Unknown fields** at any level are ignored and never stored.

**The day is stamped by the collector**: the UTC date at receipt. The client sends no date or time.

**Repeats are fine.** Several pings for the same `(day, tool, install_id)` update that one row (last
write wins for `version`/`os`/`arch`/`channel`) and union the client kinds. The intended behaviour: a ping
is sent for a CLI after its first invocation of a UTC day; the HexoKit daemon pings at the first client
connect of a UTC day, and again only when a client kind appears that it hasn't reported that day, each
carrying the cumulative set. A use that could not be sent on its own UTC day is dropped, never sent late.

**Responses.**

| Status | Meaning | Client behaviour |
|---|---|---|
| 204 | accepted | mark the day as sent |
| 400 | invalid; body `{"error":"<code>"}` | drop silently, do not retry that payload |
| 404 / 405 | wrong path / method (`Allow: POST` on 405) | — |
| 410 | reserved: collector retired | stop sending until the tool is upgraded |
| 413 | body over 2048 bytes | drop silently |
| 429 | rate limited | try again at the next natural trigger |
| 5xx | collector fault | try again at the next natural trigger |

The collector sends **no CORS headers** and answers `OPTIONS` with 405: this endpoint is called by
`shll` and the HexoKit daemon, and browsers must not be able to post to it. `GET /` returns a short
plain-text description; `GET /health` returns `200 ok`. The public numbers and the statement of what is
stored are at https://telemetry.hexokit.com.

