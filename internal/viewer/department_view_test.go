package viewer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/workflowupgrade"
)

// withMarketingWorkflow gives the project a Marketing department (system
// UI) on the bundled content template, or on content when it isn't "".
func withMarketingWorkflow(t *testing.T, a *tracker.Project, content string) {
	t.Helper()
	if content == "" {
		data, err := workflowupgrade.ReadTemplate("content")
		if err != nil {
			t.Fatal(err)
		}
		content = string(data)
	}
	path := filepath.Join(a.TelemetryRoot(), "workflows", "marketing.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	a.Departments = []tracker.Department{{Name: "Marketing", Systems: []string{"UI"}, Workflow: "workflows/marketing.yaml"}}
}

func TestDepartmentRoomShowsItsOwnLine(t *testing.T) {
	a := setupAgentsProject(t)
	stubAgentsGit(t)
	stubLeadPane(t, "")
	withMockTmuxSessions(t, nil)
	withMarketingWorkflow(t, &a, "")
	ts := newTestServer(t, []tracker.Project{a})
	defer ts.Close()
	_, company := getBody(t, ts.URL+"/p/agents/company")
	assertContains(t, company, `LINE · marketing.yaml`, `owner review`)
	if strings.Contains(company, `class="wb-dept-error"`) {
		t.Error("a good file shows no workflow error")
	}
}

func TestDepartmentRoomShowsABrokenFile(t *testing.T) {
	a := setupAgentsProject(t)
	stubAgentsGit(t)
	stubLeadPane(t, "")
	withMockTmuxSessions(t, nil)
	withMarketingWorkflow(t, &a, "statuses: [: broken\n")
	ts := newTestServer(t, []tracker.Project{a})
	defer ts.Close()
	_, company := getBody(t, ts.URL+"/p/agents/company")
	assertContains(t, company, `<div class="wb-dept-error" role="alert">`, `department Marketing`, `workflow error`)
	// Product's room still draws its line.
	assertContains(t, company, `data-testid="floor.tile.product"`, `LINE · workflow.yaml`)
}
