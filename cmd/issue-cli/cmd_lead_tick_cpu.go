package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/autostart"
	"github.com/kacperwerema/dark-factory/internal/cpuload"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// Each tick samples whose processes use the CPU (internal/cpuload), keeps
// the sample in machine/cpu.jsonl and credits a held start's minutes to
// its kind in the project's ledger; a load hold's line names the top
// projects and their sources. On 2026-11-23 DF was held on load for about
// three hours and nothing said whose load it was
// (factory/the-tick-records-cpu-per-project-…).

// leadTickSample reads the CPU now; ok false when ps failed. A var so
// tests never read the machine.
var leadTickSample = func(ctx *Context) (cpuload.Sample, bool) {
	s, err := cpuload.Read(cpuOwners(ctx), tmuxPanes(), ctx.now())
	if err != nil {
		return cpuload.Sample{}, false
	}
	l := autostart.ReadLoad()
	s.Load1, s.Load5, s.Cores = l.Avg1, l.Avg5, l.Cores
	return s, true
}

// cpuOwners are the projects in projects.yaml with their folders and
// shared tmux session.
func cpuOwners(ctx *Context) []cpuload.Owner {
	var projects []*tracker.Project
	for i := range ctx.AllProjects {
		projects = append(projects, &ctx.AllProjects[i])
	}
	if len(projects) == 0 && ctx.Project != nil {
		projects = []*tracker.Project{ctx.Project}
	}
	var out []cpuload.Owner
	for _, p := range projects {
		o := cpuload.Owner{Project: p.Slug, Session: agentrun.SharedSession(p)}
		if root := projectRoot(p); root != "" {
			o.Roots = append(o.Roots, root)
		}
		out = append(out, o)
	}
	return out
}

// tmuxPanes lists the shared server's panes: pid, session and the
// session's folder.
func tmuxPanes() []cpuload.Pane {
	out, err := agentrun.ReadOutput("tmux", "list-panes", "-a", "-F", agentrun.Format("session_name", "pane_pid", "session_path"))
	if err != nil {
		return nil
	}
	var panes []cpuload.Pane
	for _, line := range strings.Split(string(out), "\n") {
		f := agentrun.SplitFields(line, 3)
		if len(f) < 2 {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(f[1]))
		if err != nil {
			continue
		}
		pn := cpuload.Pane{PID: pid, Session: f[0]}
		if len(f) > 2 {
			pn.Path = f[2]
		}
		panes = append(panes, pn)
	}
	return panes
}

// leadTickCPU samples, records the sample and, when the start was held and
// nothing started, credits the time since the previous tick to the hold's
// kind. A failure to write is a warning: the tick goes on. Each orphaned
// test process in the sample gets its line once, with the kill command
// for the owner: the tick never signals one itself.
func leadTickCPU(ctx *Context, t *leadTicker, kind autostart.HoldKind) {
	if s, ok := leadTickSample(ctx); ok {
		t.cpu = &s
		for _, o := range s.Orphans {
			t.say("orphan:"+strconv.Itoa(o.PID), o.Line())
		}
		if _, err := cpuload.Record(cpuload.Path(), s); err != nil {
			fmt.Fprintf(ctx.Stderr, "warning: recording the CPU sample: %v\n", err)
		}
	}
	if kind == autostart.HoldNone {
		return
	}
	if err := cpuload.AddHeld(cpuload.HeldDir(), ctx.Project.Slug, string(kind), t.prev.Since, t.now); err != nil {
		fmt.Fprintf(ctx.Stderr, "warning: recording held minutes: %v\n", err)
	}
}

// loadSplit is reason with the sample's split when the load holds: "load
// 79.4/82.8 on 14 cores (max 14): orchard 61% (solver x6), …".
func loadSplit(t *leadTicker, kind autostart.HoldKind, reason string) string {
	if kind != autostart.HoldLoad || t.cpu == nil || reason == "" {
		return reason
	}
	if sp := cpuload.Split(*t.cpu); sp != "" {
		return reason + ": " + sp
	}
	return reason
}
