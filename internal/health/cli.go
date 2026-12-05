package health

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/viewerstate"
)

// The cli family: what one issue-cli call costs before it does any work,
// timed on `issue-cli version` as an agent calls it. Agents make hundreds
// of calls an issue, and nothing else times the start (clilog's duration
// starts at main, after exec and init). The measurement behind it, and the
// budget TestIssueCLIStartupStaysUnderItsBudget holds a build to, is in
// factory/issue-cli-start-up-time-measured-a-health-row-for-it-and-a-budget-guard-set-from-the-measurement.
// See docs/workbench-files.md, "The cli family".
func init() {
	Register(CLIFamily, cliFamily)
	Describe(CLIFamily, "start-up of issue-cli version; budget: TestIssueCLIStartupStaysUnderItsBudget")
}

// CLIFamily is the family's name; CLIStartupMetric its one series.
const (
	CLIFamily        = "cli"
	CLIStartupMetric = "cli.startup_ms"
)

// UnitMS is a duration in milliseconds.
const UnitMS = "ms"

// CLIStartupRuns is how many timed runs the family takes, after one
// untimed warm-up (the first exec of a new build waits on macOS's
// first-exec check, ~0.4 s, which is not the code's).
const CLIStartupRuns = 5

// cliStartupBinary is the issue-cli the family times: the one on PATH (the
// installed build agents call, so the series moves with an install), else
// the snapshot's own executable when it is an issue-cli. A var for tests.
// In a test binary it is none (errInTestBinary): a test whose snapshot
// runs every family (a viewer's, a playtest's) must not run the machine's
// installed issue-cli; the family's own tests set a stand-in.
var cliStartupBinary = func() (string, error) {
	if testing.Testing() {
		return "", errInTestBinary
	}
	if p, err := exec.LookPath("issue-cli"); err == nil {
		return p, nil
	}
	if exe, err := os.Executable(); err == nil && strings.HasPrefix(filepath.Base(exe), "issue-cli") {
		return exe, nil
	}
	return "", fmt.Errorf("no issue-cli on PATH")
}

var errInTestBinary = errors.New("a test binary times no issue-cli")

func cliFamily(ctx context.Context, env Env) ([]Metric, error) {
	if env.Backfill {
		return nil, ErrNoPast
	}
	bin, err := cliStartupBinary()
	if errors.Is(err, errInTestBinary) {
		return nil, nil
	}
	if err != nil {
		Warn(ctx, "cli.startup_ms: %v, so no start-up row", err)
		return nil, nil
	}
	runs, err := TimeCLIStartup(ctx, bin, CLIStartupRuns)
	if err != nil {
		return nil, err
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i] < runs[j] })
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()/100) / 10 }
	help := fmt.Sprintf("Wall time of one `issue-cli version` (%s), %d runs after a warm-up, outside the project", bin, len(runs))
	return []Metric{
		{Name: CLIStartupMetric, Labels: map[string]string{"cmd": "version", "stat": "p50"}, Value: ms(runs[len(runs)/2]), Unit: UnitMS, Help: help},
		{Name: CLIStartupMetric, Labels: map[string]string{"cmd": "version", "stat": "max"}, Value: ms(runs[len(runs)-1]), Unit: UnitMS, Help: help},
	}, nil
}

// TimeCLIStartup runs `bin version` once untimed, then n times timed, and
// returns the n wall times. Each run is outside any project: its own
// working folder (CLIStartupDir), no ISSUE_VIEWER_* variable, and
// XDG_STATE_HOME and XDG_CONFIG_HOME in that folder, so no run writes a
// clilog or telemetry line into a real project or the machine's state.
func TimeCLIStartup(ctx context.Context, bin string, n int) ([]time.Duration, error) {
	dir, err := CLIStartupDir(time.Now())
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	env := CLIStartupEnv(os.Environ(), dir)
	run := func() (time.Duration, error) {
		cmd := exec.CommandContext(ctx, bin, "version")
		cmd.Dir, cmd.Env = dir, env
		start := time.Now()
		out, err := cmd.CombinedOutput()
		d := time.Since(start)
		if err != nil {
			return 0, fmt.Errorf("%s version: %v: %s", bin, err, strings.TrimSpace(string(out)))
		}
		return d, nil
	}
	if _, err := run(); err != nil {
		return nil, err
	}
	runs := make([]time.Duration, 0, n)
	for range n {
		d, err := run()
		if err != nil {
			return nil, err
		}
		runs = append(runs, d)
	}
	return runs, nil
}

// cliStartupStale is how old another process's run folder is before a run
// takes it: a snapshot killed mid-family (a viewer stopped by its test)
// leaves its folder, and the family takes 6 runs of tens of ms.
const cliStartupStale = 10 * time.Minute

// CLIStartupDir is this process's run folder, empty, under the machine's
// state (<state>/machine/cli-startup/<pid>), not $TMPDIR: a kill mid-run
// leaves nothing in a test's TMPDIR, and the next run takes what it left.
func CLIStartupDir(now time.Time) (string, error) {
	state := viewerstate.Dir()
	if state == "" {
		return "", fmt.Errorf("no state folder (XDG_STATE_HOME or HOME)")
	}
	parent := filepath.Join(state, "machine", "cli-startup")
	own := strconv.Itoa(os.Getpid())
	if entries, err := os.ReadDir(parent); err == nil {
		for _, e := range entries {
			if info, err := e.Info(); err == nil && e.Name() != own && now.Sub(info.ModTime()) > cliStartupStale {
				_ = os.RemoveAll(filepath.Join(parent, e.Name()))
			}
		}
	}
	dir := filepath.Join(parent, own)
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	return dir, os.MkdirAll(dir, 0o700)
}

// CLIStartupEnv is environ for a start-up run in dir: without the
// variables that name a project or an issue (ISSUE_VIEWER_*) or the
// machine's state and config folders, with both folders in dir.
func CLIStartupEnv(environ []string, dir string) []string {
	env := make([]string, 0, len(environ)+2)
	for _, kv := range environ {
		if strings.HasPrefix(kv, "ISSUE_VIEWER_") || strings.HasPrefix(kv, "XDG_STATE_HOME=") || strings.HasPrefix(kv, "XDG_CONFIG_HOME=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "XDG_STATE_HOME="+filepath.Join(dir, "state"), "XDG_CONFIG_HOME="+filepath.Join(dir, "config"))
}

// CLIStartupLine is the cli family's summary for issue-cli health's family
// line ("version p50 21 ms (max 24 ms)"), "" when the snapshot has no row.
func (s *Snapshot) CLIStartupLine() string {
	p50, ok := s.Value(CLIStartupMetric, map[string]string{"cmd": "version", "stat": "p50"})
	if !ok {
		return ""
	}
	line := fmt.Sprintf("version p50 %g ms", p50)
	if mx, ok := s.Value(CLIStartupMetric, map[string]string{"cmd": "version", "stat": "max"}); ok {
		line += fmt.Sprintf(" (max %g ms)", mx)
	}
	return line
}
