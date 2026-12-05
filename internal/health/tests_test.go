package health

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/testresults"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// fakeResults stands in for local CI's results, which internal/ci plugs in
// from init() (internal/ci/health.go, tested there).
func fakeResults(t *testing.T, runs map[string]TestRun) {
	t.Helper()
	SetTestResults(func(root, kind string, now time.Time, n int) []TestRun {
		if r, ok := runs[kind]; ok {
			return []TestRun{r}
		}
		return nil
	})
	t.Cleanup(func() { SetTestResults(nil) })
}

func TestTestsFamily(t *testing.T) {
	now := time.Now()
	root, proj := healthRepo(t, now)
	writeT(t, root, "playtest/sessions/board.yaml", "session: board\nissue: ui/board\nsteps:\n  - id: TP1\n  - id: TP2\n")
	writeT(t, root, "playtest/sessions/notes.yaml", "# no steps: not a session\nfoo: 1\n")
	commitAt(t, root, now.AddDate(0, 0, -1), "sessions")
	// issues: UI has a session, Core has none; an old done issue is out of the window.
	writeT(t, root, "issues/UI/board.md", "---\ntitle: \"Board\"\nstatus: \"done\"\nsystem: \"UI\"\n---\n")
	writeT(t, root, "issues/Core/engine.md", "---\ntitle: \"Engine\"\nstatus: \"done\"\nsystem: \"Core\"\n---\n")
	writeT(t, root, "issues/Core/old.md", "---\ntitle: \"Old\"\nstatus: \"done\"\nsystem: \"Core\"\n---\n")
	for name, days := range map[string]int{"UI/board": 3, "Core/engine": 10, "Core/old": 200} {
		st := tracker.StatsStore{Transitions: []tracker.TransitionStat{{From: "shipping", To: "done", TS: now.AddDate(0, 0, -days)}}}
		if err := tracker.SaveStats(filepath.Join(root, "issues", name+".md"), st); err != nil {
			t.Fatal(err)
		}
	}
	fakeResults(t, map[string]TestRun{"unit": {Finished: now.Add(-48 * time.Hour),
		Summary: testresults.Summary{Tests: 3, Passed: 2, Failed: 1, Skipped: 3, SkippedBy: map[string]int{"tool:git": 2, "short": 1}, WallS: 30, SumS: 40, MeanMS: 13333, P50MS: 10, P90MS: 39000,
			Parts: []testresults.Part{{Name: "cmd/playtest", Seconds: 30}}},
		Tests: []testresults.Test{{Name: "TestA", Part: "cmd/playtest", Area: "cmd", Seconds: 39, Outcome: "pass"}, {Name: "TestB", Part: ".", Area: ".", Seconds: 0.5, Outcome: "pass"}, {Name: "TestC", Part: ".", Area: ".", Seconds: 0.5, Outcome: "fail"}}}})

	env, err := NewEnv(proj, root, now)
	if err != nil {
		t.Fatal(err)
	}
	snap, _, err := take(context.Background(), env, TriggerManual, []registered{{"tests", testsFamily}})
	if err != nil {
		t.Fatal(err)
	}
	if e := snap.Families["tests"].Error; e != "" {
		t.Fatal(e)
	}
	want := map[string]float64{
		"tests.count{kind=unit,result=all}":                        3,
		"tests.count{kind=unit,result=fail}":                       1,
		"tests.wall_seconds{kind=unit}":                            30,
		"tests.per_test_ms{kind=unit,stat=mean}":                   13333,
		"tests.part.seconds{kind=unit,part=cmd/playtest}":          30,
		"tests.slow{kind=unit}":                                    1,
		"tests.count_by_area{area=.,kind=unit}":                    2,
		"tests.slowest.seconds{kind=unit,test=cmd/playtest.TestA}": 39,
		"tests.run_age_days{kind=unit}":                            2,
		"tests.skipped{kind=unit,reason=tool:git}":                 2,
		"tests.skipped{kind=unit,reason=short}":                    1,
		"tests.e2e.sessions{system=all}":                           1,
		"tests.e2e.steps{system=all}":                              2,
		"tests.e2e.sessions{system=UI}":                            1,
		"tests.e2e.coverage":                                       0.5,
		"tests.e2e.uncovered{system=Core}":                         1,
	}
	for id, v := range want {
		if got, ok := value(snap, id); !ok || got != v {
			t.Errorf("%s = %v (present %v), want %v", id, got, ok, v)
		}
	}
	if _, ok := value(snap, "tests.count{kind=e2e,result=all}"); ok {
		t.Error("no e2e results were recorded, so there must be no e2e count row (not a zero)")
	}
}

