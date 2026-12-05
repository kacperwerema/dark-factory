package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// idlePane is one of agentrun's captured panes.
func idlePane(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "internal", "agentrun", "testdata", "panes", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// idleProject is makeRoutingProject with agent-base (base, in progress)
// live at its idle prompt and re-prompts counted, not sent.
func idleProject(t *testing.T) (*tracker.Project, map[string]string, *int) {
	t.Helper()
	proj := makeRoutingProject(t)
	panes := map[string]string{"agent-base": idlePane(t, "claude-idle-in-progress")}
	stubPanes(t, panes)
	n := 0
	orig := repromptWorker
	repromptWorker = func(_ *tracker.Project, issue *tracker.Issue, _ string) agentrun.Response {
		n++
		return agentrun.Response{Status: "reprompted", Session: tracker.AgentSessionName(issue.Slug)}
	}
	t.Cleanup(func() { repromptWorker = orig })
	return proj, panes, &n
}

func idleRunAt(t *testing.T, proj *tracker.Project, at time.Time, run func(*Context) error) string {
	t.Helper()
	ctx, stdout, _ := newTestContext(proj, false)
	ctx.Now = func() time.Time { return at }
	if err := run(ctx); err != nil {
		t.Fatal(err)
	}
	return stdout.String()
}

func agentsStatus(c *Context) error { return runAgents(c, []string{"status"}) }
func queueNext(c *Context) error    { return runQueue(c, []string{"next"}) }

// AC1: a worker at its idle prompt with its issue in progress is named in
// agents status after 15 minutes, not before; agents status only reports.
func TestIdleWorkerIsReportedAfterFifteenMinutes(t *testing.T) {
	proj, _, reprompts := idleProject(t)
	t0 := time.Date(2026, 11, 23, 11, 30, 0, 0, time.Local)
	for _, at := range []time.Time{t0, t0.Add(14 * time.Minute)} {
		if out := idleRunAt(t, proj, at, agentsStatus); strings.Contains(out, "idle at its prompt") {
			t.Fatalf("at %s:\n%s", at.Sub(t0), out)
		}
	}
	out := idleRunAt(t, proj, t0.Add(15*time.Minute), agentsStatus)
	assertContains(t, out, "agent-base: idle at its prompt for 15 min at in progress")
	if *reprompts != 0 {
		t.Fatalf("agents status re-prompted %d times", *reprompts)
	}
}

// AC2: the same pane gives no line while the issue waits on the owner: its
// newest comment a question:, or a gate the owner passes.
func TestIdleWorkerWaitingOnTheOwnerIsNotReported(t *testing.T) {
	t0 := time.Date(2026, 11, 23, 11, 30, 0, 0, time.Local)
	for name, wait := range map[string]func(*tracker.Project){
		"question": func(p *tracker.Project) {
			if err := tracker.AddCommentBy(filepath.Join(p.IssueDir, "base.md"), 0, "question: which page first?", "cli", "agent-base"); err != nil {
				t.Fatal(err)
			}
		},
		"gate": func(p *tracker.Project) {
			mustWrite(t, p.WorkflowFile, "statuses:\n  - name: \"backlog\"\n  - name: \"in progress\"\n  - name: \"done\"\ntransitions:\n  - from: \"in progress\"\n    to: \"done\"\n    actions:\n      - type: \"require_human_approval\"\n        status: \"done\"\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			proj, _, reprompts := idleProject(t)
			wait(proj)
			for _, at := range []time.Time{t0, t0.Add(time.Hour)} {
				for _, run := range []func(*Context) error{agentsStatus, queueNext} {
					if out := idleRunAt(t, proj, at, run); strings.Contains(out, "idle at its prompt") {
						t.Fatalf("%s:\n%s", name, out)
					}
				}
			}
			if *reprompts != 0 {
				t.Fatalf("re-prompted %d times", *reprompts)
			}
		})
	}
}

// AC3: the tick re-sends the briefing once, in a held line; a second idle
// spell at the same status is the lead's news line, with no second
// re-prompt.
func TestIdleWorkerIsRepromptedOnceThenLeftToTheLead(t *testing.T) {
	proj, panes, reprompts := idleProject(t)
	t0 := time.Date(2026, 11, 23, 11, 30, 0, 0, time.Local)
	idleRunAt(t, proj, t0, queueNext)
	out := idleRunAt(t, proj, t0.Add(15*time.Minute), queueNext)
	assertContains(t, out, "↻ agent-base idle at its prompt for 15 min at in progress: re-sent its briefing once")
	if *reprompts != 1 {
		t.Fatalf("re-prompts: %d", *reprompts)
	}
	comments, err := tracker.LoadComments(filepath.Join(proj.IssueDir, "base.md"))
	if err != nil {
		t.Fatal(err)
	}
	if c := comments; len(c) == 0 || !strings.HasPrefix(c[len(c)-1].Text, "reprompt: agent-base") {
		t.Fatalf("no reprompt comment: %+v", c)
	}

	// The worker works, then stops again at the same status.
	panes["agent-base"] = idlePane(t, "claude-working")
	idleRunAt(t, proj, t0.Add(16*time.Minute), queueNext)
	panes["agent-base"] = strings.Replace(idlePane(t, "claude-idle-in-progress"), "done 11:20 AM", "done 11:48 AM", 1)
	at := t0.Add(18 * time.Minute)
	idleRunAt(t, proj, at, queueNext)
	if out := idleRunAt(t, proj, at.Add(14*time.Minute), queueNext); strings.Contains(out, "idle at its prompt") {
		t.Fatalf("second spell before 15 min:\n%s", out)
	}
	ctx, _, _ := newTestContext(proj, false)
	ctx.Now = func() time.Time { return at.Add(15 * time.Minute) }
	lines := idleWorkers(ctx, nil, true)
	if len(lines) != 1 || !lines[0].news || !strings.HasPrefix(lines[0].text, "⚠ agent-base idle at its prompt for 15 min at in progress, after one re-sent briefing: attach") {
		t.Fatalf("second spell: %+v", lines)
	}
	if *reprompts != 1 {
		t.Fatalf("re-prompted again: %d", *reprompts)
	}
}
