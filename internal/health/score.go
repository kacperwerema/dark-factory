package health

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/kacperwerema/dark-factory/internal/period"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The derived health score: after the families ran, Derive turns the
// snapshot's rows (and the snapshot from 30 days before) into one 0–100
// score. Each component maps one measured value linearly from Good (100) to
// Bad (0), clamped; components without data are left out and the weights
// renormalised. It rewards fast feedback and lean code: more tests is never
// a reward in itself, only their cost counts. See docs/workbench-files.md,
// "Scores".

// ScoreFamily is the group the score rows carry.
const ScoreFamily = "score"

// minCoverage is the share of the weight that must have data before a total
// is written.
const minCoverage = 0.5

// TrendDays is how far back the trend components compare.
const TrendDays = 30

// WindowDays is how many days of snapshots unit_cost_trend takes the median
// of, on each side: the last WindowDays, and WindowDays centred on
// TrendDays ago.
const WindowDays = 7

// halfWindow is half of WindowDays.
const halfWindow = WindowDays * 12 * time.Hour

// Component is one part of the derived score.
type Component struct {
	Name   string
	Help   string // what is measured, one line
	Good   float64
	Bad    float64
	Weight float64
	// Unit says how to show Good, Bad and the value: seconds, share,
	// change (a relative change, 0.1 = +10%) or delta (an absolute change).
	Unit string
	// Missing is why there is often no data, for the Health view.
	Missing string
	// Optional: without data the component is left out entirely (no weight
	// row, not in the coverage), so a project it doesn't apply to keeps its
	// score. The departments component is optional.
	Optional bool
	measure  func(in trendInput) (float64, bool)
}

// trendInput is what a component measures: the snapshot, the one 30 days
// before (nil when there is none) and the two windows unit_cost_trend
// compares (docs/workbench-files.md, "Scores").
type trendInput struct {
	cur, past *Snapshot
	// recent is the snapshots of the last WindowDays, cur included; base
	// those of the WindowDays around TrendDays ago.
	recent, base []*Snapshot
}

// DefaultComponents is the score with its defaults, in display order.
func DefaultComponents() []Component {
	return []Component{
		{Name: "unit_wait", Help: "Unit suite wall time, best of the last 5 CI runs", Good: 60, Bad: 240, Weight: 20, Unit: UnitSeconds,
			Missing: "no unit results from local CI (ci.run results:)", measure: unitWait},
		{Name: "unit_cost_trend", Help: "Mean time per unit test, median of runs under the core count: last 7 days vs 7 days around 30 days ago", Good: 0.10, Bad: 1.00, Weight: 10, Unit: "change",
			Missing: "needs unit results of runs under the core count from about 30 days ago (7 days around it)", measure: unitCostTrend},
		{Name: "e2e_wait", Help: "E2E suite wall time (CI run under 14 days old, else the estimate)", Good: 600, Bad: 2400, Weight: 10, Unit: UnitSeconds,
			Missing: "no e2e run in local CI (issue-cli ci run --tier slow) and no estimate", measure: e2eWait},
		{Name: "e2e_coverage", Help: "Done work (90 days) in systems with a playtest session", Good: 0.9, Bad: 0.5, Weight: 10, Unit: UnitShare,
			Missing: "no playtest sessions or no done issues with a system", measure: row("tests.e2e.coverage")},
		{Name: "flaky", Help: "ux-test steps that failed and passed on one build / steps run, 14 days", Good: 0, Bad: 0.05, Weight: 10, Unit: UnitShare,
			Missing: "no ux-test run in 14 days (make ux-test, or local CI's slow tier)", measure: row("tests.e2e.flaky_share", "window", "14d")},
		{Name: "big_files", Help: "Source lines in big files", Good: 0.05, Bad: 0.30, Weight: 15, Unit: UnitShare,
			Missing: "no shape family rows", measure: row("shape.big_lines.share")},
		{Name: "long_funcs", Help: "Functions over the long-function limit", Good: 0.02, Bad: 0.10, Weight: 10, Unit: UnitShare,
			Missing: "no functions parsed", measure: row("shape.long_funcs.share")},
		{Name: "test_balance", Help: "Change in test lines per code line over 30 days (only a fall counts)", Good: -0.02, Bad: -0.15, Weight: 10, Unit: "delta",
			Missing: "no codebase growth for 30 days", measure: testBalance},
		{Name: "hotspots", Help: "Share of 30-day churn in big files", Good: 0.10, Bad: 0.50, Weight: 5, Unit: UnitShare,
			Missing: "no churn in 30 days", measure: row("shape.churn.big_share", "window", "30d")},
		{Name: "lint", Help: "issue-cli health lint warnings: workflow.yaml problems and undated issues", Good: 0, Bad: 20, Weight: 10, Unit: UnitCount,
			Missing: "no lint family in the snapshot (taken before it existed)", measure: row("lint.warnings")},
		{Name: "departments", Help: "Departments on track: goals moving, outputs reviewed in time, jobs run when due", Good: 0.9, Bad: 0.5, Weight: 10, Unit: UnitShare,
			Missing: "no departments in projects.yaml, or no goals, outputs or jobs yet", Optional: true, measure: row("departments.on_track")},
	}
}

