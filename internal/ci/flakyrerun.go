package ci

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/gitdir"
	"github.com/kacperwerema/dark-factory/internal/testresults"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// A red test step re-runs its failing tests once before main is marked
// red: on 2026-11-23 three reds (8e917e4, 0d325a2, c2862a0) were green on a
// plain re-run of the same head, and each held every start in the project
// until the lead ran ci run by hand. A command opts in with rerun:, a
// template the red's packages and tests fill in.

// testStep is the make validate step whose red is re-run; any other step
// red beside it (vet, fmt-check, leak-check, cover-cli …) is not.
const testStep = "test"

// rerunPlan is the re-run a red command gets, "" when none: the command
// has rerun:, did not time out, and its red is the test step alone (make
// validate's verdict names only test, or the output has no verdict line)
// with both failing tests and failing packages named. module is cut off
// the package paths.
func rerunPlan(c tracker.CICommand, output, module string, failures []string, timedOut bool) (cmd string, tests []string) {
	if c.Rerun == "" || timedOut || len(failures) == 0 {
		return "", nil
	}
	if all := validateVerdict.FindAllStringSubmatch(output, -1); len(all) > 0 {
		if steps := strings.Split(all[len(all)-1][1], ", "); len(steps) != 1 || steps[0] != testStep {
			return "", nil
		}
	}
	pkgs := testresults.ParseRedText(output, module).Packages
	if len(pkgs) == 0 {
		return "", nil
	}
	tests = topLevel(failures)
	return FillRerun(c.Rerun, pkgs, tests), tests
}

// FillRerun fills a rerun: template: {packages} with each package as a
// ./path ("." for the module root), {tests} with ^(TestA|TestB)$, the names
// regex-quoted.
func FillRerun(template string, pkgs, tests []string) string {
	paths := make([]string, len(pkgs))
	for i, p := range pkgs {
		switch {
		case p == ".", strings.HasPrefix(p, "./"):
			paths[i] = p
		case strings.Contains(strings.SplitN(p, "/", 2)[0], "."):
			paths[i] = p // a package outside the module, by its import path
		default:
			paths[i] = "./" + p
		}
	}
	quoted := make([]string, len(tests))
	for i, t := range tests {
		quoted[i] = regexp.QuoteMeta(t)
	}
	r := strings.NewReplacer("{packages}", strings.Join(paths, " "), "{tests}", "^("+strings.Join(quoted, "|")+")$")
	return r.Replace(template)
}

// topLevel is each failing test's top-level test, once, in order: go test
// -run matches a subtest's parent at the first level.
func topLevel(failures []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range failures {
		top, _, _ := strings.Cut(f, "/")
		if !seen[top] {
			seen[top] = true
			out = append(out, top)
		}
	}
	return out
}

// FlakyText is "TestA, TestB (green on re-run)", how ci status, the run's
// log and the lead tick name a flaky test.
func FlakyText(tests []string) string {
	return FailureList(tests) + " (green on re-run)"
}

// rerunFailing runs a red's failing tests once more in the CI worktree,
// its output appended to the run's log. Green: the run is green, Flaky
// names the tests and the log, kept in .ci/red (not marked first), is
// FlakyLog. Red again: the run stays red as it was.
func rerunFailing(opts Options, red *Run) *Run {
	root := opts.Root
	logPath := filepath.Join(root, red.Log)
	logFile, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		fmt.Fprintf(opts.Out, "CI could not re-run the failing tests: %v\n", err)
		return red
	}
	defer logFile.Close()
	out := io.MultiWriter(logFile, opts.Out)
	fmt.Fprintf(out, "\n== local CI: the test step failed (%s): re-running its failing tests once ==\n$ %s\n", FailureList(red.rerunTests), red.rerunCmd)

	ctx, cancel := context.WithTimeout(context.Background(), opts.Config.TierTimeout(red.Tier))
	defer cancel()
	start := time.Now()
	exit, timedOut, startErr := runCommand(ctx, WorktreePath(root), red.rerunCmd, opts.Config.NiceLevel(), "", out)
	red.Commands = append(red.Commands, CommandResult{Cmd: red.rerunCmd, Tier: red.Tier, Exit: exit, DurationMS: time.Since(start).Milliseconds(), TimedOut: timedOut})
	if startErr != nil || exit != 0 || timedOut {
		fmt.Fprintf(out, "\n== local CI: still red on re-run: %s stays red ==\n", red.Branch)
		logFile.Sync()
		red.LogTail = tail(logPath, tailLines)
		return red
	}
	red.Flaky = red.rerunTests
	fmt.Fprintf(out, "\nflaky: %s\n\n== local CI green at %s after re-running %s ==\n", FlakyText(red.Flaky), gitdir.ShortSHA(red.Sha), FailureList(red.Flaky))
	logFile.Sync()
	red.State, red.Failed, red.Failures, red.Red, red.Leftover = Green, "", nil, "", ""
	red.Finished = opts.now()
	red.LogTail = tail(logPath, tailLines)
	kept, err := keepRedLog(root, red, false)
	if err != nil {
		fmt.Fprintf(opts.Out, "CI could not keep the flaky red's log: %v\n", err)
	}
	red.FlakyLog = kept
	return red
}