func TestTestsFamilyWithoutResultsWritesNothing(t *testing.T) {
	now := time.Now()
	root, proj := healthRepo(t, now)
	env, err := NewEnv(proj, root, now)
	if err != nil {
		t.Fatal(err)
	}
	m, err := testsFamily(context.Background(), env)
	if err != nil || len(m) != 0 {
		t.Errorf("rows = %v, err = %v", m, err)
	}
}

// A glob that matches no file is a warning on the family, not a silent zero:
// the default e2e_sessions in a repo with no playtest sessions, and
// test_globs set to a pattern no file has.
func TestFamiliesWarnWhenAGlobMatchesNothing(t *testing.T) {
	now := time.Now()
	root, proj := healthRepo(t, now)
	fams := []registered{{"codebase", codebaseFamily}, {"tests", testsFamily}}
	env, err := NewEnv(proj, root, now)
	if err != nil {
		t.Fatal(err)
	}
	snap, _, err := take(context.Background(), env, TriggerManual, fams)
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(snap.Families["tests"].Warnings, "\n"); !strings.Contains(w, "health.e2e_sessions") || !strings.Contains(w, "playtest/sessions/*.yaml") {
		t.Errorf("tests warnings = %q, want the default e2e_sessions glob named", w)
	}
	if w := snap.Families["codebase"].Warnings; len(w) != 0 {
		t.Errorf("codebase warnings = %q: cmd/app/app_test.go matches the default test globs", w)
	}

	writeT(t, root, "workflow.yaml", "statuses:\n  - name: idea\ntransitions: []\nhealth:\n  test_globs: [\"spec/**/*_spec.rb\"]\n  e2e_sessions: [\"e2e/*.yaml\"]\n")
	writeT(t, root, "e2e/board.yaml", "session: board\nissue: ui/board\nsteps:\n  - id: TP1\n")
	commitAt(t, root, now.Add(-time.Minute), "e2e")
	if env, err = NewEnv(proj, root, now); err != nil {
		t.Fatal(err)
	}
	snap, _, err = take(context.Background(), env, TriggerManual, fams)
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(snap.Families["codebase"].Warnings, "\n"); !strings.Contains(w, "health.test_globs") || !strings.Contains(w, "spec/**/*_spec.rb") {
		t.Errorf("codebase warnings = %q, want the configured test_globs named", w)
	}
	if w := snap.Families["tests"].Warnings; len(w) != 0 {
		t.Errorf("tests warnings = %q: e2e/board.yaml matches", w)
	}
}