// Components is the score as configured: the defaults with health.score
// overrides applied.
func Components(cfg *tracker.HealthConfig) []Component {
	comps := DefaultComponents()
	if cfg == nil {
		return comps
	}
	for i, c := range comps {
		k, ok := cfg.Score[c.Name]
		if !ok {
			continue
		}
		if k.Good != nil {
			comps[i].Good = float64(*k.Good)
		}
		if k.Bad != nil {
			comps[i].Bad = float64(*k.Bad)
		}
		if k.Weight != nil {
			comps[i].Weight = *k.Weight
		}
	}
	return comps
}

// Sub maps v to 0–100 between Good and Bad.
func (c Component) Sub(v float64) float64 {
	if c.Bad == c.Good {
		return 0
	}
	f := (c.Bad - v) / (c.Bad - c.Good)
	return math.Round(math.Max(0, math.Min(1, f)) * 100)
}

// Derive computes the score rows for cur. past is the newest snapshot at or
// before 30 days earlier (nil when there is none); it is also the only
// snapshot of unit_cost_trend's baseline window, and cur the only one of its
// recent window (deriveInto reads the windows from disk).
func Derive(cur, past *Snapshot, comps []Component) []Metric {
	in := trendInput{cur: cur, past: past, recent: []*Snapshot{cur}}
	if past != nil {
		in.base = []*Snapshot{past}
	}
	return derive(in, comps)
}

func derive(in trendInput, comps []Component) []Metric {
	var out []Metric
	total, withData, sum := 0.0, 0.0, 0.0
	for _, c := range comps {
		if c.Weight <= 0 {
			continue
		}
		v, ok := c.measure(in)
		if !ok && c.Optional {
			continue
		}
		total += c.Weight
		l := map[string]string{"component": c.Name}
		out = append(out, Metric{Name: "score.component.weight", Labels: l, Value: c.Weight, Help: "Weight of each score component (configured)"})
		if !ok {
			continue
		}
		sub := c.Sub(v)
		withData += c.Weight
		sum += sub * c.Weight
		out = append(out,
			Metric{Name: "score.component", Labels: l, Value: sub, Help: "Sub-score of each component, 0–100"},
			Metric{Name: "score.component.value", Labels: l, Value: math.Round(v*10000) / 10000, Help: "The measured value behind each sub-score"})
	}
	if withData == 0 {
		return nil // nothing measured: no score, not a zero
	}
	cov := math.Round(withData/total*1000) / 1000
	out = append(out, Metric{Name: "score.coverage", Value: cov, Unit: UnitShare, Help: "Share of the score's weight that had data"})
	if cov >= minCoverage {
		out = append(out, Metric{Name: "score.derived", Value: math.Round(sum / withData), Help: "Derived health, 0–100"})
	}
	return out
}

