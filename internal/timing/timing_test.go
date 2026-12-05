package timing

import (
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tmuxguard"
)

func TestMain(m *testing.M) { tmuxguard.Main(m) }

// timer is a stand-in clock: each call returns d, times factor for the
// first spiked calls (every call when spiked < 0).
func timer(d time.Duration, spiked int, factor time.Duration) func() time.Duration {
	n := 0
	return func() time.Duration {
		n++
		if spiked < 0 || n <= spiked {
			return d * factor
		}
		return d
	}
}

func steady(d time.Duration) func() time.Duration { return timer(d, 0, 1) }

// A burst on the operation's first samples (three in a row) fails nothing
// while later samples are back to normal; an operation slow in every
// sample still fails, and says so with its samples.
func TestRunRidesOutABurst(t *testing.T) {
	c := Check{Limit: 150 * time.Millisecond, Ratio: 3, Load: quiet}
	if r := c.Run(timer(200*time.Millisecond, 3, 5), steady(80*time.Millisecond)); r.Slow || r.Rounds != 4 {
		t.Errorf("a burst on the first three samples: %+v", r)
	}
	r := c.Run(timer(200*time.Millisecond, -1, 5), steady(80*time.Millisecond))
	if !r.Slow || r.Rounds != DefaultRounds || len(r.Samples) != DefaultRounds {
		t.Fatalf("slow in every sample: %+v", r)
	}
	if s := r.String(); !strings.Contains(s, "best 1s against best baseline 80ms (limit 240ms) over 8 rounds") || !strings.Contains(s, "3× the baseline") {
		t.Errorf("message = %s", s)
	}
}

// A burst on the baseline alone never passes a slow operation: the
// baseline's best is its own cost.
func TestRunBaselineBurstDoesNotHideASlowOperation(t *testing.T) {
	c := Check{Limit: 150 * time.Millisecond, Ratio: 3, Rounds: 4, Load: quiet}
	if r := c.Run(steady(time.Second), timer(80*time.Millisecond, 2, 10)); !r.Slow || r.BestBase != 80*time.Millisecond {
		t.Errorf("a baseline burst passed a slow operation: %+v", r)
	}
}

// The quiet-machine limit passes on its own and stops at the first round;
// with no baseline Limit alone holds.
func TestRunLimitAlone(t *testing.T) {
	calls := 0
	op := func() time.Duration { calls++; return 10 * time.Millisecond }
	if r := (Check{Limit: time.Second}).Run(op, nil); r.Slow || calls != 1 || r.BestBase != 0 {
		t.Errorf("under the limit: %+v after %d calls", r, calls)
	}
	r := (Check{Limit: time.Second, Rounds: 2, Load: quiet}).Run(steady(2*time.Second), nil)
	if !r.Slow || r.Rounds != 2 || strings.Contains(r.String(), "baseline") {
		t.Errorf("over the limit with no baseline: %+v %s", r, r)
	}
}

// Max caps the slow-machine limit: a timeout check whose baseline crawls
// still fails an operation that ran as long as the uncut one would.
func TestRunMaxCapsTheSlowLimit(t *testing.T) {
	c := Check{Limit: 3 * time.Second, Ratio: 3, Max: 4500 * time.Millisecond, Rounds: 2, Load: quiet}
	if r := c.Run(steady(5*time.Second), steady(10*time.Second)); !r.Slow || r.Allowed != 4500*time.Millisecond {
		t.Errorf("an uncut operation passed under a crawling baseline: %+v", r)
	}
	if r := c.Run(steady(4*time.Second), steady(2*time.Second)); r.Slow {
		t.Errorf("4s against a 2s baseline (limit 4.5s): %+v", r)
	}
}

func TestOfTimesTheCall(t *testing.T) {
	// one sample: a lower bound; load only adds time.
	if d := Of(func() { time.Sleep(20 * time.Millisecond) }); d < 20*time.Millisecond {
		t.Errorf("Of = %v", d)
	}
	ran := false
	if Timed(func() { ran = true })(); !ran {
		t.Error("Timed did not run the call")
	}
}

// quiet, saturated and overloaded are stand-in load readings for a
// 14-core machine: under the cores, above them, and above OverloadFactor×
// them (bd92098's red run).
func quiet() (float64, int, bool)      { return 4, 14, true }
func saturated() (float64, int, bool)  { return 50, 14, true }
func overloaded() (float64, int, bool) { return 114.3, 14, true }

