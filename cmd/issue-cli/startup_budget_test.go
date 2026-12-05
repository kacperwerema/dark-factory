package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/health"
	"github.com/kacperwerema/dark-factory/internal/testbin"
	"github.com/kacperwerema/dark-factory/internal/timing"
)

// The start-up budget, from the measurement on 9c3ab97 (20 warm runs of
// version on an installed-style build at load 18-24 on 14 cores: p50
// 20.7 ms, p90 23.2 ms; `hook read-nudge`, which returns at the top of
// main, ~10-15 ms; version/read-nudge 1.3-2× up to load 36). See
// factory/issue-cli-start-up-time-measured-a-health-row-for-it-and-a-budget-guard-set-from-the-measurement.
// A walk of the checkout on every call (stale_build.go's, 110-250 ms) is
// 10× the baseline and fails both.
const (
	startupLimit = 60 * time.Millisecond // ~3× the warm p50
	startupRatio = 4                     // × the same binary's read-nudge
	startupRuns  = 5
)

// TestIssueCLIStartupStaysUnderItsBudget runs the built issue-cli's
// version, the cli health family's command, against the same binary's
// `hook read-nudge` (same exec, page-ins and package init, no command), so
// what it holds to the budget is what a call costs before its own work.
func TestIssueCLIStartupStaysUnderItsBudget(t *testing.T) {
	bin := testbin.Path(t, "./cmd/issue-cli")
	dir := t.TempDir()
	env := health.CLIStartupEnv(os.Environ(), dir)
	call := func(args ...string) time.Duration {
		cmd := exec.Command(bin, args...)
		cmd.Dir, cmd.Env = dir, env
		start := time.Now()
		out, err := cmd.CombinedOutput()
		d := time.Since(start)
		if err != nil {
			t.Fatalf("issue-cli %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return d
	}
	// The first exec of a new build waits on macOS's first-exec check
	// (~0.4 s measured), which is not the code's.
	call("version")
	call("hook", "read-nudge")

	version := func() time.Duration { return call("version") }
	nudge := func() time.Duration { return call("hook", "read-nudge") }
	check := timing.Check{Limit: startupLimit, Ratio: startupRatio, Rounds: startupRuns}

	// The check bites: the same start made 10× slower (a per-call walk is
	// that) fails it (docs/testing.md, "Timing self-checks").
	if self := check.Run(check.Slowed(10, version, nudge)); !self.Missed() && !self.Saturated {
		t.Errorf("a version 10× slower passed the start-up budget: %s", self)
	}

	r := check.Run(version, nudge)
	r.SkipSaturated(t)
	if r.Slow {
		t.Errorf("issue-cli version start-up: %s (baseline: hook read-nudge, which returns at the top of main). "+
			"Something now costs every call before its work: an init() (GODEBUG=inittrace=1 issue-cli version lists each package's), "+
			"or a walk, git call or file read in main's path (cmd/issue-cli/main.go); see docs/workbench-files.md, \"The cli family\"", r)
	}
	t.Logf("issue-cli version start-up: %s", r)
}
