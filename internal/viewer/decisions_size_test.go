package viewer

import (
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The log's size is checked in bytes, not in time: the page answered 7.5 MB
// for 1728 decisions, drawing every one with its forms.

const decisionsSizeMax = 400_000

// logEntries builds a log of days × perDay issues with rows decisions each,
// newest day first, with slugs as long as the live board's.
func logEntries(days, perDay, rows int) []*tracker.DecisionEntry {
	var out []*tracker.DecisionEntry
	start := time.Date(2026, 11, 25, 0, 0, 0, 0, time.Local)
	for d := 0; d < days; d++ {
		for i := 0; i < perDay; i++ {
			slug := fmt.Sprintf("ui/d%02d-issue-%03d-%s", d, i, strings.Repeat("long-title-words-", 5))
			issue := &tracker.Issue{Slug: slug, Title: slug, System: "UI", Status: "done"}
			for r := 1; r <= rows; r++ {
				id := fmt.Sprintf("D-%d", r)
				e := &tracker.DecisionEntry{Decision: tracker.Decision{Slug: slug, ID: id, Ref: slug + "#" + id, How: "recorded by agent",
					Text: strings.Repeat("A worker records the answer it gave itself. ", 6)}, Issue: issue, State: tracker.DecisionActive}
				e.Date = start.AddDate(0, 0, -d)
				out = append(out, e)
			}
		}
	}
	return out
}

func renderDecisions(t *testing.T, entries []*tracker.DecisionEntry, f decisionsFilter) (DecisionsWbData, string) {
	t.Helper()
	srv, err := NewServer(nil)
	if err != nil {
		t.Fatal(err)
	}
	d := buildDecisionsWb(entries, "/p/x", f, time.Date(2026, 11, 25, 12, 0, 0, 0, time.Local))
	var b strings.Builder
	if err := srv.tmpl.ExecuteTemplate(&b, "decisions_wb.html", d); err != nil {
		t.Fatal(err)
	}
	return d, b.String()
}

func drawnRefs(html string) int { return strings.Count(html, `<li class="wb-drow`) }

// Proves: AC1 — 1728 decisions answer a small page, and more decisions on
// older days add no bytes but their counts' digits.
func TestDecisionsLogPageSize(t *testing.T) {
	_, page := renderDecisions(t, logEntries(24, 36, 2), decisionsFilter{})
	if len(page) > decisionsSizeMax {
		t.Errorf("1728 decisions answer %d bytes (%d drawn), want at most %d", len(page), drawnRefs(page), decisionsSizeMax)
	}
	_, bigger := renderDecisions(t, logEntries(24, 360, 2), decisionsFilter{})
	if d := len(bigger) - len(page); d > 2_000 {
		t.Errorf("ten times the decisions on the same days add %d bytes, want none but the counts", d)
	}
	_, longer := renderDecisions(t, logEntries(48, 36, 2), decisionsFilter{})
	if d := len(longer) - len(page); d > 24*600 {
		t.Errorf("24 more days add %d bytes, want one line each", d)
	}
	// A filter or a search that matches everything is no bigger.
	for _, f := range []decisionsFilter{{Who: decisionsWhoAlone}, {Query: "worker"}, {State: "active"}} {
		if _, html := renderDecisions(t, logEntries(24, 36, 2), f); len(html) > decisionsSizeMax {
			t.Errorf("%+v answers %d bytes", f, len(html))
		}
	}
}

// Proves: AC4 — the counts come from the whole log whatever is drawn, and a
// search for one ref draws it.
func TestDecisionsLogCountsAreTheWholeLog(t *testing.T) {
	entries := logEntries(24, 36, 2)
	folded, page := renderDecisions(t, entries, decisionsFilter{})
	whole, all := renderDecisions(t, entries, decisionsFilter{Open: []string{decisionsOpenAll}})
	if n := drawnRefs(all); n != len(entries) {
		t.Fatalf("?open=all draws %d of %d", n, len(entries))
	}
	if n := drawnRefs(page); n < decisionsDrawMax || n > decisionsDrawMax+2 {
		t.Errorf("the first page draws %d decisions", n)
	}
	for _, p := range []struct {
		name string
		a, b any
	}{
		{"count", folded.Count, whole.Count}, {"summary", folded.Summary, whole.Summary},
		{"pills", folded.Search, whole.Search}, {"bars", folded.BySystem, whole.BySystem}, {"hygiene", folded.Hygiene, whole.Hygiene},
	} {
		if !reflect.DeepEqual(p.a, p.b) {
			t.Errorf("%s: %+v folded, %+v whole", p.name, p.a, p.b)
		}
	}
	// What is drawn and what the folds say add up to the whole log.
	issues, rows, waiting := 0, 0, 0
	for _, d := range folded.Days {
		for _, th := range d.Threads {
			issues++
			rows += len(th.Rows)
			for _, r := range th.Rows {
				if r.Confirm != nil {
					waiting++
				}
			}
		}
		if d.Fold != nil {
			issues, rows, waiting = issues+d.Fold.Issues, rows+d.Fold.Decisions, waiting+d.Fold.Waiting
		}
	}
	if issues != 24*36 || rows != len(entries) || waiting != len(entries) {
		t.Errorf("drawn + folded = %d issues, %d decisions, %d waiting", issues, rows, waiting)
	}
	last := entries[len(entries)-1].Ref
	if _, html := renderDecisions(t, entries, decisionsFilter{Query: last}); drawnRefs(html) != 1 || !strings.Contains(html, `data-ref="`+last+`"`) {
		t.Errorf("a search for %s does not draw it alone", last)
	}
}

// Proves: AC3 — a folded day is a link that draws that day, whole and beside
// what the first page draws; the links keep the filters and the open days.
func TestDecisionsLogFoldLinks(t *testing.T) {
	entries := logEntries(4, 50, 2)
	d, page := renderDecisions(t, entries, decisionsFilter{Who: decisionsWhoAlone})
	if len(d.Days) != 4 || len(d.Days[0].Threads) != decisionsDrawMax/2 || d.Days[0].Fold == nil || d.Days[0].Fold.Issues != 50-decisionsDrawMax/2 {
		t.Fatalf("the newest day: %d threads, fold %+v", len(d.Days[0].Threads), d.Days[0].Fold)
	}
	assertContains(t, page, `href="/p/x/decisions?open=2026-11-23&amp;who=alone#day-2026-11-23"`, `id="day-2026-11-23"`,
		`data-testid="decisions.fold.2026-11-23"`, `50 issues · 100 decisions · 100 to confirm`,
		`href="/p/x/decisions?open=all&amp;who=alone"`, `data-testid="decisions.open_all"`)
	if strings.Contains(page, `href="/p/x/decisions?open=2026-11-23&amp;state`) {
		t.Error("a filter pill carries the open days")
	}

	open, html := renderDecisions(t, entries, decisionsFilter{Who: decisionsWhoAlone, Open: []string{"2026-11-23", "not-a-day"}})
	if n := drawnRefs(html); n != decisionsDrawMax+100 || open.Days[2].Fold != nil || len(open.Days[2].Threads) != 50 {
		t.Errorf("?open=2026-11-23 draws %d", n)
	}
	assertContains(t, html, `href="/p/x/decisions?open=2026-11-22&amp;open=2026-11-23&amp;who=alone#day-2026-11-22"`)
	if strings.Contains(html, "not-a-day") {
		t.Error("an unknown day stays in the links")
	}
	// The partly drawn newest day opens whole too.
	open, _ = renderDecisions(t, entries, decisionsFilter{Open: []string{"2026-11-25"}})
	if open.Days[0].Fold != nil || len(open.Days[0].Threads) != 50 || open.Days[1].Fold == nil || len(open.Days[1].Threads) != 0 {
		t.Errorf("the newest day opened: %d threads, next day %d", len(open.Days[0].Threads), len(open.Days[1].Threads))
	}
}

// A short log looks as it did: no folds and no "draw all".
func TestDecisionsLogShortHasNoFold(t *testing.T) {
	if _, html := renderDecisions(t, logEntries(3, 4, 2), decisionsFilter{}); drawnRefs(html) != 24 || strings.Contains(html, "decisions.fold") || strings.Contains(html, "decisions.open_all") {
		t.Error("a short log folds")
	}
}

// Proves: AC2 — ?part=<day> answers that day alone, with the filters, for
// the page to put in place.
func TestDecisionsLogPart(t *testing.T) {
	proj := setupDecisionsProject(t)
	writeTillDecision(t, proj)
	withMockTmuxSessions(t, nil)
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()
	code, html := getBody(t, ts.URL+"/p/wb/decisions?"+url.Values{"part": {"2026-10-05"}}.Encode())
	if code != 200 || !strings.HasPrefix(strings.TrimSpace(html), `<section class="wb-decday" id="day-2026-10-05"`) || drawnRefs(html) != 1 || strings.Contains(html, "<body") {
		t.Fatalf("part: %d %s", code, html)
	}
	assertContains(t, html, `data-confirm="/p/wb/decisions/till/D-1/confirm"`, `disabled title="Start the CEO first"`)
	for _, q := range []string{"part=2026-01-01", "part=x", "part=2026-10-05&who=words", "part=all"} {
		if code, _ := getBody(t, ts.URL+"/p/wb/decisions?"+q); code != 404 {
			t.Errorf("?%s: %d, want 404", q, code)
		}
	}
}
