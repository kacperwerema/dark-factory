package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/clilog"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

var waitingNow = time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local)

// waitingProject is a sandbox project with one done bugfix that waited 5 h
// at testing → shipping for an approval (and its last 18 min at shipping), its agent's calls logged.
func waitingProject(t *testing.T, withIssue bool) *tracker.Project {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "issues", "Factory")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	proj := &tracker.Project{Slug: "proj", Name: "Proj", IssueDir: filepath.Join(root, "issues"), WorkDir: root}
	if !withIssue {
		mustWrite(t, filepath.Join(dir, "plain.md"), "---\ntitle: \"Plain\"\nstatus: \"backlog\"\ncreated: \"2026-11-15\"\n---\n\nNothing done.\n")
		return proj
	}
	path := filepath.Join(dir, "fix-thing.md")
	mustWrite(t, path, "---\ntitle: \"Fix thing\"\nstatus: \"done\"\ntype: \"bugfix\"\ncreated: \"2026-11-18\"\n---\n\nBody.\n")
	t0 := waitingNow.Add(-10 * time.Hour)
	approved := t0.Add(6 * time.Hour)
	store := tracker.StatsStore{
		Dispatches: []tracker.Dispatch{{At: t0}},
		Transitions: []tracker.TransitionStat{
			{From: "in progress", To: "testing", TS: t0.Add(30 * time.Minute)},
			{From: "testing", To: "shipping", TS: approved.Add(time.Minute), ApprovedAt: &approved},
			{From: "shipping", To: "done", TS: approved.Add(20 * time.Minute)},
		},
	}
	if err := tracker.SaveStats(path, store); err != nil {
		t.Fatal(err)
	}
	slug := "factory/fix-thing"
	exit, dur := 0, int64(1000)
	for _, r := range []clilog.Record{
		{TS: t0.Add(time.Minute).Format(time.RFC3339), Args: []string{"start", slug}},
		{TS: t0.Add(29 * time.Minute).Format(time.RFC3339), Args: []string{"transition", slug, "--to", "testing"}},
		{TS: t0.Add(time.Hour).Format(time.RFC3339), Args: []string{"comment", slug}},
		{TS: approved.Add(time.Minute).Format(time.RFC3339), Args: []string{"transition", slug, "--to", "shipping"}},
		{TS: approved.Add(19 * time.Minute).Format(time.RFC3339), Args: []string{"transition", slug, "--to", "done"}},
	} {
		r.Exit, r.DurMS = &exit, &dur
		if err := clilog.Append(clilog.AgentPath(root, tracker.AgentSessionName(slug)), r); err != nil {
			t.Fatal(err)
		}
	}
	return proj
}

// stats --waiting prints the share, the share without the longest waits
// (each named) and the by-gate table; --json gives the same numbers; an
// empty window says what a wait is; plain stats names the command.
func TestStatsWaitingCLI(t *testing.T) {
	proj := waitingProject(t, true)
	ctx, out, _ := newTestContext(proj, false)
	ctx.Now = func() time.Time { return waitingNow }
	if err := runStats(ctx, []string{"--waiting"}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"== Waiting: issues done in the last 30 days ==", "Waiting share: ", "Without the 2 longest waits: 0%", "testing → shipping  factory/fix-thing", "GATE", "The rows add up to the share's waiting."} {
		if !strings.Contains(got, want) {
			t.Errorf("stats --waiting lacks %q:\n%s", want, got)
		}
	}

	ctx, out, _ = newTestContext(proj, true)
	ctx.Now = func() time.Time { return waitingNow }
	if err := runStats(ctx, []string{"--waiting", "--days", "7"}); err != nil {
		t.Fatal(err)
	}
	var rep struct {
		Days    int     `json:"days"`
		Share   float64 `json:"share"`
		Without float64 `json:"without_longest"`
		Waiting float64 `json:"waiting_seconds"`
		Longest []struct {
			Issue, Gate string
			Seconds     float64
		} `json:"longest"`
		ByGate []struct {
			From, To string
			Seconds  float64
		} `json:"by_gate"`
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("json: %v\n%s", err, out.String())
	}
	sum := 0.0
	for _, g := range rep.ByGate {
		sum += g.Seconds
	}
	if rep.Days != 7 || rep.Share <= 0 || rep.Without != 0 || len(rep.Longest) != 2 || rep.Longest[0].Gate != "testing → shipping" || len(rep.ByGate) != 2 || sum != rep.Waiting {
		t.Errorf("--json = %+v", rep)
	}

	empty := waitingProject(t, false)
	ctx, out, _ = newTestContext(empty, false)
	ctx.Now = func() time.Time { return waitingNow }
	if err := runStats(ctx, []string{"--waiting"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "No issue done in the window waited") {
		t.Errorf("empty window:\n%s", out.String())
	}
	ctx, out, _ = newTestContext(empty, true)
	ctx.Now = func() time.Time { return waitingNow }
	if err := runStats(ctx, []string{"--waiting"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"by_gate": []`) {
		t.Errorf("empty --json:\n%s", out.String())
	}
	ctx, _, _ = newTestContext(empty, false)
	if err := runStats(ctx, []string{"--waiting", "--days", "0"}); err == nil || !strings.Contains(err.Error(), "--days must be 1 or more") {
		t.Errorf("--days 0: %v", err)
	}
	ctx, out, _ = newTestContext(empty, false)
	if err := runStats(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "issue-cli --project proj stats --waiting") && !strings.Contains(out.String(), "issue-cli stats --waiting") {
		t.Errorf("plain stats names no --waiting:\n%s", out.String())
	}
}
