package upload_test

import (
	"context"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sahil87/shll/src/telemetry"
	"github.com/sahil87/shll/src/telemetry/internal/hook"
	"github.com/sahil87/shll/src/telemetry/telemetrytest"
	"github.com/sahil87/shll/src/telemetry/upload"
)

// uploaderEnv turns this test binary into a stand-in for `shll telemetry
// flush` when started with those arguments and a loopback endpoint.
const uploaderEnv = "TELEMETRY_TEST_UPLOADER_ENDPOINT"

func TestMain(m *testing.M) {
	if endpoint := os.Getenv(uploaderEnv); isUploaderInvocation(os.Args[1:], endpoint) {
		hook.Endpoint = endpoint
		upload.Flush(context.Background())
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func isUploaderInvocation(args []string, endpoint string) bool {
	if !slices.Equal(args, []string{"telemetry", "flush"}) {
		return false
	}
	u, err := url.Parse(endpoint)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && net.ParseIP(u.Hostname()).IsLoopback()
}

func TestUploaderInvocationRequiresExactArgsAndLoopback(t *testing.T) {
	const loopback = "http://127.0.0.1:8080/v1/ping"
	flush := []string{"telemetry", "flush"}
	for _, tc := range []struct {
		name     string
		args     []string
		endpoint string
		want     bool
	}{
		{name: "IPv4 loopback", args: flush, endpoint: loopback, want: true},
		{name: "IPv6 loopback", args: flush, endpoint: "http://[::1]:8080", want: true},
		{name: "inherited endpoint with test flags", args: []string{"-test.v"}, endpoint: loopback},
		{name: "inherited endpoint without arguments", endpoint: loopback},
		{name: "extra argument", args: []string{"telemetry", "flush", "extra"}, endpoint: loopback},
		{name: "wrong verb", args: []string{"telemetry", "status"}, endpoint: loopback},
		{name: "remote host", args: flush, endpoint: "https://example.invalid/v1/ping"},
		{name: "remote IP", args: flush, endpoint: "http://192.0.2.1:8080"},
		{name: "loopback in userinfo", args: flush, endpoint: "http://127.0.0.1@example.invalid"},
		{name: "relative URL", args: flush, endpoint: "127.0.0.1/v1/ping"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isUploaderInvocation(tc.args, tc.endpoint); got != tc.want {
				t.Errorf("uploader mode for %v and %q = %t, want %t", tc.args, tc.endpoint, got, tc.want)
			}
		})
	}
}

// The real chain, across processes: a tool records a use and returns at
// once, the uploader it started runs on its own and sends the ping, and the
// next run of the tool finds the day answered.
func TestAToolsUseIsSentByAnotherProcess(t *testing.T) {
	s := newServer(t)
	telemetrytest.Isolate(t, s.URL)
	hook.Kick = nil // start a real process, as a released tool does

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(self, filepath.Join(bin, "shll")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv(uploaderEnv, s.URL)

	began := time.Now()
	telemetry.Start("wt", "1.2.3", []string{"create"}).Wait()
	if waited := time.Since(began); waited > 150*time.Millisecond {
		t.Errorf("the tool waited %v; it must not wait for the upload", waited)
	}

	deadline := time.Now().Add(10 * time.Second)
	for telemetry.Inspect("wt", "1.2.3", "", nil).LastDay == "" {
		if time.Now().After(deadline) {
			t.Fatalf("the upload never completed; server saw %d pings", s.count())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if s.count() != 1 {
		t.Errorf("%d pings, want 1", s.count())
	}
	if body := s.bodies[0]; body["tool"] != "wt" || body["version"] != "1.2.3" {
		t.Errorf("ping body: %v", body)
	}

	// The day is answered: more runs start nothing.
	telemetry.Start("wt", "1.2.3", []string{"list"}).Wait()
	time.Sleep(200 * time.Millisecond)
	if s.count() != 1 {
		t.Errorf("%d pings after a second run the same day, want 1", s.count())
	}
}
