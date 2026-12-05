package timeline

import (
	"context"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// One 400 h wait among many 1 min waits: the share is mostly that one
// visit, so the share without the 3 longest visits is a different, much
// smaller number, and the dropped visits are named longest first.
func TestWaitingShareReportsTheShareWithoutTheThreeLongestBands(t *testing.T) {
	var issues []IssueStat
	long := IssueStat{Slug: "long", Known: true, Working: time.Hour,
		Statuses: map[string]StatusTime{"in design": {Waiting: 400 * time.Hour}},
		Bands:    []BandWait{{Status: "in design", Exit: "backlog", Waiting: 400 * time.Hour}}}
	issues = append(issues, long)
	for i := 0; i < 40; i++ {
		issues = append(issues, IssueStat{Slug: "short-" + string(rune('a'+i%26)) + string(rune('a'+i/26)), Known: true, Working: 10 * time.Minute,
			Statuses: map[string]StatusTime{"testing": {Waiting: time.Minute, Idle: time.Minute}},
			Bands:    []BandWait{{Status: "testing", Exit: "shipping", Waiting: time.Minute}}})
	}
	// An unsplit issue's numbers count for nothing.
	issues = append(issues, IssueStat{Slug: "unsplit", Known: false, Statuses: map[string]StatusTime{"testing": {Total: 900 * time.Hour}}})
	rep := Report{Issues: issues}
	rep.summarize(nil)

	share := rep.WaitingShare()
	var all TypeRow
	for _, r := range rep.Types {
		if r.Type == All {
			all = r
		}
	}
	if share != all.WaitingShare() {
		t.Fatalf("WaitingShare = %v, the all row's = %v", share, all.WaitingShare())
	}
	without, dropped := rep.WaitingWithout(LongestWaits)
	if len(dropped) != 3 || dropped[0].Slug != "long" || dropped[0].Waiting != 400*time.Hour || dropped[1].Waiting != time.Minute {
		t.Fatalf("dropped = %+v", dropped)
	}
	// 38 one-minute waits over 38 + 40 idle minutes + 400 min working.
	want := 38.0 / (38 + 40 + 400 + 60)
	if diff := without - want; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("share without the 3 longest = %v, want %v", without, want)
	}
	if share < 0.9 || without > 0.1 {
		t.Errorf("share %v and %v without the 3 longest should differ widely", share, without)
	}

	// Fewer visits than n: all dropped, nothing left to share.
	small := Report{Issues: issues[:1]}
	if s, d := small.WaitingWithout(LongestWaits); s != 0 || len(d) != 1 {
		t.Errorf("one visit: share %v, dropped %+v", s, d)
	}
	if s, d := (Report{}).WaitingWithout(LongestWaits); s != 0 || len(d) != 0 {
		t.Errorf("empty report: %v %+v", s, d)
	}
}

// The by-gate rows of a fixture project's aggregate sum to the waiting
// share's numerator, and each row's share of waiting adds up to 1.
func TestWaitingByGateSumsToTheShare(t *testing.T) {
	proj, issues := testProject(t)
	now := localCIDone.Add(24 * time.Hour)
	rep := Aggregate(context.Background(), proj, tracker.DefaultWorkflow(), issues, now, 90*24*time.Hour)

	var all TypeRow
	for _, r := range rep.Types {
		if r.Type == All {
			all = r
		}
	}
	rows := rep.WaitingByGate()
	if all.Waiting == 0 || len(rows) == 0 {
		t.Fatalf("fixture has no waiting: all %v, %d gates", all.Waiting, len(rows))
	}
	var sum time.Duration
	var share float64
	for i, r := range rows {
		sum += r.Waiting
		share += r.Share
		if r.Bands == 0 || r.P90 < r.P50 || r.P50 <= 0 {
			t.Errorf("row %s: %+v", r.Gate(), r)
		}
		if i > 0 && r.Waiting > rows[i-1].Waiting {
			t.Errorf("row %s is longer than the row before it", r.Gate())
		}
	}
	if sum != all.Waiting {
		t.Errorf("gate rows sum to %v, the share's numerator is %v", sum, all.Waiting)
	}
	if share < 0.999999 || share > 1.000001 {
		t.Errorf("gate shares sum to %v", share)
	}
	// Filter keeps the visits, so a narrower window still sums.
	narrow := rep.Filter(now.Add(-Window), now)
	var nsum time.Duration
	for _, r := range narrow.WaitingByGate() {
		nsum += r.Waiting
	}
	var nall time.Duration
	for _, r := range narrow.Types {
		if r.Type == All {
			nall = r.Waiting
		}
	}
	if nsum != nall {
		t.Errorf("filtered: gate rows %v, numerator %v", nsum, nall)
	}
}
