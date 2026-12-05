package timeline

import (
	"sort"
	"time"
)

// BandWait is one status visit of a split issue that held waiting: the
// status, the status it left to (Exit, "" for the issue's last band) and its
// waiting. IssueStat keeps one per band with waiting, so the waiting share
// can be taken apart by gate and by its longest visits.
type BandWait struct {
	Slug         string
	Status, Exit string
	Waiting      time.Duration
}

// Gate is "status → exit", "status → (end)" for a last band.
func (b BandWait) Gate() string {
	exit := b.Exit
	if exit == "" {
		exit = "(end)"
	}
	return b.Status + " → " + exit
}

// GateWaitRow is the waiting at one gate (a band's status and the status it
// left to) across the report's split issues.
type GateWaitRow struct {
	From, To string
	// Bands is how many visits held waiting at the gate.
	Bands   int
	Waiting time.Duration
	// Share is the gate's part of all waiting.
	Share float64
	// P50, P90 are over the gate's visits with waiting.
	P50, P90 time.Duration
}

// Gate is "from → to", "from → (end)" for a last band.
func (g GateWaitRow) Gate() string { return BandWait{Status: g.From, Exit: g.To}.Gate() }

// LongestWaits is how many of the longest visits WaitingWithout leaves out
// on the Stats page and in stats --waiting: 3 of them were 42.7% of all
// waiting in report o-20261129-20a1.
const LongestWaits = 3

// waitTotals are the split issues' waiting and their whole split time
// (working + waiting + idle), the numerator and denominator of
// TypeRow.WaitingShare for the All row.
func (r Report) waitTotals() (waiting, all time.Duration) {
	for _, s := range r.Issues {
		if !s.Known {
			continue
		}
		all += s.Working
		for _, st := range s.Statuses {
			waiting += st.Waiting
			all += st.Waiting + st.Idle
		}
	}
	return waiting, all
}

// bandWaits are every split issue's visits with waiting, longest first
// (ties by slug, then gate, so the order is stable).
func (r Report) bandWaits() []BandWait {
	var out []BandWait
	for _, s := range r.Issues {
		if !s.Known {
			continue
		}
		for _, b := range s.Bands {
			if b.Waiting > 0 {
				b.Slug = s.Slug
				out = append(out, b)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Waiting != b.Waiting {
			return a.Waiting > b.Waiting
		}
		if a.Slug != b.Slug {
			return a.Slug < b.Slug
		}
		return a.Gate() < b.Gate()
	})
	return out
}

// WaitingShare is the share of the split issues' time spent waiting: the
// All type row's TypeRow.WaitingShare.
func (r Report) WaitingShare() float64 {
	w, all := r.waitTotals()
	if all <= 0 {
		return 0
	}
	return float64(w) / float64(all)
}

// WaitingWithout is the waiting share with the n longest visits' waiting
// taken out of both sides, (W - top) / (T - top), and those visits, longest
// first. With no more than n visits holding waiting the share is 0 when
// nothing else is left.
func (r Report) WaitingWithout(n int) (float64, []BandWait) {
	w, all := r.waitTotals()
	bands := r.bandWaits()
	if n > len(bands) {
		n = len(bands)
	}
	dropped := bands[:n]
	for _, b := range dropped {
		w -= b.Waiting
		all -= b.Waiting
	}
	if all <= 0 || w <= 0 {
		return 0, dropped
	}
	return float64(w) / float64(all), dropped
}

// WaitingByGate sums the split issues' waiting by gate, the most waiting
// first. The rows' Waiting adds up to the share's numerator.
func (r Report) WaitingByGate() []GateWaitRow {
	total, _ := r.waitTotals()
	type key struct{ from, to string }
	rows := map[key]*GateWaitRow{}
	each := map[key][]float64{}
	var keys []key
	for _, b := range r.bandWaits() {
		k := key{b.Status, b.Exit}
		row := rows[k]
		if row == nil {
			row = &GateWaitRow{From: b.Status, To: b.Exit}
			rows[k] = row
			keys = append(keys, k)
		}
		row.Bands++
		row.Waiting += b.Waiting
		each[k] = append(each[k], float64(b.Waiting))
	}
	out := make([]GateWaitRow, 0, len(keys))
	for _, k := range keys {
		row := rows[k]
		if total > 0 {
			row.Share = float64(row.Waiting) / float64(total)
		}
		p := pct(each[k])
		row.P50, row.P90 = p.P50, p.P90
		out = append(out, *row)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Waiting != out[j].Waiting {
			return out[i].Waiting > out[j].Waiting
		}
		return out[i].Gate() < out[j].Gate()
	})
	return out
}
