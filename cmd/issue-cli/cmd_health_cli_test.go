package main

import (
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/health"
)

// TestHealthPrintsTheCLIStartupRow: plain issue-cli health shows the cli
// family's p50 and max on its line, beside the family's hint.
func TestHealthPrintsTheCLIStartupRow(t *testing.T) {
	row := func(stat string, v float64) health.Row {
		l := map[string]string{"cmd": "version", "stat": stat}
		return health.Row{ID: health.RowID(health.CLIStartupMetric, l), Metric: health.CLIStartupMetric, Labels: l, Value: v, Group: health.CLIFamily}
	}
	s := &health.Snapshot{
		Run:      health.RunInfo{Date: "2026-11-29T22:15", Trigger: health.TriggerManual},
		Families: map[string]health.FamilyResult{health.CLIFamily: {MS: 120, Metrics: 2, Hint: "start-up of issue-cli version"}},
		Metrics:  []health.Row{row("p50", 19.9), row("max", 22.3)},
	}
	var b strings.Builder
	printHealth(&b, s, "snap.json")
	want := "cli        ok, 2 metrics (120 ms) · version p50 19.9 ms (max 22.3 ms) · start-up of issue-cli version"
	if !strings.Contains(b.String(), want) {
		t.Errorf("health output lacks %q:\n%s", want, b.String())
	}
}
