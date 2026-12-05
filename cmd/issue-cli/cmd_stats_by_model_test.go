package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/timeline"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// byModelIssue is one launch of an issue's worker: its model and, for a
// staged issue, the stage it ran.
type byModelIssue struct {
	name       string
	dispatches []tracker.Dispatch
}

// byModelProject is a sandbox project whose bugfixes were each dispatched
// and done the day before waitingNow.
func byModelProject(t *testing.T, issues ...byModelIssue) *tracker.Project {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "issues", "Factory")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	proj := &tracker.Project{Slug: "proj", Name: "Proj", IssueDir: filepath.Join(root, "issues"), WorkDir: root}
	t0 := waitingNow.Add(-24 * time.Hour)
	for _, is := range issues {
		path := filepath.Join(dir, is.name+".md")
		mustWrite(t, path, "---\ntitle: \""+is.name+"\"\nstatus: \"done\"\ntype: \"bugfix\"\ncreated: \"2026-11-18\"\n---\n\nBody.\n")
		session := tracker.AgentSessionName("factory/" + is.name)
		var ds []tracker.Dispatch
		for i, d := range is.dispatches {
			d.Session = session
			d.At = t0.Add(time.Duration(i) * time.Hour)
			ds = append(ds, d)
		}
		store := tracker.StatsStore{
			Dispatches: ds,
			Transitions: []tracker.TransitionStat{
				{From: "in progress", To: "testing", TS: t0.Add(3 * time.Hour)},
				{From: "testing", To: "shipping", TS: t0.Add(4 * time.Hour)},
				{From: "shipping", To: "done", TS: t0.Add(5 * time.Hour)},
			},
		}
		if err := tracker.SaveStats(path, store); err != nil {
			t.Fatal(err)
		}
	}
	return proj
}

func runByModel(t *testing.T, proj *tracker.Project, jsonOut bool, args ...string) (string, error) {
	t.Helper()
	ctx, out, _ := newTestContext(proj, jsonOut)
	ctx.Now = func() time.Time { return waitingNow }
	err := runStats(ctx, append([]string{"--by-model"}, args...))
	return out.String(), err
}

// AC1: two models give one row per model, sorted by model within a type
// (all first); no staged issue prints no stage note.
func TestStatsByModelPrintsOneSortedRowPerModel(t *testing.T) {
	proj := byModelProject(t,
		byModelIssue{"zeta-fix", []tracker.Dispatch{{Model: "m-zeta"}}},
		byModelIssue{"alpha-fix", []tracker.Dispatch{{Model: "m-alpha"}}},
	)
	got, err := runByModel(t, proj, false)
	if err != nil {
		t.Fatalf("stats --by-model: %v\n%s", err, got)
	}
	var rows []string
	for _, l := range strings.Split(got, "\n") {
		if f := strings.Fields(l); len(f) >= 2 && (f[1] == "m-alpha" || f[1] == "m-zeta") {
			rows = append(rows, f[0]+" "+f[1])
		}
	}
	want := []string{timeline.All + " m-alpha", timeline.All + " m-zeta", "bugfix m-alpha", "bugfix m-zeta"}
	if strings.Join(rows, "|") != strings.Join(want, "|") {
		t.Errorf("rows %q, want %q:\n%s", rows, want, got)
	}
	for _, w := range []string{"== By model: issues done in the last 30 days ==", "TYPE  ", "TOKENS p50"} {
		if !strings.Contains(got, w) {
			t.Errorf("output lacks %q:\n%s", w, got)
		}
	}
	if strings.Contains(got, "(plan)") || strings.Contains(got, "(build)") || strings.Contains(got, "one stage of issues") {
		t.Errorf("no staged issue, yet a stage row or note:\n%s", got)
	}

	// --json: the same rows, in the same order.
	js, err := runByModel(t, proj, true, "--days", "7")
	if err != nil {
		t.Fatalf("stats --by-model --json: %v", err)
	}
	var rep struct {
		Days int             `json:"days"`
		Rows []statsModelRow `json:"rows"`
	}
	if err := json.Unmarshal([]byte(js), &rep); err != nil {
		t.Fatalf("json: %v\n%s", err, js)
	}
	var jrows []string
	for _, r := range rep.Rows {
		jrows = append(jrows, r.Type+" "+r.Model)
		if r.Issues != 1 || r.TokensP50 != nil || r.Stage != "" {
			t.Errorf("json row %+v: want 1 issue, no tokens, no stage", r)
		}
	}
	if rep.Days != 7 || strings.Join(jrows, "|") != strings.Join(want, "|") {
		t.Errorf("json days %d rows %q, want 7 and %q", rep.Days, jrows, want)
	}
}

// A staged issue's stage rows bring the stage note; an empty window says
// how models get recorded; --days 0 is a usage error.
func TestStatsByModelStageNoteEmptyWindowAndBadDays(t *testing.T) {
	proj := byModelProject(t, byModelIssue{"staged-fix", []tracker.Dispatch{
		{Model: "m-opus", Stage: tracker.StagePlan},
		{Model: "m-sonnet", Stage: tracker.StageBuild},
	}})
	got, err := runByModel(t, proj, false)
	if err != nil {
		t.Fatalf("stats --by-model: %v\n%s", err, got)
	}
	for _, w := range []string{tracker.StageLabel("m-opus", tracker.StagePlan), tracker.StageLabel("m-sonnet", tracker.StageBuild), "one stage of issues routing: stages: ran"} {
		if !strings.Contains(got, w) {
			t.Errorf("staged output lacks %q:\n%s", w, got)
		}
	}

	got, err = runByModel(t, byModelProject(t), false)
	if err != nil || !strings.Contains(got, "No done issue in the window was dispatched") || strings.Contains(got, "TYPE") {
		t.Errorf("empty window: %v\n%s", err, got)
	}

	if _, err := runByModel(t, proj, false, "--days", "0"); err == nil || !strings.Contains(err.Error(), "--days must be 1 or more") {
		t.Errorf("--days 0: %v", err)
	}
}

func TestHasStageRows(t *testing.T) {
	cases := []struct {
		rows []timeline.ModelRow
		want bool
	}{
		{nil, false},
		{[]timeline.ModelRow{{Model: "a"}, {Model: "b"}}, false},
		{[]timeline.ModelRow{{Model: "a"}, {Model: "b", Stage: tracker.StageBuild}}, true},
	}
	for i, c := range cases {
		if got := hasStageRows(c.rows); got != c.want {
			t.Errorf("case %d: %v, want %v", i, got, c.want)
		}
	}
}
