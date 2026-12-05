package viewer

import (
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/leaks"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// TestNeedsYouNamesLongRunningSessions: the health watcher's report puts
// one machine-wide row in Needs you naming each lead past its rotation and
// each grown process, pointing at issue-cli health; an empty report none.
func TestNeedsYouNamesLongRunningSessions(t *testing.T) {
	now := time.Date(2026, 11, 21, 8, 0, 0, 0, time.Local)
	prevRead, prevRec, prevLive := readLongLived, recordLongLived, longLive
	t.Cleanup(func() { readLongLived, recordLongLived, longLive = prevRead, prevRec, prevLive; longLast.Store(nil) })
	longLive = func() bool { return true }
	recorded := 0
	recordLongLived = func(time.Time) error { recorded++; return nil }
	var gotProjects int
	readLongLived = func(ps []*tracker.Project, _ time.Time) leaks.LongReport {
		gotProjects = len(ps)
		return leaks.LongReport{
			Sessions: []leaks.SessionFinding{{Kind: leaks.SessionUnrotated, Session: "lead-orchard-marketing", Project: "orchard", Age: 8 * 24 * time.Hour}},
			Grown:    []leaks.Growth{{Name: "issue-viewer", FromMB: 400, ToMB: 1020}},
		}
	}
	refreshLongLived([]tracker.Project{{Slug: "orchard"}, {Slug: "quince"}}, now, map[string]string{})
	if recorded != 1 || gotProjects != 2 {
		t.Fatalf("recorded %d times over %d projects, want 1 over 2", recorded, gotProjects)
	}
	p := &tracker.Project{Name: "Orchard", Slug: "orchard"}
	rows := longNeedsYou(p, "", "/p/orchard", now)
	if len(rows) != 1 || rows[0].Kind != "sessions" || !machineWideKinds["sessions"] {
		t.Fatalf("rows = %+v", rows)
	}
	note := rows[0].Note
	for _, want := range []string{"1 lead session ran past its rotation (26 h)", "lead-orchard-marketing 8d0h", "1 long-lived process doubled its memory in a day", "issue-viewer 400→1020 MB", "issue-cli health prints the command"} {
		if !strings.Contains(note, want) {
			t.Errorf("note lacks %q: %s", want, note)
		}
	}
	readLongLived = func([]*tracker.Project, time.Time) leaks.LongReport { return leaks.LongReport{} }
	refreshLongLived(nil, now, map[string]string{})
	if rows := longNeedsYou(p, "", "/p/orchard", now); len(rows) != 0 {
		t.Errorf("an empty report still has rows: %+v", rows)
	}
}

// TestNeedsYouSaysViewerHeapOrFragmentation: the grown process's name in
// the row carries its live heap, flat (fragmentation) or grown (a leak).
func TestNeedsYouSaysViewerHeapOrFragmentation(t *testing.T) {
	t.Cleanup(func() { longLast.Store(nil) })
	now := time.Date(2026, 11, 26, 22, 0, 0, 0, time.Local)
	p := &tracker.Project{Name: "Orchard", Slug: "orchard"}
	for _, c := range []struct {
		g    leaks.Growth
		want string
	}{
		{leaks.Growth{Name: "issue-viewer", FromMB: 248, ToMB: 511, FromHeapMB: 61, ToHeapMB: 64}, "issue-viewer 248→511 MB (live heap flat 61→64 MB: fragmentation)"},
		{leaks.Growth{Name: "issue-viewer", FromMB: 248, ToMB: 511, FromHeapMB: 61, ToHeapMB: 180}, "issue-viewer 248→511 MB (live heap 61→180 MB: a leak)"},
	} {
		longLast.Store(&leaks.LongReport{Grown: []leaks.Growth{c.g}})
		rows := longNeedsYou(p, "", "/p/orchard", now)
		if len(rows) != 1 || !strings.Contains(rows[0].Note, c.want) {
			t.Errorf("rows %+v lack %q", rows, c.want)
		}
	}
}