// deriveInto adds the score rows to snap, from the snapshot 30 days before
// and, for unit_cost_trend, the snapshots of the last WindowDays (snap
// included) and of the WindowDays around 30 days ago.
func deriveInto(env Env, snap *Snapshot) {
	then := env.Now.AddDate(0, 0, -TrendDays)
	in := trendInput{
		cur:    snap,
		past:   Before(env.Root, then),
		recent: append(rangeBefore(env.Root, env.Now.AddDate(0, 0, -WindowDays), env.Now), snap),
		base:   Range(env.Root, then.Add(-halfWindow), then.Add(halfWindow)),
	}
	rows := derive(in, Components(env.Config))
	if len(rows) == 0 {
		return
	}
	rows = append(rows, trendWaits(env, snap, rows)...)
	for _, m := range rows {
		snap.Metrics = append(snap.Metrics, Row{ID: RowID(m.Name, m.Labels), Metric: m.Name, Labels: m.Labels, Value: m.Value, Name: m.Help, Group: ScoreFamily, Band: band(m.Unit)})
	}
	snap.Families[ScoreFamily] = FamilyResult{Metrics: len(rows), Hint: "components and opinion: /health"}
}

// WaitsMetric is the row a component without data writes when only time
// will give it some: its value is the calendar days left, its name (help)
// the sentence the Health views show instead of the component's Missing.
const WaitsMetric = "score.component.waits_days"

// unitTrendRow is the row unit_cost_trend compares against the past.
var unitTrendRow = map[string]string{"kind": "unit", "stat": "mean"}

// trendWaits says when unit_cost_trend will have data: when the oldest
// snapshot on disk (or this one) with unit results of a run under the core
// count enters the baseline window, TrendDays less half of WindowDays after
// it. Nothing when it has data already, when no snapshot has such results,
// or when that day has come (the gap is then elsewhere: Missing says it).
func trendWaits(env Env, snap *Snapshot, rows []Metric) []Metric {
	const comp = "unit_cost_trend"
	for _, m := range rows {
		if m.Name == "score.component.value" && m.Labels["component"] == comp {
			return nil
		}
	}
	oldest, ok := oldestUnloaded(env.Root)
	if !ok {
		if _, has := unloadedMean(snap); !has {
			return nil
		}
		oldest = env.Now
	}
	from := oldest.AddDate(0, 0, TrendDays).Add(-halfWindow)
	days := calendarDays(env.Now, from)
	if days <= 0 {
		return nil
	}
	why := fmt.Sprintf("needs unit results of runs under the core count from about %d days ago: the oldest snapshot with them is from %s, so it has data from %s (%d days)",
		TrendDays, period.DayKey(oldest.Local()), period.DayKey(from.Local()), days)
	return []Metric{{Name: WaitsMetric, Labels: map[string]string{"component": comp}, Value: float64(days), Unit: UnitCount, Help: why}}
}

// oldestUnloaded is the time of the oldest readable snapshot whose unit run
// has a mean and a load reading below its core count.
func oldestUnloaded(root string) (time.Time, bool) {
	for _, st := range list(root) {
		if s := readCached(st.path); s != nil {
			if _, ok := unloadedMean(s); ok {
				return st.at, true
			}
		}
	}
	return time.Time{}, false
}

// rangeBefore is Range(root, from, to) without the snapshots taken at to:
// deriveInto adds the one it is deriving itself.
func rangeBefore(root string, from, to time.Time) []*Snapshot {
	return Range(root, from, to.Add(-time.Nanosecond))
}

// unloadedMean is s's mean per unit test when its run's load was read and
// was below its core count. A snapshot without a load reading (taken before
// local CI recorded it, 2026-11-17) or under load has none.
func unloadedMean(s *Snapshot) (float64, bool) {
	if s == nil {
		return 0, false
	}
	k := map[string]string{"kind": "unit"}
	load, ok1 := s.Value("tests.load", k)
	cores, ok2 := s.Value("tests.cores", k)
	if !ok1 || !ok2 || cores <= 0 || load >= cores {
		return 0, false
	}
	v, ok := s.Value("tests.per_test_ms", unitTrendRow)
	return v, ok && v > 0
}

// medianUnloaded is the median of unloadedMean over snaps.
func medianUnloaded(snaps []*Snapshot) (float64, bool) {
	var vs []float64
	for _, s := range snaps {
		if v, ok := unloadedMean(s); ok {
			vs = append(vs, v)
		}
	}
	if len(vs) == 0 {
		return 0, false
	}
	sort.Float64s(vs)
	n := len(vs)
	if n%2 == 1 {
		return vs[n/2], true
	}
	return (vs[n/2-1] + vs[n/2]) / 2, true
}

