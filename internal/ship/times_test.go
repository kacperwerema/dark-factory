package ship

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// fakeClock is a clock that moves only when a stand-in says so: no test
// here waits on real time.
type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }
func (c *fakeClock) add(sec int)    { c.now = c.now.Add(time.Duration(sec) * time.Second) }
func newClock() *fakeClock          { return &fakeClock{now: time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)} }
func (c *fakeClock) prepare(full, re int) func(string, string) (bool, string, error) {
	return func(_, command string) (bool, string, error) {
		if strings.Contains(command, "recheck") {
			c.add(re)
		} else {
			c.add(full)
		}
		return false, "", nil
	}
}

// AC1: the verdict ends with the seconds of the lock wait, the merges, each
// round's check and the check on the landed tree. The stand-in validate is
// timed by the fake clock: 100 s a full check, 40 s a re-check, 3 s on the
// index.lock, whose holder moves main.
func TestShipVerdictGivesSecondsPerPhase(t *testing.T) {
	f := newFixture(t)
	var out bytes.Buffer
	o := f.opts(&out)
	c := newClock()
	o.Now, o.Prepare = c.Now, c.prepare(100, 40)
	holdIndexLock(t, f, &o, func(lock string) {
		c.add(3)
		_ = os.Remove(lock)
		f.commit(f.main, "m.txt", "m\n", "feat: main moved")
	})
	res := Run(o)
	if !res.Landed || res.ExitCode() != ExitLanded {
		t.Fatalf("not landed: %s\n%s", res.Verdict(), out.String())
	}
	want := "ship: LANDED " + res.SHA[:7] + " [lock wait 3s, merge 0s, round 1 check 100s, round 2 re-check 40s, landed check 100s, total 243s]"
	if got := res.Verdict(); got != want {
		t.Errorf("verdict\n got %q\nwant %q", got, want)
	}
	tm := res.Times
	if tm == nil || !tm.Landed || tm.LockWaitSec != 3 || tm.TotalSec != 243 || !tm.At.Equal(newClock().now) ||
		len(tm.Rounds) != 2 || tm.Rounds[0] != (tracker.ShipRound{Check: "check", Sec: 100}) ||
		tm.Rounds[1] != (tracker.ShipRound{Check: "re-check", Sec: 40}) || tm.LandedCheckSec == nil || *tm.LandedCheckSec != 100 {
		t.Errorf("times %+v", tm)
	}
}

// A red check ends NOT LANDED with the seconds spent so far; a refusal
// before the merge timed nothing and has no bracket.
func TestShipVerdictTimesARedRunAndNotARefusal(t *testing.T) {
	f := newFixture(t)
	o := f.opts(&bytes.Buffer{})
	c := newClock()
	o.Now, o.Prepare = c.Now, c.prepare(70, 0)
	o.Check = []string{"echo 'validate: FAIL (test)'; exit 1"}
	res := Run(o)
	if got, want := res.Verdict(), "ship: NOT LANDED (check FAIL (test) at "+git(t, f.wt, "rev-parse", "--short=7", "HEAD")+") [lock wait 0s, merge 0s, round 1 check 70s, total 70s]"; got != want {
		t.Errorf("verdict\n got %q\nwant %q", got, want)
	}
	if res.Times == nil || res.Times.Landed {
		t.Errorf("times %+v", res.Times)
	}

	o = f.opts(&bytes.Buffer{})
	o.Check = nil
	res = Run(o)
	if res.Times != nil || strings.Contains(res.Verdict(), "[") {
		t.Errorf("a preflight refusal is timed: %q", res.Verdict())
	}
}

// A round whose PASS is remembered runs no check: it reads "skipped".
func TestShipVerdictNamesASkippedRound(t *testing.T) {
	f := newFixture(t)
	o := f.opts(&bytes.Buffer{})
	RecordPass(f.wt, git(t, f.wt, "rev-parse", "HEAD"))
	o.Now = newClock().Now
	res := Run(o)
	if !strings.HasSuffix(res.Verdict(), " [lock wait 0s, merge 0s, round 1 skipped 0s, total 0s]") {
		t.Errorf("verdict %q", res.Verdict())
	}
}
