package telemetry

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/shllai/shll-cli/src/telemetry/internal/hook"
)

// These tests read contract-v1.md and fail when the sender and the published
// contract disagree, so neither can change without the other.

func contract(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("contract-v1.md")
	if err != nil {
		t.Fatalf("read the contract: %v", err)
	}
	return string(data)
}

// tableRow returns the cells of the contract table row whose first cell
// starts with the given field.
func tableRow(t *testing.T, doc, field string) []string {
	t.Helper()
	for _, line := range strings.Split(doc, "\n") {
		if !strings.HasPrefix(line, "| "+field) {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		return cells
	}
	t.Fatalf("the contract has no row for %s", field)
	return nil
}

var codeSpan = regexp.MustCompile("`([^`]+)`")

func codeSpans(cell string) []string {
	var out []string
	for _, match := range codeSpan.FindAllStringSubmatch(cell, -1) {
		out = append(out, match[1])
	}
	return out
}

func TestContractEndpointAndBodyLimit(t *testing.T) {
	doc := contract(t)
	request := regexp.MustCompile("\\*\\*Request\\.\\*\\* `POST ([^`]+)`, body is JSON, at most (\\d+) bytes").FindStringSubmatch(doc)
	if request == nil {
		t.Fatal("the contract's request line did not parse")
	}
	if request[1] != Endpoint || hook.Endpoint != Endpoint {
		t.Errorf("endpoint: contract %q, Endpoint %q, in use %q", request[1], Endpoint, hook.Endpoint)
	}
	if request[2] != "2048" || maxBodyBytes != 2048 {
		t.Errorf("body limit: contract %s, sender %d", request[2], maxBodyBytes)
	}
}

func TestContractEnums(t *testing.T) {
	doc := contract(t)
	for field, want := range map[string][]string{
		"`tool`":              toolNames,
		"`os`":                machineOSes,
		"`arch`":              architectures,
		"`channel`":           channels,
		"`clients[].surface`": clientSurfaces,
		"`clients[].os`":      clientOSes,
		"`clients[].browser`": clientBrowsers,
		"`clients[].form`":    clientForms,
	} {
		if got := codeSpans(tableRow(t, doc, field)[1]); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: contract %v, sender %v", field, got, want)
		}
	}
	if cell := tableRow(t, doc, "`schema`")[1]; cell != "integer `1`" || schemaVersion != 1 {
		t.Errorf("schema: contract %q, sender %d", cell, schemaVersion)
	}
	if cell := tableRow(t, doc, "`clients`")[1]; !strings.Contains(cell, "0–12 objects") || maxClients != 12 {
		t.Errorf("clients limit: contract %q, sender %d", cell, maxClients)
	}
}

func TestContractPatterns(t *testing.T) {
	doc := contract(t)
	idPattern := regexp.MustCompile(codeSpans(tableRow(t, doc, "`install_id`")[1])[0])
	for i := 0; i < 200; i++ {
		id, err := newInstallID()
		if err != nil {
			t.Fatal(err)
		}
		if !idPattern.MatchString(id) || !validInstallID(id) {
			t.Fatalf("generated ID %q does not match the contract", id)
		}
	}
	for _, id := range []string{
		"", "3F2B8C1E-9A4D-4C7B-8E21-5D6F7A8B9C0D", "3f2b8c1e-9a4d-1c7b-8e21-5d6f7a8b9c0d",
		"3f2b8c1e-9a4d-4c7b-ce21-5d6f7a8b9c0d", "3f2b8c1e9a4d4c7b8e215d6f7a8b9c0d", "3f2b8c1e-9a4d-4c7b-8e21-5d6f7a8b9c0g",
	} {
		if validInstallID(id) != idPattern.MatchString(id) {
			t.Errorf("validInstallID(%q) disagrees with the contract pattern", id)
		}
	}

	versionPattern := regexp.MustCompile(codeSpans(tableRow(t, doc, "`version`")[1])[0])
	for _, v := range []string{"0.0.0", "2.14.0", "9999.9999.9999", "10000.0.0", "1.2", "1.2.3.4", "1.2.x", "1.2.3-rc1", "", "dev", "1..3"} {
		_, ok := releaseVersion(v)
		if ok != versionPattern.MatchString(v) {
			t.Errorf("releaseVersion(%q) = %v disagrees with the contract pattern", v, ok)
		}
	}
	if got, ok := releaseVersion("v0.1.39"); !ok || got != "0.1.39" {
		t.Errorf("releaseVersion(v0.1.39) = %q, %v; want the bare release", got, ok)
	}
}

