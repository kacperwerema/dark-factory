package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/memory"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

func runMemoryAdd(ctx *Context, args []string) error {
	fs := newFlagSet("memory add", ctx)
	kind := fs.String("kind", memory.KindFact, "fact, convention, pitfall, howto or who")
	scope := fs.String("scope", "", "project, lead, department, agent or machine (default: your department, else the project)")
	issueFlag := fs.String("issue", "", "the issue it was learned on (a worker's own by default)")
	commit := fs.String("commit", "", "the commit it was learned from")
	comment := fs.Int("comment", 0, "the issue comment (1-based) it was learned from")
	tags := fs.String("tag", "", "tags, comma-separated")
	system := fs.String("system", "", "the system it is about (default: the source issue's)")
	expires := fs.String("expires", "", "the last day it is true (YYYY-MM-DD)")
	at := fs.String("at", "", "the status it matters at: transition prints it on entering that status")
	links := fs.String("links", "", "related memory ids, comma-separated")
	suggest := fs.Bool("suggest-pin", false, "ask a lead or the owner to pin it")
	updates := fs.String("updates", "", "UPDATE: replace this memory's text (the same fact, better worded)")
	supersedes := fs.String("supersedes", "", "SUPERSEDE: these memories (id or id,id) are no longer true or are merged; yours replaces them")
	isNew := fs.Bool("new", false, "ADD even though similar memories exist")
	force := fs.Bool("force", false, "the same as --new: ADD even though a near-duplicate exists")
	yes := fs.Bool("yes", false, "with --updates: replace the text even when it shares under a third of its words with yours")
	if err := parseFlagsArgs(ctx, fs, args); err != nil {
		return err
	}
	text := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if text == "" {
		return &usageError{msg: `usage: issue-cli memory add "<fact>" [--kind K] [--scope S] [--issue <slug>] [--commit <sha>] [--updates <id> [--yes] | --supersedes <id> | --new|--force]`}
	}
	// The text's own limits (length, a secret) come first: a fact refused
	// for another reason and then again for its length costs two rounds.
	if err := memory.CheckText(text); err != nil {
		return err
	}
	opt, err := memoryAddMode(*updates, *supersedes, *isNew || *force, *yes)
	if err != nil {
		return err
	}

	p := ctx.Project
	atStatus, err := memoryAtStatus(p, *at)
	if err != nil {
		return err
	}
	issues, _ := tracker.LoadIssues(p.IssueDir)
	who := memoryCaller(p, issues)
	d := memory.Draft{Text: text, Kind: *kind, Project: projectKey(p), Author: who.Name, Tags: splitList(*tags),
		Links: splitList(*links), Expires: strings.TrimSpace(*expires), At: atStatus, SuggestPin: *suggest,
		Source: memory.Source{Commit: strings.TrimSpace(*commit), Comment: *comment}}
	issue, err := memoryAddSource(ctx, &d, who, *issueFlag, *system)
	if err != nil {
		return err
	}
	store, err := memoryAddScope(p, &d, who, *scope)
	if err != nil {
		return err
	}
	if store, err = memoryAddTarget(ctx, store, who, opt, *supersedes); err != nil {
		return err
	}
	if err := checkDurable(ctx, who, issue, issues, text); err != nil {
		return ctx.refuse("memory/issue_note", err)
	}
	res, err := store.Add(d, opt, ctx.now())
	if err != nil {
		return memoryAddError(ctx, opt, err)
	}
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, map[string]any{"op": res.Op, "memory": res.Memory})
	}
	printMemoryAdded(ctx.Stdout, res, atStatus)
	return nil
}

// memoryAddMode reads the update step's flags (--updates, --supersedes,
// --new or --force, --yes) into the options store.Add takes.
func memoryAddMode(updates, supersedes string, isNew, yes bool) (memory.AddOptions, error) {
	opt := memory.AddOptions{}
	decisions := 0
	if updates != "" {
		opt, decisions = memory.AddOptions{Mode: memory.ModeUpdates, Target: updates, Yes: yes}, decisions+1
	}
	if supersedes != "" {
		ids := splitList(supersedes)
		if len(ids) == 0 {
			return opt, &usageError{msg: "--supersedes needs a memory id (or id,id to merge several)"}
		}
		opt, decisions = memory.AddOptions{Mode: memory.ModeSupersedes, Target: ids[0], Targets: ids[1:]}, decisions+1
	}
	if isNew {
		opt, decisions = memory.AddOptions{Mode: memory.ModeNew}, decisions+1
	}
	if decisions > 1 {
		return opt, &usageError{msg: "pick one of --updates, --supersedes and --new (--force)"}
	}
	if yes && updates == "" {
		return opt, &usageError{msg: "--yes goes with --updates <id>: it replaces a text that shares under a third of its words with yours"}
	}
	return opt, nil
}

// memoryAddSource fills the draft's source issue, system and department
// (--issue, else the caller's own issue) and returns that issue.
func memoryAddSource(ctx *Context, d *memory.Draft, who memCaller, issueFlag, system string) (*tracker.Issue, error) {
	issue := who.Issue
	if slug := strings.TrimSpace(issueFlag); slug != "" {
		found, _, err := findIssueOrErr(ctx, slug)
		if err != nil {
			return nil, err
		}
		issue = found
	}
	dept := who.Department
	if issue != nil {
		d.Source.Issue, d.System = issue.Slug, issue.System
		dept = ctx.Project.DepartmentOf(issue)
	}
	if s := strings.TrimSpace(system); s != "" {
		d.System = s
	}
	d.Department = dept
	return issue, nil
}