// noSleep is a stand-in Sleep that only counts the wait.
func noSleep(waited *time.Duration) func(time.Duration) {
	return func(d time.Duration) { *waited += d }
}

// The samples 9dead35's red run took (at load 65.8 on 14 cores; read
// here at 50, under OverloadFactor× the cores): /status best
// 211.1 ms against /board 56.1 ms is 3.76× the baseline. On a saturated
// machine (load above the core count) Ratio doubles and it passes, saying
// so; on a quiet reading it still fails; a page 5× slower (11.9× in that
// run) fails on a saturated machine too.
func TestRunWidensTheRatioOnASaturatedMachine(t *testing.T) {
	c := Check{Limit: 150 * time.Millisecond, Ratio: 3, Load: saturated}
	r := c.Run(steady(211100*time.Microsecond), steady(56100*time.Microsecond))
	if r.Slow || !r.Saturated || r.Allowed != 336600*time.Microsecond {
		t.Errorf("3.76× on a saturated machine: %+v", r)
	}
	if s := r.String(); !strings.Contains(s, "load 50.0 on 14 cores") || !strings.Contains(s, "6×") {
		t.Errorf("a widened pass does not say so: %s", s)
	}
	c.Load = quiet
	if r := c.Run(steady(211100*time.Microsecond), steady(56100*time.Microsecond)); !r.Slow || r.Saturated {
		t.Errorf("3.76× on a quiet machine passed: %+v", r)
	}
	c.Load = saturated
	r = c.Run(steady(678300*time.Microsecond), steady(57100*time.Microsecond))
	if !r.Slow {
		t.Fatalf("a page 5× slower passed on a saturated machine: %+v", r)
	}
	if s := r.String(); !strings.Contains(s, "load 50.0 on 14 cores") || !strings.Contains(s, Marker) {
		t.Errorf("the failure does not name the load and the marker: %s", s)
	}
}

// Slack 1 keeps Ratio on a saturated machine: a baseline doing the
// operation's own work (cpuload's sample against the ps and lsof it
// starts) is slowed alike, and a sample made 3× slower (300 ms against
// 100 ms) has to fail at Ratio 1.5 there, as it does on a quiet one. A
// sample 1.1× its baseline passes, and the result names the ratio it was
// held to.
func TestRunSlackOneKeepsTheRatioWhenSaturated(t *testing.T) {
	c := Check{Limit: 50 * time.Millisecond, Ratio: 1.5, Slack: 1, Load: saturated}
	r := c.Run(steady(300*time.Millisecond), steady(100*time.Millisecond))
	if !r.Slow || !r.Saturated || r.Allowed != 150*time.Millisecond {
		t.Errorf("3× with Slack 1 on a saturated machine: %+v", r)
	}
	if s := r.String(); !strings.Contains(s, "ratio kept at 1.5×") {
		t.Errorf("the result does not name the ratio held: %s", s)
	}
	if r := c.Run(steady(110*time.Millisecond), steady(100*time.Millisecond)); r.Slow {
		t.Errorf("1.1× with Slack 1 failed: %+v", r)
	}
	c.Slack = 0
	if r := c.Run(steady(300*time.Millisecond), steady(100*time.Millisecond)); r.Slow || r.Allowed != 300*time.Millisecond {
		t.Errorf("Slack 0 did not double Ratio: %+v", r)
	}
}

// The load is read only once the operation misses Limit (a quiet pass
// runs no sysctl), and again before a failure when the first reading was
// under the cores; an unreadable load counts as quiet; Limit alone (no
// Ratio) is never widened.
func TestRunReadsTheLoadOnlyWhenSlow(t *testing.T) {
	reads := 0
	counting := func() (float64, int, bool) { reads++; return 1, 14, true }
	c := Check{Limit: time.Second, Ratio: 3, Load: counting}
	if r := c.Run(steady(10*time.Millisecond), steady(time.Millisecond)); r.Slow || reads != 0 {
		t.Errorf("a quiet pass read the load %d times: %+v", reads, r)
	}
	climbing := func() (float64, int, bool) { reads++; return float64(reads) * 10, 14, true }
	reads = 0
	c = Check{Limit: 150 * time.Millisecond, Ratio: 3, Load: climbing}
	if r := c.Run(steady(211100*time.Microsecond), steady(56100*time.Microsecond)); r.Slow || reads != 2 {
		t.Errorf("load that climbs past the cores during the run: %+v after %d reads", r, reads)
	}
	unread := func() (float64, int, bool) { return 0, 0, false }
	c.Load = unread
	if r := c.Run(steady(211100*time.Microsecond), steady(56100*time.Microsecond)); !r.Slow || r.Saturated {
		t.Errorf("an unreadable load widened the ratio: %+v", r)
	}
	c = Check{Limit: time.Second, Rounds: 2, Load: saturated}
	if r := c.Run(steady(2*time.Second), nil); !r.Slow || r.Allowed != time.Second {
		t.Errorf("Limit alone widened: %+v", r)
	}
}

