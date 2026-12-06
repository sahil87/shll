package telemetry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// Contract limits (contract-v1.md).
const (
	schemaVersion = 1
	maxBodyBytes  = 2048
	maxClients    = 12
)

const other = "other"

// The enums of contract-v1.md. A value outside its enum is sent as "other",
// so no free text ever leaves the machine.
var (
	toolNames      = []string{"hexokit", "shll", "fab-kit", "gig", "wt", "idea", "tu", "hop"}
	machineOSes    = []string{"linux", "darwin", "windows", "freebsd", other}
	architectures  = []string{"amd64", "arm64", other}
	channels       = []string{channelBrew, other}
	clientSurfaces = []string{"browser", "shell", "pwa", other}
	clientOSes     = []string{"macos", "windows", "linux", "ios", "android", "chromeos", other}
	clientBrowsers = []string{"chrome", "safari", "firefox", "edge", "electron", other}
	clientForms    = []string{"desktop", "mobile", other}
)

const channelBrew = "brew"

// Client is one kind of UI client connected to HexoKit. Command-line tools
// send none.
type Client struct {
	Surface string `json:"surface"`
	OS      string `json:"os"`
	Browser string `json:"browser"`
	Form    string `json:"form"`
}

// payload is the request body. Its fields are the contract's, in the
// contract's order, and nothing else.
type payload struct {
	Schema    int      `json:"schema"`
	Tool      string   `json:"tool"`
	InstallID string   `json:"install_id"`
	Version   string   `json:"version"`
	OS        string   `json:"os"`
	Arch      string   `json:"arch"`
	Channel   string   `json:"channel"`
	Clients   []Client `json:"clients,omitempty"`
}

// Tools returns the tool names the collector accepts, in contract order.
func Tools() []string { return append([]string(nil), toolNames...) }

func knownTool(tool string) bool { return contains(toolNames, tool) }

func contains(set []string, value string) bool {
	for _, v := range set {
		if v == value {
			return true
		}
	}
	return false
}

func clamp(set []string, value string) string {
	if contains(set, value) {
		return value
	}
	return other
}

// releaseVersion returns the x.y.z form of a release version, accepting one
// leading "v". Anything else is a development build, which never sends.
func releaseVersion(version string) (string, bool) {
	v := strings.TrimPrefix(version, "v")
	if _, ok := versionParts(v); !ok {
		return "", false
	}
	return v, true
}

func versionParts(v string) ([3]int, bool) {
	var parts [3]int
	fields := strings.Split(v, ".")
	if len(fields) != len(parts) {
		return parts, false
	}
	for i, field := range fields {
		if len(field) < 1 || len(field) > 4 {
			return parts, false
		}
		for _, c := range field {
			if c < '0' || c > '9' {
				return parts, false
			}
			parts[i] = parts[i]*10 + int(c-'0')
		}
	}
	return parts, true
}

// versionAfter reports whether release version a is newer than b. A version
// that does not parse is never newer.
func versionAfter(a, b string) bool {
	pa, okA := versionParts(a)
	pb, okB := versionParts(b)
	if !okA || !okB {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

// validInstallID reports whether id is a lowercase UUID v4.
func validInstallID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		case 14:
			if c != '4' {
				return false
			}
		case 19:
			if c != '8' && c != '9' && c != 'a' && c != 'b' {
				return false
			}
		default:
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return false
			}
		}
	}
	return true
}

// normalizeClients clamps every field to its enum, drops duplicates, sorts
// and caps the set at the contract's limit.
func normalizeClients(clients []Client) []Client {
	seen := make(map[Client]bool, len(clients))
	out := make([]Client, 0, len(clients))
	for _, c := range clients {
		c = Client{
			Surface: clamp(clientSurfaces, c.Surface),
			OS:      clamp(clientOSes, c.OS),
			Browser: clamp(clientBrowsers, c.Browser),
			Form:    clamp(clientForms, c.Form),
		}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return clientKey(out[i]) < clientKey(out[j]) })
	if len(out) > maxClients {
		out = out[:maxClients]
	}
	return out
}

func clientKey(c Client) string {
	return c.Surface + "/" + c.OS + "/" + c.Browser + "/" + c.Form
}

// unionClients merges new kinds into those already acknowledged. Acknowledged
// kinds keep their place when the set is at the contract's limit.
func unionClients(acked, more []Client) []Client {
	acked = normalizeClients(acked)
	seen := make(map[Client]bool, len(acked))
	for _, c := range acked {
		seen[c] = true
	}
	out := acked
	for _, c := range normalizeClients(more) {
		if len(out) >= maxClients {
			break
		}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return clientKey(out[i]) < clientKey(out[j]) })
	return out
}

// Channel reports how the binary at exe was installed: "brew" when it
// resolves into a Homebrew Cellar, otherwise "other". An empty exe means the
// running binary.
func Channel(exe string) string {
	if exe == "" {
		running, err := os.Executable()
		if err != nil {
			return other
		}
		exe = running
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if strings.Contains(filepath.ToSlash(exe), "/Cellar/") {
		return channelBrew
	}
	return other
}

func newPayload(tool, version, installID, channel string, clients []Client) payload {
	return payload{
		Schema:    schemaVersion,
		Tool:      tool,
		InstallID: installID,
		Version:   version,
		OS:        clamp(machineOSes, runtime.GOOS),
		Arch:      clamp(architectures, runtime.GOARCH),
		Channel:   clamp(channels, channel),
		Clients:   clients,
	}
}

func (p payload) body() ([]byte, error) {
	return json.Marshal(p)
}
