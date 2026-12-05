package health

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// snapOf builds a snapshot from "metric{k=v}" ids, the way take writes them.
func snapOf(rows map[string]float64) *Snapshot {
	s := &Snapshot{}
	for id, v := range rows {
		name, rest, hasLabels := strings.Cut(id, "{")
		var labels map[string]string
		if hasLabels {
			labels = map[string]string{}
			for _, kv := range strings.Split(strings.TrimSuffix(rest, "}"), ",") {
				k, val, _ := strings.Cut(kv, "=")
				labels[k] = val
			}
		}
		s.Metrics = append(s.Metrics, Row{ID: RowID(name, labels), Metric: name, Labels: labels, Value: v})
	}
	return s
}

func scoreRows(ms []Metric) map[string]float64 {
	out := map[string]float64{}
	for _, m := range ms {
		out[RowID(m.Name, m.Labels)] = m.Value
	}
	return out
}

func TestComponentSub(t *testing.T) {
	low := Component{Good: 60, Bad: 240}   // lower is better
	high := Component{Good: 0.9, Bad: 0.5} // higher is better
	for _, c := range []struct {
		comp Component
		v    float64
		want float64
	}{
		{low, 30, 100}, {low, 60, 100}, {low, 150, 50}, {low, 240, 0}, {low, 999, 0},
		{high, 1, 100}, {high, 0.79, 73}, {high, 0.5, 0}, {high, 0.1, 0},
		{Component{Good: 1, Bad: 1}, 1, 0},
	} {
		if got := c.comp.Sub(c.v); got != c.want {
			t.Errorf("Sub(%v) with good %v bad %v = %v, want %v", c.v, c.comp.Good, c.comp.Bad, got, c.want)
		}
	}
}

// issue-viewer on 23 Oct 2026, the numbers in the design: 86 from 6 of 9
// components (70% of the weight).
func TestDeriveIssueViewer(t *testing.T) {
	cur := snapOf(map[string]float64{
		"tests.wall_seconds{kind=unit}":               30.3,
		"tests.e2e.coverage":                          1,
		"shape.big_lines.share":                       0.182,
		"shape.long_funcs.share":                      0.032,
		"shape.churn.big_share{window=30d}":           0.121,
		"codebase.test_ratio":                         0.52,
		"codebase.lines{kind=code}":                   65091,
		"codebase.lines{kind=test}":                   33829,
		"codebase.growth.lines{kind=code,window=30d}": 38021,
		"codebase.growth.lines{kind=test,window=30d}": 20471,
		"tests.per_test_ms{kind=unit,stat=mean}":      55,
	})
	got := scoreRows(Derive(cur, nil, DefaultComponents()))
	want := map[string]float64{
		"score.component{component=unit_wait}":    100,
		"score.component{component=e2e_coverage}": 100,
		"score.component{component=big_files}":    47,
		"score.component{component=long_funcs}":   85,
		"score.component{component=test_balance}": 100,
		"score.component{component=hotspots}":     95,
		"score.coverage":                          0.636, // 70 of 110: the lint component has no row here
		"score.derived":                           86,
		"score.component.weight{component=flaky}": 10,
	}
	for id, v := range want {
		if got[id] != v {
			t.Errorf("%s = %v, want %v", id, got[id], v)
		}
	}
	for _, missing := range []string{"unit_cost_trend", "e2e_wait", "flaky"} {
		if _, ok := got["score.component{component="+missing+"}"]; ok {
			t.Errorf("%s has no data and must have no sub-score", missing)
		}
	}
}

