package tracker

import (
	"strings"
	"sync/atomic"
)

// cloneCount counts Clone calls, for the tests that pin how many a pass
// costs (TestWorkflowMemoClonesOncePerKey).
var cloneCount atomic.Int64

func cloneBoardConfig(b WorkflowBoardConfig) WorkflowBoardConfig {
	return WorkflowBoardConfig{
		CardFields: append([]string(nil), b.CardFields...),
		Columns:    append([]string(nil), b.Columns...),
	}
}

func cloneScoringConfig(s ScoringConfig) ScoringConfig {
	out := ScoringConfig{
		Enabled:     s.Enabled,
		DefaultSort: s.DefaultSort,
		Formula: ScoringFormula{
			DueDate: s.Formula.DueDate,
			Age:     s.Formula.Age,
		},
	}
	if s.Formula.Priority != nil {
		out.Formula.Priority = make(ScoringPriority, len(s.Formula.Priority))
		for k, v := range s.Formula.Priority {
			out.Formula.Priority[k] = v
		}
	}
	if s.Formula.Labels != nil {
		out.Formula.Labels = make(ScoringLabels, len(s.Formula.Labels))
		for k, v := range s.Formula.Labels {
			out.Formula.Labels[k] = v
		}
	}
	return out
}

// Clone is a copy of w that ForIssue, ForType and ForSystem can scope
// without touching w. Every exported field must be copied here (pointer
// blocks are shared, read-only): TestCloneCopiesEveryField fills
// them all by reflection and names any this leaves zero.
func (w *WorkflowConfig) Clone() *WorkflowConfig {
	if w == nil {
		return nil
	}
	cloneCount.Add(1)

	clone := &WorkflowConfig{
		Template: w.Template,
		Features: FeatureRecord{
			Installed: append([]string(nil), w.Features.Installed...),
			Declined:  append([]string(nil), w.Features.Declined...),
		},
		Statuses:         append([]WorkflowStatus(nil), w.Statuses...),
		Transitions:      make([]WorkflowTransition, len(w.Transitions)),
		Systems:          make(map[string]WorkflowOverlay, len(w.Systems)),
		IssueActions:     append([]CustomAction(nil), w.IssueActions...),
		Actions:          append([]CustomAction(nil), w.Actions...),
		ProjectActions:   append([]CustomAction(nil), w.ProjectActions...),
		Leads:            w.Leads.clone(),
		Board:            cloneBoardConfig(w.Board),
		Scoring:          cloneScoringConfig(w.Scoring),
		Workbench:        cloneWorkbench(w.Workbench),
		CI:               cloneCI(w.CI),
		Deploy:           cloneDeploy(w.Deploy),
		Health:           cloneHealth(w.Health),
		Evals:            cloneEvals(w.Evals),
		Rules:            append([]ProjectRule(nil), w.Rules...),
		Routing:          cloneRouting(w.Routing),
		Critique:         cloneCritique(w.Critique),
		Postmortem:       w.Postmortem,
		Memory:           w.Memory,
		Workers:          w.Workers.clone(),
		Decisions:        w.Decisions,
		Privacy:          w.Privacy,
		Playtest:         w.Playtest,
		AllowShell:       w.AllowShell,
		MaxRedRounds:     w.MaxRedRounds,
		PlaytestCommand:  w.PlaytestCommand,
		PlaytestReport:   w.PlaytestReport,
		Worktree:         w.Worktree,
		WorktreeSetup:    w.WorktreeSetup,
		WorktreeDeps:     w.WorktreeDeps,
		LookupIssue:      w.LookupIssue,
		ChildrenOf:       w.ChildrenOf,
		ClosedIssue:      w.ClosedIssue,
		DecisionsInForce: w.DecisionsInForce,
		// The per-call runtime fields issue-cli sets before a transition;
		// the decision runtime (decisionState) stays per config: its holds
		// belong to the config that validated.
		DeferOwnerProof:    w.DeferOwnerProof,
		KeepOwnAssignee:    w.KeepOwnAssignee,
		ClaimAs:            w.ClaimAs,
		CheckHold:          w.CheckHold,
		CheckDone:          w.CheckDone,
		DeferDecisionHolds: w.DeferDecisionHolds,
		SkipCommandRules:   w.SkipCommandRules,
		IssuesRoot:         w.IssuesRoot,
		ProjectRoot:        w.ProjectRoot,
		RepoRoot:           w.RepoRoot,
		DefaultType:        w.DefaultType,
		ActiveType:         w.ActiveType,
		OffPathStatus:      w.OffPathStatus,
		Department:         w.Department,
		File:               w.File,
		LoadErr:            w.LoadErr,
	}
	if w.WorktreeSparseExclude != nil {
		excl := append([]string(nil), (*w.WorktreeSparseExclude)...)
		clone.WorktreeSparseExclude = &excl
	}
	if w.typePath != nil {
		clone.typePath = make(map[string]bool, len(w.typePath))
		for k, v := range w.typePath {
			clone.typePath[k] = v
		}
	}
	for i := range w.Transitions {
		clone.Transitions[i] = cloneTransition(w.Transitions[i])
	}
	for name, overlay := range w.Systems {
		clone.Systems[name] = WorkflowOverlay{
			Statuses:    append([]WorkflowStatus(nil), overlay.Statuses...),
			Transitions: cloneTransitions(overlay.Transitions),
		}
	}
	if w.Types != nil {
		clone.Types = make(map[string]WorkflowType, len(w.Types))
		for name, t := range w.Types {
			clone.Types[name] = WorkflowType{
				Description: t.Description,
				Path:        append([]string(nil), t.Path...),
				Statuses:    append([]WorkflowStatus(nil), t.Statuses...),
				Transitions: cloneTransitions(t.Transitions),
			}
		}
	}
	return clone
}

