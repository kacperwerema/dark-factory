package spend

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// nudgeRun writes lines as a transcript and runs the hook on it, as the
// running call (tool use id running) of tool with command runs; it returns
// the hook's answer.
func nudgeRun(t *testing.T, state, running, tool, command string, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(map[string]string{"command": command})
	in := fmt.Sprintf(`{"session_id":"sess-1","transcript_path":%q,"hook_event_name":"PostToolUse","tool_name":%q,"tool_input":%s,"tool_use_id":%q}`, path, tool, input, running)
	var out bytes.Buffer
	if err := ReadNudge(strings.NewReader(in), &out, state); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// twoCalls is an assistant message with two Bash calls in one turn.
func twoCalls(id string, at time.Time, a, b string) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":%q,"content":[{"type":"tool_use","id":"tu-%s-a","name":"Bash","input":{"command":%q}},{"type":"tool_use","id":"tu-%s-b","name":"Bash","input":{"command":%q}}]}}`,
		at.Format(time.RFC3339Nano), id, id, a, id, b)
}

// The nudge comes in the first follow-on read: the last finished turn was
// one read-only call and the running call reads too.
func TestReadNudgeOnTheFirstFollowOnRead(t *testing.T) {
	at := func(m int) time.Time { return time.Date(2026, 11, 23, 9, m, 0, 0, time.UTC) }
	state := t.TempDir()
	build := []string{toolTurn("m1", "Bash", at(1), 100, `go build ./...`), toolResult("m1", at(1), false, "ok")}
	read := []string{toolTurn("m2", "Bash", at(2), 100, `grep -rn foo internal`), toolResult("m2", at(2), false, "x")}
	lines := append(append([]string(nil), build...), read...)
	out := nudgeRun(t, state, "tu-m3", "Read", "", lines...)
	var doc struct {
		Out struct {
			Event   string `json:"hookEventName"`
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Out.Event != "PostToolUse" || doc.Out.Context != NudgeText {
		t.Fatalf("one read, then a read running: want the nudge, got %q (%v)", out, err)
	}
	// Another call of the same running turn: nudged already.
	if out := nudgeRun(t, state, "tu-m3b", "Bash", "cat a.go", lines...); out != "" {
		t.Errorf("same running turn again: want nothing, got %q", out)
	}

	for name, c := range map[string]struct {
		tool, command string
		lines         []string
	}{
		"running call writes":        {"Bash", `sed -i '' s/a/b/ a.go`, lines},
		"running call edits":         {"Edit", "", lines},
		"running call is a build":    {"Bash", "go test ./...", lines},
		"last finished turn builds":  {"Read", "", build},
		"last finished turn batched": {"Read", "", []string{twoCalls("m2", at(2), "cat a.go", "cat b.go")}},
		"text-only turn between": {"Read", "", append(append([]string(nil), read...),
			`{"type":"assistant","message":{"id":"m9","content":[{"type":"text","text":"hm"}]}}`)},
		// Claude Code wrote the running turn already, with two calls: it
		// batched, so it is no follow-on.
		"running turn written, batched": {"Bash", "cat a.go", append(append([]string(nil), lines...), twoCalls("m3", at(3), "cat a.go", "cat b.go"))},
		// Written with one read and m2 before it: the follow-on is real.
		// (Checked below, with its own state.)
		// A subagent's turns are not the worker's.
		"sidechain": {"Read", "", append(append([]string(nil), build...),
			strings.Replace(read[0], `{"type":"assistant"`, `{"isSidechain":true,"type":"assistant"`, 1))},
		"no tool name": {"", "", lines},
	} {
		running := "tu-m3"
		if strings.HasPrefix(name, "running turn written") {
			running = "tu-m3-a"
		}
		if out := nudgeRun(t, t.TempDir(), running, c.tool, c.command, c.lines...); out != "" {
			t.Errorf("%s: want no nudge, got %q", name, out)
		}
	}
	written := append(append([]string(nil), lines...), toolTurn("m3", "Bash", at(3), 100, `ls`))
	if out := nudgeRun(t, t.TempDir(), "tu-m3", "Bash", "ls", written...); !strings.Contains(out, "Read nudge") {
		t.Errorf("running turn written with one read: want the nudge, got %q", out)
	}
	var none bytes.Buffer
	if err := ReadNudge(strings.NewReader(`{"session_id":"s","transcript_path":"/nowhere/x.jsonl","tool_name":"Read"}`), &none, t.TempDir()); err != nil || none.Len() > 0 {
		t.Errorf("no transcript: %q %v", none.String(), err)
	}
	// The next follow-on read nudges again.
	more := append(append([]string(nil), lines...), toolTurn("m3", "Read", at(3), 100, "/repo/a.go"), toolResult("m3", at(3), false, "x"))
	if out := nudgeRun(t, state, "tu-m4", "Bash", "git log -3", more...); !strings.Contains(out, "Read nudge") {
		t.Errorf("next follow-on: want the nudge, got %q", out)
	}
}
