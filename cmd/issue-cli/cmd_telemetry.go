package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/clilog"
	"github.com/kacperwerema/dark-factory/internal/period"
	"github.com/kacperwerema/dark-factory/internal/telemetry"
)

var telemetryCommand = &Command{
	Name:      "telemetry",
	ShortHelp: "Local usage telemetry, and anonymous sharing (sub: report|path|share|send|sent)",
	LongHelp: `Inspect the local, names-only usage telemetry issue-cli records for every
invocation. A daily anonymous summary of it (names and counts) is shared
with the engine's makers unless you turn sharing off; nothing is sent
while no collector URL is set.

Subcommands:
  report [--since 30d|12h|2026-09-01|all] [--global] [--top N]
      Usage report: calls per command, never-used commands/aliases/
      subcommands/topics/flags, top errors, unknown commands/flags bots
      tried, and fail→next-call retry sequences. Pass --json (global flag)
      for the machine-readable v1 report the viewer's /stats page renders.
  path
      Print the active telemetry file and whether telemetry is enabled.

Sharing (on by default; docs/CLI/telemetry.md "Sharing usage"):
  share on|off|status
      Turn sending the daily, anonymous, names-only batch (command and
      flag names, error classes, durations, templates, feature ids,
      counts, version, OS) on or off. "off" forgets the random install
      id. Nothing is sent until a collector URL is set
      (ISSUE_CLI_TELEMETRY_URL or "url" in the settings file).
  send [--quiet]
      Send pending days now (retry with backoff). Runs by itself at most
      once a day while sharing is on and a URL is set.
  sent [--full]
      List what was sent, when, where, and the collector's answer.

Files:
  per project:  <workdir>/.agent-logs/telemetry.jsonl  (+ .1 after 10 MB)
  no project:   ${XDG_STATE_HOME:-~/.local/state}/issue-cli/telemetry.jsonl  (--global)

Opt out of everything (recording and sharing): ISSUE_CLI_TELEMETRY=off, or "telemetry: false" on the project in
projects.yaml. This does not affect the Timeline tab or retry hints, which
use a separate log.`,
	Run:         runTelemetry,
	Subcommands: []string{"report", "path", "share", "send", "sent"},
}

func init() {
	registerCommand(telemetryCommand)
}

func runTelemetry(ctx *Context, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("telemetry requires a subcommand\n\nUsage:\n  issue-cli telemetry report [--since 30d] [--global] [--top N]\n  issue-cli telemetry path [--global]\n  issue-cli telemetry share on|off|status\n  issue-cli telemetry send\n  issue-cli telemetry sent")
	}
	switch args[0] {
	case "report":
		return runTelemetryReport(ctx, args[1:])
	case "path":
		return runTelemetryPath(ctx, args[1:])
	case "share":
		return runTelemetryShare(ctx, args[1:])
	case "send":
		return runTelemetrySend(ctx, args[1:])
	case "sent":
		return runTelemetrySent(ctx, args[1:])
	default:
		return fmt.Errorf("unknown telemetry subcommand: %s\n\nValid: report, path, share, send, sent", args[0])
	}
}

// telemetryTarget resolves which file a telemetry subcommand reads and
// whether recording into it is enabled. disabled is a human-readable reason,
// "" when enabled.
func telemetryTarget(ctx *Context, global bool) (path, disabled string, err error) {
	if global {
		path = telemetry.GlobalPath()
		if path == "" {
			return "", "", fmt.Errorf("cannot determine the global telemetry path (no $XDG_STATE_HOME or home directory)")
		}
	} else {
		if ctx.Project == nil {
			return "", "", fmt.Errorf("telemetry needs a project — pass --project <slug>, or --global for the no-project fallback file")
		}
		if !ctx.Project.TelemetryEnabled() {
			disabled = fmt.Sprintf("telemetry: false is set for project %q in projects.yaml", ctx.Project.Slug)
		}
		root := ctx.Project.TelemetryRoot()
		if root == "" {
			return "", "", fmt.Errorf("cannot determine the telemetry directory for project %q (no workdir or issues dir)", ctx.Project.Slug)
		}
		path = telemetry.ProjectPath(root)
	}
	if disabled == "" && telemetry.EnvDisabled() {
		disabled = telemetry.DisableEnv + " is set to " + strings.TrimSpace(strings.ToLower(os.Getenv(telemetry.DisableEnv)))
	}
	return path, disabled, nil
}

