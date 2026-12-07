package clilog

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/telemetry"
)

func TestTransitionsByStatusSplitsP50ByDestination(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	zero, one := 0, 1
	rec := func(age time.Duration, exit *int, dur int64, args ...string) Record {
		r := Record{TS: now.Add(-age).Format(time.RFC3339), Args: args, Exit: exit}
		if dur >= 0 {
			r.DurMS = &dur
		}
		return r
	}
	tr := func(to string) []string { return []string{"--project", "alpha", "transition", "--to", to} }
	for _, r := range []Record{
		rec(time.Hour, &zero, 900, tr("testing")...),
		rec(time.Hour, &zero, 1100, tr("testing")...),
		rec(time.Hour, &one, 300, tr("Testing")...), // case folds; refused
		rec(time.Hour, &zero, 4000, "--project", "alpha", "transition", "a/b", "--to=shipping", "--check", "S1"),
		rec(time.Hour, &zero, 200, "transition", "--to", "in progress"),                   // no --project: kept
		rec(time.Hour, &zero, 5000, tr("done")[2:]...),                                    // same, no --project
		rec(time.Hour, &zero, 9000, "--project", "fixture", "transition", "--to", "done"), // a test run's fixture
		rec(30*24*time.Hour, &zero, 9000, tr("done")...),                                  // before since
		rec(time.Hour, &zero, -1, tr("done")...),                                          // no duration (pre-v0.54)
		rec(time.Hour, nil, 9000, tr("done")...),                                          // no exit
		rec(time.Hour, &zero, 9000, "--project", "alpha", "transition", "a/b"),            // no --to
		rec(time.Hour, &zero, 9000, "--project", "alpha", "show", "--to", "done"),         // not a transition
	} {
		if err := Append(path, r); err != nil {
			t.Fatal(err)
		}
	}
	got := TransitionsByStatus(path, "alpha", now.Add(-7*24*time.Hour))
	want := []telemetry.TransitionStat{
		{To: "testing", Calls: 3, Refused: 1, P50MS: 900, MaxMS: 1100},
		{To: "done", Calls: 1, P50MS: 5000, MaxMS: 5000},
		{To: "in progress", Calls: 1, P50MS: 200, MaxMS: 200},
		{To: "shipping", Calls: 1, P50MS: 4000, MaxMS: 4000},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
	if none := TransitionsByStatus(filepath.Join(t.TempDir(), FileName), "alpha", time.Time{}); none == nil || len(none) != 0 {
		t.Errorf("a missing clilog gives %#v, want an empty list", none)
	}
}
