package viewer

import (
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/chart"
	"github.com/kacperwerema/dark-factory/internal/timeline"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The Waiting on you gauge carries the share without the longest waits
// beside the share, and the Waiting by gate table's rows add up to the
// waiting the gauge shares.
func TestStatsWaitingGaugeAndGateTable(t *testing.T) {
	proj := fixItProject(t)
	now := time.Now()
	d := dashboardFor(t, &proj, "range=7d&group=type", nil, now)
	g := d.Gauges[0]
	if !strings.Contains(g.Context, "without the ") || !strings.Contains(g.Context, " longest waits") || !strings.Contains(string(g.SVG), " longest waits") {
		t.Errorf("waiting gauge context = %q", g.Context)
	}

	issues, _ := tracker.LoadIssues(proj.IssueDir)
	rep := timeline.Aggregate(t.Context(), &proj, nil, issues, now, 7*24*time.Hour)
	table := gateWaitTable(rep)
	if table.Empty != nil || len(table.Rows) == 0 {
		t.Fatalf("gate table = %+v", table)
	}
	var sum time.Duration
	for _, r := range rep.WaitingByGate() {
		sum += r.Waiting
	}
	var all timeline.TypeRow
	for _, r := range rep.Types {
		if r.Type == timeline.All {
			all = r
		}
	}
	if sum != all.Waiting || table.Rows[0][3].Text != chart.Format(chart.Share, rep.WaitingByGate()[0].Share) {
		t.Errorf("gate rows sum %v, gauge's waiting %v; first row %+v", sum, all.Waiting, table.Rows[0])
	}
	if empty := gateWaitTable(timeline.Report{}); empty.Empty == nil || len(empty.Rows) != 0 {
		t.Errorf("empty report table = %+v", empty)
	}
}
