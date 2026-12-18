//go:build unix

package upload_test

import (
	"context"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/shllai/shll-cli/src/telemetry"
	"github.com/shllai/shll-cli/src/telemetry/internal/hook"
	"github.com/shllai/shll-cli/src/telemetry/telemetrytest"
	"github.com/shllai/shll-cli/src/telemetry/upload"
)

// uploaderEnv names the endpoint this test binary uploads to when it stands in
// for shll. The binary takes that part only when it was started under the
// name `shll`, which the tests arrange with a symlink.
const uploaderEnv = "TELEMETRY_TEST_UPLOADER_ENDPOINT"

// oldUploaderEnv makes the stand-in refuse --detach, as an shll released
// before the flag does.
const oldUploaderEnv = "TELEMETRY_TEST_UPLOADER_PREDATES_DETACH"

const standInName = "shll"

func TestMain(m *testing.M) {
	// Started as `shll`, this binary is the uploader and must never run the
	// tests: one of them starts it, and that would not end.
	if filepath.Base(os.Args[0]) == standInName {
		os.Exit(standInUploader(os.Args[1:], os.Getenv(uploaderEnv)))
	}
	os.Exit(m.Run())
}

// standInUploader does what `shll telemetry flush` does, against a loopback
// endpoint only: with --detach it starts the upload as a process of its own
// and returns; without it, it uploads.
func standInUploader(args []string, endpoint string) int {
	if slices.Equal(args, []string{"telemetry", "flush", "--detach"}) {
		if os.Getenv(oldUploaderEnv) != "" {
			return 2
		}
		cmd := exec.Command(os.Args[0], "telemetry", "flush")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if cmd.Start() != nil {
			return 1
		}
		return 0
	}
	if !isUploaderInvocation(args, endpoint) {
		return 2
	}
	hook.Endpoint = endpoint
	upload.Flush(context.Background())
	return 0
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

// standIn puts this test binary on PATH as `shll` and points it at endpoint.
func standIn(t *testing.T, endpoint string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(self, filepath.Join(bin, standInName)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv(uploaderEnv, endpoint)
}

func waitForUpload(t *testing.T, s *server, tool string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for telemetry.Inspect(tool, "1.2.3", "", nil).LastDay == "" {
		if time.Now().After(deadline) {
			t.Fatalf("the upload never completed; server saw %d pings", s.count())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// children lists the processes whose parent is this one, as "pid state",
// read from /proc. ok is false where /proc is not available.
func children(t *testing.T) (list []string, ok bool) {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, false
	}
	self := strconv.Itoa(os.Getpid())
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if err != nil {
			continue
		}
		// pid (comm) state ppid ...; comm may hold spaces, so cut after ")".
		stat := string(data)
		rest := strings.Fields(stat[strings.LastIndex(stat, ")")+1:])
		if len(rest) >= 2 && rest[1] == self {
			list = append(list, entry.Name()+" "+rest[0])
		}
	}
	return list, true
}

// The real chain, across processes: a tool records a use and returns at
// once, the uploader detaches itself and sends the ping on its own, and the
// next run of the tool finds the day answered. When Start returns, the tool
// has no child left: a tool that replaces itself with another program right
// away (gig starting an agent) leaves nothing behind for that program.
func TestAToolsUseIsSentByAnotherProcess(t *testing.T) {
	s := newServer(t)
	telemetrytest.Isolate(t, s.URL)
	hook.Kick = nil // start a real process, as a released tool does
	standIn(t, s.URL)

	began := time.Now()
	telemetry.Start("wt", "1.2.3", []string{"create"}).Wait()
	// Start waits for the uploader to detach, at most 250 ms; the stand-in
	// is this test binary, which is slow to start under the race detector.
	// The upload itself is never waited for.
	if waited := time.Since(began); waited > 400*time.Millisecond {
		t.Errorf("the tool waited %v; it must not wait for the upload", waited)
	}
	// The detach step is a process start: a few milliseconds, more on a
	// loaded machine or under the race detector. Once it has returned, this
	// process has no child, although the upload is still to come.
	deadline := time.Now().Add(5 * time.Second)
	for {
		left, ok := children(t)
		if !ok || len(left) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("child processes stayed attached after the uploader detached: %v", left)
		}
		time.Sleep(10 * time.Millisecond)
	}

	waitForUpload(t, s, "wt")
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

// An shll that predates --detach still gets the use sent: the tool starts the
// upload itself and collects it when it ends.
func TestAnOlderUploaderStillSends(t *testing.T) {
	s := newServer(t)
	telemetrytest.Isolate(t, s.URL)
	hook.Kick = nil
	standIn(t, s.URL)
	t.Setenv(oldUploaderEnv, "1")

	telemetry.Start("hop", "1.2.3", []string{"ls"}).Wait()
	waitForUpload(t, s, "hop")
	if s.count() != 1 {
		t.Errorf("%d pings, want 1", s.count())
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		left, ok := children(t)
		if !ok || len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the finished uploader was never collected: %v", left)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
