// Package hook holds the seams the telemetry package's tests replace. It is
// internal so that only this module can reach them: a tool that imports
// telemetry cannot move the endpoint, and no environment variable or flag can.
package hook

import "time"

// Endpoint is where pings are posted. Release binaries never change it;
// telemetrytest points it at a test server.
var Endpoint = "https://telemetry.shll.ai/v1/ping"

// Now is the clock.
var Now = time.Now
