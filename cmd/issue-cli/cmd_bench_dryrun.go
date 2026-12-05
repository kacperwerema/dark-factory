package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/bench"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// benchDryWorkflow is one workflow file a dry run read and its
// session: fresh statuses.
type benchDryWorkflow struct {
	Workflow string              `json:"workflow"`
	Type     string              `json:"type,omitempty"`
	Statuses []bench.FreshStatus `json:"statuses"`
}

// benchRunDryRun is bench run --dry-run: it reads the workflow files the
// run's tasks would walk (each --workflow, else each task's project or
// department file) and says, per session: fresh status, whether the
// harness restarts a worker there. It builds nothing, waits on nothing and
// starts no worker, so it needs no --quote; a status the harness cannot
// restart at is an error naming it.
func benchRunDryRun(ctx *Context, name string, flags []string) error {
	b, err := loadBenchmark(name)
	if err != nil {
		return err
	}
	_, byBox, err := parseWorkflowFlags(flags)
	if err != nil {
		return err
	}
	files, err := benchDryFiles(ctx, b, byBox)
	if err != nil {
		return err
	}
	var out []benchDryWorkflow
	var bad []string
	for _, f := range files {
		wf, err := tracker.LoadWorkflow(f.path)
		if err != nil {
			return err
		}
		for _, typ := range bench.PlanTypes(wf, f.types) {
			plan := bench.FreshPlanFor(wf, typ)
			out = append(out, benchDryWorkflow{Workflow: f.path, Type: typ, Statuses: plan})
			where := f.path
			if typ != "" {
				where += ", type " + typ
			}
			for _, s := range bench.Unrestartable(plan) {
				bad = append(bad, fmt.Sprintf("%q (%s)", s, where))
			}
		}
	}
	if ctx.JSONOutput {
		if err := writeJSON(ctx.Stdout, out); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(ctx.Stdout, "bench run %s --dry-run: no worker started, no tokens spent\n", b.Name)
		for _, w := range out {
			if w.Type != "" {
				fmt.Fprintf(ctx.Stdout, "\nworkflow %s (type %s)\n", w.Workflow, w.Type)
			} else {
				fmt.Fprintf(ctx.Stdout, "\nworkflow %s\n", w.Workflow)
			}
			if len(w.Statuses) == 0 {
				fmt.Fprintln(ctx.Stdout, "  no session: fresh status: one worker per task")
			}
			for _, s := range w.Statuses {
				verdict := "restarts"
				if !s.Restarts {
					verdict = "cannot restart"
				}
				fmt.Fprintf(ctx.Stdout, "  %s (session: fresh): %s: %s\n", s.Status, verdict, s.Why)
			}
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("bench run --dry-run: the harness cannot restart a worker at %s: a fresh variant there would be scored as one continued session or a stop; move session: fresh to a status the worker enters by itself before the last one", strings.Join(bad, ", "))
	}
	return nil
}

// benchDryFile is one workflow file a run of b would use and the types
// of the tasks that walk it (Task.Type, as bench add recorded it).
type benchDryFile struct {
	path  string
	types []string
}

// benchDryFiles is the workflow files a run of b would use: the --workflow
// files, or each task's project (or department) file, without repeats,
// each with its tasks' types: a type's overlay can gate or skip a fresh
// status the base workflow leaves open.
func benchDryFiles(ctx *Context, b *bench.Benchmark, byBox map[string]string) ([]benchDryFile, error) {
	var files []benchDryFile
	add := func(f, typ string, task bool) {
		if f == "" {
			return
		}
		i := slices.IndexFunc(files, func(d benchDryFile) bool { return d.path == f })
		if i < 0 {
			files = append(files, benchDryFile{path: f})
			i = len(files) - 1
		}
		if task && !slices.Contains(files[i].types, typ) {
			files[i].types = append(files[i].types, typ)
		}
	}
	if len(byBox) > 0 {
		keys := make([]string, 0, len(byBox))
		for k := range byBox {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			add(byBox[k], "", false)
		}
		for _, t := range b.Tasks {
			if f, ok := byBox[t.WorkflowKey()]; ok {
				add(f, t.Type, true)
			}
		}
		return files, nil
	}
	for _, t := range b.Tasks {
		var p *tracker.Project
		for i := range ctx.AllProjects {
			if ctx.AllProjects[i].Slug == t.Project {
				p = &ctx.AllProjects[i]
			}
		}
		if p == nil {
			return nil, fmt.Errorf("task %s: no project %q in projects.yaml (name its workflow with --workflow <file>)", t.ID(), t.Project)
		}
		f, err := bench.DepartmentWorkflowFile(p, t.WorkflowKey())
		if err != nil {
			return nil, fmt.Errorf("task %s: %w", t.ID(), err)
		}
		add(f, t.Type, true)
	}
	return files, nil
}
