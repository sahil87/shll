package telemetry

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"sync"

	"github.com/shllai/shll-cli/src/telemetry/internal/hook"
)

// The tests in this package drive the engine with a poster of their own,
// because the real one lives in the upload package, which imports this one.

var testHTTPClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func testPost(ctx context.Context, endpoint, userAgent string, body []byte) (int, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := testHTTPClient.Do(req)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	return resp.StatusCode, true
}

// Send is the daemon's entry point, as the upload package exposes it.
func Send(ctx context.Context, tool, version string, clients []Client) (Outcome, Reason) {
	return engine{}.Send(ctx, testPost, tool, version, clients)
}

// flush is the uploader's entry point, as the upload package exposes it.
func flush(ctx context.Context) []Flushed {
	return engine{}.Flush(ctx, testPost)
}

// kickInProcess stands in for starting `shll telemetry flush`: the upload
// runs in this process, so a test can see it and Wait can bound it.
func kickInProcess(parent context.Context, uploads *sync.WaitGroup) (<-chan struct{}, func()) {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	uploads.Add(1)
	go func() {
		defer uploads.Done()
		defer close(done)
		defer cancel()
		flush(ctx)
	}()
	return done, cancel
}

// The upload package supplies the random IDs in a real program; these tests
// stand in for it.
func init() {
	hook.NewID = func() (string, error) {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return "", err
		}
		id[6] = (id[6] & 0x0f) | 0x40
		id[8] = (id[8] & 0x3f) | 0x80
		return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:]), nil
	}
}