// One heavy package (internal/bench on dark-factory, 39% of the summed time
// on 2026-11-29) moves the whole mean: the family sets the part with the
// most summed time apart, with the mean of the rest beside it.
func TestTopPartIsSetApart(t *testing.T) {
	tests := []testresults.Test{
		{Name: "TestBench1", Part: "internal/bench", Seconds: 30},
		{Name: "TestBench2", Part: "internal/bench", Seconds: 10},
		{Name: "TestA", Part: "internal/a", Seconds: 4},
		{Name: "TestB", Part: "internal/a", Seconds: 2},
		{Name: "TestC", Part: "cmd/c", Seconds: 4},
	}
	got := map[string]float64{}
	for _, m := range topPartMetrics("unit", tests) {
		got[RowID(m.Name, m.Labels)] = m.Value
	}
	want := map[string]float64{
		"tests.per_test_ms{kind=unit,stat=mean_without_top}":        3333.333,
		"tests.top_part.per_test_ms{kind=unit,part=internal/bench}": 20000,
		"tests.top_part.tests{kind=unit,part=internal/bench}":       2,
		"tests.top_part.share{kind=unit,part=internal/bench}":       0.8,
	}
	if len(got) != len(want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
	for id, v := range want {
		if got[id] != v {
			t.Errorf("%s = %v, want %v", id, got[id], v)
		}
	}
	// One part only, or no time at all: nothing to set apart.
	if m := topPartMetrics("unit", tests[:2]); m != nil {
		t.Errorf("one part: rows %v, want none", m)
	}
	if m := topPartMetrics("unit", []testresults.Test{{Part: "a"}, {Part: "b"}}); m != nil {
		t.Errorf("no time: rows %v, want none", m)
	}
}

// Only work whose type's path has the testing (verify) status can have a
// playtest session: dark-factory's Product counted 39 uncovered in Nov 2026,
// all chores (lead flushes) and reports (queue sweeps) with no page. A
// system spelled in lowercase folds into its capitalised spelling.
func TestCoverageIgnoresTypesWithNoUI(t *testing.T) {
	now := time.Now()
	root, proj := healthRepo(t, now)
	writeT(t, root, "workflow.yaml", `statuses:
  - name: idea
  - name: in progress
  - name: testing
  - name: done
transitions: []
types:
  feature:
    path: [idea, in progress, testing, done]
  report:
    path: [idea, in progress, done]
`)
	writeT(t, root, "playtest/sessions/board.yaml", "session: board\nissue: factory/board\nsteps:\n  - id: TP1\n")
	commitAt(t, root, now.AddDate(0, 0, -1), "sessions")
	issues := map[string]string{
		"Ops/sweep-1": "report", "Ops/sweep-2": "report", "Ops/sweep-3": "report",
		"Ops/feat-1": "feature", "Ops/feat-2": "feature",
		"Factory/board": "feature", "Factory/tweak": "feature",
	}
	for name, typ := range issues {
		sys := filepath.Dir(name)
		if name == "Factory/tweak" {
			sys = "factory"
		}
		writeT(t, root, "issues/"+name+".md", "---\ntitle: \""+filepath.Base(name)+"\"\nstatus: \"done\"\ntype: \""+typ+"\"\nsystem: \""+sys+"\"\n---\n")
		st := tracker.StatsStore{Transitions: []tracker.TransitionStat{{From: "in progress", To: "done", TS: now.AddDate(0, 0, -2)}}}
		if err := tracker.SaveStats(filepath.Join(root, "issues", name+".md"), st); err != nil {
			t.Fatal(err)
		}
	}
	env, err := NewEnv(proj, root, now)
	if err != nil {
		t.Fatal(err)
	}
	snap, _, err := take(context.Background(), env, TriggerManual, []registered{{"tests", testsFamily}})
	if err != nil {
		t.Fatal(err)
	}
	if e := snap.Families["tests"].Error; e != "" {
		t.Fatal(e)
	}
	if got, _ := value(snap, "tests.e2e.uncovered{system=Ops}"); got != 2 {
		t.Errorf("uncovered{system=Ops} = %v, want 2: the 3 reports have no testing status", got)
	}
	if got, _ := value(snap, "tests.e2e.coverage"); got != 0.5 {
		t.Errorf("coverage = %v, want 0.5 (2 of 4 features in covered systems)", got)
	}
	if _, ok := value(snap, "tests.e2e.uncovered{system=factory}"); ok {
		t.Error("a lowercase factory row: system names must fold into Factory")
	}
}
