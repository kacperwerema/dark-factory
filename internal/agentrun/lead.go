package agentrun

import (
	"github.com/kacperwerema/dark-factory/internal/shell"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/autostart"
	"github.com/kacperwerema/dark-factory/internal/briefing"
	"github.com/kacperwerema/dark-factory/internal/ci"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// LeadSpec builds the launch spec for the project lead, rooted at the
// project checkout root. The caller fills in AgentType and Headless, then
// starts it.
func LeadSpec(proj *tracker.Project, wf *tracker.WorkflowConfig, root string, now time.Time) Spec {
	return Spec{
		WorkDir:   root,
		Workflow:  wf,
		Session:   tracker.LeadSessionName(proj),
		LeadScope: tracker.LeadScopeProject,
		Prompt:    briefing.LeadBrief(wf, briefing.LeadBriefInput{Project: proj, Root: root, Now: now, AutoStart: AutostartBrief(proj, root)}),
		Decisions: leadInjected(proj, wf, "", tracker.LeadSessionName(proj), now),
	}
}

// leadInjected is the injected event for a lead's brief (department "" is
// the CEO); nil when no decision is in force for it.
func leadInjected(proj *tracker.Project, wf *tracker.WorkflowConfig, department, session string, now time.Time) *tracker.Injected {
	refs := tracker.LeadDecisionBlock(proj, department, wf, now).Refs()
	if len(refs) == 0 {
		return nil
	}
	briefing, role := tracker.BriefingLead, tracker.RoleProjectLead
	if department != "" {
		briefing, role = tracker.BriefingDepartmentLead, tracker.RoleDepartmentLead
	}
	return &tracker.Injected{Briefing: briefing, Refs: refs, Actor: tracker.DecisionActor{Name: session, Role: string(role)}}
}

// AutostartBrief reads the project's auto-start for the lead brief: nil
// when it is off. root is the project checkout; the state lives in the main
// checkout, beside .yolo/.
func AutostartBrief(proj *tracker.Project, root string) *briefing.AutoStartBrief {
	st, err := autostart.Load(ci.RepoRoot(root), proj.Slug)
	if err != nil || !st.On {
		return nil
	}
	return &briefing.AutoStartBrief{Words: st.Words, Below: st.Below, MaxWorkers: st.MaxWorkers, MaxLoad: st.MaxLoad, Paused: st.Paused}
}

// MainBranch names the repository's main branch (tracker.MainBranch's
// order), "" when git can't say.
func MainBranch(workdir string) string {
	name, err := tracker.MainBranch(workdir)
	if err != nil || name == "HEAD" {
		return ""
	}
	return name
}

// DepartmentLeadSpec builds the launch spec for department dept's lead,
// rooted at the project checkout like the CEO's. wf is the department's
// workflow. The caller fills in AgentType and Headless, then starts it.
func DepartmentLeadSpec(proj *tracker.Project, dept *tracker.Department, wf *tracker.WorkflowConfig, root string, now time.Time) Spec {
	return Spec{
		WorkDir:   root,
		Workflow:  wf,
		Session:   tracker.DepartmentLeadName(proj, dept.Name),
		LeadScope: tracker.LeadScopeDepartment(dept.Name),
		Prompt: briefing.DepartmentLeadBrief(wf, dept, briefing.LeadBriefInput{Project: proj, Root: root, Now: now,
			Live: func(name string) bool { return IsLive(proj, name) }}),
		Decisions: leadInjected(proj, wf, dept.Name, tracker.DepartmentLeadName(proj, dept.Name), now),
	}
}

// LeadRestartCommand is the command that starts the lead of scope again
// (tracker.LeadScopeProject, or "department:<name>"), with --project.
func LeadRestartCommand(proj *tracker.Project, scope string) string {
	cmd := "issue-cli lead spawn"
	if dept, ok := strings.CutPrefix(scope, tracker.LeadScopeDepartmentPrefix); ok && dept != "" {
		cmd += " --department " + shell.Quote(tracker.DepartmentKey(dept))
	}
	return tracker.InjectProject(proj, cmd)
}
