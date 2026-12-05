package cpuload

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/timing"
)

// A fixed ps listing: orchard's regression runs in a worktree (the
// solvers name it on their command line), its CI vitest under a shell in
// its root; a dark-factory worker whose claude names no path, found by its
// tmux pane; the system's own processes.
const psListing = `
    1     0   0.3 /sbin/launchd
   90     1   1.0 /opt/homebrew/bin/tmux -L default new-session
  100    90   0.0 -zsh
  101   100  12.0 claude --dangerously-skip-permissions
  102   101  95.0 go test ./...
  103   101  40.5 go build ./cmd/issue-cli
  104   101   5.0 git status
  105   101   2.0 gofmt -l .
  200     1   0.0 /bin/zsh -c cd /Users/me/Repo/orchard/.worktrees/regr23b-new && make regr
  201   200 180.0 /Users/me/Repo/orchard/.worktrees/regr23b-new/target/release/solver --bench a
  202   200 175.5 ./target/release/solver --bench b
  203   200 160.0 ./target/release/solver --bench c
  210     1   0.0 sh -c cd /Users/me/Repo/orchard && npm test
  211   210  70.0 node /Users/me/Repo/orchard/node_modules/vitest/vitest.mjs run
  212   210   1.0 node /Users/me/Repo/orchard/node_modules/.bin/eslint src
  300     1  30.0 /System/Library/CoreServices/WindowServer
  301     1   5.0 /usr/libexec/kernelmanagerd
  not a line
`

var owners = []Owner{
	{Project: "orchard", Roots: []string{"/Users/me/Repo/orchard"}},
	{Project: "dark-factory", Roots: []string{"/Users/me/Repo/dark-factory"}},
	// A project inside another's folder is its own.
	{Project: "orchard-site", Roots: []string{"/Users/me/Repo/orchard/site"}},
}

var panes = []Pane{{PID: 100, Session: "agent-factory-x", Path: "/Users/me/Repo/dark-factory/.worktrees/factory/x"}}

func TestSampleSumsPerProjectWithTopThree(t *testing.T) {
	at := time.Date(2026, 11, 23, 9, 30, 0, 0, time.UTC)
	s := Sum(ParsePS(psListing), owners, panes, at)
	got := map[string]ProjectCPU{}
	for _, pc := range s.Projects {
		got[pc.Project] = pc
	}
	if s.Total != 777.3 {
		t.Errorf("total = %v, want 777.3", s.Total)
	}
	if o := got["orchard"]; o.CPU != 586.5 {
		t.Errorf("orchard = %+v, want 586.5", o)
	}
	if d := got["dark-factory"]; d.CPU != 154.5 {
		t.Errorf("dark-factory = %+v, want 154.5", d)
	}
	if o := got[Other]; o.CPU != 36.3 {
		t.Errorf("other = %+v, want 36.3 (launchd, tmux, WindowServer, kernelmanagerd)", o)
	}
	if len(s.Projects) != 3 || s.Projects[0].Project != "orchard" || s.Projects[1].Project != "dark-factory" {
		t.Errorf("projects not by CPU: %+v", s.Projects)
	}
	wantTop := map[string][]Source{
		"orchard":      {{"solver", 3, 515.5}, {"node vitest", 1, 70}, {"node eslint", 1, 1}},
		"dark-factory": {{"go", 2, 135.5}, {"claude", 1, 12}, {"git", 1, 5}},
	}
	for proj, want := range wantTop {
		top := got[proj].Top
		if len(top) != TopN {
			t.Fatalf("%s top = %+v, want %d", proj, top, TopN)
		}
		for i := range want {
			if top[i] != want[i] {
				t.Errorf("%s top[%d] = %+v, want %+v", proj, i, top[i], want[i])
			}
		}
	}
	line := Split(s)
	want := "orchard 75% (solver x3, node vitest, node eslint), dark-factory 20% (go x2, claude, git), other 5% (WindowServer)"
	if line != want {
		t.Errorf("Split =\n  %s\nwant\n  %s", line, want)
	}
}

func TestAttributeLongestRootAndAncestors(t *testing.T) {
	procs := ParsePS(`
  10 1 1.0 /bin/zsh -c cd /Users/me/Repo/orchard/site && hugo
  11 10 50.0 hugo server
  12 1 3.0 vim /Users/me/Repo/orchardx/notes
`)
	own := Attribute(procs, owners, nil)
	if own[11] != "orchard-site" || own[10] != "orchard-site" {
		t.Errorf("nested root: %v", own)
	}
	if own[12] != Other {
		t.Errorf("a path that only starts like a root (orchardx) counted: %v", own)
	}
}

func TestSplitEmptyAndSmall(t *testing.T) {
	if got := Split(Sample{}); got != "" {
		t.Errorf("empty sample = %q", got)
	}
	s := Sample{Total: 100, Projects: []ProjectCPU{{Project: "a", CPU: 99.5}, {Project: "b", CPU: 0.5}}}
	if got := Split(s); got != "a 100%" {
		t.Errorf("a project under 1%% kept: %q", got)
	}
}

