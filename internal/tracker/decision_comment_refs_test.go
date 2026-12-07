package tracker

import (
	"strings"
	"testing"
)

func TestMissingCommentRefs(t *testing.T) {
	own := decisionIssue("sim/heap", "in progress", "## Decisions\n"+
		"- **D-1** · 2026-11-01 · chat: One.\n"+
		"- **D-2** · 2026-11-01 · chat: Two.\n"+
		"- **D-3** · 2026-11-01 · chat: Three.\n"+
		"- **D-4** · 2026-11-02 · chat: Four. (replaces D-3)")
	other := decisionIssue("sim/other", "backlog", "## Decisions\n- **D-1** · 2026-11-01 · chat: A.\n- **D-3** · 2026-11-01 · chat: C.\n- **D-6** · 2026-11-01 · chat: F.")
	bare := decisionIssue("sim/bare", "idea", "No decisions here.")
	x := BuildDecisionIndex([]*Issue{own, other, bare}, nil)

	for _, c := range []struct {
		name, slug, text string
		want             []string // Describe() of each miss, in order
	}{
		{"plain text", "sim/heap", "progress: tests green", nil},
		{"existing own", "sim/heap", "per D-1 and #D-2, and `decide --replaces D-4`", nil},
		{"replaced still has its line", "sim/heap", "D-3 was replaced", nil},
		{"existing other", "sim/heap", "follows sim/other#D-3", nil},
		{"unknown slug", "sim/heap", "see elsewhere/thing#D-9", nil},
		{"word part", "sim/heap", "AD-5, x-D-6, ID-12, D-7a and path/D-8", nil},
		{"fenced", "sim/heap", "log:\n```\nD-9 from another issue\n```", nil},
		{"placeholder", "sim/heap", "write D-n here", nil},
		{"own miss", "sim/heap", "progress: followed D-5 (amended from D-4)", []string{"cites D-5, but ## Decisions of sim/heap has no D-5 (it has D-1…D-4)"}},
		{"own hash miss counted once", "sim/heap", "#D-6, again D-6 and sim/heap#D-6", []string{"cites D-6, but ## Decisions of sim/heap has no D-6 (it has D-1…D-4)"}},
		{"other miss", "sim/heap", "per sim/other#D-2, D-1", []string{"cites sim/other#D-2, but ## Decisions of sim/other has no D-2 (it has D-1, D-3, D-6)"}},
		{"url path resolves", "sim/heap", "http://127.0.0.1/p/x/issue/sim/other#D-9", []string{"cites sim/other#D-9, but ## Decisions of sim/other has no D-9 (it has D-1, D-3, D-6)"}},
		{"no decisions at all", "sim/bare", "as D-1 says", []string{"cites D-1, but ## Decisions of sim/bare has no D-1 (it has none)"}},
		{"leading zero", "sim/heap", "D-05", []string{"cites D-5, but ## Decisions of sim/heap has no D-5 (it has D-1…D-4)"}},
		{"shortened other slug", "sim/heap", "per sim/oth…#D-6 and brand-found…#D-8", nil},
		{"shortened slug, three dots", "sim/heap", "per sim/oth...#D-6", nil},
		{"shortened slug resolves and misses", "sim/heap", "per sim/oth…#D-9", []string{"cites sim/other#D-9, but ## Decisions of sim/other has no D-9 (it has D-1, D-3, D-6)"}},
		{"shortened slug of two issues", "sim/heap", "per sim/…#D-9", nil},
		{"bare after other ref", "sim/heap", "per sim/other#D-6, then D-6 again", nil},
		{"bare before other ref", "sim/heap", "D-6 first (sim/other#D-6)", nil},
		{"bare of another number still warns", "sim/heap", "sim/other#D-6, and D-7", []string{"cites D-7, but ## Decisions of sim/heap has no D-7 (it has D-1…D-4)"}},
		{"bare repeating a missing other ref", "sim/heap", "sim/other#D-2, again D-2", []string{"cites sim/other#D-2, but ## Decisions of sim/other has no D-2 (it has D-1, D-3, D-6)"}},
	} {
		var got []string
		for _, m := range MissingCommentRefs(c.text, c.slug, x) {
			got = append(got, m.Describe())
		}
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	if got := MissingCommentRefs("D-9", "sim/heap", nil); got != nil {
		t.Errorf("nil index: %+v", got)
	}
}
