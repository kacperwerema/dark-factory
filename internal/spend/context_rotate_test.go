package spend

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// usageTurn is a finished assistant turn whose context is n tokens.
func usageTurn(id string, at time.Time, n int64) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":%q,"model":"claude-test","usage":{"input_tokens":1,"cache_read_input_tokens":%d,"output_tokens":1},"content":[{"type":"tool_use","id":"tu-%s","name":"Bash","input":{"command":"go build ./..."}}]}}`,
		at.Format(time.RFC3339Nano), id, n-1, id)
}

func hookContext(t *testing.T, out string) string {
	t.Helper()
	if out == "" {
		return ""
	}
	var doc struct {
		Out struct {
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("hook answer %q: %v", out, err)
	}
	return doc.Out.Context
}

// The worker's hook asks the rotator only over the smallest bound, says
// its lines once per session, and leaves the read nudge as it was.
func TestWorkerHookContextRotate(t *testing.T) {
	at := func(m int) time.Time { return time.Date(2026, 11, 29, 9, m, 0, 0, time.UTC) }
	var asked []int64
	rotate := func(n int64) string {
		asked = append(asked, n)
		if n > 150_000 {
			return "Context rotate: write HANDOFF.md"
		}
		return ""
	}
	run := func(state string, lines ...string) string {
		t.Helper()
		path := writeTranscript(t, lines...)
		in := fmt.Sprintf(`{"session_id":"sess-1","transcript_path":%q,"tool_use_id":"tu-next","tool_name":"Read"}`, path)
		var out strings.Builder
		if err := WorkerHook(strings.NewReader(in), &out, state, rotate); err != nil {
			t.Fatal(err)
		}
		return hookContext(t, out.String())
	}

	// Under the smallest bound: the rotator (and its workflow read) is
	// never asked.
	if got := run(t.TempDir(), usageTurn("m1", at(1), 40_000)); got != "" || len(asked) != 0 {
		t.Fatalf("40k: said %q, asked %v", got, asked)
	}
	// Over it but under the issue's bound: asked, nothing said, and it
	// asks again on the next call.
	state := t.TempDir()
	if got := run(state, usageTurn("m1", at(1), 120_000)); got != "" {
		t.Fatalf("120k said %q", got)
	}
	// Over the bound: said once, then never again in this session.
	if got := run(state, usageTurn("m1", at(1), 120_000), usageTurn("m2", at(2), 163_000)); got != "Context rotate: write HANDOFF.md" {
		t.Fatalf("163k said %q", got)
	}
	if got := run(state, usageTurn("m3", at(3), 170_000)); got != "" {
		t.Fatalf("second time said %q", got)
	}
	if strings.Trim(fmt.Sprint(asked), "[]") != "120000 163000" {
		t.Fatalf("asked %v", asked)
	}

	// The read nudge and the rotation share one answer.
	reads := []string{
		toolTurn("r1", "Bash", at(1), 100, `go build ./...`),
		toolTurn("r2", "Bash", at(2), 100, `grep -rn foo internal`),
		toolTurn("r3", "Read", at(3), 160_000, "/repo/a.go"),
	}
	got := run(t.TempDir(), reads...)
	if !strings.Contains(got, NudgeText) || !strings.HasSuffix(got, "\n\nContext rotate: write HANDOFF.md") {
		t.Fatalf("nudge and rotate: %q", got)
	}
	// ReadNudge alone never rotates.
	asked = nil
	path := writeTranscript(t, usageTurn("m1", at(1), 200_000))
	var out strings.Builder
	_ = ReadNudge(strings.NewReader(fmt.Sprintf(`{"session_id":"s","transcript_path":%q}`, path)), &out, t.TempDir())
	if out.Len() != 0 || len(asked) != 0 {
		t.Fatalf("ReadNudge rotated: %q %v", out.String(), asked)
	}
}

// writeTranscript writes lines as a transcript and returns its path.
func writeTranscript(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
