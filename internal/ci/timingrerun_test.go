package ci

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/timing"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The marker CI looks for is the one timing.Check prints.
func TestTimingMarkerIsTimingChecks(t *testing.T) {
	if timingMarker != timing.Marker {
		t.Fatalf("ci looks for %q; timing.Check prints %q", timingMarker, timing.Marker)
	}
	r := timing.Check{Limit: time.Millisecond, Rounds: 1, Load: func() (float64, int, bool) { return 1, 14, true }}.Run(func() time.Duration { return time.Second }, nil)
	if !r.Slow || !strings.Contains(r.String(), timingMarker) {
		t.Fatalf("a slow check: %s", r)
	}
}

const timingFail = `--- FAIL: TestSystemsPageFastOnABigProject (2.10s)
    systems_speed_test.go:107: /systems warm: best 678.5ms against best baseline 13.3ms (limit 300ms) over 8 rounds: ...; want under 300ms, or 3× the baseline on a slow machine (load 50.0 on 14 cores) [timing.Check]
FAIL
FAIL	github.com/kacperwerema/dark-factory/internal/viewer	40.1s
`

const plainFail = `--- FAIL: TestBoardRenders (0.01s)
    board_test.go:12: want "Board", got ""
FAIL
FAIL	github.com/kacperwerema/dark-factory/internal/viewer	1.1s
`

const subtestFail = `--- FAIL: TestStatusPages (1.00s)
    --- FAIL: TestStatusPages/status (0.50s)
        status_test.go:9: /status warm: best 1s (limit 150ms) [timing.Check]
    --- FAIL: TestStatusPages/md (0.50s)
        status_test.go:10: want a table
FAIL
`

// verboseTimingFail is the failing block of 8e917e4's red log
// (.ci/red/20261123T182332Z-8e917e4….first.log, lines kept as written): in
// local CI make validate pipes go test -json through issue-cli ci gotest,
// which prints the -v order, a test's own lines above its --- FAIL line.
const verboseTimingFail = `=== RUN   TestSystemsPageFastOnABigProject
    systems_speed_test.go:107: /systems warm: best 408.8ms against best baseline 8.6ms (limit 300ms) over 8 rounds: 764.7ms (base 60.1ms), 408.8ms (base 33.4ms), 636ms (base 13.3ms), 873.3ms (base 24.5ms), 482.5ms (base 15.1ms), 528.1ms (base 8.6ms), 482.9ms (base 17.1ms), 533.3ms (base 14.5ms); want under 300ms, or 6× the baseline on a slow machine (load 56.0 on 14 cores: saturated, ratio widened to 12×) [timing.Check] (baseline: /issues.json)
    systems_speed_test.go:109: 800 issues: cold 1.347726125s, warm best 408.8ms against best baseline 8.6ms (limit 300ms) over 8 rounds: 764.7ms (base 60.1ms), 408.8ms (base 33.4ms), 636ms (base 13.3ms), 873.3ms (base 24.5ms), 482.5ms (base 15.1ms), 528.1ms (base 8.6ms), 482.9ms (base 17.1ms), 533.3ms (base 14.5ms); want under 300ms, or 6× the baseline on a slow machine (load 56.0 on 14 cores: saturated, ratio widened to 12×) [timing.Check]
--- FAIL: TestSystemsPageFastOnABigProject (14.64s)
FAIL
coverage: [no statements]
FAIL	github.com/kacperwerema/dark-factory/internal/viewer	141.252s
`

const verbosePlainFail = `=== RUN   TestBoardRenders
    board_test.go:12: want "Board", got ""
--- FAIL: TestBoardRenders (0.01s)
FAIL
FAIL	github.com/kacperwerema/dark-factory/internal/viewer	1.1s
`