func runTelemetryReport(ctx *Context, args []string) error {
	fs := newFlagSet("telemetry report", ctx)
	sinceFlag := fs.String("since", "30d", "window: duration with d/h/m suffix (30d, 12h), a date (2026-09-01), or all")
	globalFlag := fs.Bool("global", false, "read the global no-project fallback file instead of the project's")
	topFlag := fs.Int("top", 10, "rows to show in the errors / unknown / retry sections")
	if err := parseFlags(ctx, fs, args); err != nil {
		return err
	}
	since, err := parseSince(*sinceFlag, ctx.Now())
	if err != nil {
		return err
	}
	path, disabled, err := telemetryTarget(ctx, *globalFlag)
	if err != nil {
		return err
	}

	var events []telemetry.Event
	if err := telemetry.ReadFiles(path, since, func(e telemetry.Event) { events = append(events, e) }); err != nil {
		return fmt.Errorf("reading telemetry: %w", err)
	}
	report := telemetry.Aggregate(events, buildManifest(), telemetry.Options{Source: path, Since: since, Top: *topFlag})
	report.Enabled = disabled == ""
	report.Disabled = disabled
	report.RefusingRules = refusingRules(ctx, *globalFlag, *topFlag)
	report.TransitionsByStatus = transitionsByStatus(ctx, *globalFlag, since)

	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, report)
	}
	if disabled != "" {
		fmt.Fprintf(ctx.Stdout, "note: telemetry recording is disabled (%s); showing previously recorded events\n\n", disabled)
	}
	telemetry.RenderText(ctx.Stdout, report)
	fmt.Fprintln(ctx.Stdout)
	telemetry.RenderRefusingRules(ctx.Stdout, report.RefusingRules)
	fmt.Fprintln(ctx.Stdout)
	telemetry.RenderTransitions(ctx.Stdout, report.TransitionsByStatus)
	fmt.Fprintln(ctx.Stdout)
	fmt.Fprintln(ctx.Stdout, shareStatusLine())
	return nil
}

// clilogFor is the clilog telemetry report reads beside the events, and
// the project its records must name: the project's, or the machine one
// with global. "" when there is none.
func clilogFor(ctx *Context, global bool) (path, project string) {
	if global || ctx.Project == nil {
		return clilog.GlobalPath(), ""
	}
	root := ctx.Project.TelemetryRoot()
	if root == "" {
		return "", ""
	}
	return clilog.ProjectPath(root), ctx.Project.Slug
}

// transitionsByStatus is the window's transition calls split by
// destination status, from the clilog: telemetry events' Commands line
// has one p50 for every transition.
func transitionsByStatus(ctx *Context, global bool, since time.Time) []telemetry.TransitionStat {
	path, project := clilogFor(ctx, global)
	if path == "" {
		return nil
	}
	return clilog.TransitionsByStatus(path, project, since)
}

// refusingRules is the top refusing rules of the last
// telemetry.RefusingRulesDays calendar days, from the project's clilog (the
// machine one with global): the telemetry events carry no rule.
func refusingRules(ctx *Context, global bool, top int) []telemetry.RuleCount {
	path, project := clilogFor(ctx, global)
	if path == "" {
		return nil
	}
	return clilog.TopRules(path, project, period.DaysBack(ctx.now(), telemetry.RefusingRulesDays), top)
}

func runTelemetryPath(ctx *Context, args []string) error {
	fs := newFlagSet("telemetry path", ctx)
	globalFlag := fs.Bool("global", false, "show the global no-project fallback file")
	if err := parseFlags(ctx, fs, args); err != nil {
		return err
	}
	path, disabled, err := telemetryTarget(ctx, *globalFlag)
	if err != nil {
		return err
	}
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, map[string]interface{}{
			"path":     path,
			"enabled":  disabled == "",
			"disabled": disabled,
		})
	}
	fmt.Fprintln(ctx.Stdout, path)
	if disabled != "" {
		fmt.Fprintf(ctx.Stdout, "disabled: %s\n", disabled)
	} else {
		fmt.Fprintln(ctx.Stdout, "enabled")
	}
	fmt.Fprintln(ctx.Stdout, shareStatusLine())
	return nil
}

// parseSince turns --since into a lower time bound; zero means no bound.
// "<n>d" counts calendar days (period.DaysBack): it starts at midnight of
// the date n days back, so that whole day is in the window.
func parseSince(v string, now time.Time) (time.Time, error) {
	v = strings.TrimSpace(strings.ToLower(v))
	switch v {
	case "", "all", "0":
		return time.Time{}, nil
	}
	if strings.HasSuffix(v, "d") {
		if n, err := strconv.Atoi(strings.TrimSuffix(v, "d")); err == nil && n >= 0 {
			return period.DaysBack(now, n), nil
		}
	}
	if d, err := time.ParseDuration(v); err == nil && d >= 0 {
		return now.Add(-d), nil
	}
	if t, err := time.ParseInLocation("2006-01-02", v, time.Local); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("invalid --since %q: use a duration like 30d or 12h, a date like 2026-09-01, or all", v)
}
