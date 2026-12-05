// Package ci is the local CI: it runs a project's `ci:` commands on the head
// of its integration branch in a persistent worktree and records the result
// under <root>/.ci/. issue-cli runs it (`ci run`); the viewer only starts runs
// and reads .ci/state.json. See docs/workflow.md, "Local CI".
package ci

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/jsonfile"
	"github.com/kacperwerema/dark-factory/internal/testresults"
)

// Run states.
const (
	Green = "green"
	Red   = "red"
	// Error means CI could not run (git or the worktree failed): nobody is
	// blamed and nothing is marked red.
	Error = "error"
)

// keepRuns is how many run records of each tier .ci/runs keeps.
const keepRuns = 50

// CommandResult is one command of a run.
type CommandResult struct {
	Cmd        string   `json:"cmd"`
	Tier       string   `json:"tier"`
	Exit       int      `json:"exit"`
	DurationMS int64    `json:"duration_ms"`
	TimedOut   bool     `json:"timed_out,omitempty"`
	Failures   []string `json:"failures,omitempty"`
	// Skipped is why the command did not run (an install whose lock file is
	// unchanged: InstallSkip), "" when it ran.
	Skipped string `json:"skipped,omitempty"`
	// Steps are the command's own steps with their wall time, from the
	// `validate: <step> <seconds>s` lines make validate prints (ParseSteps).
	Steps []Step `json:"steps,omitempty"`
}

// Step is one step of a command and how long it took.
type Step struct {
	Name       string `json:"name"`
	DurationMS int64  `json:"duration_ms"`
}

// stepLine is the line make validate prints when a step ends. `total` is the
// whole run, not a step.
var stepLine = regexp.MustCompile(`(?m)^validate: (\S+) (\d+(?:\.\d+)?)s\r?$`)

// ParseSteps reads a command's output for the steps it timed, in the order
// they ended. A step printed twice keeps its last time.
func ParseSteps(output string) []Step {
	var steps []Step
	at := map[string]int{}
	for _, m := range stepLine.FindAllStringSubmatch(output, -1) {
		if m[1] == "total" {
			continue
		}
		secs, err := strconv.ParseFloat(m[2], 64)
		if err != nil {
			continue
		}
		s := Step{Name: m[1], DurationMS: int64(secs * 1000)}
		if i, ok := at[s.Name]; ok {
			steps[i] = s
			continue
		}
		at[s.Name] = len(steps)
		steps = append(steps, s)
	}
	return steps
}

// SlowestStep is the run's longest step across its commands; ok is false
// when no command timed its steps.
func (r Run) SlowestStep() (step Step, ok bool) {
	for _, c := range r.Commands {
		for _, s := range c.Steps {
			if !ok || s.DurationMS > step.DurationMS {
				step, ok = s, true
			}
		}
	}
	return step, ok
}

// Merged is one branch (or a commit made straight on the branch) that landed
// since the last green run. Slug is "" when no issue matches.
type Merged struct {
	Branch  string `json:"branch,omitempty"`
	Slug    string `json:"slug,omitempty"`
	Sha     string `json:"sha"`
	Subject string `json:"subject,omitempty"`
}

