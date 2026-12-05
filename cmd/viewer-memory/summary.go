package main

import (
	"fmt"
	"io"
)

// warmUpMin is left out of the "after warm-up" slope: caches fill and the
// stats aggregate builds in the first minutes.
const warmUpMin = 15

// Summary reads a run's samples.
type Summary struct {
	N                      int
	FirstMB, LastMB        float64
	MinMB, MaxMB           float64
	SlopeMBh, WarmSlopeMBh float64 // least squares; WarmSlope after warmUpMin
	WarmN                  int     // samples after warmUpMin
	FirstRSS, LastRSS      float64
}

// SwingMB is max - min: a sawtooth (a cache that keeps garbage until its
// rebuild) shows as a big swing over a small slope.
func (s Summary) SwingMB() float64 { return s.MaxMB - s.MinMB }

func summarize(samples []Sample) Summary {
	s := Summary{N: len(samples)}
	if len(samples) == 0 {
		return s
	}
	s.FirstMB, s.LastMB = samples[0].LiveMB, samples[len(samples)-1].LiveMB
	s.FirstRSS, s.LastRSS = samples[0].RSSMB, samples[len(samples)-1].RSSMB
	s.MinMB, s.MaxMB = s.FirstMB, s.FirstMB
	var warm []Sample
	for _, x := range samples {
		s.MinMB = min(s.MinMB, x.LiveMB)
		s.MaxMB = max(s.MaxMB, x.LiveMB)
		if x.TMin >= warmUpMin {
			warm = append(warm, x)
		}
	}
	s.SlopeMBh = slopePerHour(samples)
	s.WarmSlopeMBh, s.WarmN = slopePerHour(warm), len(warm)
	return s
}

// slopePerHour is the least-squares slope of live heap over time, in MB/h.
func slopePerHour(xs []Sample) float64 {
	if len(xs) < 2 {
		return 0
	}
	var sx, sy, sxx, sxy float64
	for _, x := range xs {
		sx += x.TMin
		sy += x.LiveMB
		sxx += x.TMin * x.TMin
		sxy += x.TMin * x.LiveMB
	}
	n := float64(len(xs))
	den := n*sxx - sx*sx
	if den == 0 {
		return 0
	}
	return (n*sxy - sx*sy) / den * 60
}

func (s Summary) print(w io.Writer) {
	if s.N == 0 {
		fmt.Fprintln(w, "summary: no samples")
		return
	}
	fmt.Fprintf(w, "summary: %d samples, live heap (post-GC) %.2f -> %.2f MB, min %.2f, max %.2f, swing %.2f MB\n",
		s.N, s.FirstMB, s.LastMB, s.MinMB, s.MaxMB, s.SwingMB())
	warm := fmt.Sprintf("%.2f MB/h after the first %d min", s.WarmSlopeMBh, warmUpMin)
	if s.WarmN < 2 {
		warm = fmt.Sprintf("no slope after the first %d min (run longer: warm-up fills the caches)", warmUpMin)
	}
	fmt.Fprintf(w, "         slope %.2f MB/h overall, %s; RSS %.0f -> %.0f MB\n", s.SlopeMBh, warm, s.FirstRSS, s.LastRSS)
	fmt.Fprintln(w, "         read the slope, not the endpoints: a swing far above slope × hours is a sawtooth (garbage kept until a rebuild); RSS climbing over a flat live heap is fragmentation, not live data")
}
