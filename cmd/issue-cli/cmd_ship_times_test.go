package main

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/trace"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// shipTimes is the bracket ship's verdict ends with after a one-round
// landing.
var shipTimes = regexp.MustCompile(`^\[lock wait \d+s, merge \d+s, round 1 check \d+s, total \d+s\]$`)

// AC1, AC2: the stand-in validate's landing ends with the seconds per phase,
// the stats sidecar records the run, and the trace's span holding the ship
// carries the same fields in its .traces/<slug>.jsonl line.
func TestShipRecordsItsSecondsInTheTrace(t *testing.T) {
	proj, issuePath, _, tree := shipFixture(t)
	old := traceProjectsDir
	traceProjectsDir = t.TempDir()
	t.Cleanup(func() { traceProjectsDir = old })
	ctx, stdout, stderr := newTestContext(proj, false)
	if err := runShip(ctx, []string{"--check", "echo 'validate: PASS'"}); err != nil {
		t.Fatalf("ship: %v\n%s%s", err, stdout, stderr)
	}
	head := gitLine(t, tree, "rev-parse", "HEAD")
	last := lastLine(stdout.String())
	if !shipTimes.MatchString(strings.TrimPrefix(last, "ship: LANDED "+head[:7]+" ")) {
		t.Fatalf("last line %q", last)
	}
	store, err := tracker.LoadStats(issuePath)
	if err != nil || len(store.Ships) != 1 {
		t.Fatalf("sidecar ships %+v (%v)", store.Ships, err)
	}
	want := store.Ships[0]
	if !want.Landed || len(want.Rounds) != 1 || want.Rounds[0].Check != tracker.ShipCheck || want.LandedCheckSec != nil {
		t.Errorf("recorded run %+v", want)
	}
	if want.Line() != last[strings.Index(last, "["):] {
		t.Errorf("recorded %s, verdict says %s", want.Line(), last)
	}

	ctx, _, stderr = newTestContext(proj, false)
	if err := runTrace(ctx, []string{"cli/sample", "--write"}); err != nil {
		t.Fatalf("trace: %v\n%s", err, stderr)
	}
	path := trace.Path(proj.IssueDir, "cli/sample")
	spans, err := trace.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	var got []tracker.ShipRun
	for _, s := range spans {
		got = append(got, s.Ships...)
	}
	if len(got) != 1 || got[0].Line() != want.Line() || !got[0].At.Equal(want.At) || got[0].Landed != want.Landed {
		t.Errorf("trace ships %+v, want %+v", got, want)
	}
	raw, _ := os.ReadFile(path)
	for _, field := range []string{`"ships":[`, `"lock_wait_sec":`, `"merge_sec":`, `"rounds":[{"check":"check","sec":`, `"total_sec":`} {
		if !strings.Contains(string(raw), field) {
			t.Errorf("trace file lacks %s:\n%s", field, raw)
		}
	}
}
