package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/cpuload"
)

// autostart holds: every project's held minutes per hold kind over the
// last days (the ledger each lead tick writes), and whose processes made
// the CPU while the load was over the cores (machine/cpu.jsonl). The data
// a fair load hold is chosen from (factory/the-tick-records-cpu-per-project-…).

// holdsReport is autostart holds' --json.
type holdsReport struct {
	Since string `json:"since"`
	Until string `json:"until"`
	// Minutes is held minutes by project, then kind.
	Minutes map[string]map[string]float64 `json:"minutes"`
	// Days is the same per day (--by-day), by project, day, kind.
	Days map[string]map[string]map[string]float64 `json:"days,omitempty"`
	// LoadSamples is how many cpu.jsonl samples had the load over the
	// cores; LoadShare their mean CPU per project.
	LoadSamples int                  `json:"load_samples"`
	LoadShare   []cpuload.ProjectCPU `json:"load_share,omitempty"`
	LoadTotal   float64              `json:"load_total,omitempty"`
}

func runAutostartHolds(ctx *Context, args []string) error {
	fs := newFlagSet("autostart holds", ctx)
	days := fs.Int("days", 7, "how many days back, today included")
	byDay := fs.Bool("by-day", false, "a line per project and day")
	if err := parseFlags(ctx, fs, args); err != nil {
		return err
	}
	if *days < 1 {
		return &usageError{msg: "autostart holds [--days 7] [--by-day] [--json]: --days is at least 1"}
	}
	now := ctx.now().Local()
	rep := holdsFor(cpuload.HeldDir(), cpuload.Path(), now, *days, *byDay)
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, rep)
	}
	printHolds(ctx, rep)
	return nil
}

// holdsFor reads the ledgers in dir and the samples at cpuPath over the
// days up to now.
func holdsFor(dir, cpuPath string, now time.Time, days int, byDay bool) holdsReport {
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, -(days - 1))
	rep := holdsReport{Since: start.Format("2006-01-02"), Until: now.Format("2006-01-02"), Minutes: map[string]map[string]float64{}}
	ls := cpuload.Ledgers(dir)
	for _, p := range cpuload.SortedProjects(ls) {
		if m := ls[p].Minutes(rep.Since, rep.Until); len(m) > 0 {
			rep.Minutes[p] = m
		}
		if !byDay {
			continue
		}
		for day, kinds := range ls[p].Days {
			if day < rep.Since || day > rep.Until {
				continue
			}
			if rep.Days == nil {
				rep.Days = map[string]map[string]map[string]float64{}
			}
			if rep.Days[p] == nil {
				rep.Days[p] = map[string]map[string]float64{}
			}
			rep.Days[p][day] = kinds
		}
	}
	var over []cpuload.Sample
	for _, s := range cpuload.Load(cpuPath, start, now) {
		if s.Over(0) {
			over = append(over, s)
		}
	}
	rep.LoadSamples = len(over)
	if len(over) > 0 {
		m := cpuload.Mean(over)
		rep.LoadShare, rep.LoadTotal = m.Projects, m.Total
	}
	return rep
}

func printHolds(ctx *Context, rep holdsReport) {
	w := ctx.Stdout
	fmt.Fprintf(w, "Held minutes per project and kind, %s to %s (each lead tick's held start, at most %d min a tick):\n", rep.Since, rep.Until, int(cpuload.CreditCap.Minutes()))
	if len(rep.Minutes) == 0 {
		fmt.Fprintln(w, "  none recorded: each project's lead tick writes it (issue-cli lead tick --watch)")
	} else {
		var projects []string
		for p := range rep.Minutes {
			projects = append(projects, p)
		}
		sort.Strings(projects)
		width := len("project")
		for _, p := range projects {
			width = max(width, len(p))
		}
		cols := append(append([]string{}, cpuload.Kinds...), "other")
		fmt.Fprintf(w, "  %-*s", width, "project")
		for _, c := range cols {
			fmt.Fprintf(w, " %8s", c)
		}
		fmt.Fprintln(w)
		row := func(label string, kinds map[string]float64) {
			fmt.Fprintf(w, "  %-*s", width, label)
			for _, v := range holdColumns(kinds) {
				fmt.Fprintf(w, " %8s", fmtMinutes(v))
			}
			fmt.Fprintln(w)
		}
		for _, p := range projects {
			row(p, rep.Minutes[p])
			var days []string
			for d := range rep.Days[p] {
				days = append(days, d)
			}
			sort.Strings(days)
			for _, d := range days {
				row("  "+d, rep.Days[p][d])
			}
		}
		fmt.Fprintln(w, "  (other: nothing ready, auto-start off or paused, and the rest)")
	}
	if rep.LoadSamples == 0 {
		fmt.Fprintln(w, "CPU while the load was over the cores: no sample (cpu.jsonl gets one each 5 min of lead ticks)")
		return
	}
	s := cpuload.Sample{Total: rep.LoadTotal, Projects: rep.LoadShare}
	fmt.Fprintf(w, "CPU while the load was over the cores (%d samples, 5 min apart): %s\n", rep.LoadSamples, cpuload.Split(s))
}

// holdColumns is kinds in cpuload.Kinds' order, then the rest summed.
func holdColumns(kinds map[string]float64) []float64 {
	out := make([]float64, len(cpuload.Kinds)+1)
	named := map[string]int{}
	for i, k := range cpuload.Kinds {
		named[k] = i
	}
	for k, v := range kinds {
		if i, ok := named[k]; ok {
			out[i] += v
		} else {
			out[len(out)-1] += v
		}
	}
	return out
}

// fmtMinutes is whole minutes, "-" for none.
func fmtMinutes(v float64) string {
	if v <= 0 {
		return "-"
	}
	return strings.TrimSpace(fmt.Sprintf("%.0f", math.Round(v)))
}
