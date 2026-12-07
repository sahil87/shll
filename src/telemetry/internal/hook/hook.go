// Package hook holds the seams the telemetry package's tests replace. It is
// internal so that only this module can reach them: a tool that imports
// telemetry cannot move the endpoint, and no environment variable or flag can.
package hook

import (
	"context"
	"time"
)

// Endpoint is where pings are posted. Release binaries never change it;
// telemetrytest points it at a test server.
var Endpoint = "https://telemetry.shll.ai/v1/ping"

// Now is the clock.
var Now = time.Now

// Post sends one request body to endpoint and reports the HTTP status, or
// ok=false when there was no answer. The upload package supplies the real
// one; this module's other packages never link an HTTP client.
type Post func(ctx context.Context, endpoint, userAgent string, body []byte) (status int, ok bool)

// Engine is set by package telemetry to the value the upload package drives.
// It is untyped here because this package cannot import telemetry's types.
var Engine any

// Kick, when set, replaces starting the uploader in another process: it
// starts an upload in this one and returns a channel closed when it is done
// and a function that abandons it. telemetrytest sets it.
var Kick func() (done <-chan struct{}, cancel func())

// NewID, when set, returns a random lowercase UUID v4. The upload package
// sets it. It is a hook, not an import, so that package telemetry and this
// package never link a random source into a tool's binary.
var NewID func() (string, error)