// verboseSubtests is ci gotest's text for a test with two subtests, one a
// timing check, one plain.
const verboseSubtests = `=== RUN   TestStatusPages
=== RUN   TestStatusPages/status
    status_test.go:9: /status warm: best 1s (limit 150ms) [timing.Check]
--- FAIL: TestStatusPages/status (0.50s)
=== RUN   TestStatusPages/md
    status_test.go:10: want a table
--- FAIL: TestStatusPages/md (0.50s)
--- FAIL: TestStatusPages (1.00s)
FAIL
`

// verboseParallel is ci gotest's text for two parallel subtests whose lines
// interleave: the === NAME lines say whose line each is.
const verboseParallel = `=== RUN   TestPar
=== RUN   TestPar/a
=== PAUSE TestPar/a
=== RUN   TestPar/b
=== PAUSE TestPar/b
=== CONT  TestPar/a
    p_test.go:9: line1 a
=== CONT  TestPar/b
    p_test.go:9: plain
=== NAME  TestPar/a
    p_test.go:9: /x warm: best 1s (limit 150ms) [timing.Check]
--- FAIL: TestPar/a (0.00s)
=== NAME  TestPar/b
--- FAIL: TestPar/b (0.00s)
--- FAIL: TestPar (0.00s)
FAIL
`