// Run is one recorded run, .ci/runs/<sha>.json (<sha>.<tier>.json for a
// non-default tier).
type Run struct {
	Sha      string          `json:"sha"`
	Subject  string          `json:"subject,omitempty"`
	Branch   string          `json:"branch"`
	Tier     string          `json:"tier"`
	Started  time.Time       `json:"started"`
	Finished time.Time       `json:"finished"`
	State    string          `json:"state"`
	Error    string          `json:"error,omitempty"`
	Commands []CommandResult `json:"commands"`
	// Failed is the command that stopped the run ("" when green).
	Failed   string   `json:"failed,omitempty"`
	Failures []string `json:"failures,omitempty"`
	// Red is the failed command's verdict with the failing go test
	// packages named, "FAIL (test: internal/ci, internal/ship)"; Leftover
	// the first tmuxguard leftover line in its output (RedSummary).
	Red      string `json:"red,omitempty"`
	Leftover string `json:"leftover,omitempty"`
	Log      string `json:"log"`
	// KeptLog is the red run's copy of Log under .ci/red, which outlives
	// the next green run ("" for a green run, or once pruned).
	KeptLog   string   `json:"kept_log,omitempty"`
	LogTail   []string `json:"log_tail,omitempty"`
	RangeFrom string   `json:"range_from,omitempty"`
	// Results are the parsed test results per kind (unit, e2e), from the
	// files the commands' results: entries name.
	Results map[string]testresults.Summary `json:"results,omitempty"`
	Merged  []Merged                       `json:"merged,omitempty"`
	// TimingRerun names the tests of a red run whose only failures were
	// timing checks (internal/timing), which this run re-ran once on the
	// same head; TimingRerunLog is that red's log, kept in .ci/red.
	TimingRerun    []string `json:"timing_rerun,omitempty"`
	TimingRerunLog string   `json:"timing_rerun_log,omitempty"`
	// Flaky names the tests of a red test step that were green when re-run
	// once (the command's rerun:), which made this run green; FlakyLog is
	// the run's log with both outputs, kept in .ci/red.
	Flaky    []string `json:"flaky,omitempty"`
	FlakyLog string   `json:"flaky_log,omitempty"`
	// timingOnly marks a red whose failing tests are all timing checks.
	timingOnly bool
	// rerunCmd is the filled rerun: command a red test step gets, with the
	// tests it re-runs ("" when the red is not re-run: rerunPlan).
	rerunCmd   string
	rerunTests []string
}

// TierState is the newest run of a non-default tier.
type TierState struct {
	Sha      string    `json:"sha"`
	State    string    `json:"state"`
	Failed   string    `json:"failed,omitempty"`
	Failures []string  `json:"failures,omitempty"`
	Red      string    `json:"red,omitempty"`
	Leftover string    `json:"leftover,omitempty"`
	Finished time.Time `json:"finished"`
	Log      string    `json:"log"`
}

// State is .ci/state.json: where the branch stands. It is the one file the
// viewer reads. Blame and nudges follow the default tier only.
type State struct {
	Branch string `json:"branch"`
	// LastSha is the newest default-tier run's commit.
	LastSha  string `json:"last_sha,omitempty"`
	State    string `json:"state,omitempty"`
	GreenSha string `json:"green_sha,omitempty"`
	// GreenAt is when GreenSha's run finished.
	GreenAt time.Time `json:"green_at,omitempty"`
	// RedSince is the first red commit of the current red streak.
	RedSince string `json:"red_since,omitempty"`
	// RedAt is when RedSince's run finished: how long the branch has been red.
	RedAt    time.Time `json:"red_at,omitempty"`
	Failed   string    `json:"failed,omitempty"`
	Failures []string  `json:"failures,omitempty"`
	Red      string    `json:"red,omitempty"`
	Leftover string    `json:"leftover,omitempty"`
	Error    string    `json:"error,omitempty"`
	// Merged / Blamed: what landed since the last green run, and the issues
	// among it (they carry the ci-red marker while red).
	Merged   []Merged  `json:"merged,omitempty"`
	Blamed   []string  `json:"blamed,omitempty"`
	RedIssue string    `json:"red_issue,omitempty"`
	Log      string    `json:"log,omitempty"`
	LogTail  []string  `json:"log_tail,omitempty"`
	Updated  time.Time `json:"updated"`
	// LastRedLog is the newest kept red log (.ci/red, any tier), with its
	// commit, tier and finish time. A green run leaves them: they point at
	// the last failure after the branch is green again.
	LastRedLog  string    `json:"last_red_log,omitempty"`
	LastRedSha  string    `json:"last_red_sha,omitempty"`
	LastRedTier string    `json:"last_red_tier,omitempty"`
	LastRedAt   time.Time `json:"last_red_at,omitempty"`
	// Tiers holds the newest run of each non-default tier.
	Tiers map[string]TierState `json:"tiers,omitempty"`
	// TimingRerun is the newest default-tier run's TimingRerun: the
	// timing checks a red re-ran before this verdict.
	TimingRerun []string `json:"timing_rerun,omitempty"`
	// Flaky is the newest default-tier run's Flaky: the tests a red test
	// step re-ran green before this verdict.
	Flaky []string `json:"flaky,omitempty"`
}

