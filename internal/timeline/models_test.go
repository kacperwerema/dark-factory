package timeline

import (
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

func TestModelRowsCompareTypesByModel(t *testing.T) {
	done := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	rep := Report{Issues: []IssueStat{
		{Slug: "a", Type: "docs", Model: "claude-sonnet-5-5", DoneAt: done, Cycle: time.Hour, RedRounds: 2, Backward: 1},
		{Slug: "b", Type: "docs", Model: "claude-sonnet-5-5", DoneAt: done, Cycle: time.Hour},
		{Slug: "c", Type: "docs", Model: tracker.ModelUnnamed, DoneAt: done, Cycle: time.Hour, RedRounds: 1},
		{Slug: "d", Type: "feature", Model: tracker.ModelUnnamed, DoneAt: done, Cycle: 30 * 24 * time.Hour},
		{Slug: "e", Type: "feature", DoneAt: done}, // never dispatched: no row
	}}
	rep.summarize(nil)
	rep = rep.WithTokens(map[string]int64{"a": 100, "b": 300, "d": 5000}, done.AddDate(0, 0, -7))
	row := func(typ, model string) ModelRow {
		for _, m := range rep.Models {
			if m.Type == typ && m.Model == model {
				return m
			}
		}
		t.Fatalf("no row %s/%s in %+v", typ, model, rep.Models)
		return ModelRow{}
	}
	s := row("docs", "claude-sonnet-5-5")
	if s.N != 2 || s.Reopened != 1 || s.ReopenRate() != 0.5 || s.RedRounds != 2 || s.TokensKnown != 2 || s.Tokens != 100 { // nearest-rank p50
		t.Errorf("docs on sonnet = %+v", s)
	}
	if d := row("docs", tracker.ModelUnnamed); d.N != 1 || d.TokensKnown != 0 {
		t.Errorf("docs on default = %+v (no transcript: unknown, never 0)", d)
	}
	// d started 30 days before it was done, before the transcripts' window.
	if f := row("feature", tracker.ModelUnnamed); f.N != 1 || f.TokensKnown != 0 {
		t.Errorf("feature = %+v: work older than the window must stay unknown", f)
	}
	if a := row(All, "claude-sonnet-5-5"); a.N != 2 {
		t.Errorf("all on sonnet = %+v", a)
	}
	if !rep.HasModels() {
		t.Error("HasModels is false with a sonnet row")
	}
	if rep.Models[0].Type != All {
		t.Errorf("all rows come first: %+v", rep.Models)
	}
}

func TestWorkerModelAndRedRounds(t *testing.T) {
	w := tracker.AgentSessionName("x")
	cases := []struct {
		ds   []tracker.Dispatch
		want string
	}{
		{nil, ""},
		{[]tracker.Dispatch{{Session: w}}, tracker.ModelUnnamed},
		{[]tracker.Dispatch{{Session: w, Model: "m1"}, {Session: "postmortem-x", Model: "m2"}, {Session: w, Model: "m1"}}, "m1"},
		{[]tracker.Dispatch{{Session: w, Model: "m1"}, {Session: w}}, tracker.ModelMixed},
	}
	for i, c := range cases {
		if got := tracker.WorkerModel(tracker.StatsStore{Dispatches: c.ds}, "x"); got != c.want {
			t.Errorf("case %d: %q, want %q", i, got, c.want)
		}
	}
	rounds := []tracker.RoundResult{
		{Check: "gate:a", Red: true, Head: "h1"},
		{Check: "gate:a", Red: true, Head: "h1"}, // a retry: same round
		{Check: "gate:a", Red: true, Head: "h2"},
		{Check: "gate:b", Red: true},
		{Check: "gate:a", Red: false, Head: "h3"},
	}
	if got := tracker.RedRoundCount(rounds); got != 3 {
		t.Errorf("RedRoundCount = %d, want 3", got)
	}
}

// An issue routing: stages: ran counts once in each stage model's row,
// with the red rounds and tokens of the time that model ran.
func TestModelRowsByStage(t *testing.T) {
	done := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	start := done.Add(-10 * time.Hour)
	build := done.Add(-6 * time.Hour)
	plan := tracker.StagePart{Model: "claude-opus-5-5", Stage: tracker.StagePlan, RedRounds: 1, Spans: []tracker.TimeSpan{{To: build}}}
	bld := tracker.StagePart{Model: "claude-sonnet-5-5", Stage: tracker.StageBuild, RedRounds: 3, Spans: []tracker.TimeSpan{{From: build}}}
	rep := Report{Issues: []IssueStat{
		{Slug: "a", Type: "feature", Model: tracker.ModelMixed, DoneAt: done, Cycle: 10 * time.Hour, RedRounds: 4,
			Parts: []StageStat{{StagePart: plan}, {StagePart: bld}}},
		{Slug: "b", Type: "feature", Model: "claude-opus-5-5", DoneAt: done, Cycle: time.Hour, RedRounds: 2},
	}}
	rep.summarize(nil)
	since := done.AddDate(0, 0, -7)
	rep = rep.WithTokens(map[string]int64{"a": 1100, "b": 50}, since)
	rep = rep.WithTokenPoints(map[string][]tracker.TokenPoint{"a": {{At: start, Tokens: 100}, {At: build.Add(time.Hour), Tokens: 1000}}}, since)
	row := func(model, stage string) ModelRow {
		for _, m := range rep.Models {
			if m.Type == "feature" && m.Model == model && m.Stage == stage {
				return m
			}
		}
		t.Fatalf("no row %s/%s in %+v", model, stage, rep.Models)
		return ModelRow{}
	}
	if p := row("claude-opus-5-5", tracker.StagePlan); p.N != 1 || p.RedRounds != 1 || p.TokensKnown != 1 || p.Tokens != 100 {
		t.Errorf("plan row %+v", p)
	}
	if b := row("claude-sonnet-5-5", tracker.StageBuild); b.N != 1 || b.RedRounds != 3 || b.TokensKnown != 1 || b.Tokens != 1000 {
		t.Errorf("build row %+v", b)
	}
	// The one-model issue keeps its own row, apart from the stage rows.
	if o := row("claude-opus-5-5", ""); o.N != 1 || o.RedRounds != 2 || o.Tokens != 50 {
		t.Errorf("one-model row %+v", o)
	}
	for _, m := range rep.Models {
		if m.Model == tracker.ModelMixed {
			t.Errorf("a staged issue folded into mixed: %+v", m)
		}
	}
}