// unitCostTrend is the change of the median mean per unit test over the
// recent window against the baseline window, both from runs under the core
// count only.
func unitCostTrend(in trendInput) (float64, bool) {
	now, ok1 := medianUnloaded(in.recent)
	then, ok2 := medianUnloaded(in.base)
	if !ok1 || !ok2 {
		return 0, false
	}
	return now/then - 1, true
}

// calendarDays is how many local calendar days to's date is after from's.
func calendarDays(from, to time.Time) int {
	a, b := period.DayStart(from.Local()), period.DayStart(to.Local())
	n := 0
	for a.Before(b) {
		a = a.AddDate(0, 0, 1)
		n++
	}
	return n
}

// MissingFor is why c has no data in s: the waits row's sentence when only
// time will give it data, else c.Missing.
func (s *Snapshot) MissingFor(c Component) string {
	id := RowID(WaitsMetric, map[string]string{"component": c.Name})
	for _, r := range s.Metrics {
		if r.ID == id && r.Name != "" {
			return r.Name
		}
	}
	return c.Missing
}

func band(unit string) *Band {
	if unit == "" {
		return nil
	}
	return &Band{Unit: unit}
}

// row reads one metric with the given label pairs.
func row(name string, kv ...string) func(in trendInput) (float64, bool) {
	labels := pairs(kv)
	return func(in trendInput) (float64, bool) {
		return in.cur.Value(name, labels)
	}
}

func pairs(kv []string) map[string]string {
	if len(kv) == 0 {
		return nil
	}
	m := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

// unitWait is the best unit wall of the recent CI runs
// (tests.wall_seconds_best); a snapshot taken before that row existed
// falls back to its one run's wall.
func unitWait(in trendInput) (float64, bool) {
	cur := in.cur
	if v, ok := cur.Value("tests.wall_seconds_best", map[string]string{"kind": "unit", "window": bestWindow}); ok {
		return v, true
	}
	return cur.Value("tests.wall_seconds", map[string]string{"kind": "unit"})
}

// e2eWait is the e2e wall from a CI run at most 14 days old, else the
// telemetry estimate.
func e2eWait(in trendInput) (float64, bool) {
	cur := in.cur
	k := map[string]string{"kind": "e2e"}
	if age, ok := cur.Value("tests.run_age_days", k); ok && age <= 14 {
		if v, ok := cur.Value("tests.wall_seconds", k); ok {
			return v, true
		}
	}
	return cur.Value("tests.e2e.estimated_seconds", nil)
}

// testBalance is the change in codebase.test_ratio over 30 days, from the
// past snapshot or, without one, from the 30-day growth rows. A rise counts
// as zero: only code outgrowing its tests is penalised.
func testBalance(in trendInput) (float64, bool) {
	cur, past := in.cur, in.past
	now, ok := cur.Value("codebase.test_ratio", nil)
	if !ok {
		return 0, false
	}
	then, ok := 0.0, false
	if past != nil {
		then, ok = past.Value("codebase.test_ratio", nil)
	}
	if !ok {
		w := func(kind string) map[string]string { return map[string]string{"kind": kind, "window": "30d"} }
		code, ok1 := cur.Value("codebase.lines", map[string]string{"kind": KindCode})
		test, ok2 := cur.Value("codebase.lines", map[string]string{"kind": KindTest})
		gc, ok3 := cur.Value("codebase.growth.lines", w(KindCode))
		gt, ok4 := cur.Value("codebase.growth.lines", w(KindTest))
		if !ok1 || !ok2 || !ok3 || !ok4 || code-gc <= 0 {
			return 0, false
		}
		then = (test - gt) / (code - gc)
	}
	return math.Min(0, now-then), true
}

// ScoreAt is the derived score of the newest snapshot at or before t, for the
// 7- and 30-day changes; ok is false without one.
func ScoreAt(root string, t time.Time) (float64, bool) {
	s := Before(root, t)
	if s == nil {
		return 0, false
	}
	return s.Value("score.derived", nil)
}
