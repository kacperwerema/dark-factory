package viewer

import (
	"flag"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/jsonshape"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// updateViewerShapes rewrites testdata/json-shapes from each case's answer:
// go test ./internal/viewer -run TestViewerJSONShapes -update
var updateViewerShapes = flag.Bool("update", false, "rewrite testdata/json-shapes from each public JSON route's answer")

// viewerJSONRule is the 1.x contract a public JSON route keeps, quoted when
// a key is gone or retyped.
const viewerJSONRule = "Within 1.x a public viewer JSON route may gain keys but never loses, renames or retypes one (docs/API/overview.md#json-routes)."

// viewerShapeCase is one public JSON route called on the sandbox board:
// key is its jsonRoutes key, name its shape file (testdata/json-shapes/<name>.json).
type viewerShapeCase struct {
	key, name string
	path      string // the request's path and query; {root} is the board's folder
	body      string // a POST's JSON body
	code      int    // the status the answer must have
	maps      []string
	// board stubs what the route reads and returns the board it is called
	// on (agentsShapeBoard unless set).
	board func(t *testing.T) tracker.Project
}

// viewerShapeCases each run on a board of their own.
var viewerShapeCases = []viewerShapeCase{
	{key: "GET release.json", name: "release", path: "/p/{slug}/release.json", code: 200, board: releaseShapeBoard},
	{key: "GET status.json", name: "status", path: "/p/agents/status.json", code: 200, maps: []string{"counts"}},
	{key: "GET issue/<slug>/approvals.json", name: "approvals", path: "/p/agents/issue/ui/idle/approvals.json", code: 200},
	{key: "GET /project-for", name: "project-for", path: "/project-for?cwd={root}", code: 200},
	// ui/child's worker is live: the answer names the nudge it got.
	{key: "POST issue/<slug>/approve", name: "approve", path: "/p/agents/issue/ui/child/approve", body: `{"status":"testing","words":"ship it"}`, code: 200, board: approveShapeBoard},
	// No scripts/checks names the issue on the sandbox: the answer the mod
	// shows then, the same DispatchResponse a started run has.
	{key: "POST issue/<slug>/check-script", name: "check-script", path: "/p/agents/issue/ui/idle/check-script", code: 404},
	{key: "GET needs-you.json", name: "needs-you", path: "/p/agents/needs-you.json", code: 200},
	{key: "GET agents.json", name: "agents", path: "/p/agents/agents.json", code: 200},
	{key: "GET lead.json", name: "lead", path: "/p/agents/lead.json?waiting=1", code: 200, board: leadShapeBoard},
}

// agentsShapeBoard is the Crew tests' board (an epic, its children, a
// question, a gate) with the lead and two workers live and git stubbed.
func agentsShapeBoard(t *testing.T) tracker.Project {
	proj := setupAgentsProject(t)
	proj.TmuxSession = "work"
	stubAgentsGit(t)
	withMockTmuxSessions(t, []AgentSession{{Name: "work:lead-agents"}, {Name: "work:agent-ui-child"}, {Name: "work:agent-ui-asker"}})
	return proj
}

// leadShapeBoard is agentsShapeBoard with the lead's pane read from the
// lead chat tests' transcript.
func leadShapeBoard(t *testing.T) tracker.Project {
	proj := agentsShapeBoard(t)
	origHas, origCap := agentrun.HasSession, agentrun.CaptureHistory
	agentrun.HasSession = func(string) bool { return true }
	agentrun.CaptureHistory = func(string, int) (string, error) { return leadChatPaneText, nil }
	t.Cleanup(func() { agentrun.HasSession, agentrun.CaptureHistory = origHas, origCap })
	return proj
}

// approveShapeBoard is agentsShapeBoard with the nudge into the worker's
// pane taken.
func approveShapeBoard(t *testing.T) tracker.Project {
	proj := agentsShapeBoard(t)
	withMockTmuxSendKeys(t, func(string, []string) error { return nil })
	return proj
}

// releaseShapeBoard is a release candidate soaking, ready to publish
// (TestReleaseJSONIsTheCardsMilestone's board).
func releaseShapeBoard(t *testing.T) tracker.Project {
	proj := readyRCProject(t, rcBlock+"privacy:\n  code: snapshots\n  decided: x\n")
	stubCandidates(t, map[string]time.Time{"v0.53.0-rc.1": time.Now().Add(-50 * time.Hour)}, 0)
	stubReleaseBranch(t, nil)
	stubValidated(t, "8a847f5000", "8a847f5000")
	withMockTmuxSessions(t, nil)
	stubAgentsGit(t)
	return proj
}

func viewerShapeKeys() map[string]bool {
	out := map[string]bool{}
	for _, c := range viewerShapeCases {
		out[c.key] = true
	}
	return out
}

// TestViewerJSONShapes serves a sandbox board, calls each public JSON route
// (jsonRoutes, public) and compares the key paths and types of its answer
// with testdata/json-shapes/<name>.json through internal/jsonshape, the
// compare issue-cli's TestJSONShapesMatchTheirCommands uses: a removed,
// renamed or retyped key fails, an added one passes with a note.
func TestViewerJSONShapes(t *testing.T) {
	dir, err := filepath.Abs(filepath.Join("testdata", "json-shapes"))
	if err != nil {
		t.Fatal(err)
	}
	const regen = "go test ./internal/viewer -run TestViewerJSONShapes -update"
	for _, c := range viewerShapeCases {
		t.Run(c.name, func(t *testing.T) {
			board := c.board
			if board == nil {
				board = agentsShapeBoard
			}
			proj := board(t)
			ts := newTestServer(t, []tracker.Project{proj})
			defer ts.Close()
			method, _, _ := strings.Cut(c.key, " ")
			path := strings.NewReplacer("{root}", url.QueryEscape(proj.WorkDir), "{slug}", proj.Slug).Replace(c.path)
			var body io.Reader
			if c.body != "" {
				body = strings.NewReader(c.body)
			}
			req, err := http.NewRequest(method, ts.URL+path, body)
			if err != nil {
				t.Fatal(err)
			}
			if c.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			req.Header.Set("Origin", ts.URL)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			out, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != c.code {
				t.Fatalf("%s = %d, want %d: %s", c.key, resp.StatusCode, c.code, out)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("%s answers %q, not JSON", c.key, ct)
			}
			jsonshape.Check(t, jsonshape.Case{
				Call: c.key,
				Path: filepath.Join(dir, c.name+".json"),
				Show: filepath.Join("internal/viewer/testdata/json-shapes", c.name+".json"),
				Out:  out,
				Maps: c.maps,
			}, *updateViewerShapes, viewerJSONRule, regen)
		})
	}
	if *updateViewerShapes {
		return
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	named := map[string]bool{}
	for _, c := range viewerShapeCases {
		named[c.name] = true
	}
	for _, f := range files {
		if !named[strings.TrimSuffix(filepath.Base(f), ".json")] {
			t.Errorf("%s has no case in viewerShapeCases: delete it or add its case", f)
		}
	}
}