// IsRed reports whether the branch is red now.
func (s *State) IsRed() bool { return s != nil && s.State == Red }

// Tier returns the newest run of a non-default tier.
func (s *State) Tier(name string) (TierState, bool) {
	if s == nil {
		return TierState{}, false
	}
	ts, ok := s.Tiers[name]
	return ts, ok
}

// Dir is the project's CI directory.
func Dir(root string) string { return filepath.Join(root, ".ci") }

// RunsDir holds the run records and logs.
func RunsDir(root string) string { return filepath.Join(Dir(root), "runs") }

// StatePath is .ci/state.json.
func StatePath(root string) string { return filepath.Join(Dir(root), "state.json") }

// WorktreePath is the persistent CI worktree.
func WorktreePath(root string) string { return filepath.Join(root, ".worktrees", ".ci") }

// runName is a run's file stem: <sha>, or <sha>.<tier> off the default tier.
func runName(sha, tier string) string {
	if tier == "" || tier == defaultTier {
		return sha
	}
	return sha + "." + tier
}

// RelLog is a run's log path relative to the project root.
func RelLog(sha, tier string) string {
	return filepath.Join(".ci", "runs", runName(sha, tier)+".log")
}

// ensureDir creates .ci/runs and a .gitignore that ignores the whole
// directory, so no repo has to list .ci/ itself.
func ensureDir(root string) error {
	if err := os.MkdirAll(RunsDir(root), 0o755); err != nil {
		return err
	}
	ignore := filepath.Join(Dir(root), ".gitignore")
	if _, err := os.Stat(ignore); errors.Is(err, os.ErrNotExist) {
		return os.WriteFile(ignore, []byte("# Local CI runs (issue-cli ci); never committed\n*\n"), 0o644)
	}
	return nil
}

// ReadState reads .ci/state.json; a missing file is a nil state, no error.
func ReadState(root string) (*State, error) {
	data, err := os.ReadFile(StatePath(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("%s: %w", StatePath(root), err)
	}
	return &st, nil
}

// WriteState replaces .ci/state.json.
func WriteState(root string, st *State) error {
	if err := ensureDir(root); err != nil {
		return err
	}
	return jsonfile.Write(StatePath(root), st, 0o600)
}

func writeRun(root string, run *Run) error {
	return jsonfile.Write(filepath.Join(RunsDir(root), runName(run.Sha, run.Tier)+".json"), run, 0o600)
}

// RecentRuns lists the newest n run records, newest first.
func RecentRuns(root string, n int) []Run {
	paths, _ := filepath.Glob(filepath.Join(RunsDir(root), "*.json"))
	var runs []Run
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var r Run
		if json.Unmarshal(data, &r) == nil && r.Sha != "" {
			runs = append(runs, r)
		}
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].Started.After(runs[j].Started) })
	if n > 0 && len(runs) > n {
		runs = runs[:n]
	}
	return runs
}

// prune keeps the newest keepRuns records of each tier and their logs. Per
// tier, so the default tier's runs (one per merge) never push out the slow
// tier's nightly run: its e2e results are what health's e2e_wait reads.
func prune(root string) {
	seen := map[string]int{}
	for _, r := range RecentRuns(root, 0) {
		tier := r.Tier
		if tier == "" {
			tier = defaultTier
		}
		seen[tier]++
		if seen[tier] <= keepRuns {
			continue
		}
		stem := filepath.Join(RunsDir(root), runName(r.Sha, r.Tier))
		os.Remove(stem + ".json")
		os.Remove(stem + ".log")
		os.RemoveAll(ResultsDir(root, r.Sha, r.Tier))
	}
}

// FailureList is "TestA, TestB, TestC (+4)": the first three names.
func FailureList(names []string) string {
	if len(names) == 0 {
		return ""
	}
	if len(names) <= 3 {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s (+%d)", strings.Join(names[:3], ", "), len(names)-3)
}
