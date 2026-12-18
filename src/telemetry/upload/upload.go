// Package upload is the half of the telemetry sender that talks to the
// collector. Only programs that already carry a network stack import it: shll,
// which sends the uses the command-line tools record, and the HexoKit daemon,
// which sends those and its own ping.
package upload

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"net/http"

	"github.com/shllai/shll-cli/src/telemetry"
	"github.com/shllai/shll-cli/src/telemetry/internal/hook"
)

// engine is the part of package telemetry that decides what is due and
// records the answer. It reaches this package through internal/hook.
type engine interface {
	Send(ctx context.Context, post hook.Post, tool, version string, clients []telemetry.Client) (telemetry.Outcome, telemetry.Reason)
	Flush(ctx context.Context, post hook.Post) []telemetry.Flushed
}

func core() engine {
	e, _ := hook.Engine.(engine)
	return e
}

// Send reports clients for a long-running tool and blocks until the collector
// answers or ctx ends. It sends when the tool has not been answered for today,
// or when clients holds a kind today's pings have not carried; each ping
// carries every kind reported so far today. Send never prints the notice: the
// caller shows its own and records it with telemetry.MarkNoticeShown.
func Send(ctx context.Context, tool, version string, clients []telemetry.Client) (telemetry.Outcome, telemetry.Reason) {
	e := core()
	if e == nil {
		return telemetry.Skipped, telemetry.ReasonNone
	}
	return e.Send(ctx, post, tool, version, clients)
}

// Flush sends the ping for every tool that recorded a use today and has not
// been answered, and reports what it did for each. A use recorded on an
// earlier day is dropped, because the collector stamps the day on receipt.
// Every rule that stops a tool from sending stops Flush too, read from this
// process's environment and the machine's files.
func Flush(ctx context.Context) []telemetry.Flushed {
	e := core()
	if e == nil {
		return nil
	}
	return e.Flush(ctx, post)
}

var httpClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func post(ctx context.Context, endpoint, userAgent string, body []byte) (int, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	// The collector's answer is entirely in the status code.
	return resp.StatusCode, true
}

func init() { hook.NewID = randomID }

// randomID returns a random lowercase UUID v4, for the machine's install ID
// and for telling one upload attempt from another.
func randomID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:]), nil
}
