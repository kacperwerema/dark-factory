package postmortem

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/gitfile"
	"github.com/kacperwerema/dark-factory/internal/jsonfile"
)

// The default answers an open action without judging it: it is refused,
// never agreed, so nothing is written outside the retro and Reopen undoes
// it. Every line of one run ends with the run's tag, so one Undo takes the
// run back. The owner starts a run on the queue page, or turns on After and
// the viewer runs it for fresh post-mortems; no agent or CLI verb does.

// DefaultAuthor signs a line the timed default wrote: nobody clicked.
const DefaultAuthor = "default"

const (
	defaultReason = "default, not applied: the retro sweep carries the cause"
	autoSuffix    = "-auto"
	tagTime       = "20060102-150405"
)

// Why Default leaves an action as it is.
var (
	ErrNotOpen = errors.New("not open any more")
	ErrChanged = errors.New("changed since the page loaded")
)

var tagRe = regexp.MustCompile(`default, not applied: .*\[(d-\d{8}-\d{6}(?:` + autoSuffix + `)?)\]$`)

// Hash is what the action says, not how it ended: a page posts it back so
// an action rewritten since isn't answered.
func (a Action) Hash() string {
	sum := sha256.Sum256([]byte(strings.Join([]string{a.Title, a.Differently, a.PlaceString(), a.Text, a.Under, a.At}, "\x00")))
	return hex.EncodeToString(sum[:])
}

// DefaultTag names the default run that refused the action, or "".
func (a Action) DefaultTag() string {
	how, line := a.mark()
	if how != OutcomeRefused {
		return ""
	}
	if m := tagRe.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	return ""
}

// Underway is whether an open issue carries the action's fix: the default
// names it instead of the sweep.
func (f Fix) Underway() bool { return f.Kind == FixIssue && !f.Done }

// DefaultReason is why the default refuses an action with fix f.
func DefaultReason(f Fix) string {
	if f.Underway() {
		return "default, not applied: " + f.By + " carries it"
	}
	return defaultReason
}

// DefaultRunTag is a run's tag; auto is the timed default's.
func DefaultRunTag(now time.Time, auto bool) string {
	tag := "d-" + now.Format(tagTime)
	if auto {
		tag += autoSuffix
	}
	return tag
}

// ParseDefaultTag is when a run was, and whether the timed default made it.
func ParseDefaultTag(tag string, loc *time.Location) (at time.Time, auto, ok bool) {
	s, found := strings.CutPrefix(tag, "d-")
	if !found {
		return time.Time{}, false, false
	}
	s, auto = strings.CutSuffix(s, autoSuffix)
	at, err := time.ParseInLocation(tagTime, s, loc)
	return at, auto, err == nil
}

// Default refuses the open action it with its default reason, words and
// tag, when the action still says what hash saw. Nothing is applied.
func Default(it Item, hash, author, words, tag string, now time.Time) (string, error) {
	mu.Lock()
	defer mu.Unlock()
	raw, err := os.ReadFile(it.Path)
	if err != nil {
		return "", err
	}
	a, ok := openAction(string(raw), it.ID)
	if !ok {
		return "", ErrNotOpen
	}
	if a.Hash() != hash {
		return "", ErrChanged
	}
	note := DefaultReason(it.Fix)
	if w := strings.Join(strings.Fields(words), " "); w != "" {
		note += " · " + w
	}
	line := outcomeLine("", author, note+" ["+tag+"]", now)
	next, err := MarkAs(string(raw), a.ID, OutcomeRefused, line)
	if err != nil {
		return "", err
	}
	if err := gitfile.WriteAtomic(it.Path, []byte(next), 0o644); err != nil {
		return "", err
	}
	return line, nil
}

// The timed default's bounds, and the number the page proposes.
const (
	AfterProposed = 7
	AfterMax      = 90
)

// After is the owner's setting of the timed default, one file per project
// under <root>/.postmortem-defaults. The zero value is off.
type After struct {
	// Days is how long an action waits; 0 is off.
	Days int `json:"days"`
	// Since is when it was turned on: only post-mortems written from then
	// on take the default.
	Since time.Time `json:"since"`
	By    string    `json:"by"`
}

// On is whether the timed default runs.
func (s After) On() bool { return s.Days > 0 && !s.Since.IsZero() }

// AfterPath is the setting's file for project under root.
func AfterPath(root, project string) string {
	return filepath.Join(root, ".postmortem-defaults", project+".json")
}

// LoadAfter reads the setting; a missing file is off.
func LoadAfter(root, project string) (After, error) {
	raw, err := os.ReadFile(AfterPath(root, project))
	if errors.Is(err, os.ErrNotExist) {
		return After{}, nil
	}
	if err != nil {
		return After{}, err
	}
	var s After
	if err := json.Unmarshal(raw, &s); err != nil {
		return After{}, fmt.Errorf("%s: %w", AfterPath(root, project), err)
	}
	return s, nil
}

// SetAfter sets the days; 0 turns it off. Changing the days keeps Since;
// turning it on starts a new one.
func SetAfter(root, project string, days int, by string, now time.Time) (After, error) {
	if days < 0 || days > AfterMax {
		return After{}, fmt.Errorf("days is 1 to %d, or 0 to turn it off", AfterMax)
	}
	cur, err := LoadAfter(root, project)
	if err != nil {
		return After{}, err
	}
	next := After{Days: days, By: by}
	if days > 0 {
		next.Since = now
		if cur.On() {
			next.Since = cur.Since
		}
	}
	path := AfterPath(root, project)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return After{}, err
	}
	ignore := filepath.Join(filepath.Dir(path), ".gitignore")
	if _, err := os.Stat(ignore); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(ignore, []byte("# the owner's post-mortem default setting; never committed\n*\n"), 0o644); err != nil {
			return After{}, err
		}
	}
	return next, jsonfile.Write(path, next, 0o600)
}

// Due are the items the timed default answers now: a post-mortem written
// since the setting was turned on, at least Days old, and an action the
// owner never reopened.
func (s After) Due(items []Item, now time.Time) []Item {
	var out []Item
	if !s.On() {
		return out
	}
	for _, it := range items {
		if it.Since.IsZero() || it.Since.Before(s.Since.Truncate(time.Second)) || len(it.Reopened) > 0 || it.Since.AddDate(0, 0, s.Days).After(now) {
			continue
		}
		out = append(out, it)
	}
	return out
}
