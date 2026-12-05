package decisionstats

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/health"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

var now = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

// fixture writes a project whose ledger, counted by hand, is:
//
//	rules#D-1 project, hard, the owner's words      in force
//	rules#D-2 replaced by rules#D-3                  out
//	rules#D-3 issue scope, soft, no quote            in force, no quote
//	rules#D-4 system:UI, soft, YOLO provisional      in force, provisional
//	rules#D-5 type:bugfix, expired 2026-01-01        out
//
// The log, inside the window: rules#D-1 held 3 times on 2 issues (1 passed,
// under two rules), rules#D-3 held once; 2 start and 1 dispatch briefings
// over 2 issues; rules#D-1 challenged and resolved, rules#D-4 challenged:
// 1 open of 2. Outside the window: one more hold and one briefing.
func fixture(t *testing.T) *tracker.Project {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "issues")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("rules.md", "---\ntitle: \"Rules\"\nstatus: \"done\"\n---\n\n## Decisions\n\n"+
		`- **D-1** · 2026-10-01 · chat: Agents merge into local main, "merge locally" {scope: project; hard}`+"\n"+
		`- **D-2** · 2026-10-02 · chat: Old storage rule, "old"`+"\n"+
		`- **D-3** · 2026-10-03 · chat: New storage rule (replaces D-2)`+"\n"+
		`- **D-4** · 2026-10-04 · YOLO, provisional: Cards wrap at 390px {scope: system:UI}`+"\n"+
		`- **D-5** · 2026-10-05 · chat: Bugfixes skip design, "skip it" {scope: type:bugfix; expires: 2026-01-01}`+"\n")
	write("ui-card.md", "---\ntitle: \"UI card\"\nstatus: \"in design\"\n---\n\nBody.\n")
	at := func(d time.Duration) string { return now.Add(-d).Format(time.RFC3339) }
	held := func(write, ref, issue, rule string, passed bool, ago time.Duration) tracker.DecisionEvent {
		return tracker.DecisionEvent{Write: write, Op: tracker.DecisionOpDone, Event: tracker.DecisionHeld, Ref: ref, At: at(ago),
			Rule: rule, Issue: issue, From: "in design", To: "backlog", Passed: passed}
	}
	injected := func(write, briefing, issue string, ago time.Duration) tracker.DecisionEvent {
		return tracker.DecisionEvent{Write: write, Op: tracker.DecisionOpDone, Event: tracker.DecisionInjected, At: at(ago),
			Briefing: briefing, Issue: issue, Refs: []string{"rules#D-1"}}
	}
	day := 24 * time.Hour
	cited := tracker.DecisionsCitedRule
	evs := []tracker.DecisionEvent{
		{Write: "r1", Op: tracker.DecisionOpDone, Event: tracker.DecisionRecorded, Ref: "rules#D-1", At: at(40 * day)},
		held("h0", "rules#D-1", "ui-card", cited, false, 40*day), // outside the window
		injected("i0", tracker.BriefingStart, "old", 40*day),
		held("h1", "rules#D-1", "ui-card", cited, false, 3*day),
		held("h2", "rules#D-1", "ui-card", "other-rule", true, 2*day),
		held("h3", "rules#D-1", "rules", cited, false, day),
		held("h4", "rules#D-3", "ui-card", cited, false, day),
		// A pending hold without its done never counts.
		{Write: "h5", Op: tracker.DecisionOpPending, Event: tracker.DecisionHeld, Ref: "rules#D-3", At: at(day), Issue: "ui-card"},
		injected("i1", tracker.BriefingStart, "ui-card", 3*day),
		injected("i2", tracker.BriefingStart, "rules", 2*day),
		injected("i3", tracker.BriefingDispatch, "ui-card", day),
		{Write: "c1", Op: tracker.DecisionOpDone, Event: tracker.DecisionChallenged, Ref: "rules#D-1", Issue: "ui-card", At: at(5 * day)},
		{Write: "c2", Op: tracker.DecisionOpDone, Event: tracker.DecisionResolved, Ref: "rules#D-1", At: at(4 * day)},
		{Write: "c3", Op: tracker.DecisionOpDone, Event: tracker.DecisionChallenged, Ref: "rules#D-4", Issue: "ui-card", At: at(day)},
	}
	if err := tracker.AppendDecisionEvents(dir, evs); err != nil {
		t.Fatal(err)
	}
	return &tracker.Project{Name: "test", IssueDir: dir}
}

