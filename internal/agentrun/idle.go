package agentrun

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/jsonfile"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// IdleLimit is how long a worker may sit at its idle prompt, its issue open
// and waiting on nobody, before the tick acts: on 2026-11-23 three workers
// sat there from an hour and a half to two days, each holding a slot.
const IdleLimit = 15 * time.Minute

// idleKeyLines is how many lines above Claude's input box key an idle
// spell: its turn's last words and its "✻ … · done <time>" line, which a
// new turn always changes.
const idleKeyLines = 4

// IdlePrompt reports whether pane ends at Claude Code's idle input box (a
// "❯" line between two rules, nothing running) and returns the spell's key:
// a hash of the lines above the box. The box's own text is left out of the
// key, as its grey suggestion can change while the agent sits. A pane at a
// dialog, a prompt or mid-turn is not idle.
func IdlePrompt(pane string) (string, bool) {
	if StartupDialog(pane) != "" || PanePrompt(pane) != "" {
		return "", false
	}
	tail := lastLines(pane)
	if len(tail) == 0 || strings.Contains(strings.Join(tail, "\n"), paneWorkingMark) {
		return "", false
	}
	var lines []string
	for _, l := range strings.Split(pane, "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	// The box is in the pane's last few lines: below it only its rule and
	// the footer (mode, hints).
	from := len(lines) - 5
	if from < 1 {
		from = 1
	}
	for i := len(lines) - 2; i >= from; i-- {
		t := boxText(lines[i])
		if t != "❯" && !strings.HasPrefix(t, "❯ ") {
			continue
		}
		if !isRule(lines[i+1]) || !boxTop(lines[i-1]) {
			return "", false
		}
		above := lines[:i-1]
		if len(above) > idleKeyLines {
			above = above[len(above)-idleKeyLines:]
		}
		h := fnv.New64a()
		for _, l := range above {
			h.Write([]byte(strings.TrimSpace(l) + "\n"))
		}
		return fmt.Sprintf("%016x", h.Sum64()), true
	}
	return "", false
}

// boxTop is the input box's top rule: a plain rule, or one with the
// session's name in it ("──── agent-x ─").
func boxTop(line string) bool {
	t := strings.TrimSpace(line)
	return isRule(line) || strings.HasPrefix(t, "──") || strings.HasSuffix(t, " ─")
}

// IdleWorker is a worker at its idle prompt IdleLimit or longer.
type IdleWorker struct {
	Session string
	// Status is the issue's status the spell was seen at.
	Status string
	// Idle is how long the spell has run, from the first scan that saw it.
	Idle time.Duration
	// Since is when the spell began: a report keys its line on it.
	Since time.Time
	// Reprompted says the worker was re-sent its briefing in an earlier
	// spell at this status: this spell is the lead's.
	Reprompted bool
}

// Words is the idle worker as a report says it.
func (w IdleWorker) Words() string {
	s := fmt.Sprintf("idle at its prompt for %d min at %s", int(w.Idle/time.Minute), w.Status)
	if w.Reprompted {
		s += ", after one re-sent briefing"
	}
	return s
}

// idleSpell is a worker's idle record: the spell it is in, and the status
// its last re-prompt was at.
type idleSpell struct {
	Key   string    `json:"key,omitempty"`
	Since time.Time `json:"since,omitempty"`
	// RepromptedAt is the issue status the tick last re-sent the briefing at.
	RepromptedAt string `json:"reprompted_at,omitempty"`
}

// idlePath is session's idle record, beside its dispatch prompt.
func idlePath(root, session string) string {
	return filepath.Join(root, ".agent-logs", session, "idle.json")
}

func readIdle(root, session string) idleSpell {
	var s idleSpell
	if data, err := os.ReadFile(idlePath(root, session)); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s
}

func writeIdle(root, session string, s idleSpell) {
	path := idlePath(root, session)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
		_ = jsonfile.Write(path, s, 0o644)
	}
}

// ScanIdle reads the panes of proj's live workers and returns those at
// their idle prompt IdleLimit or longer. working gives the issue status of
// a worker whose issue is at a working status and waits on nobody (ok
// false: closed, parked, at a gate the owner passes, a question: open), so
// its idle prompt is a stop nobody hears. A spell starts at the first scan
// that sees the pane idle, as tmux's activity times move while Claude sits
// at its prompt, and ends when the pane shows work or new words; each
// worker's spell is kept in .agent-logs/<session>/idle.json. It sends
// nothing to a pane.
func ScanIdle(proj *tracker.Project, root string, now time.Time, working func(session string) (string, bool)) []IdleWorker {
	var out []IdleWorker
	for _, s := range ForProject(proj, root, ListSessions()) {
		name := BareName(s.Name)
		if !strings.HasPrefix(name, "agent-") {
			continue
		}
		status, ok := working(name)
		if !ok {
			continue
		}
		pane, err := CapturePane(Target(proj, name))
		if err != nil {
			continue
		}
		spell := readIdle(root, name)
		key, idle := IdlePrompt(pane)
		if !idle {
			if spell.Key != "" {
				spell.Key, spell.Since = "", time.Time{}
				writeIdle(root, name, spell)
			}
			continue
		}
		if spell.Key != key || spell.Since.IsZero() {
			spell.Key, spell.Since = key, now
			writeIdle(root, name, spell)
		}
		if d := now.Sub(spell.Since); d >= IdleLimit {
			out = append(out, IdleWorker{Session: name, Status: status, Idle: d, Since: spell.Since, Reprompted: spell.RepromptedAt == status})
		}
	}
	return out
}

// MarkReprompted records that session was re-sent its briefing at status:
// a later spell at the same status is left to the lead.
func MarkReprompted(root, session, status string) {
	spell := readIdle(root, session)
	spell.RepromptedAt = status
	writeIdle(root, session, spell)
}