// memoryAddScope sets the draft's scope from --scope and returns the store
// it goes in: the machine's for --scope machine, else the project's.
func memoryAddScope(p *tracker.Project, d *memory.Draft, who memCaller, scope string) (memory.Store, error) {
	store := memory.ProjectStore(p.IssueDir)
	dept := d.Department
	switch strings.TrimSpace(scope) {
	case "":
		if dept != "" {
			d.Scope = memory.DepartmentScope(deptKey(dept))
		}
	case memory.ScopeProject:
		d.Scope = memory.ScopeProject
	case memory.ScopeLead:
		d.Scope = memory.ScopeLead
	case "department":
		if dept == "" {
			return store, fmt.Errorf("no department to scope it to: the issue is Product's and you are not a department's agent; use --scope project")
		}
		d.Scope = memory.DepartmentScope(deptKey(dept))
	case "agent":
		d.Scope = memory.AgentScope(who.Name)
	case memory.ScopeMachine:
		if projectIsPrivate(p) {
			return store, fmt.Errorf("refused: %s keeps its work private (privacy: in workflow.yaml), so its memories stay in the project; add it without --scope machine", projectKey(p))
		}
		store = memory.MachineStore()
	default:
		d.Scope = strings.TrimSpace(scope)
	}
	return store, nil
}

// memoryAddTarget refuses an --updates or --supersedes target the caller
// may not change, and returns the store the target lives in.
func memoryAddTarget(ctx *Context, store memory.Store, who memCaller, opt memory.AddOptions, supersedes string) (memory.Store, error) {
	p := ctx.Project
	if opt.Target != "" && memory.StoreOfID(opt.Target) == "machine" {
		if err := refuseMachineWrite(p, opt.Target); err != nil {
			if opt.Mode == memory.ModeUpdates {
				return store, refuseUpdate(ctx, opt.Target, "private", err)
			}
			return store, err
		}
		store = memory.MachineStore()
	}
	if opt.Mode == memory.ModeUpdates {
		if rule, err := checkUpdateTarget(store, who, opt.Target, ctx.now()); err != nil {
			return store, refuseUpdate(ctx, opt.Target, rule, err)
		}
	}
	for _, id := range opt.Targets {
		if memory.StoreOfID(id) != memory.StoreOfID(opt.Target) {
			return store, fmt.Errorf("--supersedes %s: every id must be in the same store (m- the project's, s- the machine's)", supersedes)
		}
	}

	if opt.Target != "" {
		if err := refuseLeadChange(store, who, append([]string{opt.Target}, opt.Targets...)...); err != nil {
			return store, err
		}
	}
	return store, nil
}

// memoryAddError turns store.Add's refusal of an --updates into its rule.
func memoryAddError(ctx *Context, opt memory.AddOptions, err error) error {
	var un *memory.UnrelatedUpdateError
	switch {
	case opt.Mode != memory.ModeUpdates:
	case errors.As(err, &un):
		return refuseUpdate(ctx, opt.Target, "unrelated", err)
	case errors.Is(err, memory.ErrNotFound):
		return refuseUpdate(ctx, opt.Target, "unknown_id", memoryNotFound(err))
	}
	return err
}

// printMemoryAdded prints what memory add wrote and where agents see it.
func printMemoryAdded(w io.Writer, res memory.AddResult, atStatus string) {
	m := res.Memory
	switch res.Op {
	case memory.OpNoop:
		if atStatus != "" {
			fmt.Fprintf(w, "Already remembered as %s; its text stands, and it matters at %s.\n", m.ID, m.At)
			return
		}
		fmt.Fprintf(w, "Already remembered as %s; nothing written.\n", m.ID)
		return
	case memory.OpUpdate:
		fmt.Fprintf(w, "✓ Updated %s (history kept: issue-cli memory show %s)\n", m.ID, m.ID)
		return
	}
	line := fmt.Sprintf("✓ Added %s (%s, %s)", m.ID, m.Kind, m.Scope)
	if s := m.Source.String(); s != "" {
		line += " · " + s
	}
	if res.Op == memory.OpSupersede {
		line += " · supersedes " + strings.Join(m.Links, ", ")
	}
	fmt.Fprintln(w, line)
	printEntityHint(w, m)
	switch {
	case m.Scope == memory.ScopeLead && !m.Pinned:
		fmt.Fprintf(w, "Every lead's brief lists it, and no worker reads it but the lead flush; a lead pins it for the whole text: issue-cli memory pin %s.", m.ID)
	case m.At != "":
		fmt.Fprintf(w, "Agents see it on entering %s, whatever their issue is about.", m.At)
	default:
		fmt.Fprintf(w, "Agents see it at start when it matches their issue; a fact about a step, not a subject, takes --at <status>.")
	}
	fmt.Fprintf(w, " Fix it: issue-cli memory edit %s --text \"...\"; no longer true: issue-cli memory forget %s --reason \"...\"\n", m.ID, m.ID)
}