// bd92098's red run: /systems best 678.5 ms against a 13.3 ms /issues.json
// baseline (limit 300 ms, ratio 3) at load 114.3 on 14 cores. Past
// OverloadFactor× the cores the check waits for the load to fall, measures
// again, and still overloaded is skipped, saying so; the same page at load
// 10 fails.
func TestRunSkipsAnOverloadedMachine(t *testing.T) {
	var waited time.Duration
	c := Check{Limit: 300 * time.Millisecond, Ratio: 3, Load: overloaded, Sleep: noSleep(&waited)}
	ops := 0
	op := func() time.Duration { ops++; return 678500 * time.Microsecond }
	r := c.Run(op, steady(13300*time.Microsecond))
	if r.Slow || !r.Skipped || !r.Remeasured || waited != SettleWait || ops != 2*DefaultRounds {
		t.Fatalf("a slow page at load 114.3 on 14 cores: %+v after waiting %v and %d ops", r, waited, ops)
	}
	if s := r.String(); !strings.HasPrefix(s, "skipped: saturated (load 114.3 on 14 cores)") {
		t.Errorf("message = %s", s)
	}
	skipped := false
	ft := &fakeT{TB: t, skip: func() { skipped = true }}
	r.SkipSaturated(ft)
	if !skipped {
		t.Error("SkipSaturated did not skip an overloaded check")
	}

	c.Load = func() (float64, int, bool) { return 10, 14, true }
	waited = 0
	r = c.Run(steady(678500*time.Microsecond), steady(13300*time.Microsecond))
	if !r.Slow || r.Skipped || r.Remeasured || waited != 0 {
		t.Fatalf("a slow page at load 10 on 14 cores: %+v (waited %v)", r, waited)
	}
	if s := r.String(); !strings.Contains(s, "load 10.0 on 14 cores") || !strings.Contains(s, Marker) {
		t.Errorf("message = %s", s)
	}
	skipped = false
	r.SkipSaturated(ft)
	// Under -race a slow result skips (make race is after races, not time).
	if skipped != RaceDetector {
		t.Errorf("SkipSaturated under the overload skipped=%v, want %v (race detector %v)", skipped, RaceDetector, RaceDetector)
	}
}

// Load that falls while the check waits ends the wait; a second
// measurement that is slow under OverloadFactor× the cores fails, and one
// that passes passes. Load that rises past it during the rounds counts,
// and a Limit-alone check is skipped on an overloaded machine too.
func TestRunRemeasuresWhenTheLoadFalls(t *testing.T) {
	reads := 0
	falling := func() (float64, int, bool) {
		reads++
		if reads <= 3 {
			return 114.3, 14, true
		}
		return 12, 14, true
	}
	var waited time.Duration
	c := Check{Limit: 300 * time.Millisecond, Ratio: 3, Rounds: 2, Load: falling, Sleep: noSleep(&waited)}
	r := c.Run(steady(678500*time.Microsecond), steady(13300*time.Microsecond))
	if !r.Slow || r.Skipped || !r.Remeasured || waited >= SettleWait || !strings.Contains(r.String(), "measured twice") {
		t.Errorf("load that fell to 12: %+v (waited %v)", r, waited)
	}

	reads, waited = 0, 0
	c.Load = falling
	r = c.Run(timer(10*time.Millisecond, 2, 68), steady(13300*time.Microsecond))
	if r.Slow || r.Skipped || !r.Remeasured {
		t.Errorf("a page fast once the load fell: %+v", r)
	}

	rising := func() (float64, int, bool) {
		reads++
		if reads <= 2 {
			return 10, 14, true
		}
		return 114.3, 14, true
	}
	reads, waited = 0, 0
	c.Load = rising
	if r := c.Run(steady(678500*time.Microsecond), steady(13300*time.Microsecond)); !r.Skipped {
		t.Errorf("load that rose past 4× the cores during the rounds: %+v", r)
	}

	waited = 0
	c = Check{Limit: time.Second, Rounds: 2, Load: overloaded, Sleep: noSleep(&waited)}
	if r := c.Run(steady(2*time.Second), nil); !r.Skipped || r.Slow {
		t.Errorf("Limit alone on an overloaded machine: %+v", r)
	}
}

