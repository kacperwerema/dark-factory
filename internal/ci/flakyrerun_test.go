package ci

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// testStepRed is make validate's output when only the test step is red:
// c2862a0's TestLeadView_WindowSlot, "no server running".
const testStepRed = `=== RUN   TestLeadView_WindowSlot
    leadview_test.go:40: no server running on /tmp/tmux-501/default
--- FAIL: TestLeadView_WindowSlot (0.20s)
FAIL
FAIL	github.com/kacperwerema/dark-factory/internal/agentrun	12.0s
validate: red so far: test
validate: FAIL (test)
`

// leakRed is a red with leak-check beside the test step.
const leakRed = testStepRed + "validate: red so far: leak-check\nvalidate: FAIL (leak-check, test)\n"

// standInRerun is a rerun: template whose command records the packages and
// tests it was given and fails its first n runs; args reads what it got.
func standInRerun(t *testing.T, n int) (template string, args func() []string) {
	dir := t.TempDir()
	log := filepath.Join(dir, "args")
	script, _ := sometimes(t, n, "--- FAIL: TestLeadView_WindowSlot (0.10s)\n", "")
	return "echo '{packages} {tests}' >> " + log + "; " + script, func() []string {
		data, _ := os.ReadFile(log)
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
}

// AC1: a red test step whose failing test passes when re-run once leaves
// main green, the flaky test named in ci status and in the kept log.
func TestExecuteReRunsARedTestStepsFailingTestsOnce(t *testing.T) {
	root := newRepo(t)
	script, count := sometimes(t, 1, testStepRed, "")
	rerun, args := standInRerun(t, 0)
	c := failing(script)
	c.Rerun = rerun
	var out strings.Builder
	runs, _, err := Execute(Options{Root: root, Config: cfg(c), Out: &out})
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%v err=%v", runs, err)
	}
	r := runs[0]
	if r.State != Green || count() != 1 || strings.Join(r.Flaky, ",") != "TestLeadView_WindowSlot" {
		t.Fatalf("a test-step red green on re-run: %+v after %d whole runs\n%s", r, count(), out.String())
	}
	if got := strings.Join(args(), "|"); got != "github.com/kacperwerema/dark-factory/internal/agentrun ^(TestLeadView_WindowSlot)$" {
		t.Errorf("the re-run got %q", got)
	}
	if !strings.Contains(out.String(), "re-running its failing tests once") || !strings.Contains(out.String(), "flaky: TestLeadView_WindowSlot (green on re-run)") {
		t.Errorf("the output does not say it re-ran:\n%s", out.String())
	}
	data, err := os.ReadFile(filepath.Join(root, r.FlakyLog))
	if err != nil || !strings.Contains(string(data), "validate: FAIL (test)") || !strings.Contains(string(data), "flaky: TestLeadView_WindowSlot (green on re-run)") {
		t.Errorf("the flaky red's log %q: %v\n%s", r.FlakyLog, err, data)
	}
	st := mustState(t, root)
	line := OneLine(st, nil, false, "main", time.Now())
	if st.State != Green || !strings.Contains(line, "· flaky: TestLeadView_WindowSlot (green on re-run)") {
		t.Errorf("state %+v, line %q", st, line)
	}
	if st.LastRedLog != "" || st.RedSince != "" {
		t.Errorf("a re-run green marked main red: %+v", st)
	}
}

// AC2: a test that fails on its re-run too keeps main red, as before the
// re-run, re-run once only.
func TestExecuteRedTestStepRedOnReRunStaysRed(t *testing.T) {
	root := newRepo(t)
	script, count := sometimes(t, 9, testStepRed, "")
	rerun, args := standInRerun(t, 9)
	c := failing(script)
	c.Rerun = rerun
	runs, _, _ := Execute(Options{Root: root, Config: cfg(c)})
	r := runs[0]
	if r.State != Red || count() != 1 || len(args()) != 1 || r.Flaky != nil {
		t.Fatalf("a red twice: %+v, %d whole runs, re-runs %q", r, count(), args())
	}
	if strings.Join(r.Failures, ",") != "TestLeadView_WindowSlot" || !strings.Contains(r.Red, "test: github.com/kacperwerema/dark-factory/internal/agentrun") {
		t.Errorf("the red's failures: %q, %q", r.Failures, r.Red)
	}
	st := mustState(t, root)
	if st.State != Red || st.LastRedLog == "" || len(st.Flaky) > 0 || strings.Contains(OneLine(st, nil, false, "main", time.Now()), "flaky") {
		t.Errorf("state %+v", st)
	}
	data, _ := os.ReadFile(filepath.Join(root, st.LastRedLog))
	if !strings.Contains(string(data), "still red on re-run") {
		t.Errorf("the kept red log lacks the re-run:\n%s", data)
	}
}

// AC3: a red step other than test (leak-check beside it, vet, a build
// failure with no test named), a timeout, or a command without rerun: is
// not re-run.
func TestExecuteNoReRunBesideAnotherRedStep(t *testing.T) {
	for name, text := range map[string]string{
		"leak-check": leakRed,
		"vet":        "internal/ci/x.go:1: unreachable code\nvalidate: FAIL (vet)\n",
		"build":      "FAIL\tgithub.com/kacperwerema/dark-factory/internal/ci [build failed]\nvalidate: FAIL (test)\n",
	} {
		root := newRepo(t)
		script, count := sometimes(t, 1, text, "")
		rerun, args := standInRerun(t, 0)
		c := failing(script)
		c.Rerun = rerun
		runs, _, _ := Execute(Options{Root: root, Config: cfg(c)})
		if runs[0].State != Red || count() != 1 || args()[0] != "" || runs[0].Flaky != nil {
			t.Errorf("%s: re-ran: %+v, re-runs %q", name, runs[0], args())
		}
	}

	// No rerun: on the command: red, as before.
	root := newRepo(t)
	script, _ := sometimes(t, 1, testStepRed, "")
	runs, _, _ := Execute(Options{Root: root, Config: cfg(failing(script))})
	if runs[0].State != Red {
		t.Errorf("no rerun: went %s", runs[0].State)
	}
}

func TestFillRerun(t *testing.T) {
	got := FillRerun("go test -count=1 {packages} -run '{tests}'", []string{"internal/ci", ".", "example.com/x/y"}, topLevel([]string{"TestA/sub", "TestA/other", "TestB.x"}))
	want := `go test -count=1 ./internal/ci . example.com/x/y -run '^(TestA|TestB\.x)$'`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// DF's own make validate opts in.
func TestRerunPlanOnlyForTheTestStep(t *testing.T) {
	c := tracker.CICommand{Cmd: "make validate", Rerun: "go test {packages} -run '{tests}'"}
	if cmd, _ := rerunPlan(c, testStepRed, "github.com/kacperwerema/dark-factory", []string{"TestLeadView_WindowSlot"}, false); cmd != "go test ./internal/agentrun -run '^(TestLeadView_WindowSlot)$'" {
		t.Errorf("test step: %q", cmd)
	}
	if cmd, _ := rerunPlan(c, testStepRed, "", []string{"TestLeadView_WindowSlot"}, true); cmd != "" {
		t.Errorf("a timeout re-ran: %q", cmd)
	}
	if cmd, _ := rerunPlan(c, leakRed, "", []string{"TestLeadView_WindowSlot"}, false); cmd != "" {
		t.Errorf("leak-check re-ran: %q", cmd)
	}
}