// The contract's example body, rebuilt by the sender, must come out with the
// same fields in the same order and nothing else.
func TestContractExamplePayload(t *testing.T) {
	doc := contract(t)
	start := strings.Index(doc, "```json\n")
	end := strings.Index(doc[start+8:], "```")
	if start < 0 || end < 0 {
		t.Fatal("the contract's example body did not parse")
	}
	var want bytes.Buffer
	if err := json.Compact(&want, []byte(doc[start+8:start+8+end])); err != nil {
		t.Fatalf("compact the example: %v", err)
	}

	p := payload{
		Schema: schemaVersion, Tool: "hexokit", InstallID: "3f2b8c1e-9a4d-4c7b-8e21-5d6f7a8b9c0d",
		Version: "2.14.0", OS: "linux", Arch: "amd64", Channel: "brew",
		Clients: normalizeClients([]Client{
			{Surface: "shell", OS: "macos", Browser: "electron", Form: "desktop"},
			{Surface: "browser", OS: "macos", Browser: "chrome", Form: "desktop"},
		}),
	}
	got, err := p.body()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want.String() {
		t.Errorf("payload differs from the contract's example\n got: %s\nwant: %s", got, want.String())
	}

	p.Clients = nil
	got, _ = p.body()
	if strings.Contains(string(got), "clients") {
		t.Errorf("a tool with no clients must omit the field: %s", got)
	}
}

func TestContractResponses(t *testing.T) {
	doc := contract(t)
	want := map[int]Outcome{
		http.StatusNoContent:             Sent,
		http.StatusBadRequest:            Rejected,
		http.StatusNotFound:              Rejected,
		http.StatusMethodNotAllowed:      Rejected,
		http.StatusGone:                  Retired,
		http.StatusRequestEntityTooLarge: Rejected,
		http.StatusTooManyRequests:       Failed,
		http.StatusInternalServerError:   Failed,
		http.StatusBadGateway:            Failed,
		http.StatusServiceUnavailable:    Failed,
	}
	for _, status := range []string{"204", "400", "404 / 405", "410", "413", "429", "5xx"} {
		tableRow(t, doc, status) // every status the sender handles is a row of the contract
	}
	for status, outcome := range want {
		if got := outcomeFor(status); got != outcome {
			t.Errorf("status %d: outcome %d, want %d", status, got, outcome)
		}
	}
	// Anything the contract does not list is not an acceptance.
	for _, status := range []int{200, 201, 301, 302, 401, 403} {
		if got := outcomeFor(status); got != Failed {
			t.Errorf("unlisted status %d: outcome %d, want Failed", status, got)
		}
	}
}

func TestLargestPayloadFitsTheBodyLimit(t *testing.T) {
	var clients []Client
	for _, surface := range clientSurfaces {
		for _, system := range clientOSes {
			clients = append(clients, Client{Surface: surface, OS: system, Browser: "electron", Form: "desktop"})
		}
	}
	clients = normalizeClients(clients)
	if len(clients) != maxClients {
		t.Fatalf("normalizeClients kept %d kinds, want the cap of %d", len(clients), maxClients)
	}
	body, err := newPayload("hexokit", "9999.9999.9999", "3f2b8c1e-9a4d-4c7b-8e21-5d6f7a8b9c0d", "brew", clients).body()
	if err != nil {
		t.Fatal(err)
	}
	if len(body) > maxBodyBytes {
		t.Errorf("largest payload is %d bytes, over the limit of %d", len(body), maxBodyBytes)
	}
}