func measure(t *testing.T, from time.Time) Counts {
	t.Helper()
	x, evs, err := Load(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	return Measure(Input{Index: x, Events: evs, Today: now, From: from, To: now.Add(time.Second)})
}

func TestMeasureLedger(t *testing.T) {
	c := measure(t, now.Add(-Window))
	if c.Empty() {
		t.Fatal("a project with a ledger reads as empty")
	}
	if c.Total != 5 || c.InForce != 3 || c.Hard != 1 || c.Soft != 2 || c.Provisional != 1 || c.NoQuote != 1 {
		t.Errorf("total %d in force %d hard %d soft %d provisional %d no quote %d; want 5 3 1 2 1 1",
			c.Total, c.InForce, c.Hard, c.Soft, c.Provisional, c.NoQuote)
	}
	if want := map[string]int{"project": 1, "issue": 1, "system": 1}; !reflect.DeepEqual(c.ByScope, want) {
		t.Errorf("by scope %v, want %v", c.ByScope, want)
	}
	if c.ChallengesOpen != 1 || c.ChallengesEver != 2 {
		t.Errorf("challenges open %d ever %d, want 1 2", c.ChallengesOpen, c.ChallengesEver)
	}
	if c.Logged != 13 {
		t.Errorf("logged %d, want 13 done events", c.Logged)
	}
}

func TestMeasureWindow(t *testing.T) {
	c := measure(t, now.Add(-Window))
	if c.HoldEvents != 4 {
		t.Errorf("hold events %d, want 4", c.HoldEvents)
	}
	want := []RefHolds{
		{Ref: "rules#D-1", Issue: "rules", Events: 3, Issues: 2, Passed: 1, Rules: []string{tracker.DecisionsCitedRule, "other-rule"}},
		{Ref: "rules#D-3", Issue: "rules", Events: 1, Issues: 1, Rules: []string{tracker.DecisionsCitedRule}},
	}
	if !reflect.DeepEqual(c.Holds, want) {
		t.Errorf("holds\n got %+v\nwant %+v", c.Holds, want)
	}
	if c.Briefings != 3 || c.BriefedIssues != 2 {
		t.Errorf("briefings %d on %d issues, want 3 on 2", c.Briefings, c.BriefedIssues)
	}
	if want := map[string]int{tracker.BriefingStart: 2, tracker.BriefingDispatch: 1}; !reflect.DeepEqual(c.Injected, want) {
		t.Errorf("injected %v, want %v", c.Injected, want)
	}

	// No window counts the old hold and briefing too.
	x, evs, err := Load(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	all := Measure(Input{Index: x, Events: evs, Today: now})
	if all.HoldEvents != 5 || all.Briefings != 4 || all.BriefedIssues != 3 {
		t.Errorf("no window: holds %d briefings %d on %d issues, want 5 4 3", all.HoldEvents, all.Briefings, all.BriefedIssues)
	}
}

func TestInWindow(t *testing.T) {
	ev := func(at string) tracker.DecisionEvent { return tracker.DecisionEvent{At: at} }
	from, to := now.Add(-time.Hour), now
	if !inWindow(ev(""), time.Time{}, time.Time{}) {
		t.Error("no bounds: an event with no time is out")
	}
	if inWindow(ev(""), from, to) {
		t.Error("an event with no time is in a bounded window")
	}
	if !inWindow(ev(from.Format(time.RFC3339)), from, to) {
		t.Error("From is not inclusive")
	}
	if inWindow(ev(to.Format(time.RFC3339)), from, to) {
		t.Error("To is not exclusive")
	}
	if !inWindow(ev(now.Add(-48*time.Hour).Format(time.RFC3339)), time.Time{}, to) {
		t.Error("a zero From does not count from the start")
	}
}

func TestEmptyProject(t *testing.T) {
	c := Measure(Input{Today: now})
	if !c.Empty() {
		t.Fatalf("no index and no events: %+v", c)
	}
	m := Metrics(c)
	if len(m) != 1 || m[0].Name != "decisions.total" || m[0].Value != 0 {
		t.Fatalf("metrics of an empty ledger: %+v", m)
	}
}

func TestMetrics(t *testing.T) {
	c := measure(t, now.Add(-Window))
	got := map[string]float64{}
	for _, m := range Metrics(c) {
		key := m.Name
		for _, v := range m.Labels {
			key += "/" + v
		}
		if m.Unit != health.UnitCount || m.Help == "" {
			t.Errorf("metric %s: unit %q help %q", key, m.Unit, m.Help)
		}
		got[key] = m.Value
	}
	want := map[string]float64{
		"decisions.total": 5, "decisions.in_force": 3, "decisions.hard": 1, "decisions.soft": 2,
		"decisions.provisional": 1, "decisions.no_quote": 1, "decisions.challenges_open": 1,
		"decisions.holds": 4, "decisions.injected": 3,
		"decisions.in_force_by_scope/project": 1, "decisions.in_force_by_scope/issue": 1, "decisions.in_force_by_scope/system": 1,
		"decisions.injected_by_briefing/" + tracker.BriefingStart:    2,
		"decisions.injected_by_briefing/" + tracker.BriefingDispatch: 1,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("metrics\n got %v\nwant %v", got, want)
	}
}

func TestFamily(t *testing.T) {
	ctx := context.Background()
	if _, err := family(ctx, health.Env{Backfill: true}); !errors.Is(err, health.ErrNoPast) {
		t.Errorf("backfill: %v, want ErrNoPast", err)
	}
	if _, err := family(ctx, health.Env{Now: now}); err == nil {
		t.Error("no project: no error")
	}
	missing := &tracker.Project{Name: "gone", IssueDir: filepath.Join(t.TempDir(), "nope")}
	if _, err := family(ctx, health.Env{Project: missing, Now: now}); err == nil {
		t.Error("an issues dir that does not exist: no error")
	}
	m, err := family(ctx, health.Env{Project: fixture(t), Now: now})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range m {
		if x.Name == "decisions.holds" && x.Value != 4 {
			t.Errorf("decisions.holds = %v, want 4 (the 30-day window)", x.Value)
		}
	}
	if len(m) < 2 || m[0].Name != "decisions.total" || m[0].Value != 5 {
		t.Errorf("family metrics %+v", m)
	}
}

func TestOrders(t *testing.T) {
	if len(Scopes) == 0 || Scopes[0] != "issue" || Scopes[len(Scopes)-1] != "project" {
		t.Errorf("Scopes %v: want most specific (issue) first, project last", Scopes)
	}
	if len(Briefings) != 5 || Briefings[0] != tracker.BriefingStart {
		t.Errorf("Briefings %v", Briefings)
	}
	if !contains([]string{"a", "b"}, "b") || contains(nil, "a") {
		t.Error("contains")
	}
}
