package postmortem

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const defaultsBody = `## Steps
x

## Proposed actions

- [ ] A1: Remember it
  Differently: a fresh agent would retry the lock test first
  Place: memory pitfall
  Text: Retry the lock test.
- [ ] A2: Say it
  Differently: a fresh agent would read the docs page first
  Place: file CLAUDE.md
  Text: Read it.
`

func defaultsRetro(t *testing.T, now time.Time) (string, []Item) {
	t.Helper()
	dir := t.TempDir()
	if _, err := Save(dir, Meta{Issue: "cart", Title: "Cart"}, defaultsBody, now); err != nil {
		t.Fatal(err)
	}
	return dir, Queue(dir)
}

func TestDefaultRefusesNamesTheFixAndReopens(t *testing.T) {
	now := time.Date(2026, 11, 24, 21, 40, 5, 0, time.UTC)
	dir, items := defaultsRetro(t, now)
	tag := DefaultRunTag(now, false)
	items[1].Fix = Fix{By: "ui/fix", Kind: FixIssue, Status: "in progress"}
	if _, err := Default(items[0], "stale", "owner", "", tag, now); !errors.Is(err, ErrChanged) {
		t.Fatalf("stale hash: %v", err)
	}
	for _, it := range items {
		if _, err := Default(it, it.Hash(), "owner", "do\n defaults", tag, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Default(items[0], items[0].Hash(), "owner", "", tag, now); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("twice: %v", err)
	}
	marked := Marked(dir, now, "owner", DefaultAuthor)
	if len(marked) != 2 || len(Queue(dir)) != 0 {
		t.Fatalf("marked %+v, queue %+v", marked, Queue(dir))
	}
	want := map[string]string{
		"A1": "2026-11-24 (owner): default, not applied: the retro sweep carries the cause · do defaults [d-20261124-214005]",
		"A2": "2026-11-24 (owner): default, not applied: ui/fix carries it · do defaults [d-20261124-214005]",
	}
	for _, it := range marked {
		if it.Refused != want[it.ID] || it.DefaultTag() != tag || it.Done || it.Applied != "" {
			t.Errorf("%s: %+v", it.ID, it.Action)
		}
		if _, err := Reopen(it.Path, it.ID, "owner", now); err != nil {
			t.Fatal(err)
		}
	}
	back := Queue(dir)
	if len(back) != 2 || back[0].Text != items[0].Text || back[0].Hash() != items[0].Hash() {
		t.Fatalf("after undo: %+v", back)
	}
	at, auto, ok := ParseDefaultTag(DefaultRunTag(now, true), time.UTC)
	if !ok || !auto || !at.Equal(now) {
		t.Fatalf("tag: %v %v %v", at, auto, ok)
	}
}

// A refusal in the owner's own words is never read as a default.
func TestDefaultTagOnlyOnDefaults(t *testing.T) {
	for _, line := range []string{
		"2026-11-24 (owner): no [d-20261124-214005]",
		"2026-11-24 (owner): default, not applied: x",
		"2026-11-24 (owner): default, not applied: x [d-2026]",
	} {
		if tag := (Action{ID: "A1", Refused: line}).DefaultTag(); tag != "" {
			t.Errorf("%q: %q", line, tag)
		}
	}
}

func TestAfterIsOffUntilSetAndTakesOnlyFreshOnes(t *testing.T) {
	root := t.TempDir()
	on := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	if st, err := LoadAfter(root, "acme"); err != nil || st.On() {
		t.Fatalf("unset: %+v %v", st, err)
	}
	st, err := SetAfter(root, "acme", 7, "owner", on)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ = SetAfter(root, "acme", 5, "owner", on.Add(time.Hour)); st.Days != 5 || !st.Since.Equal(on) {
		t.Fatalf("new days keep since: %+v", st)
	}
	if _, err := SetAfter(root, "acme", AfterMax+1, "owner", on); err == nil {
		t.Fatal("days over the bound")
	}
	item := func(since time.Time, reopened ...string) Item {
		return Item{Action: Action{ID: "A1", Reopened: reopened}, Since: since}
	}
	now := on.AddDate(0, 0, 5)
	for name, c := range map[string]struct {
		it   Item
		want int
	}{
		"fresh and old enough":    {item(on), 1},
		"not old enough":          {item(on.Add(time.Minute)), 0},
		"written before it is on": {item(on.Add(-time.Minute)), 0},
		"reopened by the owner":   {item(on, "x"), 0},
		"no date":                 {item(time.Time{}), 0},
	} {
		if got := len(st.Due([]Item{c.it}, now)); got != c.want {
			t.Errorf("%s: %d due, want %d", name, got, c.want)
		}
	}
	if st, _ = SetAfter(root, "acme", 0, "owner", now); st.On() || len(st.Due([]Item{item(on)}, now)) != 0 {
		t.Fatalf("off: %+v", st)
	}
	if st, _ = SetAfter(root, "acme", 5, "owner", now); !st.Since.Equal(now) {
		t.Fatalf("on again starts over: %+v", st)
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(AfterPath(root, "acme")), ".gitignore"))
	if err != nil || !strings.Contains(string(raw), "*") {
		t.Fatalf("setting not ignored: %q %v", raw, err)
	}
}
