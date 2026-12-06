package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/sahil87/shll/internal/proc"
	"github.com/sahil87/shll/src/telemetry"
)

// telemetryTool is the name shll reports itself under.
const telemetryTool = "shll"

// telemetryVerb is the subcommand that shows and changes telemetry. Running it
// is not use of shll, so it never sends a ping of its own.
const telemetryVerb = "telemetry"

// updateVerb is shll's own update command. The shared sender treats `update`
// as housekeeping, because shll runs `<tool> update` on every tool; for shll
// itself it is the command the user typed, so it counts.
const updateVerb = "update"

const telemetryLong = `Show or change the anonymous usage telemetry of every tool in the toolkit.

Each tool sends one small ping on a UTC day it is used: its name and version,
this machine's operating system and CPU type, how it was installed, and a
random ID shared by the tools on this machine. HexoKit also sends the kinds of
client connected to it. The numbers are public at ` + telemetry.Dashboard + `.

Nothing is sent from development builds, when CI or DO_NOT_TRACK is set, or
until 24 hours after the one-time notice has been shown on this machine.

The opt-out and the ID live in ~/.config/shll/telemetry.json, which every tool
reads. Setting DO_NOT_TRACK=1 turns sending off without this command.`

// startTelemetry begins shll's ping for the day when args is a use of shll.
func startTelemetry(args []string) *telemetry.Run {
	if len(args) > 0 {
		switch args[0] {
		case telemetryVerb:
			return nil
		case updateVerb:
			args = args[1:]
		}
	}
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "-v" {
			return nil
		}
	}
	return telemetry.Start(telemetryTool, version, args)
}

func newTelemetryCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "telemetry",
		Short: "show or change anonymous usage telemetry for every shll tool",
		Long:  telemetryLong,
		Example: `  shll telemetry status
  shll telemetry status --json
  shll telemetry disable
  shll telemetry enable`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	status := &cobra.Command{
		Use:   "status",
		Short: "show whether telemetry is on, the install ID, and the exact payload each tool sends",
		Long: `Print whether telemetry is on for this machine, the install ID, and for every
installed tool the exact request body it sends. Read-only: it sends nothing
and creates nothing.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			jsonOut, _ := cmd.Flags().GetBool(jsonFlag)
			return runTelemetryStatus(cmd.Context(), cmd.OutOrStdout(), jsonOut)
		},
	}
	status.Flags().Bool(jsonFlag, false, "emit the status as a JSON object (for scripting)")
	cmd.AddCommand(status, &cobra.Command{
		Use:   "enable",
		Short: "turn telemetry on for every shll tool on this machine",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runTelemetryEnable(cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}, &cobra.Command{
		Use:   "disable",
		Short: "turn telemetry off for every shll tool on this machine and forget the install ID",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runTelemetryDisable(cmd.OutOrStdout())
		},
	})
	return cmd
}

func runTelemetryEnable(stdout, stderr io.Writer) error {
	if err := telemetry.Enable(); err != nil {
		return fmt.Errorf("could not turn telemetry on: %w", err)
	}
	fmt.Fprintln(stdout, "Telemetry is on for every shll tool on this machine.")
	if env := telemetry.ReadMachine().Env; env != telemetry.ReasonNone {
		fmt.Fprintf(stderr, "note: %s in this shell, so nothing is sent from it.\n", env)
	}
	return nil
}

func runTelemetryDisable(stdout io.Writer) error {
	if err := telemetry.Disable(); err != nil {
		return fmt.Errorf("could not turn telemetry off: %w", err)
	}
	fmt.Fprintln(stdout, "Telemetry is off for every shll tool on this machine. The install ID and the send history were removed.")
	return nil
}

// telemetryStatus is the `shll telemetry status --json` document. New fields
// are added as optional; existing ones keep their meaning.
type telemetryStatus struct {
	Enabled       bool                  `json:"enabled"`
	Reason        string                `json:"reason,omitempty"`
	InstallID     string                `json:"install_id,omitempty"`
	ConfigPath    string                `json:"config_path"`
	Endpoint      string                `json:"endpoint"`
	Dashboard     string                `json:"dashboard"`
	NoticeShownAt string                `json:"notice_shown_at,omitempty"`
	SendingStarts string                `json:"sending_starts,omitempty"`
	Tools         []telemetryToolStatus `json:"tools"`
}

type telemetryToolStatus struct {
	Name      string          `json:"name"`
	Installed bool            `json:"installed"`
	Version   string          `json:"version,omitempty"`
	Sends     bool            `json:"sends"`
	Reason    string          `json:"reason,omitempty"`
	LastSent  string          `json:"last_sent_day,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

func runTelemetryStatus(ctx context.Context, stdout io.Writer, jsonOut bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	status := readTelemetryStatus(ctx, time.Now())
	if jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(status)
	}
	writeTelemetryStatus(stdout, status)
	return nil
}