// fakeT records a Skip instead of ending the test.
type fakeT struct {
	testing.TB
	skip func()
}

func (f *fakeT) Helper()          {}
func (f *fakeT) Skip(args ...any) { f.skip() }

// The shape v0.65.0's public CI had (ubuntu, run 44957743950): a warm
// /status of 36 ms against a /board of 60 ms. Made 5× slower it is 180 ms,
// inside 3× the baseline, so a fixed factor proved nothing there; Slowed's
// stand-in is reported slow on that machine and on a fast one, also when
// the first baseline lands in a burst or the baseline climbs during the check. On a saturated reading it may
// pass, and says so (the self-check skips then).
func TestSlowedIsReportedSlowWhereTheBaselineIsSlowToo(t *testing.T) {
	c := Check{Limit: 150 * time.Millisecond, Ratio: 3, Rounds: 8, Load: quiet}
	page, board := steady(36*time.Millisecond), steady(60*time.Millisecond)
	if r := c.Run(func() time.Duration { return 5 * page() }, board); r.Slow {
		t.Fatalf("the repro no longer holds: a 5× page passed before the fix too: %+v", r)
	}
	if r := c.Run(c.Slowed(5, page, board)); !r.Slow {
		t.Errorf("Slowed's stand-in passed on the CI shape: %s", r)
	}
	if r := c.Run(c.Slowed(5, steady(20*time.Millisecond), steady(5*time.Millisecond))); !r.Slow {
		t.Errorf("Slowed's stand-in passed on a fast machine: %s", r)
	}
	if r := c.Run(c.Slowed(5, page, timer(60*time.Millisecond, 1, 3))); !r.Slow {
		t.Errorf("Slowed's stand-in passed after a burst on the first baseline: %s", r)
	}
	n := 0
	climbing := func() time.Duration { n++; return time.Duration(n) * 40 * time.Millisecond }
	if r := c.Run(c.Slowed(5, page, climbing)); !r.Slow {
		t.Errorf("Slowed's stand-in passed against a climbing baseline: %s", r)
	}
	if op, base := (Check{Limit: 150 * time.Millisecond}).Slowed(5, page, nil); base != nil || op() < 300*time.Millisecond {
		t.Errorf("with no baseline the stand-in is not twice Limit")
	}
	c.Load = saturated
	if r := c.Run(c.Slowed(5, page, board)); r.Slow || !r.Saturated {
		t.Errorf("on a saturated reading the stand-in should pass, saying so: %+v", r)
	}
}

// A negative check (the old code must fail the limit) reads Missed, not
// Slow: at load 63 on 14 cores TestBuildStaleCurrentBuildBeatsTheWalk's old
// code was slow twice, Skipped with Slow false, and read as a pass. A
// passing operation is not Missed at any load.
func TestMissedCountsAnOverloadedSkipAsSlow(t *testing.T) {
	var waited time.Duration
	c := Check{Ratio: 0.8, Slack: 1, Load: overloaded, Sleep: noSleep(&waited)}
	r := c.Run(steady(203*time.Millisecond), steady(195*time.Millisecond))
	if !r.Skipped || r.Slow || !r.Missed() {
		t.Errorf("a slow operation skipped at load 114.3 on 14 cores: Missed() = %v, want true (%+v)", r.Missed(), r)
	}
	c.Load = func() (float64, int, bool) { return 10, 14, true }
	if r := c.Run(steady(203*time.Millisecond), steady(195*time.Millisecond)); !r.Missed() {
		t.Errorf("a slow operation at load 10: Missed() = false (%+v)", r)
	}
	for _, load := range []func() (float64, int, bool){overloaded, c.Load} {
		c.Load = load
		if r := c.Run(steady(100*time.Millisecond), steady(195*time.Millisecond)); r.Missed() {
			t.Errorf("a passing operation: Missed() = true (%+v)", r)
		}
	}
}
