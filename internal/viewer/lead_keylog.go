package viewer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/kacperwerema/dark-factory/internal/viewerstate"
)

// The lead-chat key log: every key the lead chat presses in a lead's pane
// and every message it pastes there, one JSON line each in
// <state dir>/lead-keys.log, kept across viewer restarts. A lead that left
// its pane on 2026-11-29 23:56 may have been sent a key from the chat, and
// nothing said whether it was. A message's text is not logged, only its
// size: the transcript holds what arrived.

// LeadKeyEntry is one line of the key log.
type LeadKeyEntry struct {
	At      time.Time `json:"at"`
	Project string    `json:"project"`
	// Target is the tmux target the key went to.
	Target string `json:"target"`
	// Key is the lead-chat key's name (leadChatKeys), or "message".
	Key string `json:"key"`
	// Bytes is a message's size.
	Bytes int `json:"bytes,omitempty"`
	// Result is "sent", or why it was not ("too-soon", "no-session", an
	// error).
	Result string `json:"result"`
	// From is the request's remote address.
	From string `json:"from,omitempty"`
}

// leadKeyLogMax is the log's size before it is moved to lead-keys.log.1
// (the one before is dropped).
var leadKeyLogMax int64 = 1 << 20

var leadKeyLogMu sync.Mutex

// LeadKeyLogPath is the key log, "" without a state dir.
func LeadKeyLogPath() string {
	if d := viewerstate.Dir(); d != "" {
		return filepath.Join(d, "lead-keys.log")
	}
	return ""
}

// logLeadKey appends e to the key log. A log that can't be written is
// skipped: a key press never fails on it.
func logLeadKey(e LeadKeyEntry) {
	p := LeadKeyLogPath()
	if p == "" {
		return
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	line, err := json.Marshal(e)
	if err != nil {
		return
	}
	leadKeyLogMu.Lock()
	defer leadKeyLogMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	rotateLeadKeyLog(p)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	f.Write(append(line, '\n'))
}

// rotateLeadKeyLog moves a log past leadKeyLogMax aside to <p>.1, so the
// next line starts a new one. The log is appended to, never rewritten.
func rotateLeadKeyLog(p string) {
	if fi, err := os.Stat(p); err == nil && fi.Size() >= leadKeyLogMax {
		os.Rename(p, p+".1")
	}
}