func readTelemetryStatus(ctx context.Context, now time.Time) telemetryStatus {
	machine := telemetry.ReadMachine()
	status := telemetryStatus{
		InstallID:  machine.InstallID,
		ConfigPath: machine.ConfigPath,
		Endpoint:   telemetry.Endpoint,
		Dashboard:  telemetry.Dashboard,
	}
	if !machine.NoticeShownAt.IsZero() {
		status.NoticeShownAt = machine.NoticeShownAt.UTC().Format(time.RFC3339)
		if starts := machine.NoticeShownAt.Add(telemetry.NoticeGrace); starts.After(now) {
			status.SendingStarts = starts.UTC().Format(time.RFC3339)
		}
	}
	status.Reason = machineOffReason(machine, now)
	status.Enabled = status.Reason == ""

	status.Tools = append(status.Tools, toolTelemetryStatus(telemetry.Inspect(telemetryTool, version, "", nil)))
	for _, tool := range Roster {
		if !isTelemetryTool(tool.Name) {
			continue
		}
		out, name, err := probeToolVersionWithName(ctx, tool)
		if err != nil {
			status.Tools = append(status.Tools, telemetryToolStatus{Name: tool.Name, Reason: notInstalledLabel})
			continue
		}
		report := telemetry.Inspect(tool.Name, normalizeVersion(string(out)), proc.Path(name), nil)
		status.Tools = append(status.Tools, toolTelemetryStatus(report))
	}
	return status
}

func isTelemetryTool(name string) bool {
	for _, tool := range telemetry.Tools() {
		if tool == name {
			return true
		}
	}
	return false
}

// machineOffReason is why no tool on this machine sends, in the words status
// prints; empty when telemetry is on.
func machineOffReason(machine telemetry.Machine, now time.Time) string {
	switch {
	case machine.Env != telemetry.ReasonNone:
		return string(machine.Env) + " in this shell"
	case machine.Problem != "":
		return machine.Problem + " (run `shll telemetry enable` or `shll telemetry disable` to rewrite it)"
	case machine.Disabled:
		return "turned off with `shll telemetry disable`"
	case machine.NoticeShownAt.IsZero():
		return "waiting for the one-time notice, which a tool prints the first time it runs in a terminal"
	case machine.NoticeShownAt.Add(telemetry.NoticeGrace).After(now):
		return "the notice was shown less than 24 hours ago"
	}
	return ""
}

func toolTelemetryStatus(report telemetry.Report) telemetryToolStatus {
	return telemetryToolStatus{
		Name:      report.Tool,
		Installed: true,
		Version:   report.Version,
		Sends:     report.Off == telemetry.ReasonNone,
		Reason:    string(report.Off),
		LastSent:  report.LastDay,
		Payload:   json.RawMessage(report.Body),
	}
}

func writeTelemetryStatus(stdout io.Writer, status telemetryStatus) {
	if status.Enabled {
		fmt.Fprintln(stdout, "Telemetry: on")
	} else {
		fmt.Fprintln(stdout, "Telemetry: off — "+status.Reason)
	}
	id := status.InstallID
	if id == "" {
		id = "not created yet (made when the first ping is due)"
	}
	fmt.Fprintln(stdout, "Install ID:", id)
	fmt.Fprintln(stdout, "File:", status.ConfigPath)
	if status.SendingStarts != "" {
		fmt.Fprintln(stdout, "Sending starts:", status.SendingStarts)
	}
	fmt.Fprintln(stdout, "Sent to:", status.Endpoint)
	fmt.Fprintln(stdout, "Public numbers:", status.Dashboard)

	fmt.Fprintln(stdout)
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "TOOL\tVERSION\tSENDS\tLAST SENT")
	for _, tool := range status.Tools {
		version, sends, last := tool.Version, "yes", tool.LastSent
		if !tool.Sends {
			sends = "no — " + tool.Reason
		}
		if version == "" {
			version = "-"
		}
		if last == "" {
			last = "never"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", tool.Name, version, sends, last)
	}
	_ = w.Flush()

	var payloads []telemetryToolStatus
	for _, tool := range status.Tools {
		if len(tool.Payload) > 0 {
			payloads = append(payloads, tool)
		}
	}
	if len(payloads) == 0 {
		return
	}
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, "The request body each tool sends, at most once per UTC day:")
	for _, tool := range payloads {
		fmt.Fprintf(stdout, "  %s\n", tool.Payload)
	}
	if strings.Contains(string(payloads[len(payloads)-1].Payload), `"install_id":""`) {
		fmt.Fprintln(stdout, `"install_id" is filled in once the ID exists.`)
	}
	for _, tool := range payloads {
		if tool.Name == "hexokit" {
			fmt.Fprintln(stdout, `hexokit also sends "clients": the kinds of UI client connected that day.`)
		}
	}
}
