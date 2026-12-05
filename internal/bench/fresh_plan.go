package bench

import (
	"slices"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// FreshStatus is one session: fresh status of a workflow and whether bench
// run starts a new worker there (Why says why not, or what happens).
type FreshStatus struct {
	Status   string `json:"status"`
	Restarts bool   `json:"restarts"`
	Why      string `json:"why"`
}

// FreshPlan is every session: fresh status of wf in file order, each with
// whether the harness restarts a worker there: what bench run --dry-run
// prints before any token is spent.
func FreshPlan(wf *tracker.WorkflowConfig) []FreshStatus {
	if wf == nil {
		return nil
	}
	var out []FreshStatus
	for _, s := range wf.Statuses {
		if !wf.IsFreshStatus(s.Name) {
			continue
		}
		ok, why := freshRestartable(wf, s.Name)
		out = append(out, FreshStatus{Status: s.Name, Restarts: ok, Why: why})
	}
	return out
}

// FreshPlanFor is FreshPlan of wf as an issue of type typ walks it: the
// type's path and overlay merged first (ForType), so a status the type
// never enters is left out and an owner_only gate only the overlay sets
// counts. A workflow without types plans as FreshPlan does.
func FreshPlanFor(wf *tracker.WorkflowConfig, typ string) []FreshStatus {
	if wf == nil {
		return nil
	}
	return FreshPlan(wf.ForType(typ))
}

// PlanTypes is the types wf resolves the task types to (ResolveType: an
// empty or unknown one falls back to default_type, else to the base
// walk, ""), sorted without repeats: one plan per type a run walks. A
// workflow without types gives [""], and so do no task types.
func PlanTypes(wf *tracker.WorkflowConfig, types []string) []string {
	if len(types) == 0 {
		types = []string{""}
	}
	var out []string
	for _, t := range types {
		r, _ := wf.ResolveType(t)
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	slices.Sort(out)
	return out
}

// Unrestartable is the statuses of plan the harness cannot restart at.
func Unrestartable(plan []FreshStatus) []string {
	var out []string
	for _, f := range plan {
		if !f.Restarts {
			out = append(out, f.Status)
		}
	}
	return out
}

// freshRestartable reports whether bench run starts a new worker when one
// enters status, a session: fresh status: not at the last status (the task
// ends there), and not where every move in is an owner_only gate (YOLO
// never passes it, so the sandbox worker never enters it and no stage:
// mark is posted). The run loop asks it too, so a dry run and a run agree.
func freshRestartable(wf *tracker.WorkflowConfig, status string) (bool, string) {
	if wf.IsLastStatus(status) {
		return false, "it is the workflow's last status: the task ends there, so no worker is left to restart"
	}
	if ownerOnlyEntry(wf, status) {
		return false, "every move into it is an owner_only gate YOLO never passes: the sandbox worker never enters it"
	}
	return true, "a new worker starts on its stage briefing (dispatch-prompt) when one ends its turn there"
}

// ownerOnlyEntry reports whether every move into status is an owner_only
// approval: the forward move from the status before it, and every edge
// that names it as to. A status with no move in reports false.
func ownerOnlyEntry(wf *tracker.WorkflowConfig, status string) bool {
	entries, gated := 0, 0
	for i, s := range wf.Statuses {
		if i > 0 && strings.EqualFold(s.Name, status) {
			entries++
			if wf.OwnerOnlyGate(wf.Statuses[i-1].Name, status) {
				gated++
			}
		}
	}
	for _, t := range wf.Transitions {
		if !strings.EqualFold(t.To, status) || strings.EqualFold(t.From, status) {
			continue
		}
		entries++
		if edgeOwnerOnly(t.Actions) {
			gated++
		}
	}
	return entries > 0 && gated == entries
}

// edgeOwnerOnly reports whether an edge's approval is marked owner_only,
// read as OwnerOnlyGate does: its first require_human_approval.
func edgeOwnerOnly(actions []tracker.WorkflowAction) bool {
	for _, a := range actions {
		if a.Type == "require_human_approval" {
			return a.OwnerOnly
		}
	}
	return false
}
