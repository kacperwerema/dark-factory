package main

import (
	"context"
	"fmt"
	"text/tabwriter"
	"time"

	"github.com/kacperwerema/dark-factory/internal/chart"
	"github.com/kacperwerema/dark-factory/internal/period"
	"github.com/kacperwerema/dark-factory/internal/timeline"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// statsWaitBand is one of the longest visits as --waiting --json gives it.
type statsWaitBand struct {
	Issue   string  `json:"issue"`
	Gate    string  `json:"gate"`
	Seconds float64 `json:"seconds"`
}

// statsGateRow is a timeline.GateWaitRow as --waiting --json gives it.
type statsGateRow struct {
	From    string  `json:"from"`
	To      string  `json:"to"`
	Bands   int     `json:"bands"`
	Seconds float64 `json:"seconds"`
	Share   float64 `json:"share"`
	P50     float64 `json:"p50_seconds"`
	P90     float64 `json:"p90_seconds"`
}

// printStatsWaiting prints the waiting share of the issues done in the last
// days, the share without its longest visits (a few visits can hold most of
// it) and the waiting by gate.
func printStatsWaiting(ctx *Context, proj *tracker.Project, issues []*tracker.Issue, days int) error {
	if days < 1 {
		return &usageError{msg: "stats --waiting: --days must be 1 or more"}
	}
	now := ctx.now()
	rep := timeline.Aggregate(context.Background(), proj, nil, issues, now, now.Sub(period.DaysBack(now, days)))
	share := rep.WaitingShare()
	without, dropped := rep.WaitingWithout(timeline.LongestWaits)
	gates := rep.WaitingByGate()
	waiting := totalWaiting(gates)
	if ctx.JSONOutput {
		out := map[string]any{"days": days, "share": share, "without_longest": without, "longest": []statsWaitBand{}, "waiting_seconds": waiting.Seconds(), "by_gate": []statsGateRow{}}
		var bands []statsWaitBand
		for _, b := range dropped {
			bands = append(bands, statsWaitBand{Issue: b.Slug, Gate: b.Gate(), Seconds: b.Waiting.Seconds()})
		}
		if bands != nil {
			out["longest"] = bands
		}
		var rows []statsGateRow
		for _, g := range gates {
			rows = append(rows, statsGateRow{From: g.From, To: g.To, Bands: g.Bands, Seconds: g.Waiting.Seconds(), Share: g.Share, P50: g.P50.Seconds(), P90: g.P90.Seconds()})
		}
		if rows != nil {
			out["by_gate"] = rows
		}
		return writeJSON(ctx.Stdout, out)
	}
	fmt.Fprintf(ctx.Stdout, "== Waiting: issues done in the last %d days ==\n\n", days)
	if len(gates) == 0 {
		fmt.Fprintln(ctx.Stdout, "No issue done in the window waited: a wait is a gap of 15 min or more in a status whose exit needs an approval, or the time to a consumed approval (docs/Workflow/overview.md).")
		return nil
	}
	fmt.Fprintf(ctx.Stdout, "Waiting share: %s of issue time (%s waiting)\n", chart.Format(chart.Share, share), chart.Duration(waiting))
	fmt.Fprintf(ctx.Stdout, "Without the %d longest waits: %s\n", len(dropped), chart.Format(chart.Share, without))
	for _, b := range dropped {
		fmt.Fprintf(ctx.Stdout, "  %s  %s  %s\n", chart.Duration(b.Waiting), b.Gate(), b.Slug)
	}
	fmt.Fprintln(ctx.Stdout, "\nBy gate (the status waited in → the status it left to):")
	tw := tabwriter.NewWriter(ctx.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "GATE\tVISITS\tWAITING\tSHARE\tp50 / p90")
	for _, g := range gates {
		fmt.Fprintf(tw, "%s\t%d\t%s\t%s\t%s / %s\n", g.Gate(), g.Bands, chart.Duration(g.Waiting), chart.Format(chart.Share, g.Share), chart.Duration(g.P50), chart.Duration(g.P90))
	}
	tw.Flush()
	fmt.Fprintln(ctx.Stdout, "\nVisits: status visits that held waiting; p50 / p90 over those visits. The rows add up to the share's waiting.")
	return nil
}

// totalWaiting sums the gate rows: the share's numerator.
func totalWaiting(rows []timeline.GateWaitRow) time.Duration {
	var d time.Duration
	for _, r := range rows {
		d += r.Waiting
	}
	return d
}