func TestTimingOnly(t *testing.T) {
	for _, tc := range []struct {
		name     string
		output   string
		failures []string
		want     bool
	}{
		{"a timing check", timingFail, []string{"TestSystemsPageFastOnABigProject"}, true},
		{"a plain failure", plainFail, []string{"TestBoardRenders"}, false},
		{"a timing check beside a plain failure", timingFail + plainFail, []string{"TestSystemsPageFastOnABigProject", "TestBoardRenders"}, false},
		{"no test names (a build error)", "# pkg\n./x.go:1: syntax error\n", nil, false},
		{"a timing subtest", subtestFail, []string{"TestStatusPages", "TestStatusPages/status"}, true},
		{"a timing subtest beside a plain one", subtestFail, []string{"TestStatusPages", "TestStatusPages/status", "TestStatusPages/md"}, false},
		{"the marker under another test", timingFail + "--- FAIL: TestOther (0.1s)\nFAIL\n", []string{"TestSystemsPageFastOnABigProject", "TestOther"}, false},
		{"8e917e4: a timing check in -v order", verboseTimingFail, []string{"TestSystemsPageFastOnABigProject"}, true},
		{"a plain failure in -v order", verbosePlainFail, []string{"TestBoardRenders"}, false},
		{"a timing check beside a plain failure in -v order", verboseTimingFail + verbosePlainFail, []string{"TestSystemsPageFastOnABigProject", "TestBoardRenders"}, false},
		{"a plain failure before a timing check in -v order", verbosePlainFail + verboseTimingFail, []string{"TestBoardRenders", "TestSystemsPageFastOnABigProject"}, false},
		{"a timing subtest in -v order", verboseSubtests, []string{"TestStatusPages/status", "TestStatusPages"}, true},
		{"a timing subtest beside a plain one in -v order", verboseSubtests, []string{"TestStatusPages/status", "TestStatusPages/md", "TestStatusPages"}, false},
		{"a timing parallel subtest", verboseParallel, []string{"TestPar/a", "TestPar"}, true},
		{"a plain parallel subtest beside a timing one", verboseParallel, []string{"TestPar/a", "TestPar/b", "TestPar"}, false},
	} {
		if got := timingOnly(tc.output, tc.failures); got != tc.want {
			t.Errorf("%s: timingOnly = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// sometimes prints output's first form the first n times it runs, the
// second after; count is how many times it ran (both outside the CI
// worktree).
func sometimes(t *testing.T, n int, first, then string) (script string, count func() int) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "first.txt"), first)
	writeFile(t, filepath.Join(dir, "then.txt"), then)
	runs := filepath.Join(dir, "runs")
	script = "echo x >> " + runs + "; if [ $(wc -l < " + runs + ") -le " + strconv.Itoa(n) + " ]; then cat " + filepath.Join(dir, "first.txt") + "; exit 1; fi; cat " + filepath.Join(dir, "then.txt") + "; " +
		"if [ -s " + filepath.Join(dir, "then.txt") + " ]; then exit 1; fi"
	return script, func() int {
		data, _ := os.ReadFile(runs)
		return strings.Count(string(data), "\n")
	}
}

func failing(s string) tracker.CICommand {
	return tracker.CICommand{Cmd: s, Failures: `--- FAIL: (\S+)`}
}

// A red whose only failures are timing checks runs once more before main
// is marked red: green the second time, main is green and the status line
// says "timing re-run"; the first red's log is kept.
func TestExecuteReRunsATimingOnlyRedOnce(t *testing.T) {
	root := newRepo(t)
	script, count := sometimes(t, 1, timingFail, "")
	var out strings.Builder
	runs, _, err := Execute(Options{Root: root, Config: cfg(failing(script)), Out: &out})
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%v err=%v", runs, err)
	}
	r := runs[0]
	if r.State != Green || count() != 2 || len(r.TimingRerun) != 1 || r.TimingRerun[0] != "TestSystemsPageFastOnABigProject" {
		t.Fatalf("a timing red green on its re-run: %+v after %d runs\n%s", r, count(), out.String())
	}
	if !strings.Contains(out.String(), "timing re-run") {
		t.Errorf("the output does not say it re-ran:\n%s", out.String())
	}
	data, err := os.ReadFile(filepath.Join(root, r.TimingRerunLog))
	if err != nil || !strings.Contains(string(data), timingMarker) {
		t.Errorf("the timing red's log %q: %v", r.TimingRerunLog, err)
	}
	st := mustState(t, root)
	line := OneLine(st, nil, false, "main", time.Now())
	if st.State != Green || !strings.Contains(line, "timing re-run: TestSystemsPageFastOnABigProject") {
		t.Errorf("state %+v, line %q", st, line)
	}
	if st.LastRedLog != "" {
		t.Errorf("a re-run green marked a last red log: %+v", st)
	}

	// Still red the second time: red, once only, and the line says so.
	root = newRepo(t)
	script, count = sometimes(t, 9, timingFail, "")
	runs, _, _ = Execute(Options{Root: root, Config: cfg(failing(script))})
	st = mustState(t, root)
	if runs[0].State != Red || count() != 2 || st.State != Red || !strings.Contains(OneLine(st, nil, false, "main", time.Now()), "timing re-run") {
		t.Errorf("a timing red twice: %+v after %d runs, state %+v", runs[0], count(), st)
	}

	// 8e917e4's red, in the -v order ci gotest prints: re-run once, and
	// ci status names it.
	root = newRepo(t)
	script, count = sometimes(t, 1, verboseTimingFail, "")
	runs, _, _ = Execute(Options{Root: root, Config: cfg(failing(script))})
	st = mustState(t, root)
	if runs[0].State != Green || count() != 2 || st.State != Green || !strings.Contains(OneLine(st, nil, false, "main", time.Now()), "timing re-run: TestSystemsPageFastOnABigProject") {
		t.Errorf("8e917e4's timing red: %s (re-ran %q) after %d runs, state %s", runs[0].State, runs[0].TimingRerun, count(), st.State)
	}

	// A plain failure, alone or beside a timing check, is not re-run.
	for _, text := range []string{plainFail, timingFail + plainFail, verbosePlainFail, verboseTimingFail + verbosePlainFail} {
		root = newRepo(t)
		script, count = sometimes(t, 1, text, "")
		runs, _, _ = Execute(Options{Root: root, Config: cfg(failing(script))})
		if runs[0].State != Red || count() != 1 || runs[0].TimingRerun != nil {
			t.Errorf("a plain failure re-ran: %+v after %d runs", runs[0], count())
		}
		if line := OneLine(mustState(t, root), nil, false, "main", time.Now()); strings.Contains(line, "timing re-run") {
			t.Errorf("line = %q", line)
		}
	}
}
