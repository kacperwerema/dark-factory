package viewer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/clilog"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// markerFixture is the workbench fixture plus issues for every marker and
// footer state.
func markerFixture(t *testing.T, now time.Time) workbenchFixture {
	t.Helper()
	f := setupWorkbenchProject(t, now)
	dir := f.proj.IssueDir
	f.paths["epic"] = writeWorkbenchIssue(t, dir, "epic", "in progress", "type: \"epic\"\n", "The epic.")
	f.paths["child-done"] = writeWorkbenchIssue(t, dir, "child-done", "done", "parent: \"epic\"\n", "Shipped.")
	f.paths["waits"] = writeWorkbenchIssue(t, dir, "waits", "in progress", "parent: \"epic\"\nblocked_on: \"ready\"\nassignee: \"agent-waits\"\n", "- [ ] build")
	f.paths["freed"] = writeWorkbenchIssue(t, dir, "freed", "backlog", "blocked_on:\n  - child-done\n  - nope\n", "Free now.")
	f.paths["revise"] = writeWorkbenchIssue(t, dir, "revise", "backlog", "labels:\n  - needs-revision\n", "Pre-pivot design.")
	f.paths["revise-why"] = writeWorkbenchIssue(t, dir, "revise-why", "backlog", "needs_revision: \"D-5\"\n", "Pre-pivot design.")
	f.paths["other"] = writeWorkbenchIssue(t, dir, "other", "backlog", "version: \"0.2\"\n", "Other version.")
	f.paths["someday"] = writeWorkbenchIssue(t, dir, "someday", "idea", "", "An idea.")
	f.paths["someday-asks"] = writeWorkbenchIssue(t, dir, "someday-asks", "idea", "", "An idea with a question.")
	if err := tracker.AddComment(f.paths["someday-asks"], 0, "question: worth it?", "agent"); err != nil {
		t.Fatal(err)
	}
	if err := tracker.AddComment(f.paths["asked"], 0, "question: carry gold over?", "agent"); err != nil {
		t.Fatal(err)
	}
	// "waits" entered in progress two days ago: its age turns amber.
	if err := tracker.AppendTransitionStat(f.paths["waits"], tracker.TransitionStat{From: "backlog", To: "in progress", TS: now.Add(-48 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	return f
}

// writeClilog records one issue-cli call by session at ts.
func writeClilog(t *testing.T, proj *tracker.Project, session string, ts time.Time, args string) {
	t.Helper()
	dir := filepath.Join(resolveProjectWorkDir(proj), ".agent-logs", session)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	line := `{"args":[` + args + `],"ts":"` + ts.UTC().Format(time.RFC3339) + `"}` + "\n"
	f, err := os.OpenFile(filepath.Join(dir, session+".clilog"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.WriteString(line)
}

// TestCardMarkersAndFooters: every marker and agent line state, on the issues
// the hall's crates and the station read them for.
func TestCardMarkersAndFooters(t *testing.T) {
	now := time.Now()
	f := markerFixture(t, now)
	withMockTmuxSessions(t, []AgentSession{{Name: "agent-ready"}, {Name: "agent-asked"}, {Name: "agent-waits"}, {Name: "agent-unready"}})
	writeClilog(t, &f.proj, "agent-waits", now.Add(-40*time.Minute), `"--project","wb","check","waits","Im1"`)
	// A test run in the agent's shell logs another project later; it is not the agent's call.
	writeClilog(t, &f.proj, "agent-waits", now.Add(-time.Minute), `"--project","test-project","list"`)
	writeClilog(t, &f.proj, "agent-unready", now.Add(-2*time.Minute), `"--project","wb","show","unready"`)
	issues, err := f.proj.LoadIssues()
	if err != nil {
		t.Fatal(err)
	}
	ctx := newMarkerCtxFor(&f.proj, "/p/wb", issues, issues, now)
	agents := newCardAgents(&f.proj, "/p/wb", now)
	for _, c := range []struct{ slug, markers, agent string }{
		{"ready", "gate: approve backlog · 3 h", "gate: agent waiting on your approval"},
		// An unready gate is no marker, and the agent reads as working.
		{"unready", "", "working: agent working · last call 2 m ago"},
		{"asked", "question: question", "question: agent asked you a question"},
		{"waits", "blocked-on: blocked on ready", "idle: agent idle · last call 40 m ago"},
		{"freed", "unblocked: child-done done, blocked-on: blocked on nope (not found)", ""},
		{"revise", "needs-revision: needs revision", ""},
		{"revise-why", "needs-revision: needs revision · D-5", ""},
		{"epic", "gate: approve done", "stopped: agent stopped · not running"},
		{"idle", "", ""},
	} {
		issue := tracker.FindIssue(issues, c.slug)
		if issue == nil {
			t.Fatalf("no issue %s", c.slug)
		}
		var marks []string
		for _, m := range cardMarkers(ctx, issue) {
			marks = append(marks, strings.TrimSuffix(m.Kind+": "+m.Label, " · now"))
			if m.Struck != (m.Kind == "unblocked") {
				t.Errorf("%s: %s struck = %v", c.slug, m.Kind, m.Struck)
			}
		}
		if got := strings.Join(marks, ", "); got != c.markers {
			t.Errorf("%s: markers %q, want %q", c.slug, got, c.markers)
		}
		agent := ""
		if a := agents.footer(f.proj.LoadWorkflowForIssue(issue), issue, ctx.attention[c.slug]); a != nil {
			agent = a.State + ": " + a.Text
		}
		if agent != c.agent {
			t.Errorf("%s: agent %q, want %q", c.slug, agent, c.agent)
		}
	}
}

func TestAgentsJSON_IdleAndLastCall(t *testing.T) {
	now := time.Now()
	f := markerFixture(t, now)
	withMockTmuxSessions(t, []AgentSession{{Name: "agent-waits"}, {Name: "agent-ready"}})
	writeClilog(t, &f.proj, "agent-waits", now.Add(-time.Hour), `"--project","wb","check","waits","Im1"`)
	srv, err := NewServer([]tracker.Project{f.proj})
	if err != nil {
		t.Fatal(err)
	}
	model, err := srv.buildAgentsModel(&f.proj, "/p/wb")
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]AgentNode{}
	for _, w := range model.Workers {
		states[w.Name] = w
	}
	// waits' next transition needs an approval, so the canvas says at gate
	// (idle is only for agents with no gate); the last call is still shown.
	if w := states["agent-waits"]; w.State != "at-gate" || w.LastCmd != "check waits Im1" || w.LastCall == "" {
		t.Errorf("agent-waits = %s %q %q, want at-gate with its last call", w.State, w.LastCall, w.LastCmd)
	}
	// The canvas keeps "at gate" for any pending approval, with no clilog.
	if w := states["agent-ready"]; w.State != "at-gate" || w.Gate != "backlog" || w.LastCall != "" {
		t.Errorf("agent-ready = %s %s %q, want at-gate backlog", w.State, w.Gate, w.LastCall)
	}
}

func TestWorkerState(t *testing.T) {
	wf := &tracker.WorkflowConfig{}
	issue := &tracker.Issue{Status: "in progress"}
	now := time.Now()
	q := []tracker.Comment{{Text: "question: which?"}}
	for _, c := range []struct {
		comments []tracker.Comment
		call     lastCall
		known    bool
		want     string
	}{
		{q, lastCall{At: now.Add(-time.Hour)}, true, "question"},
		{nil, lastCall{At: now.Add(-agentIdleAfter)}, true, "idle"},
		{nil, lastCall{At: now.Add(-time.Minute)}, true, "working"},
		{nil, lastCall{}, false, "working"},
	} {
		if got, _ := workerState(wf, issue, c.comments, c.call, c.known, now); got != c.want {
			t.Errorf("workerState = %s, want %s", got, c.want)
		}
	}
}

func TestLastCliCall_ReadsTheNewestRecordOfTheProject(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.clilog")
	long := strings.Repeat("x", clilog.TailBytes) // the first record is cut off by the tail read
	os.WriteFile(p, []byte(`{"args":["--project","wb","append","s","--body","`+long+`"],"ts":"2026-10-21T10:00:00Z"}`+"\n"+
		`{"args":["--project","wb","check","s","D1"],"ts":"2026-10-21T11:00:00Z"}`+"\n"+
		`{"args":["--project","other","list"],"ts":"2026-10-21T12:00:00Z"}`+"\n"+
		"not json\n"), 0644)
	c, ok := lastCliCall("wb", filepath.Join(dir, "missing.clilog"), p)
	if !ok || c.Cmd != "check s D1" || c.At.Hour() != 11 {
		t.Errorf("lastCliCall = %+v %v", c, ok)
	}
	if _, ok := lastCliCall("wb", filepath.Join(dir, "missing.clilog")); ok {
		t.Error("no readable log: not known")
	}
}

func TestAgoText(t *testing.T) {
	for d, want := range map[time.Duration]string{
		30 * time.Second: "now", 5 * time.Minute: "5 m", 3 * time.Hour: "3 h", 47 * time.Hour: "47 h", 72 * time.Hour: "3 d",
	} {
		if got := agoText(d); got != want {
			t.Errorf("agoText(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestCardMarkers_Parked(t *testing.T) {
	issue := &tracker.Issue{Slug: "sim/creeps", Status: "parked"}
	ctx := &markerCtx{now: time.Now(), bySlug: map[string]*tracker.Issue{}, attention: map[string]Attention{
		"sim/creeps": {Parked: true, ParkReason: "deferred until the lanes settle"},
	}}
	got := cardMarkers(ctx, issue)
	if len(got) != 1 || got[0].Kind != "parked" || got[0].Tone != "grey" || got[0].Label != "parked · deferred until the lanes settle" {
		t.Errorf("parked marker = %+v", got)
	}
}

func TestSystemPage_RowsCarryCardMarkers(t *testing.T) {
	now := time.Now()
	f := markerFixture(t, now)
	// The page shows 8 rows: in progress and in design fill 6, and two of
	// the six backlog issues follow, newest status change first. With no
	// transition stat that is the file's mtime, and Linux stamps mtimes
	// from a coarse clock: files written in one tick tie and fall back to
	// slug order (blocked, freed), cutting revise-why. Date them apart.
	for name, p := range f.paths {
		at := now.Add(-time.Hour)
		if name == "revise-why" {
			at = now.Add(-time.Minute)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	withMockTmuxSessions(t, nil)
	ts := newTestServer(t, []tracker.Project{f.proj})
	defer ts.Close()
	code, html := getBody(t, ts.URL+"/p/wb/systems/Economy")
	if code != 200 {
		t.Fatalf("status %d", code)
	}
	for _, want := range []string{"blocked on ready", "needs revision · D-5", `title="Waiting on you"`, `<span class="wb-chip-dot"></span>gate`} {
		if !strings.Contains(html, want) {
			t.Errorf("system page rows: missing %s", want)
		}
	}
}
