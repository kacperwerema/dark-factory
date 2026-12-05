package tracker

import (
	"strings"
	"testing"
)

func TestPreviousStageSkipsAQueueStatus(t *testing.T) {
	wf := DefaultWorkflow()
	prev, sections := wf.PreviousStageSections("in progress")
	if prev != "in design" || indexOf(sections, "Design") < 0 {
		t.Fatalf("previous stage = %q %v", prev, sections)
	}
	if prev, _ := wf.PreviousStageSections("idea"); prev != "" {
		t.Fatalf("idea has a previous stage %q", prev)
	}
}

func TestFreshPending(t *testing.T) {
	mark := Comment{Text: StageMarkComment("testing")}
	if s, ok := FreshPending([]Comment{mark}); !ok || s != "testing" {
		t.Fatalf("pending = %q %v", s, ok)
	}
	started := Comment{Text: DispatchComment("start it", FreshDispatchHow("testing"), "2026-11-07")}
	if _, ok := FreshPending([]Comment{mark, started}); ok {
		t.Fatal("a fresh dispatch didn't answer the mark")
	}
	// The fresh start quotes the issue's words again: it is no new start,
	// and no takeover.
	first := Comment{Text: DispatchComment("start it", "CEO chat", "2026-11-07")}
	cs := []Comment{first, mark, started}
	if DispatchWords(cs) != "start it" || TakenOver(cs) {
		t.Fatalf("words = %q, taken over = %v", DispatchWords(cs), TakenOver(cs))
	}
	if _, ok := FreshPending(nil); ok {
		t.Fatal("no comments, pending")
	}
}

func TestStageMarksListsEveryMarkAnsweredOrNot(t *testing.T) {
	started := Comment{Text: DispatchComment("start it", FreshDispatchHow("testing"), "2026-11-07")}
	cs := []Comment{{Text: StageMarkComment("testing")}, started, {Text: "progress: done"}, {Text: StageMarkComment("documentation") + " — recorded by lead-x"}}
	if got := strings.Join(StageMarks(cs), ","); got != "testing,documentation" {
		t.Fatalf("marks = %q", got)
	}
	if StageMarks(nil) != nil {
		t.Fatal("marks with no comments")
	}
}

func TestHandoffWithoutRouting(t *testing.T) {
	wf := DefaultWorkflow()
	wf.Routing = nil
	if !strings.Contains(HandoffPromptSection(wf), "## Handoff") || HandoffReminder(wf) == "" {
		t.Fatal("no handoff without routing:")
	}
	if !strings.Contains(HandoffPromptSection(nil), HandoffFile) {
		t.Fatal("no handoff without a workflow")
	}
}

func indexOf(xs []string, x string) int {
	for i, s := range xs {
		if s == x {
			return i
		}
	}
	return -1
}

func TestLintSessions(t *testing.T) {
	wf := DefaultWorkflow()
	wf.GetStatus("testing").Session = "new"
	wf.GetStatus("in progress").BriefingBudget = 100
	wf.GetStatus("in progress").Session = SessionFresh
	wf.GetStatus("documentation").BriefingBudget = 4000
	got := strings.Join(wf.Lint(), "\n")
	for _, want := range []string{`status "testing" has session: "new"`, `status "in progress" has briefing_budget: 100`, `status "documentation" has briefing_budget: but no session: fresh`} {
		if !strings.Contains(got, want) {
			t.Errorf("lint misses %q:\n%s", want, got)
		}
	}
	if got := DefaultWorkflow().lintSessions(); len(got) != 0 {
		t.Fatalf("the bundled workflow: %v", got)
	}
}

// A context mark names its status before " (context": it is pending like a
// fresh status's mark, and says it is a context one.
func TestContextMarkPending(t *testing.T) {
	mark := Comment{Text: ContextMarkComment("in progress", 163_400, 150_000) + " — recorded by agent-x"}
	if mark.Text != "stage: fresh session at in progress (context 163k over 150k) — recorded by agent-x" {
		t.Fatalf("mark = %q", mark.Text)
	}
	s, byContext, ok := PendingStageMark([]Comment{mark})
	if !ok || !byContext || s != "in progress" {
		t.Fatalf("pending = %q %v %v", s, byContext, ok)
	}
	if s, ok := FreshPending([]Comment{mark}); !ok || s != "in progress" {
		t.Fatalf("FreshPending = %q %v", s, ok)
	}
	if !ContextRotatePending([]Comment{mark}, "in progress") || ContextRotatePending([]Comment{mark}, "testing") {
		t.Fatal("ContextRotatePending status")
	}
	if _, byContext, _ := PendingStageMark([]Comment{{Text: StageMarkComment("testing")}}); byContext {
		t.Fatal("a status mark read as a context one")
	}
	started := Comment{Text: DispatchComment("start it", FreshDispatchHow("in progress"), "2026-11-29")}
	if ContextRotatePending([]Comment{mark, started}, "in progress") {
		t.Fatal("a fresh dispatch didn't answer the context mark")
	}
	if got := StageMarks([]Comment{mark}); len(got) != 1 || got[0] != "in progress" {
		t.Fatalf("StageMarks = %v", got)
	}
}
