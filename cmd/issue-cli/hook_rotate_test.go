package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/spend"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// rotateProject is freshProject with high in progress (a continue status),
// labelled context-rotate when labelled, and workers: rotate_context set to
// mode ("" leaves workers: out).
func rotateProject(t *testing.T, mode string, labelled bool) (*tracker.Project, *[]string) {
	t.Helper()
	proj, closed := freshProject(t, "", "⏺ Done.\n")
	wf := "statuses:\n  - name: \"backlog\"\n  - name: \"in progress\"\n  - name: \"done\"\n"
	if mode != "" {
		wf += "workers:\n  rotate_context: \"" + mode + "\"\n"
	}
	mustWrite(t, proj.WorkflowFile, wf)
	path := filepath.Join(proj.IssueDir, "high.md")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	head := "status: \"in progress\"\n"
	if labelled {
		head += "labels: [\"context-rotate\"]\n"
	}
	mustWrite(t, path, strings.Replace(string(raw), "status: \"backlog\"\n", head, 1))
	return proj, closed
}

// workerEnv is a stand-in worker's session environment for slug.
func workerEnv(slug string) func(string) string {
	env := map[string]string{"ISSUE_VIEWER_ISSUE_SLUG": slug, "ISSUE_VIEWER_PROJECT": "proj"}
	return func(k string) string { return env[k] }
}

// runWorkerHook runs the worker's hook on a stand-in transcript whose last
// turn read context tokens, as session.
func runWorkerHook(t *testing.T, proj *tracker.Project, getenv func(string) string, state, session string, context int64) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.jsonl")
	line := fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"m1","model":"claude-test","usage":{"input_tokens":1,"cache_read_input_tokens":%d},"content":[{"type":"tool_use","id":"tu-1","name":"Bash","input":{"command":"go test ./..."}}]}}`,
		time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC).Format(time.RFC3339Nano), context-1)
	mustWrite(t, path, line+"\n")
	load := func(slug string) (*tracker.Project, error) {
		if slug != proj.Slug {
			return nil, fmt.Errorf("no project %s", slug)
		}
		return proj, nil
	}
	in := fmt.Sprintf(`{"session_id":%q,"transcript_path":%q,"tool_use_id":"tu-2"}`, session, path)
	var out strings.Builder
	if err := spend.WorkerHook(strings.NewReader(in), &out, state, hookRotator(getenv, load)); err != nil {
		t.Fatal(err)
	}
	if out.Len() == 0 {
		return ""
	}
	var doc struct {
		Out struct {
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out.String()), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Out.Context
}

// A pilot worker over 150k is told to write its handoff and stop, the
// issue gets the context mark at its status, the lead is offered the
// fresh start, and dispatch --fresh starts it on the stage briefing at the
// same status. The hook starts and closes nothing.
func TestContextRotate_PilotWorkerRestartsFreshAtItsStatus(t *testing.T) {
	proj, closed := rotateProject(t, "pilot", true)
	spec := captureStart(t, "dispatched")
	state := t.TempDir()

	said := runWorkerHook(t, proj, workerEnv("high"), state, "sess-1", 163_000)
	for _, want := range []string{
		"Context rotate: your last turn read 163k tokens of context, over this issue's 150k bound",
		"Write HANDOFF.md at your worktree's root now",
		"issue-cli --project proj dispatch high --fresh",
	} {
		assertContains(t, said, want)
	}
	assertContains(t, highComments(t, proj), "stage: fresh session at in progress (context 163k over 150k)")
	if spec.Session != "" || len(*closed) != 0 {
		t.Fatalf("the hook started %+v or closed %v", spec, *closed)
	}
	// Once per session: the next tool call says nothing and marks nothing.
	if again := runWorkerHook(t, proj, workerEnv("high"), state, "sess-1", 170_000); again != "" {
		t.Fatalf("second call said %q", again)
	}
	if n := strings.Count(highComments(t, proj), "stage: fresh session at"); n != 1 {
		t.Fatalf("%d marks", n)
	}

	ctx, stdout, _ := newTestContext(proj, false)
	printTakeovers(ctx)
	assertContains(t, stdout.String(), "high's worker passed its context bound at in progress (workers: rotate_context): start its new session: issue-cli --project proj dispatch high --fresh")

	ctx, _, _ = newTestContext(proj, false)
	if err := runDispatch(ctx, []string{"high", "--fresh"}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(*closed, ",") != "agent-high" || spec.Session != "agent-high" {
		t.Fatalf("closed %v, started %q", *closed, spec.Session)
	}
	for _, want := range []string{"## You start this stage fresh", "stopped mid-stage at in progress because its context passed"} {
		if !strings.Contains(spec.Prompt, want) {
			t.Errorf("fresh prompt misses %q:\n%.600s", want, spec.Prompt)
		}
	}
	if strings.Contains(spec.Prompt, "Body of High") {
		t.Error("the fresh session's briefing inlines the issue body")
	}
	assertContains(t, highComments(t, proj), `(fresh session at in progress, `)
}

// Off by default: no workers: rotate_context, off, an unlabelled issue under
// pilot, a turn under the bound, a lead's session or an issue the session
// isn't on: nothing said, nothing marked.
func TestContextRotate_OffSaysNothing(t *testing.T) {
	leadEnv := func(k string) string {
		return map[string]string{"ISSUE_VIEWER_ISSUE_SLUG": "high", "ISSUE_VIEWER_PROJECT": "proj", "ISSUE_VIEWER_LEAD_SCOPE": "project"}[k]
	}
	for _, c := range []struct {
		name     string
		mode     string
		labelled bool
		env      func(string) string
		context  int64
	}{
		{"unset", "", true, workerEnv("high"), 200_000},
		{"off", "off", true, workerEnv("high"), 200_000},
		{"pilot, unlabelled", "pilot", false, workerEnv("high"), 200_000},
		{"under the bound", "all", true, workerEnv("high"), 149_000},
		{"a lead", "all", true, leadEnv, 200_000},
		{"no such issue", "all", true, workerEnv("nope"), 200_000},
		{"no slug", "all", true, func(string) string { return "" }, 200_000},
	} {
		proj, _ := rotateProject(t, c.mode, c.labelled)
		if said := runWorkerHook(t, proj, c.env, t.TempDir(), "s", c.context); said != "" {
			t.Errorf("%s: said %q", c.name, said)
		}
		if strings.Contains(highComments(t, proj), "stage:") {
			t.Errorf("%s: marked", c.name)
		}
	}
}
