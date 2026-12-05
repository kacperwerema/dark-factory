package main

import (
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/autostart"
	"github.com/kacperwerema/dark-factory/internal/cpuload"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// stubSample makes each tick's CPU sample *s (nil: ps failed).
func stubSample(t *testing.T, s *cpuload.Sample) {
	t.Helper()
	orig := leadTickSample
	leadTickSample = func(ctx *Context) (cpuload.Sample, bool) {
		if s == nil {
			return cpuload.Sample{}, false
		}
		c := *s
		c.At = ctx.now()
		return c, true
	}
	t.Cleanup(func() { leadTickSample = orig })
}

// loadSample is orchard's solvers over dark-factory's go builds.
func loadSample(orchard float64) *cpuload.Sample {
	return &cpuload.Sample{Load1: 32, Load5: 32, Cores: 14, Total: orchard + 30 + 10, Projects: []cpuload.ProjectCPU{
		{Project: "orchard", CPU: orchard, Top: []cpuload.Source{{Name: "solver", N: 6, CPU: orchard - 10}, {Name: "node vitest", N: 1, CPU: 10}}},
		{Project: "dark-factory", CPU: 30, Top: []cpuload.Source{{Name: "go", N: 4, CPU: 30}}},
		{Project: cpuload.Other, CPU: 10, Top: []cpuload.Source{{Name: "WindowServer", N: 1, CPU: 10}}},
	}}
}

// handTickAt is one by-hand tick at now.
func handTickAt(t *testing.T, proj *tracker.Project, now time.Time) string {
	t.Helper()
	ctx, stdout, _ := newTestContext(proj, false)
	ctx.Now = func() time.Time { return now }
	if _, err := leadTickOnce(ctx, false); err != nil {
		t.Fatalf("tick: %v\n%s", err, stdout.String())
	}
	return stdout.String()
}

// AC3: a load hold's line names the top projects and their sources; the
// ticks write the sample and credit the held minutes to load.
func TestLeadTickLoadHoldNamesTopSources(t *testing.T) {
	proj, _, _ := tickProject(t)
	stubStart(t)
	mustQ(t, proj, "add", "high", "--quote", queueWords)
	setLoad(32)
	stubSample(t, loadSample(160))
	t0 := time.Date(2026, 11, 23, 9, 10, 0, 0, time.Local)
	out := handTickAt(t, proj, t0)
	assertContains(t, out, "hold: load 32.0/32.0 on 14 cores (max 14): orchard 80% (solver x6, node vitest), dark-factory 15% (go x4), other 5% (WindowServer)")
	handTickAt(t, proj, t0.Add(5*time.Minute))
	handTickAt(t, proj, t0.Add(8*time.Minute))

	day := t0.Format("2006-01-02")
	if got := cpuload.LoadLedger(cpuload.HeldPath(cpuload.HeldDir(), proj.Slug)).Minutes(day, day); got["load"] != 8 || len(got) != 1 {
		t.Errorf("held minutes = %v, want load 8", got)
	}
	samples := cpuload.Load(cpuload.Path(), time.Time{}, time.Time{})
	if len(samples) != 2 || samples[0].Projects[0].Project != "orchard" {
		t.Errorf("cpu.jsonl = %+v, want 2 samples 5 min apart", samples)
	}

	// Another hold kind isn't split.
	setLoad(2)
	autostart.ReadMemory = func() autostart.Memory { return autostart.Memory{Found: true, Used: 60, CanStart: true} }
	out = handTickAt(t, proj, t0.Add(10*time.Minute))
	assertContains(t, out, "hold: memory 60% ≥ 50%")
	if strings.Contains(out, "orchard 80%") {
		t.Errorf("a memory hold carries the CPU split:\n%s", out)
	}
	if got := cpuload.LoadLedger(cpuload.HeldPath(cpuload.HeldDir(), proj.Slug)).Minutes(day, day); got["memory"] != 2 {
		t.Errorf("held minutes = %v, want memory 2", got)
	}
}

// AC6: the split changes from tick to tick; the hold is said once, and
// under --watch the held-long line once, with the split and the command.
func TestLeadTickLoadSplitChangeIsNoNews(t *testing.T) {
	proj, _, _ := tickProject(t)
	stubStart(t)
	mustQ(t, proj, "add", "high", "--quote", queueWords)
	setLoad(32)
	t0 := time.Date(2026, 11, 23, 9, 10, 0, 0, time.Local)
	stubSample(t, loadSample(160))
	assertContains(t, handTickAt(t, proj, t0), "orchard 80%")
	stubSample(t, loadSample(400))
	if out := handTickAt(t, proj, t0.Add(5*time.Minute)); strings.Contains(out, "hold:") {
		t.Fatalf("a changed split said the load hold again:\n%s", out)
	}

	for i, m := range []int{10, 40, 75, 80, 85} {
		stubSample(t, loadSample(float64(100+50*i)))
		out, news := watchTickNews(t, proj, t0.Add(time.Duration(m)*time.Minute))
		switch m {
		case 75:
			assertContains(t, out, "hold: nothing started for 1h15m (since 09:10), now: load 32.0/32.0 on 14 cores (max 14): orchard ")
			assertContains(t, out, "(minutes per project and kind: issue-cli --project "+proj.Slug+" autostart holds)")
		default:
			if news != 0 || strings.Contains(out, "hold:") {
				t.Fatalf("tick at +%dm said the load hold (news %d):\n%s", m, news, out)
			}
		}
	}
}

// AC5: autostart holds prints each project's held minutes per kind and
// the CPU share while the load was over the cores.
func TestAutostartHoldsPrintsMinutesAndShare(t *testing.T) {
	proj := makeAutostartProject(t)
	now := time.Date(2026, 11, 23, 18, 0, 0, 0, time.Local)
	at := func(h, m int) time.Time { return time.Date(2026, 11, 23, h, m, 0, 0, time.Local) }
	dir := cpuload.HeldDir()
	for _, c := range []struct {
		proj, kind string
		from, to   time.Time
	}{
		{"dark-factory", "load", at(9, 0), at(9, 10)},
		{"dark-factory", "load", at(9, 10), at(9, 15)},
		{"dark-factory", "gap", at(9, 15), at(9, 18)},
		{"dark-factory", "nothing-ready", at(9, 18), at(9, 20)},
		{"orchard", "workers", at(9, 0), at(9, 5)},
		{"dark-factory", "load", at(9, 0).AddDate(0, 0, -9), at(9, 10).AddDate(0, 0, -9)}, // outside 7 days
	} {
		if err := cpuload.AddHeld(dir, c.proj, c.kind, c.from, c.to); err != nil {
			t.Fatal(err)
		}
	}
	for i, s := range []*cpuload.Sample{loadSample(160), loadSample(160), {Load1: 3, Load5: 3, Cores: 14, Total: 50, Projects: []cpuload.ProjectCPU{{Project: "dark-factory", CPU: 50}}}} {
		s.At = at(9, 5*i)
		if _, err := cpuload.Record(cpuload.Path(), *s); err != nil {
			t.Fatal(err)
		}
	}
	ctx, stdout, _ := newTestContext(proj, false)
	ctx.Now = func() time.Time { return now }
	if err := runAutostart(ctx, []string{"holds", "--days", "7"}); err != nil {
		t.Fatal(err)
	}
	out := stdout.String()
	for _, want := range []string{
		"Held minutes per project and kind, 2026-11-17 to 2026-11-23",
		"project          load   memory      gap     turn  workers    other",
		"dark-factory       15        -        3        -        -        2",
		"orchard             -        -        -        -        5        -",
		"CPU while the load was over the cores (2 samples, 5 min apart): orchard 80% (solver x6, node vitest), dark-factory 15% (go x4), other 5% (WindowServer)",
	} {
		assertContains(t, out, want)
	}

	ctx, stdout, _ = newTestContext(proj, true)
	ctx.Now = func() time.Time { return now }
	if err := runAutostart(ctx, []string{"holds", "--by-day"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, stdout.String(), `"load_samples": 2`)
	assertContains(t, stdout.String(), `"2026-11-23": {`)
}
