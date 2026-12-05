package viewer

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

const projectActionsWorkflow = `statuses:
  - name: "in progress"
    description: "Actively being implemented"
project_actions:
  - id: "triage-backlog"
    label: "Triage <backlog>"
    agent: "codex"
    prompt: "Triage the backlog for {{project}}."
  - id: "shell-agent"
    label: "Shell agent"
    agent: "touch x;claude"
    prompt: "never sent"
`

// projectActionsServer is a project with two actions (one whose agent is no
// command name) and the dispatches the server made.
func projectActionsServer(t *testing.T, workflow string) (*Server, http.Handler, *[]string) {
	t.Helper()
	withMockTmuxSessions(t, nil)
	proj, dir := setupTestProject(t)
	proj.WorkflowFile = filepath.Join(dir, "workflow.yaml")
	if err := os.WriteFile(proj.WorkflowFile, []byte(workflow), 0o644); err != nil {
		t.Fatal(err)
	}
	var calls []string
	orig := dispatchAgentSession
	dispatchAgentSession = func(_ *tracker.Project, session, prompt, issueSlug, agentType string, _ *tracker.WorkflowConfig) DispatchResponse {
		calls = append(calls, strings.Join([]string{session, prompt, issueSlug, agentType}, "|"))
		return DispatchResponse{Status: "dispatched", Prompt: prompt, Session: session}
	}
	t.Cleanup(func() { dispatchAgentSession = orig })
	srv, err := NewServer([]tracker.Project{proj})
	if err != nil {
		t.Fatal(err)
	}
	srv.allowedHosts = allowedHostsFor(defaultHost, []string{"factory.example.com"})
	return srv, srv.Routes(), &calls
}

func actionReq(h http.Handler, method, path, host string, headers map[string]string) (int, string) {
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.Host = host
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

var (
	floorActionRe   = regexp.MustCompile(`data-project-action="([^"]*)"`)
	classicActionRe = regexp.MustCompile(`data-click="([^"]*dispatchProjectAction[^"]*)"`)
)

// floorActionURLs are the URLs the company floor's rows post to.
func floorActionURLs(t *testing.T, h http.Handler) []string {
	t.Helper()
	code, page := actionReq(h, "GET", "/p/test-project/company", "localhost", nil)
	if code != http.StatusOK {
		t.Fatalf("GET company = %d", code)
	}
	var out []string
	for _, m := range floorActionRe.FindAllStringSubmatch(page, -1) {
		out = append(out, html.UnescapeString(m[1]))
	}
	return out
}

// classicActionURLs are the URLs the classic sidebar's buttons post to,
// built as dispatchProjectAction (_project_actions.html) builds them.
func classicActionURLs(t *testing.T, h http.Handler) []string {
	t.Helper()
	_, page := actionReq(h, "GET", "/p/test-project/graph", "localhost", nil)
	var out []string
	for _, m := range classicActionRe.FindAllStringSubmatch(page, -1) {
		var call []string
		if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &call); err != nil {
			t.Fatalf("data-click %s: %v", m[1], err)
		}
		out = append(out, call[1]+"/action/"+url.PathEscape(call[2]))
	}
	return out
}

// A project action runs from the company floor: the row's own URL starts the
// configured agent with the templated prompt and no issue.
func TestProjectActionRunsFromTheCompanyFloor(t *testing.T) {
	_, h, calls := projectActionsServer(t, projectActionsWorkflow)
	_, page := actionReq(h, "GET", "/p/test-project/company", "localhost", nil)
	assertContains(t, page, "PROJECT ACTIONS · 2", `data-testid="floor.actions.row.triage-backlog"><span>Triage &lt;backlog&gt;</span><span class="wb-muted">starts codex</span>`, `data-testid="floor.actions.dialog"`, `src="/static/project-actions.js"`)
	hq := section(page, `data-testid="floor.inspector.hq"`, `data-testid="floor.inspector.product"`)
	if !strings.Contains(hq, `data-testid="floor.actions"`) {
		t.Error("the actions are not in HQ's room")
	}
	code, body := actionReq(h, "POST", floorActionURLs(t, h)[0], "localhost", map[string]string{"Content-Type": "application/json"})
	if code != http.StatusOK || !strings.Contains(body, `"status":"dispatched"`) {
		t.Fatalf("the floor's action = %d %s", code, body)
	}
	if len(*calls) != 1 || (*calls)[0] != "agent-test-project-triage-backlog|Triage the backlog for Test Project.||codex" {
		t.Errorf("dispatched %q", *calls)
	}
}

// Who the classic sidebar refuses, the floor refuses, with the same answer
// and nothing started.
func TestProjectActionRefusalsMatchTheClassicSidebar(t *testing.T) {
	_, h, calls := projectActionsServer(t, projectActionsWorkflow)
	floor, classic := floorActionURLs(t, h), classicActionURLs(t, h)
	if len(floor) != 2 || len(classic) != 2 {
		t.Fatalf("floor posts to %v, the classic sidebar to %v: want both actions on both", floor, classic)
	}
	for _, tc := range []struct {
		name, host string
		action     int
		suffix     string
		headers    map[string]string
		code       int
	}{
		{"another site's page", "localhost", 0, "", map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{"a foreign origin", "localhost", 0, "", map[string]string{"Origin": "http://evil.example"}, 403},
		{"a sandboxed page", "localhost", 0, "", map[string]string{"Origin": "null"}, 403},
		{"a public name without identity", "factory.example.com", 0, "", nil, 403},
		{"a tunnel that rewrites Host", "localhost", 0, "", map[string]string{"Cf-Ray": "abc"}, 403},
		{"an action the workflow has not", "localhost", 0, "-nope", nil, 404},
		{"an agent that is no command name", "localhost", 1, "", nil, 400},
	} {
		wantCode, wantBody := actionReq(h, "POST", classic[tc.action]+tc.suffix, tc.host, tc.headers)
		code, body := actionReq(h, "POST", floor[tc.action]+tc.suffix, tc.host, tc.headers)
		if wantCode != tc.code {
			t.Errorf("%s: the classic sidebar answers %d, want %d", tc.name, wantCode, tc.code)
		}
		if code != wantCode || body != wantBody {
			t.Errorf("%s: the floor answers %d %q, the classic sidebar %d %q", tc.name, code, body, wantCode, wantBody)
		}
	}
	if len(*calls) != 0 {
		t.Errorf("a refused caller started %q", *calls)
	}
}

// Without project_actions the floor draws no empty section, no dialog.
func TestCompanyFloorWithoutProjectActions(t *testing.T) {
	_, h, _ := projectActionsServer(t, "statuses:\n  - name: \"in progress\"\n")
	_, page := actionReq(h, "GET", "/p/test-project/company", "localhost", nil)
	for _, no := range []string{"PROJECT ACTIONS", "floor.actions", "project-actions.js"} {
		if strings.Contains(page, no) {
			t.Errorf("the floor has %s without project_actions", no)
		}
	}
}
