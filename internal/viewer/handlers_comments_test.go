package viewer

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

func TestHandleAddComment_AddsComment(t *testing.T) {
	proj, _ := setupTestProject(t)
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()

	body := `{"block":0,"text":"This is a test comment"}`
	resp, err := http.Post(ts.URL+"/p/test-project/issue/bug-in-login/comments", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}

	// Verify comment was saved
	issuePath := filepath.Join(proj.IssueDir, "bug-in-login.md")
	comments, err := tracker.LoadComments(issuePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(comments))
	}
	if comments[0].Text != "This is a test comment" {
		t.Fatalf("expected comment text 'This is a test comment', got '%s'", comments[0].Text)
	}
}

func TestHandleAddComment_RequiresText(t *testing.T) {
	proj, _ := setupTestProject(t)
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()

	body := `{"block":0,"text":""}`
	resp, err := http.Post(ts.URL+"/p/test-project/issue/bug-in-login/comments", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.StatusCode)
	}
}

func TestHandleAddComment_404ForUnknownIssue(t *testing.T) {
	proj, _ := setupTestProject(t)
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()

	body := `{"block":0,"text":"comment"}`
	resp, err := http.Post(ts.URL+"/p/test-project/issue/nonexistent/comments", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", resp.StatusCode)
	}
}

func TestHandleGetComments_ReturnsEmptyArray(t *testing.T) {
	proj, _ := setupTestProject(t)
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/p/test-project/issue/bug-in-login/comments")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	var comments []tracker.Comment
	json.NewDecoder(resp.Body).Decode(&comments)
	if len(comments) != 0 {
		t.Fatalf("expected 0 comments, got %d", len(comments))
	}
}

func TestHandleGetComments_ReturnsExistingComments(t *testing.T) {
	proj, _ := setupTestProject(t)

	// Add a comment directly to the file
	issuePath := filepath.Join(proj.IssueDir, "bug-in-login.md")
	tracker.AddComment(issuePath, 0, "Existing comment", "test")

	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/p/test-project/issue/bug-in-login/comments")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	var comments []tracker.Comment
	json.NewDecoder(resp.Body).Decode(&comments)
	if len(comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(comments))
	}
	if comments[0].Text != "Existing comment" {
		t.Fatalf("expected 'Existing comment', got '%s'", comments[0].Text)
	}
}

func TestHandleGetComments_404ForUnknownIssue(t *testing.T) {
	proj, _ := setupTestProject(t)
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/p/test-project/issue/nonexistent/comments")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", resp.StatusCode)
	}
}

// commentPost posts body to the issue's comments/<action> route; origin ""
// sends no Origin header.
func commentPost(t *testing.T, base, slug, action, body, origin string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("POST", base+"/p/test-project/issue/"+slug+"/comments/"+action, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// commentedIssue is the test project with two comments on bug-in-login.
func commentedIssue(t *testing.T) (tracker.Project, string) {
	t.Helper()
	proj, _ := setupTestProject(t)
	path := filepath.Join(proj.IssueDir, "bug-in-login.md")
	for _, text := range []string{"first", "second"} {
		if err := tracker.AddComment(path, 0, text, "test"); err != nil {
			t.Fatal(err)
		}
	}
	return proj, path
}

func TestHandleToggleComment_TogglesStatus(t *testing.T) {
	proj, path := commentedIssue(t)
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()

	if code, body := commentPost(t, ts.URL, "bug-in-login", "toggle", `{"id":2}`, ""); code != http.StatusOK {
		t.Fatalf("toggle = %d %s, want 200", code, body)
	}
	comments, _ := tracker.LoadComments(path)
	if comments[0].Status == "done" || comments[1].Status != "done" {
		t.Errorf("statuses after toggling 2 = %q, %q; want only the second done", comments[0].Status, comments[1].Status)
	}
}

func TestHandleDeleteComment_DeletesOne(t *testing.T) {
	proj, path := commentedIssue(t)
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()

	if code, body := commentPost(t, ts.URL, "bug-in-login", "delete", `{"id":1}`, ""); code != http.StatusOK {
		t.Fatalf("delete = %d %s, want 200", code, body)
	}
	comments, _ := tracker.LoadComments(path)
	if len(comments) != 1 || comments[0].Text != "second" {
		t.Errorf("comments after deleting 1 = %+v, want only \"second\"", comments)
	}
}

// A bad id, a bad body, an unknown issue and a cross-origin post each get a
// stated 4xx, and none of them touches the file.
func TestHandleToggleAndDeleteComment_RefusalsLeaveFileAsIs(t *testing.T) {
	proj, path := commentedIssue(t)
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name, slug, body, origin string
		want                     int
		says                     string
	}{
		{"unknown id", "bug-in-login", `{"id":99}`, "", http.StatusNotFound, "comment 99: no such comment"},
		{"zero id", "bug-in-login", `{"id":0}`, "", http.StatusNotFound, "no such comment"},
		{"negative id", "bug-in-login", `{"id":-1}`, "", http.StatusNotFound, "no such comment"},
		{"bad JSON", "bug-in-login", `{"id":`, "", http.StatusBadRequest, "invalid JSON"},
		{"string id", "bug-in-login", `{"id":"1"}`, "", http.StatusBadRequest, "invalid JSON"},
		{"unknown issue", "nonexistent", `{"id":1}`, "", http.StatusNotFound, "404 page not found"},
		{"cross-origin", "bug-in-login", `{"id":1}`, "http://evil.example", http.StatusForbidden, "cross-origin request refused"},
		{"sandboxed page", "bug-in-login", `{"id":1}`, "null", http.StatusForbidden, "cross-origin request refused"},
	}
	for _, action := range []string{"toggle", "delete"} {
		for _, c := range cases {
			code, body := commentPost(t, ts.URL, c.slug, action, c.body, c.origin)
			if code != c.want || !strings.Contains(body, c.says) {
				t.Errorf("%s %s = %d %q, want %d saying %q", action, c.name, code, body, c.want, c.says)
			}
			after, _ := os.ReadFile(path)
			if !bytes.Equal(before, after) {
				t.Fatalf("%s %s changed the issue file:\n%s", action, c.name, after)
			}
		}
	}
}
