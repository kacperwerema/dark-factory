package briefing

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/cmd/issue-cli/templates"
	"github.com/kacperwerema/dark-factory/internal/jobs"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// A report worker lists its follow-ups and the lead files them: auto mode
// refuses a worker's issue-cli create, so a report brief that says "file
// each as its own issue" sends the worker into a refusal (sweep report
// o-20261129-5fc4). Checked on the briefing a report worker gets at
// in progress, from this repo's workflow.yaml and the bundled template.
func TestReportBriefingSaysTheLeadFilesFollowUps(t *testing.T) {
	isolateHost(t)
	repo, err := tracker.LoadWorkflow("../../workflow.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for name, wf := range map[string]*tracker.WorkflowConfig{"workflow.yaml": repo, "development template": tracker.DefaultWorkflow()} {
		issue := &tracker.Issue{Slug: "api/audit", Title: "Audit", Type: "report", Status: "in progress", BodyRaw: "Body."}
		prompt := BuildDispatchPrompt(&tracker.Project{Slug: "proj"}, issue, wf.ForType("report"), "/w", nil).Prompt
		for _, want := range []string{
			`list each under "Follow-ups" in the report and in the ` + "`report:`" + ` comment, and the lead files them`,
			"a report files no issues",
		} {
			if !strings.Contains(prompt, want) {
				t.Errorf("%s: report briefing at in progress lacks %q:\n%s", name, want, prompt)
			}
		}
		for _, banned := range []string{"file each as its own issue", "or ask the lead to", "issues filed, or none"} {
			if strings.Contains(prompt, banned) {
				t.Errorf("%s: report briefing still says %q", name, banned)
			}
		}
		box := ""
		for _, tr := range wf.Types["report"].Transitions {
			for _, a := range tr.Actions {
				if a.Title == "Research" {
					box = a.Body
				}
			}
		}
		if !strings.Contains(box, "listed under Follow-ups for the lead to file") {
			t.Errorf("%s: the report's Research box = %q, want the lead to file the follow-ups", name, box)
		}
	}

	// No bundled job brief whose runs are reports tells the worker to create an issue.
	for _, name := range jobs.Builtins() {
		if jobs.BuiltinType(jobs.BuiltinPrefix+name) != "report" {
			continue
		}
		raw, err := fs.ReadFile(templates.FS, "jobs/"+name+".md")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "issue-cli create") {
			t.Errorf("report job brief %s tells the worker to run issue-cli create", name)
		}
	}
}
