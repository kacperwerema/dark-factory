package spend

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The read nudge: a Claude Code PostToolUse hook in a lean worker's
// settings (agentrun.ReadNudgeHooks) runs issue-cli hook read-nudge after
// each tool call. When the worker's last finished turn was one read-only
// call (ReadOnlyCall) and the running call reads too (the hook input's
// tool_name and tool_input), the running turn is a follow-on read: it adds
// NudgeText to the worker's context, once per running turn, so the next
// turn batches what is left.
//
// The running call's own message is usually not in the transcript while
// its tool runs (Claude Code writes it with its result). When it is there
// already and holds more than one call, the turn was batched: no nudge.
// Without it, a batched turn of reads after a one-read turn can draw the
// nudge once. A run's second turn is out of the hook's reach: it is chosen
// before any hook of it runs (473 of 988 follow-on turns in the week after
// v0.65.5; docs/agent-dispatch.md#worker-setup).

// NudgeText is what the hook adds to the worker's context.
const NudgeText = "Read nudge: your last turn and this one were each one read-only call (grep, sed -n, cat, git, issue-cli show). Every turn re-reads the whole context. Next turn: put every read left for this step in that one message (parallel tool calls) or one command, then act on what you read."

// nudgeTail is how much of the transcript's end the hook reads: the last
// two turns and their results.
const nudgeTail = 4 << 20

// hookInput is the part of Claude Code's hook input the nudge reads.
type hookInput struct {
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	ToolUseID      string `json:"tool_use_id"`
	ToolName       string `json:"tool_name"`
	ToolInput      struct {
		Command string `json:"command"`
	} `json:"tool_input"`
}

// ReadNudge reads a PostToolUse hook's input from in and writes the hook's
// answer to out: the nudge as additionalContext, or nothing. stateDir holds
// one file per session naming the turn last nudged for ("" = the temp
// dir's issue-cli-read-nudge). Any failure means no nudge: a hook must not
// stand in the worker's way.
func ReadNudge(in io.Reader, out io.Writer, stateDir string) error {
	return WorkerHook(in, out, stateDir, nil)
}

// Rotator is the context half of the worker's hook: given the context of
// the session's newest turn (over MinWorkerRotateContextTokens), it posts
// the context mark and returns the lines to say, or "" when the session
// doesn't rotate. cmd/issue-cli's hookRotator reads the issue and its
// workflow (workers: rotate_context).
type Rotator func(tokens int64) string

// WorkerHook is the worker's PostToolUse hook: the read nudge, and with
// rotate set the context rotation, asked at most once per session (a state
// file beside the nudge's). Both answers go in one additionalContext. Any
// failure means no answer: a hook must not stand in the worker's way.
func WorkerHook(in io.Reader, out io.Writer, stateDir string, rotate Rotator) error {
	var hi hookInput
	if err := json.NewDecoder(in).Decode(&hi); err != nil || hi.TranscriptPath == "" {
		return nil
	}
	if stateDir == "" {
		stateDir = filepath.Join(os.TempDir(), "issue-cli-read-nudge")
	}
	var says []string
	if nudge(hi, stateDir) {
		says = append(says, NudgeText)
	}
	if rotate != nil {
		if text := rotateOnce(hi, stateDir, rotate); text != "" {
			says = append(says, text)
		}
	}
	if len(says) == 0 {
		return nil
	}
	return json.NewEncoder(out).Encode(map[string]any{
		"hookSpecificOutput": map[string]string{
			"hookEventName":     "PostToolUse",
			"additionalContext": strings.Join(says, "\n\n"),
		},
	})
}

// nudge reports whether the read nudge is due, and records it.
func nudge(hi hookInput, stateDir string) bool {
	if hi.ToolName == "" || !ReadOnlyCall(hi.ToolName, hi.ToolInput.Command) {
		return false
	}
	turns, running := finishedTurns(hi.TranscriptPath, hi.ToolUseID)
	if len(turns) < 1 || !turns[len(turns)-1].singleRead() {
		return false
	}
	if running != nil && !running.singleRead() {
		return false // the running turn batched its calls
	}
	last := turns[len(turns)-1]
	state := filepath.Join(stateDir, safeName(hi.SessionID))
	if b, err := os.ReadFile(state); err == nil && strings.TrimSpace(string(b)) == last.id {
		return false // nudged already (another call of the running turn)
	}
	if os.MkdirAll(stateDir, 0o700) == nil {
		_ = os.WriteFile(state, []byte(last.id+"\n"), 0o600)
	}
	return true
}

// rotateOnce asks rotate when the session's newest turn read more than
// tracker.MinWorkerRotateContextTokens and this session was not rotated
// yet; a rotation it says is recorded so the session is told once.
func rotateOnce(hi hookInput, stateDir string, rotate Rotator) string {
	state := filepath.Join(stateDir, safeName(hi.SessionID)+".rotate")
	if _, err := os.Stat(state); err == nil {
		return ""
	}
	tokens, _, ok := lastTurn(hi.TranscriptPath)
	if !ok || tokens <= tracker.MinWorkerRotateContextTokens {
		return ""
	}
	text := rotate(tokens)
	if text != "" && os.MkdirAll(stateDir, 0o700) == nil {
		_ = os.WriteFile(state, []byte(strconv.FormatInt(tokens, 10)+"\n"), 0o600)
	}
	return text
}

// nudgeTurn is one finished assistant message: its tool calls and whether
// every one only reads.
type nudgeTurn struct {
	id       string
	calls    int
	readOnly bool
}

func (t nudgeTurn) singleRead() bool { return t.calls == 1 && t.readOnly }

// finishedTurns are the main thread's assistant messages in the end of the
// transcript at path, in order, leaving out the one holding the running
// call; that one comes back as cur when Claude Code wrote it already.
func finishedTurns(path, running string) (out []nudgeTurn, cur *nudgeTurn) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, nil
	}
	off := st.Size() - nudgeTail
	if off < 0 {
		off = 0
	}
	data := make([]byte, st.Size()-off)
	if _, err := f.ReadAt(data, off); err != nil && err != io.EOF {
		return nil, nil
	}
	if off > 0 { // the first line is cut: drop it
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		}
	}
	var order []string
	byID := map[string]*nudgeTurn{}
	skip := map[string]bool{}
	for _, b := range bytes.Split(data, []byte("\n")) {
		if !bytes.Contains(b, []byte(`"assistant"`)) {
			continue
		}
		var line struct {
			Type        string `json:"type"`
			IsSidechain bool   `json:"isSidechain"`
			Message     struct {
				ID      string `json:"id"`
				Content []struct {
					Type  string `json:"type"`
					ID    string `json:"id"`
					Name  string `json:"name"`
					Input struct {
						Command string `json:"command"`
					} `json:"input"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(b, &line) != nil || line.Type != "assistant" || line.IsSidechain || line.Message.ID == "" {
			continue
		}
		id := line.Message.ID
		t := byID[id]
		if t == nil {
			t = &nudgeTurn{id: id, readOnly: true}
			byID[id] = t
			order = append(order, id)
		}
		for _, bl := range line.Message.Content {
			if bl.Type != "tool_use" {
				continue
			}
			if running != "" && bl.ID == running {
				skip[id] = true
			}
			t.calls++
			if !ReadOnlyCall(bl.Name, bl.Input.Command) {
				t.readOnly = false
			}
		}
	}
	for _, id := range order {
		if skip[id] {
			t := *byID[id]
			cur = &t
		} else {
			out = append(out, *byID[id])
		}
	}
	return out, cur
}

// safeName keeps a session id to a file name's safe characters.
func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == '-' || r == '_' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}
