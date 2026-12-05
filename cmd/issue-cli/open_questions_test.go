package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The kinds that follow a worker's question on the live board, by who
// wrote them: a record never answers, a worker never answers, and words
// from the owner, a lead or an unsigned shell do.
func TestOpenQuestionsAnsweredBy(t *testing.T) {
	ask := tracker.Comment{ID: 1, Text: "Question: which port?", Author: "agent-x", Status: "open"}
	for _, c := range []struct {
		name string
		next tracker.Comment
		open bool
	}{
		{"lead's answer", tracker.Comment{Text: "answer: 8090", Author: "lead-proj"}, false},
		{"lead's scope note", tracker.Comment{Text: "lead: take 8090", Author: "lead-proj-ui"}, false},
		{"lead's decision", tracker.Comment{Text: "decision: 8090", Author: "lead-proj"}, false},
		{"owner's plain words", tracker.Comment{Text: "8090: the old one", Author: tracker.OwnerAuthor}, false},
		{"unsigned words", tracker.Comment{Text: "use 8090"}, false},
		{"lead's approval", tracker.Comment{Text: `approval: "go" (viewer, 2026-11-02) → done`, Author: "lead-proj"}, true},
		{"approval named by its recorder", tracker.Comment{Text: `approval: "go" (chat, 2026-11-02) → done — recorded by lead-proj`}, true},
		{"owner's yolo review", tracker.Comment{Text: `yolo-review: agreed "ok" (viewer, 2026-11-02) → done`, Author: tracker.OwnerAuthor}, true},
		{"yolo owner check", tracker.Comment{Text: "yolo-owner-check: AC4: owner check, not done", Author: "lead-proj"}, true},
		{"lead's progress", tracker.Comment{Text: "Progress: merged main", Author: "lead-proj"}, true},
		{"unsigned tests", tracker.Comment{Text: "tests: make validate passed"}, true},
		{"dispatch", tracker.Comment{Text: `dispatch: "go" (chat, 2026-11-02)`, Author: "lead-proj"}, true},
		{"worker's own words", tracker.Comment{Text: "taking 8090 for now", Author: "agent-x"}, true},
		{"sibling's answer", tracker.Comment{Text: "answer: from ui/y to #1: 8090", Author: "agent-ui-y"}, true},
	} {
		got := len(openWorkerQuestions([]tracker.Comment{ask, c.next})) == 1
		if got != c.open {
			t.Errorf("%s: open = %v, want %v", c.name, got, c.open)
		}
	}

	done := ask
	done.Status = "done"
	lead := tracker.Comment{ID: 2, Text: "question: ok?", Author: "lead-proj", Status: "open"}
	if got := openWorkerQuestions([]tracker.Comment{done, lead}); len(got) != 0 {
		t.Errorf("a question marked done or a lead's own is listed: %v", got)
	}
	second := tracker.Comment{ID: 3, Text: "question: which flag?", Author: "agent-x", Status: "open"}
	answer := tracker.Comment{ID: 2, Text: "answer: 8090", Author: "lead-proj"}
	if got := openWorkerQuestions([]tracker.Comment{ask, answer, second}); len(got) != 1 || got[0].ID != 3 {
		t.Errorf("want only the question after the answer: %v", got)
	}
}

// The move to done names the questions nobody answered; a move before it
// doesn't, and nothing refuses.
func TestTransitionToDoneNamesOpenQuestions(t *testing.T) {
	now := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	setup := func(status string) *tracker.Project {
		proj := leadCommentsProject(t, time.Time{},
			tracker.Comment{Date: rfcAt(now), Text: "question: which port?", Author: "agent-work"},
			tracker.Comment{Date: rfcAt(now), Text: "answer: 8090", Author: "lead-proj"},
			tracker.Comment{Date: rfcAt(now), Text: "question: can the lead file seven child issues?", Author: "agent-work"},
			tracker.Comment{Date: rfcAt(now), Text: `approval: "YOLO" (yolo, 2026-11-24) → documentation`, Author: "agent-work"},
		)
		path := filepath.Join(proj.IssueDir, "work.md")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.Replace(string(data), `status: "in progress"`, `status: "`+status+`"`, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		return proj
	}
	const want = "⚠ question #3 (agent-work) has no answer: can the lead file seven child issues?"

	proj := setup("documentation")
	for _, args := range [][]string{{"work", "--to", "done", "--dry-run"}, {"work", "--to", "done"}} {
		out, _, err := runYOLOTransition(t, proj, now, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		assertContains(t, out, want)
		assertNotContains(t, out, "question #1")
	}
	if issue := loadLeadIssue(t, proj, "work"); issue.Status != "done" {
		t.Fatalf("status = %q", issue.Status)
	}

	proj = setup("documentation")
	ctx, stdout, _ := newTestContext(proj, true)
	ctx.Now = func() time.Time { return now }
	if err := runTransition(ctx, []string{"work", "--to", "done"}); err != nil {
		t.Fatal(err)
	}
	var res transitionOutput
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("%v\n%s", err, stdout)
	}
	if len(res.OpenQuestions) != 1 || res.OpenQuestions[0].ID != 3 {
		t.Fatalf("open_questions = %+v", res.OpenQuestions)
	}

	out, _, err := runYOLOTransition(t, setup("in progress"), now, "work", "--to", "human-testing")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	assertNotContains(t, out, "has no answer")
}