func cloneTransition(t WorkflowTransition) WorkflowTransition {
	return WorkflowTransition{
		From:     t.From,
		To:       t.To,
		Actions:  append([]WorkflowAction(nil), t.Actions...),
		Fields:   append([]WorkflowField(nil), t.Fields...),
		CTALabel: t.CTALabel,
		Replace:  t.Replace,
	}
}

func cloneTransitions(ts []WorkflowTransition) []WorkflowTransition {
	out := make([]WorkflowTransition, len(ts))
	for i := range ts {
		out[i] = cloneTransition(ts[i])
	}
	return out
}

// ForSystem is a copy of w with the system's overlay merged in.
func (w *WorkflowConfig) ForSystem(system string) *WorkflowConfig {
	if w == nil {
		return nil
	}
	merged := w.Clone()
	merged.mergeSystem(system)
	return merged
}

// mergeSystem merges the system's overlay into w in place: ForIssue's
// second step on the copy ForType already made, so one issue's workflow
// costs one Clone.
func (w *WorkflowConfig) mergeSystem(system string) {
	if strings.TrimSpace(system) == "" || len(w.Systems) == 0 {
		return
	}
	overlay, ok := w.Systems[system]
	if !ok {
		return
	}
	statuses, transitions := overlay.Statuses, overlay.Transitions
	if w.typePath != nil {
		// A type path is in force: the overlay may not re-add statuses or
		// edges the type dropped.
		statuses, transitions = restrictToPath(statuses, transitions, w.typePath)
	}
	w.Merge(&WorkflowConfig{
		Statuses:    statuses,
		Transitions: transitions,
	})
}

