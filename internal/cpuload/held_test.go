package cpuload

import (
	"testing"
	"time"
)

// AC2: ticks on a fake clock credit the time since the previous tick, at
// most CreditCap, to the kind that held, per project and day.
func TestHeldMinutesPerProjectAndKind(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 11, 23, 9, 0, 0, 0, time.Local)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	type tick struct {
		project, kind string
		prev, now     int // minutes after t0; prev -1 is a first tick
	}
	for _, tk := range []tick{
		{"dark-factory", "load", -1, 0}, // first tick: nothing to credit
		{"dark-factory", "load", 0, 5},
		{"dark-factory", "load", 5, 10},
		{"dark-factory", "gap", 10, 13},
		{"dark-factory", "load", 13, 400},       // asleep: at most 10 min
		{"dark-factory", "mem-guard", 400, 405}, // counts as memory
		{"dark-factory", "memory", 405, 409},
		{"dark-factory", "", 409, 414}, // started: no hold
		{"orchard", "turn", 0, 5},
		{"orchard", "workers", 5, 10},
		{"orchard", "nothing-ready", 10, 15},
	} {
		prev := time.Time{}
		if tk.prev >= 0 {
			prev = at(tk.prev)
		}
		if err := AddHeld(dir, tk.project, tk.kind, prev, at(tk.now)); err != nil {
			t.Fatal(err)
		}
	}
	ls := Ledgers(dir)
	day := t0.Format("2006-01-02")
	want := map[string]map[string]float64{
		"dark-factory": {"load": 20, "gap": 3, "memory": 9},
		"orchard":      {"turn": 5, "workers": 5, "nothing-ready": 5},
	}
	for proj, kinds := range want {
		got := ls[proj].Minutes(day, day)
		if len(got) != len(kinds) {
			t.Errorf("%s = %v, want %v", proj, got, kinds)
		}
		for k, m := range kinds {
			if got[k] != m {
				t.Errorf("%s %s = %v min, want %v", proj, k, got[k], m)
			}
		}
	}
	if got := ls["dark-factory"].Minutes("2026-11-24", "2026-11-30"); len(got) != 0 {
		t.Errorf("minutes outside the window: %v", got)
	}
}

func TestLedgerDropsOldDays(t *testing.T) {
	l := Ledger{}
	old := time.Date(2026, 8, 1, 12, 0, 0, 0, time.Local)
	l.Add("load", 5*time.Minute, old)
	l.Add("load", 5*time.Minute, old.AddDate(0, 0, HeldKeep+1))
	if len(l.Days) != 1 {
		t.Errorf("days = %v, want only the newest", l.Days)
	}
	if Credit(old, old.Add(-time.Minute)) != 0 {
		t.Error("a clock that went back credited time")
	}
}
