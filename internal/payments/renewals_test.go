package payments

import (
	"testing"
	"time"
)

func TestDue(t *testing.T) {
	d := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		anchor string
		iv     Interval
		n      int
		want   string
	}{
		{"2026-01-31T10:00:00Z", IntervalMonth, 1, "2026-02-28T10:00:00Z"},
		{"2026-01-31T10:00:00Z", IntervalMonth, 2, "2026-03-31T10:00:00Z"},
		{"2026-01-31T10:00:00Z", IntervalMonth, 3, "2026-04-30T10:00:00Z"},
		{"2028-01-30T10:00:00Z", IntervalMonth, 1, "2028-02-29T10:00:00Z"},
		{"2026-11-15T23:30:00Z", IntervalMonth, 2, "2027-01-15T23:30:00Z"},
		{"2028-02-29T00:00:00Z", IntervalYear, 1, "2029-02-28T00:00:00Z"},
		{"2028-02-29T00:00:00Z", IntervalYear, 4, "2032-02-29T00:00:00Z"},
		{"2026-03-01T00:30:00+02:00", IntervalMonth, 1, "2026-03-28T22:30:00Z"},
	} {
		if got := Due(d(c.anchor), c.iv, c.n); !got.Equal(d(c.want)) {
			t.Errorf("Due(%s, %s, %d) = %s, want %s", c.anchor, c.iv, c.n, got, c.want)
		}
	}
}

// appOnly says renewals: app and has no MandateCharger.
type appOnly struct{ Provider }

func (appOnly) Name() string               { return "apponly" }
func (appOnly) Capabilities() Capabilities { return Capabilities{Renewals: RenewalsApp} }

func TestAppRenewalsNeedACharger(t *testing.T) {
	if _, err := NewRenewals(appOnly{}, nil, t.TempDir()); err == nil {
		t.Error("renewals: app without a MandateCharger was accepted")
	}
}