func TestDeriveTrendsAndConfig(t *testing.T) {
	past := snapOf(map[string]float64{"tests.per_test_ms{kind=unit,stat=mean}": 10, "codebase.test_ratio": 0.5,
		"tests.load{kind=unit}": 3, "tests.cores{kind=unit}": 14})
	cur := snapOf(map[string]float64{
		"tests.per_test_ms{kind=unit,stat=mean}": 15, // +50%: (1.0-0.5)/(0.9) → 56
		"tests.load{kind=unit}":                  9,
		"tests.cores{kind=unit}":                 14,
		"codebase.test_ratio":                    0.4,  // -0.10: (−0.15+0.10)/(−0.13) → 38
		"tests.wall_seconds{kind=e2e}":           1500, // (2400-1500)/1800 → 50
		"tests.run_age_days{kind=e2e}":           3,
	})
	got := scoreRows(Derive(cur, past, DefaultComponents()))
	for id, v := range map[string]float64{
		"score.component{component=unit_cost_trend}":       56,
		"score.component.value{component=unit_cost_trend}": 0.5,
		"score.component{component=test_balance}":          38,
		"score.component{component=e2e_wait}":              50,
	} {
		if got[id] != v {
			t.Errorf("%s = %v, want %v", id, got[id], v)
		}
	}
	if _, ok := got["score.derived"]; ok {
		t.Error("30% of the weight is under the 50% floor: no total")
	}

	stale := snapOf(map[string]float64{"tests.wall_seconds{kind=e2e}": 100, "tests.run_age_days{kind=e2e}": 20, "tests.e2e.estimated_seconds": 2400})
	if got := scoreRows(Derive(stale, nil, DefaultComponents())); got["score.component{component=e2e_wait}"] != 0 {
		t.Errorf("a CI run over 14 days old must give way to the estimate: %v", got)
	}

	w0, w50 := 0.0, 50.0
	good := tracker.ScoreBound(0.5)
	cfg := &tracker.HealthConfig{Score: map[string]tracker.ScoreKnob{
		"unit_cost_trend": {Weight: &w0},
		"test_balance":    {Weight: &w50, Good: &good},
	}}
	got = scoreRows(Derive(cur, past, Components(cfg)))
	if _, ok := got["score.component.weight{component=unit_cost_trend}"]; ok {
		t.Error("weight 0 must turn the component off")
	}
	if got["score.component.weight{component=test_balance}"] != 50 {
		t.Errorf("weight override: %v", got)
	}
}

func TestDeriveNothingMeasured(t *testing.T) {
	if got := Derive(&Snapshot{}, nil, DefaultComponents()); got != nil {
		t.Errorf("no data must write no score rows: %v", got)
	}
}

// unit_cost_trend waits until a run under the core count enters the
// baseline window (7 days centred on 30 days ago), so a project whose unit
// results start today waits 26.5 days. The Health views say when, from the
// oldest snapshot on disk with such results, instead of only Missing.
func TestUnitCostTrendSaysWhenItWillHaveData(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 11, 16, 0, 42, 0, 0, time.Local)
	unit := "tests.per_test_ms{kind=unit,stat=mean}"
	quiet := func(v float64) map[string]float64 {
		return map[string]float64{unit: v, "tests.load{kind=unit}": 4, "tests.cores{kind=unit}": 14}
	}
	old := snapOf(map[string]float64{"shape.big_lines.share": 0.1}) // before CI wrote unit results
	if _, err := Write(root, old, now.AddDate(0, 0, -20)); err != nil {
		t.Fatal(err)
	}
	// Unit results without a load reading, or under load, don't count.
	if _, err := Write(root, snapOf(map[string]float64{unit: 11}), time.Date(2026, 10, 30, 9, 0, 0, 0, time.Local)); err != nil {
		t.Fatal(err)
	}
	loaded := quiet(11)
	loaded["tests.load{kind=unit}"] = 30
	if _, err := Write(root, snapOf(loaded), time.Date(2026, 11, 1, 9, 0, 0, 0, time.Local)); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(root, snapOf(quiet(12)), time.Date(2026, 11, 2, 9, 0, 0, 0, time.Local)); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(root, snapOf(quiet(13)), now.AddDate(0, 0, -3)); err != nil {
		t.Fatal(err)
	}

	cur := snapOf(map[string]float64{unit: 14, "tests.wall_seconds{kind=unit}": 90})
	cur.Families = map[string]FamilyResult{}
	deriveInto(Env{Root: root, Now: now}, cur)

	comp := DefaultComponents()[1]
	if comp.Name != "unit_cost_trend" {
		t.Fatalf("component 1 is %s", comp.Name)
	}
	if v, ok := cur.Value(WaitsMetric, map[string]string{"component": comp.Name}); !ok || v != 12 {
		t.Errorf("%s = %v, %v; want 12 days (2 Nov 09:00 + 26.5 days = 28 Nov)", WaitsMetric, v, ok)
	}
	got := cur.MissingFor(comp)
	if !strings.Contains(got, "oldest snapshot with them is from 2026-11-02") || !strings.Contains(got, "has data from 2026-11-28 (12 days)") {
		t.Errorf("MissingFor = %q, want the oldest quiet unit snapshot's date and the day data comes", got)
	}
	if other := cur.MissingFor(DefaultComponents()[2]); other != DefaultComponents()[2].Missing {
		t.Errorf("e2e_wait's reason changed to %q", other)
	}

	// No snapshot has quiet unit results, this one neither: nothing to promise.
	empty := t.TempDir()
	bare := snapOf(map[string]float64{"tests.wall_seconds{kind=unit}": 90, unit: 14})
	bare.Families = map[string]FamilyResult{}
	deriveInto(Env{Root: empty, Now: now}, bare)
	if got := bare.MissingFor(comp); got != comp.Missing {
		t.Errorf("without quiet unit results anywhere MissingFor = %q, want the plain %q", got, comp.Missing)
	}

	// The first quiet unit results are this snapshot's: data on the 26th day.
	rows := quiet(14)
	rows["tests.wall_seconds{kind=unit}"] = 90
	fresh := snapOf(rows)
	fresh.Families = map[string]FamilyResult{}
	deriveInto(Env{Root: empty, Now: now}, fresh)
	if v, _ := fresh.Value(WaitsMetric, map[string]string{"component": comp.Name}); v != 26 {
		t.Errorf("first quiet unit results today: waits %v days, want 26 (16 Nov + 26.5 days = 12 Dec)", v)
	}
}