func TestRecordKeepsFiveMinutesAndFourteenDays(t *testing.T) {
	path := filepath.Join(t.TempDir(), "machine", "cpu.jsonl")
	t0 := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	s := Sum(ParsePS(psListing), owners, panes, t0)
	write := func(at time.Time) bool {
		t.Helper()
		s.At = at
		ok, err := Record(path, s)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !write(t0) {
		t.Fatal("first sample not written")
	}
	if write(t0.Add(2 * time.Minute)) {
		t.Error("a second lead's tick 2 min later wrote another line")
	}
	if !write(t0.Add(Every)) {
		t.Error("a sample 5 min later not written")
	}
	if n := len(Load(path, time.Time{}, time.Time{})); n != 2 {
		t.Fatalf("lines = %d, want 2", n)
	}
	// 15 days later: still inside Keep plus the day's slack, no prune.
	if !write(t0.Add(Keep + 12*time.Hour)) {
		t.Fatal("not written")
	}
	if n := len(Load(path, time.Time{}, time.Time{})); n != 3 {
		t.Fatalf("pruned before a day past Keep: %d lines", n)
	}
	late := t0.Add(Keep + 25*time.Hour)
	write(late)
	got := Load(path, time.Time{}, time.Time{})
	if len(got) != 2 || !got[1].At.Equal(late) {
		t.Fatalf("after prune: %d lines %+v", len(got), got)
	}
	for _, g := range got {
		if late.Sub(g.At) > Keep {
			t.Errorf("kept a line older than 14 days: %v", g.At)
		}
	}
	if got[0].Projects[0].Project != "orchard" || got[0].Projects[0].Top[0].Name != "solver" {
		t.Errorf("line lost its numbers: %+v", got[0])
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*")); len(left) != 1 {
		t.Errorf("prune left files beside cpu.jsonl: %v", left)
	}
}

func TestMeanOverLoadSamples(t *testing.T) {
	a := Sample{Total: 100, Load1: 30, Load5: 30, Cores: 14, Projects: []ProjectCPU{{Project: "orchard", CPU: 80, Top: []Source{{"solver", 4, 80}}}, {Project: "dark-factory", CPU: 20}}}
	b := Sample{Total: 100, Load1: 3, Load5: 3, Cores: 14, Projects: []ProjectCPU{{Project: "dark-factory", CPU: 100}}}
	if !a.Over(0) || b.Over(0) {
		t.Fatal("Over")
	}
	m := Mean([]Sample{a, a})
	if got := Split(m); got != "orchard 80% (solver x4), dark-factory 20%" {
		t.Errorf("mean split = %q", got)
	}
}

// AC4: a tick's sample (ps over every process, attributed and summed) is
// under 200 ms; on a slow machine within 1.5× its baseline, which starts
// the processes Read starts (sampleBaseline). A ps alone was not enough:
// Read also runs lsof for the orphan check's cwds (49 system daemons on
// the owner's Mac), which load slows more than ps, so a sample was 2.2×
// the ps on a quiet machine and 3.7× at load 13 on 14 cores (259 ms
// against 70 ms), past Ratio 3. Against the same two processes a sample
// is 0.9-1.1× its baseline loaded or not (load 57-73 on 14 cores), so
// 1.5 holds, and Slack 1 keeps it on a saturated machine: doubled to 3×,
// a Read made 3× slower passed at load 49.
func TestSampleUnder200ms(t *testing.T) {
	if _, err := exec.LookPath("ps"); err != nil {
		t.Skip("no ps")
	}
	home, _ := os.UserHomeDir()
	own := []Owner{{Project: "home", Roots: []string{filepath.Join(home, "Repo")}}}
	check := timing.Check{Limit: 200 * time.Millisecond, Ratio: 1.5, Slack: 1}
	res := check.Run(timing.Timed(func() {
		s, err := Read(own, nil, time.Now())
		if err != nil || s.Total < 0 {
			t.Errorf("Read: %v", err)
		}
	}), timing.Timed(func() {
		if err := sampleBaseline(); err != nil {
			t.Errorf("baseline: %v", err)
		}
	}))
	res.SkipSaturated(t)
	if res.Slow {
		t.Errorf("sampling: %s", res)
	}
}

// sampleBaseline starts what Read starts and nothing of its own: the ps
// listing, then the cwd lookup for the same orphan candidates. Read's
// parse, attribution and sum are what it leaves out.
func sampleBaseline() error {
	out, err := ps()
	if err != nil {
		return err
	}
	if _, pids := candidates(ParsePS(string(out))); len(pids) > 0 {
		cwdsOf(pids)
	}
	return nil
}

// TestSampleBaselineRunsWhatReadRuns: the baseline makes the same ps and
// cwd calls Read does, with the same pids, so load slows both alike. The
// ps-only baseline failed here: Read's lsof was missing from it.
func TestSampleBaselineRunsWhatReadRuns(t *testing.T) {
	origPS, origCwds := ps, cwdsOf
	t.Cleanup(func() { ps, cwdsOf = origPS, origCwds })
	var calls []string
	ps = func() ([]byte, error) {
		calls = append(calls, "ps")
		return []byte(`
    1     0   0.3  10:00.00 /sbin/launchd
   50     1   2.0  45:00.00 /usr/libexec/longdaemon
   51     1   1.0   0:01.00 /usr/libexec/shortdaemon
   60     1  99.0  50:00.00 /private/tmp/dft-1/TestFoo123456789/bin/loop
`), nil
	}
	cwdsOf = func(pids []int) map[int]string {
		calls = append(calls, fmt.Sprintf("cwds %v", pids))
		return nil
	}
	if _, err := Read(nil, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	read := calls
	calls = nil
	if err := sampleBaseline(); err != nil {
		t.Fatal(err)
	}
	want := []string{"ps", "cwds [50]"}
	if !slices.Equal(read, want) {
		t.Fatalf("Read made %q, want %q (the stand-in listing changed?)", read, want)
	}
	if !slices.Equal(calls, read) {
		t.Errorf("baseline made %q, Read %q: the baseline has to start what Read starts", calls, read)
	}
}