// Merge overlays custom workflow config onto this one.
// For matching statuses: appends validation and side_effects (deduped),
// overrides description, prompt and template if set in custom, and adds
// prompt_append after the appends already there (StatusPrompt joins them
// to the prompt, so a later prompt: never swallows one).
// New statuses from custom are appended.
func (w *WorkflowConfig) Merge(custom *WorkflowConfig) {
	for _, cs := range custom.Statuses {
		base := w.GetStatus(cs.Name)
		if base == nil {
			w.Statuses = append(w.Statuses, cs)
			continue
		}
		if cs.Description != "" {
			base.Description = cs.Description
		}
		if cs.Prompt != "" {
			base.Prompt = cs.Prompt
		}
		base.PromptAppend = appendPrompt(base.PromptAppend, cs.PromptAppend)
		if cs.Template != "" {
			base.Template = cs.Template
		}
		if cs.Optional {
			base.Optional = true
		}
		if cs.Global {
			base.Global = true
		}
		if cs.Role != "" {
			base.Role = cs.Role
		}
		if cs.Session != "" {
			base.Session = cs.Session
		}
		if cs.BriefingBudget != 0 {
			base.BriefingBudget = cs.BriefingBudget
		}
		base.Validation = appendUnique(base.Validation, cs.Validation)
		base.SideEffects = appendUnique(base.SideEffects, cs.SideEffects)
	}

	for _, ct := range custom.Transitions {
		base := w.GetTransition(ct.From, ct.To)
		if base == nil {
			w.Transitions = append(w.Transitions, cloneTransition(ct))
			continue
		}
		if ct.Replace {
			base.Actions = append([]WorkflowAction(nil), ct.Actions...)
			base.Fields = append([]WorkflowField(nil), ct.Fields...)
		} else {
			base.Actions = appendUniqueActions(base.Actions, ct.Actions)
		}
		if ct.CTALabel != "" {
			base.CTALabel = ct.CTALabel
		}
	}

	if len(custom.Systems) > 0 {
		if w.Systems == nil {
			w.Systems = make(map[string]WorkflowOverlay, len(custom.Systems))
		}
		for name, overlay := range custom.Systems {
			existing := w.Systems[name]
			cfg := &WorkflowConfig{
				Statuses:    append([]WorkflowStatus(nil), existing.Statuses...),
				Transitions: append([]WorkflowTransition(nil), existing.Transitions...),
			}
			cfg.Merge(&WorkflowConfig{
				Statuses:    overlay.Statuses,
				Transitions: overlay.Transitions,
			})
			w.Systems[name] = WorkflowOverlay{
				Statuses:    cfg.Statuses,
				Transitions: cfg.Transitions,
			}
		}
	}
}

// appendPrompt adds an overlay's prompt_append to the lines already
// appended, skipping a text already there as whole lines (the same overlay merged
// twice).
func appendPrompt(have, add string) string {
	add = strings.TrimSpace(add)
	if add == "" || strings.Contains("\n"+have+"\n", "\n"+add+"\n") {
		return have
	}
	return joinPrompt(have, add)
}

func appendUnique(base, extra []string) []string {
	seen := make(map[string]bool, len(base))
	for _, v := range base {
		seen[v] = true
	}
	for _, v := range extra {
		if !seen[v] {
			base = append(base, v)
			seen[v] = true
		}
	}
	return base
}

func appendUniqueActions(base, extra []WorkflowAction) []WorkflowAction {
	seen := make(map[string]bool, len(base))
	keyFor := func(action WorkflowAction) string {
		return strings.Join([]string{
			action.Type,
			action.Rule,
			action.Status,
			action.Title,
			action.Body,
			action.Prompt,
			action.Field,
			action.Value,
			strings.Join(action.Values, ","),
			action.Pattern,
			action.Section,
			action.Command,
			action.RefKey,
			action.LinkedStatus,
			action.Hint,
		}, "\x00")
	}
	for _, action := range base {
		seen[keyFor(action)] = true
	}
	for _, action := range extra {
		key := keyFor(action)
		if !seen[key] {
			base = append(base, action)
			seen[key] = true
		}
	}
	return base
}

func cloneEvals(in []WorkflowEval) []WorkflowEval {
	if in == nil {
		return nil
	}
	out := make([]WorkflowEval, len(in))
	for i, e := range in {
		e.Types = append([]string(nil), e.Types...)
		e.Rubric = append([]string(nil), e.Rubric...)
		e.Assert = append([]EvalAssert(nil), e.Assert...)
		e.Checks = append([]string(nil), e.Checks...)
		out[i] = e
	}
	return out
}