// unit_cost_trend compares like with like: the median mean of the runs
// under the core count over the last 7 days against the median over the 7
// days around 30 days ago. Runs under load, runs without a load reading and
// snapshots outside both windows are left out, so one loaded run or one odd
// baseline snapshot no longer moves the score.
func TestUnitCostTrendComparesMediansOfQuietRuns(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)
	unit := "tests.per_test_ms{kind=unit,stat=mean}"
	write := func(daysAgo float64, mean, load float64, withLoad bool) {
		t.Helper()
		rows := map[string]float64{unit: mean}
		if withLoad {
			rows["tests.load{kind=unit}"], rows["tests.cores{kind=unit}"] = load, 14
		}
		if _, err := Write(root, snapOf(rows), now.Add(-time.Duration(daysAgo*24*float64(time.Hour)))); err != nil {
			t.Fatal(err)
		}
	}
	// Baseline window, 26.5–33.5 days ago: quiet 100, 110, 120 (median 110).
	write(27, 100, 5, true)
	write(30, 120, 8, true)
	write(33, 110, 13, true)
	write(31, 50, 0, false)  // no load reading: left out
	write(29, 500, 20, true) // under load: left out
	write(28, 300, 14, true) // load at the core count: not below it, left out
	write(36, 10, 2, true)   // before the window
	write(20, 10, 2, true)   // between the windows
	// Recent window: quiet 150 and 170 plus the snapshot being taken (160).
	write(6, 150, 3, true)
	write(1, 170, 6, true)
	write(2, 900, 40, true) // under load: left out
	cur := snapOf(map[string]float64{unit: 160, "tests.load{kind=unit}": 7, "tests.cores{kind=unit}": 14})
	cur.Families = map[string]FamilyResult{}
	deriveInto(Env{Root: root, Now: now}, cur)

	v, ok := cur.Value("score.component.value", map[string]string{"component": "unit_cost_trend"})
	if want := 160.0/110 - 1; !ok || v != math.Round(want*10000)/10000 {
		t.Errorf("unit_cost_trend value = %v, %v; want median 160 vs median 110 = %.4f", v, ok, want)
	}
	if _, ok := cur.Value(WaitsMetric, map[string]string{"component": "unit_cost_trend"}); ok {
		t.Error("a component with data must not write a waits row")
	}

	// The snapshot being taken under load: the recent median is of the
	// stored quiet runs only (150, 170 → 160).
	busy := snapOf(map[string]float64{unit: 999, "tests.load{kind=unit}": 30, "tests.cores{kind=unit}": 14})
	busy.Families = map[string]FamilyResult{}
	deriveInto(Env{Root: root, Now: now}, busy)
	if v, _ := busy.Value("score.component.value", map[string]string{"component": "unit_cost_trend"}); v != math.Round((160.0/110-1)*10000)/10000 {
		t.Errorf("under load, unit_cost_trend value = %v, want the stored quiet runs' median against 110", v)
	}
}
