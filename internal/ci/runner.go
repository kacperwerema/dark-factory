package ci

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kacperwerema/dark-factory/internal/gitdir"
	"github.com/kacperwerema/dark-factory/internal/procs"
	"github.com/kacperwerema/dark-factory/internal/testbudget"
	"github.com/kacperwerema/dark-factory/internal/testresults"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// tailLines is how much of the log a run record and the state keep.
const tailLines = 40

// maxFailures caps the test names pulled from one command's output.
const maxFailures = 50

// Options is one `issue-cli ci run`.
type Options struct {
	// Root is the main checkout (see RepoRoot).
	Root   string
	Config *tracker.CIConfig
	// Tier is "" or "default" for the commands that run on every move, or a
	// named tier, which runs the default commands and its own, once.
	Tier string
	// OnlyUntested skips the run when the head was already tested (the
	// watchers set it; a manual `ci run` re-tests the head).
	OnlyUntested bool
	// Out receives the live output (the tmux window); nil discards it.
	Out io.Writer
	// Issues resolves merged branches to issues.
	Issues func() []*tracker.Issue
	// Report is called after each run with the state before and after it.
	Report func(prev *State, run *Run, next *State)
	Now    func() time.Time
}

func (o *Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

// Execute runs CI under the project lock until the branch head has been
// tested: merges that land during a run give one more run, of the newest
// head. It returns the runs it made; ErrBusy (with the holder) when another
// run is live.
func Execute(opts Options) ([]*Run, *Lock, error) {
	if !opts.Config.Enabled() {
		return nil, nil, errors.New("ci is not configured: add a ci: block to workflow.yaml")
	}
	tier := opts.Tier
	if tier == "" {
		tier = defaultTier
	}
	if tier != defaultTier && !hasTier(opts.Config, tier) {
		return nil, nil, fmt.Errorf("ci.run has no command with tier %q (tiers: %s)", tier, strings.Join(append([]string{defaultTier}, opts.Config.Tiers()...), ", "))
	}
	branch, err := ResolveBranch(opts.Root, opts.Config)
	if err != nil {
		return nil, nil, err
	}
	if opts.Out == nil {
		opts.Out = io.Discard
	}

	me := Lock{PID: os.Getpid(), Tier: tier, Started: opts.now()}
	held, err := acquireLock(opts.Root, me)
	// A release check holds the lock for its own full suite: wait for it
	// rather than run beside it (two suites at once starve the machine).
	for said := false; errors.Is(err, ErrBusy) && held != nil && held.Tier == ReleaseTier; said = true {
		if !said {
			fmt.Fprintf(opts.Out, "local CI: waiting for the release check (pid %d, started %s ago) to finish\n", held.PID, Ago(opts.now().Sub(held.Started)))
		}
		time.Sleep(LockPoll)
		held, err = acquireLock(opts.Root, me)
	}
	if err != nil {
		return nil, held, err
	}
	defer releaseLock(opts.Root, me.PID)

	var runs []*Run
	for first := true; ; first = false {
		head, err := Head(opts.Root, branch)
		if err != nil || head == "" {
			return runs, nil, fmt.Errorf("branch %s not found in %s", branch, opts.Root)
		}
		prev, err := ReadState(opts.Root)
		if err != nil {
			return runs, nil, err
		}
		if tier != defaultTier {
			if !first {
				break
			}
		} else if prev != nil && prev.LastSha == head && (!first || opts.OnlyUntested) {
			break
		}

		me.Sha = head
		updateLock(opts.Root, me)
		run := runOnce(opts, branch, tier, head, prev)
		if run.State == Red && run.timingOnly && tier == defaultTier {
			run = rerunTiming(opts, branch, head, prev, run)
		} else if run.State == Red && run.rerunCmd != "" && tier == defaultTier {
			run = rerunFailing(opts, run)
		}
		keepRed(opts, run, prev)
		next := applyRun(prev, run)
		if err := writeRun(opts.Root, run); err != nil {
			return runs, nil, err
		}
		if err := WriteState(opts.Root, next); err != nil {
			return runs, nil, err
		}
		runs = append(runs, run)
		if opts.Report != nil {
			opts.Report(prev, run, next)
		}
		prune(opts.Root)
		pruneRedLogs(opts.Root, opts.now())
		if tier != defaultTier {
			break
		}
	}
	return runs, nil, nil
}

// rerunTiming runs a red whose only failures are timing checks once more
// before the branch is marked red: the first red's log is kept in .ci/red
// (not marked first, and not the state's last red log), and the re-run
// records which tests it re-ran.
func rerunTiming(opts Options, branch, head string, prev *State, red *Run) *Run {
	fmt.Fprintf(opts.Out, "\n== local CI: only timing checks failed (%s): timing re-run ==\n", FailureList(red.Failures))
	kept, err := keepRedLog(opts.Root, red, false)
	if err != nil {
		fmt.Fprintf(opts.Out, "CI could not keep the timing red's log: %v\n", err)
	}
	again := runOnce(opts, branch, defaultTier, head, prev)
	again.TimingRerun, again.TimingRerunLog = red.Failures, kept
	return again
}

// keepRed copies a red run's log to .ci/red. The first red after a green
// (of its tier) is marked, so pruning keeps it past the count.
func keepRed(opts Options, run *Run, prev *State) {
	if run.State != Red {
		return
	}
	var first bool
	if run.Tier == defaultTier {
		first = !prev.IsRed()
	} else {
		ts, ok := prev.Tier(run.Tier)
		first = !ok || ts.State != Red
	}
	rel, err := keepRedLog(opts.Root, run, first)
	if err != nil {
		fmt.Fprintf(opts.Out, "CI could not keep the red log: %v\n", err)
		return
	}
	run.KeptLog = rel
}

func hasTier(cfg *tracker.CIConfig, tier string) bool {
	for _, t := range cfg.Tiers() {
		if t == tier {
			return true
		}
	}
	return false
}

// runOnce tests one commit.
func runOnce(opts Options, branch, tier, sha string, prev *State) *Run {
	root := opts.Root
	run := &Run{Sha: sha, Subject: subject(root, sha), Branch: branch, Tier: tier, Started: opts.now(), Log: RelLog(sha, tier)}
	if prev != nil && tier == defaultTier {
		run.RangeFrom = prev.GreenSha
		var issues []*tracker.Issue
		if opts.Issues != nil {
			issues = opts.Issues()
		}
		run.Merged = blame(root, branch, prev.GreenSha, sha, issues)
	}

	logPath := filepath.Join(root, run.Log)
	logFile, err := os.Create(logPath)
	if err != nil {
		return finishError(opts, run, fmt.Errorf("cannot write the log: %w", err))
	}
	defer logFile.Close()
	out := io.MultiWriter(logFile, opts.Out)
	fmt.Fprintf(out, "== local CI: %s at %s (%s), tier %s, %s ==\n", branch, gitdir.ShortSHA(sha), run.Subject, tier, run.Started.Format("2006-01-02 15:04:05"))

	dir, err := prepareWorktree(root, sha)
	if err != nil {
		fmt.Fprintf(out, "CI can't run: %v\n", err)
		return finishError(opts, run, err)
	}

	limit := opts.Config.TierTimeout(tier)
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	resultsDir, err := prepareResultsDir(root, sha, tier)
	if err != nil {
		fmt.Fprintf(out, "CI can't run: %v\n", err)
		return finishError(opts, run, err)
	}
	run.State = Green
	for _, c := range opts.Config.Commands(tier) {
		fmt.Fprintf(out, "\n$ %s\n", c.Cmd)
		skip, why, installKey := InstallSkip(dir, c.Cmd)
		if skip {
			fmt.Fprintln(out, why)
			run.Commands = append(run.Commands, CommandResult{Cmd: c.Cmd, Tier: c.TierName(), Skipped: why})
			continue
		}
		offset, _ := logFile.Seek(0, io.SeekCurrent)
		start := time.Now()
		loadDone := loadAround(c)
		exit, timedOut, startErr := runCommand(ctx, dir, c.Cmd, opts.Config.NiceLevel(), resultsDir, out)
		collectResults(root, run, c, resultsDir, loadDone(), out)
		res := CommandResult{Cmd: c.Cmd, Tier: c.TierName(), Exit: exit, DurationMS: time.Since(start).Milliseconds(), TimedOut: timedOut}
		output := readFrom(logPath, offset)
		res.Steps = ParseSteps(output)
		if startErr != nil {
			run.Commands = append(run.Commands, res)
			fmt.Fprintf(out, "CI can't run %q: %v\n", c.Cmd, startErr)
			return finishError(opts, run, fmt.Errorf("%s: %w", c.Cmd, startErr))
		}
		if exit != 0 || timedOut {
			res.Failures = c.FailureNames(output, maxFailures)
			run.timingOnly = !timedOut && timingOnly(output, res.Failures)
			run.rerunCmd, run.rerunTests = rerunPlan(c, output, testresults.GoModule(dir), res.Failures, timedOut)
			run.Commands = append(run.Commands, res)
			run.State, run.Failed, run.Failures = Red, c.Cmd, res.Failures
			run.Red, run.Leftover = RedSummary(output, testresults.GoModule(dir))
			if timedOut {
				run.Failed = fmt.Sprintf("%s (timeout after %s)", c.Cmd, limit)
			}
			break
		}
		if err := WriteInstallStamp(dir, installKey); err != nil {
			fmt.Fprintf(out, "CI could not record the install (the next run installs again): %v\n", err)
		}
		run.Commands = append(run.Commands, res)
	}
	run.Finished = opts.now()
	verdict := run.State
	if run.Failed != "" {
		verdict += ": " + FailedText(run.Failed, run.Red)
	}
	if run.Leftover != "" {
		fmt.Fprintln(out, run.Leftover)
	}
	fmt.Fprintf(out, "\n== local CI %s at %s in %s ==\n", verdict, gitdir.ShortSHA(sha), run.Finished.Sub(run.Started).Round(time.Second))
	logFile.Sync()
	run.LogTail = tail(logPath, tailLines)
	return run
}

func finishError(opts Options, run *Run, err error) *Run {
	run.State, run.Error, run.Finished = Error, err.Error(), opts.now()
	run.LogTail = tail(filepath.Join(opts.Root, run.Log), tailLines)
	return run
}

// runCommand runs one command under sh in its own session: its own process
// group, so a timeout kills everything it started, and no controlling
// terminal, so a command that wants one (an interactive shell) does not stop
// on the runner's tty. startErr means it could not start, or was refused
// before it started (PrepareInstall: it would install or delete through a
// node_modules symlink). An install PrepareInstall skips exits 0 with its
// line in out.
func runCommand(ctx context.Context, dir, command string, nice int, resultsDir string, out io.Writer) (exit int, timedOut bool, startErr error) {
	skip, note, err := PrepareInstall(dir, command)
	if note != "" {
		fmt.Fprintln(out, note)
	}
	if err != nil {
		return -1, false, err
	}
	if skip {
		return 0, false, nil
	}
	args := []string{"sh", "-c", command}
	if nice > 0 {
		if p, err := exec.LookPath("nice"); err == nil {
			args = append([]string{p, "-n", strconv.Itoa(nice)}, args...)
		}
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = commandEnv(os.Environ())
	if resultsDir != "" {
		cmd.Env = append(cmd.Env, ResultsEnv+"="+resultsDir)
	}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	if err = Children.Start(cmd); err == nil {
		err = cmd.Wait()
		Children.Done(cmd)
	}
	if cmd.Process != nil {
		// Whatever the command left running in the background goes too.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return -1, true, nil
	}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return 0, false, nil
	case errors.As(err, &exitErr):
		return exitErr.ExitCode(), false, nil
	case errors.Is(err, exec.ErrWaitDelay):
		return 0, false, nil
	default:
		return -1, false, err
	}
}

// Children are the commands a run is waiting on, each in a session of its
// own (so the runner's terminal stays out of it): a `ci run` stopped by a
// signal stops them through Children.Stop, or they run on with parent
// pid 1.
var Children procs.Groups

// commandEnv is the environment CI commands get: CI=true, and nothing that
// would make issue-cli inside a test think it is a dispatched agent or reach
// the real tmux server, nor a worker's test budget (testbudget.Strip): CI keeps
// the machine's full parallelism.
func commandEnv(env []string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range testbudget.Strip(env) {
		key, _, _ := strings.Cut(kv, "=")
		switch {
		case strings.HasPrefix(key, "ISSUE_VIEWER_"), key == "TMUX", key == "TMUX_PANE", key == "AGENT_NAME", key == "CI", key == ResultsEnv:
			continue
		}
		out = append(out, kv)
	}
	return append(out, "CI=true")
}

// applyRun is the state after run.
func applyRun(prev *State, run *Run) *State {
	next := &State{}
	if prev != nil {
		cp := *prev
		next = &cp
	}
	next.Branch, next.Updated = run.Branch, run.Finished
	if run.KeptLog != "" {
		next.LastRedLog, next.LastRedSha, next.LastRedTier, next.LastRedAt = run.KeptLog, run.Sha, run.Tier, run.Finished
	}
	if run.Tier != defaultTier {
		tiers := map[string]TierState{}
		for k, v := range next.Tiers {
			tiers[k] = v
		}
		tiers[run.Tier] = TierState{Sha: run.Sha, State: run.State, Failed: run.Failed, Failures: run.Failures, Red: run.Red, Leftover: run.Leftover, Finished: run.Finished, Log: run.Log}
		next.Tiers = tiers
		return next
	}
	next.LastSha, next.Log, next.TimingRerun, next.Flaky = run.Sha, run.Log, run.TimingRerun, run.Flaky
	switch run.State {
	case Green:
		next.State, next.GreenSha, next.GreenAt = Green, run.Sha, run.Finished
		next.RedSince, next.RedAt, next.Failed, next.Failures, next.Error = "", time.Time{}, "", nil, ""
		next.Red, next.Leftover = "", ""
		next.Merged, next.Blamed, next.RedIssue, next.LogTail = nil, nil, "", nil
	case Red:
		if !prev.IsRed() {
			next.RedSince, next.RedAt = run.Sha, run.Finished
		}
		next.State, next.Failed, next.Failures, next.Error = Red, run.Failed, run.Failures, ""
		next.Red, next.Leftover = run.Red, run.Leftover
		next.Merged, next.Blamed, next.LogTail = run.Merged, Slugs(run.Merged), run.LogTail
	default:
		next.State, next.Error, next.LogTail = Error, run.Error, run.LogTail
		next.RedSince, next.RedAt, next.Failed, next.Failures, next.Merged, next.Blamed = "", time.Time{}, "", nil, nil, nil
		next.Red, next.Leftover = "", ""
	}
	return next
}

// readFrom returns the log from offset on, at most the last 4 MB of it.
func readFrom(path string, offset int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	const max = 4 << 20
	if info, err := f.Stat(); err == nil && info.Size()-offset > max {
		offset = info.Size() - max
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return ""
	}
	data, _ := io.ReadAll(f)
	return string(data)
}

// tail returns the last n lines of the file (read from its last 64 KB).
func tail(path string, n int) []string {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	var offset int64
	if info.Size() > 64<<10 {
		offset = info.Size() - 64<<10
	}
	text := readFrom(path, offset)
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if offset > 0 && len(lines) > 1 {
		lines = lines[1:] // the first line is cut
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// RunCommand runs one command the way a CI run does (sh -c in its own
// process group, at nice, with the CI environment and $CI_RESULTS_DIR when
// resultsDir is set) and writes its output to out. prove --run runs a
// project's ci: commands in an issue's worktree with it.
func RunCommand(ctx context.Context, dir, command string, nice int, resultsDir string, out io.Writer) (exit int, timedOut bool, startErr error) {
	return runCommand(ctx, dir, command, nice, resultsDir, out)
}
