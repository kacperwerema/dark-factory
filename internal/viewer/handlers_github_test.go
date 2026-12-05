package viewer

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// stubGitHub swaps the gh call for issues (or err), counting calls; no test
// here reaches the network.
func stubGitHub(t *testing.T, issues []GitHubIssue, err error) *int {
	t.Helper()
	calls := 0
	old := fetchGitHubIssues
	fetchGitHubIssues = func(repo string) ([]GitHubIssue, error) {
		calls++
		return issues, err
	}
	t.Cleanup(func() { fetchGitHubIssues = old })
	return &calls
}

// githubProject is the test project with GitHub import on and repo set.
func githubProject(t *testing.T, repo string) tracker.Project {
	t.Helper()
	proj, _ := setupTestProject(t)
	proj.SupportsGitHub = true
	proj.Repo = repo
	proj.ImportStatus = "backlog"
	return proj
}

func githubPost(t *testing.T, base, action, body, origin string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("POST", base+"/p/test-project/github/"+action, strings.NewReader(body))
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

var remoteIssues = []GitHubIssue{
	{Number: 1, Title: "Already here", State: "OPEN", UpdatedAt: time.Now()},
	{Number: 2, Title: "New one", Body: "from GitHub", State: "OPEN", UpdatedAt: time.Now()},
}

func TestHandleGitHubFetch_MarksImported(t *testing.T) {
	proj := githubProject(t, "acme/widgets")
	// An issue already carrying #1's URL marks it imported.
	local := "---\ntitle: \"Already here\"\nstatus: \"backlog\"\ngithub_url: \"" + RemoteIssueURL("acme/widgets", 1) + "\"\n---\n"
	if err := os.WriteFile(filepath.Join(proj.IssueDir, "1.md"), []byte(local), 0644); err != nil {
		t.Fatal(err)
	}
	stubGitHub(t, remoteIssues, nil)
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()

	code, body := githubPost(t, ts.URL, "fetch", "", "")
	if code != http.StatusOK {
		t.Fatalf("fetch = %d %s, want 200", code, body)
	}
	var got struct {
		Repo   string        `json:"repo"`
		Issues []GitHubIssue `json:"issues"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("fetch body %q: %v", body, err)
	}
	if got.Repo != "acme/widgets" || len(got.Issues) != 2 || !got.Issues[0].Imported || got.Issues[1].Imported {
		t.Errorf("fetch = %+v, want acme/widgets with #1 imported and #2 not", got)
	}
}

// Every refusal is a stated 4xx or 502, never a 500, and none calls gh past
// the gate that stops it.
func TestHandleGitHubFetchAndImport_Refusals(t *testing.T) {
	cases := []struct {
		name, action, body, origin string
		repo                       string
		supports                   bool
		ghErr                      error
		want                       int
		says                       string
	}{
		{"fetch no repo", "fetch", "", "", "", true, nil, http.StatusBadRequest, "project has no `repo` configured"},
		{"import no repo", "import", `{"numbers":[2]}`, "", "", true, nil, http.StatusBadRequest, "project has no `repo` configured"},
		{"fetch off", "fetch", "", "", "acme/widgets", false, nil, http.StatusNotFound, "404 page not found"},
		{"import off", "import", `{"numbers":[2]}`, "", "acme/widgets", false, nil, http.StatusNotFound, "404 page not found"},
		{"fetch gh fails", "fetch", "", "", "acme/widgets", true, errors.New("gh issue list: no git remote"), http.StatusBadGateway, "no git remote"},
		{"import gh fails", "import", `{"numbers":[2]}`, "", "acme/widgets", true, errors.New("gh issue list: no git remote"), http.StatusBadGateway, "no git remote"},
		{"import bad JSON", "import", `{"numbers":`, "", "acme/widgets", true, nil, http.StatusBadRequest, "invalid JSON"},
		{"import none picked", "import", `{"numbers":[]}`, "", "acme/widgets", true, nil, http.StatusBadRequest, "no issues selected"},
		{"fetch cross-origin", "fetch", "", "http://evil.example", "acme/widgets", true, nil, http.StatusForbidden, "cross-origin request refused"},
		{"import cross-origin", "import", `{"numbers":[2]}`, "http://evil.example", "acme/widgets", true, nil, http.StatusForbidden, "cross-origin request refused"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			proj := githubProject(t, c.repo)
			proj.SupportsGitHub = c.supports
			calls := stubGitHub(t, remoteIssues, c.ghErr)
			ts := newTestServer(t, []tracker.Project{proj})
			defer ts.Close()

			code, body := githubPost(t, ts.URL, c.action, c.body, c.origin)
			if code != c.want || !strings.Contains(body, c.says) {
				t.Errorf("= %d %q, want %d saying %q", code, body, c.want, c.says)
			}
			if c.ghErr == nil && *calls != 0 {
				t.Errorf("gh called %d times on a refused request", *calls)
			}
			if _, err := os.Stat(filepath.Join(proj.IssueDir, "2.md")); err == nil {
				t.Error("a refused import wrote 2.md")
			}
		})
	}
}

func TestHandleGitHubImport_ImportsAndReportsEach(t *testing.T) {
	proj := githubProject(t, "acme/widgets")
	// #1 already has a file, so ImportGitHubIssue refuses to overwrite it.
	if err := os.WriteFile(filepath.Join(proj.IssueDir, "1.md"), []byte("---\ntitle: \"Mine\"\n---\n"), 0644); err != nil {
		t.Fatal(err)
	}
	stubGitHub(t, remoteIssues, nil)
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()

	code, body := githubPost(t, ts.URL, "import", `{"numbers":[2,1,404]}`, "")
	if code != http.StatusOK {
		t.Fatalf("import = %d %s, want 200", code, body)
	}
	var got struct {
		Imported int `json:"imported"`
		Results  []struct {
			Number int    `json:"number"`
			OK     bool   `json:"ok"`
			Path   string `json:"path"`
			Error  string `json:"error"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("import body %q: %v", body, err)
	}
	if got.Imported != 1 || len(got.Results) != 3 {
		t.Fatalf("import = %+v, want 1 imported of 3 results", got)
	}
	if r := got.Results[0]; !r.OK || r.Number != 2 || r.Path == "" {
		t.Errorf("#2 = %+v, want imported with a path", r)
	}
	if r := got.Results[1]; r.OK || r.Error == "" {
		t.Errorf("#1 = %+v, want refused: its file exists", r)
	}
	if r := got.Results[2]; r.OK || r.Error != "not found on remote" {
		t.Errorf("#404 = %+v, want not found on remote", r)
	}
	if data, _ := os.ReadFile(filepath.Join(proj.IssueDir, "1.md")); string(data) != "---\ntitle: \"Mine\"\n---\n" {
		t.Errorf("1.md overwritten:\n%s", data)
	}
	if data, err := os.ReadFile(filepath.Join(proj.IssueDir, "2.md")); err != nil || !strings.Contains(string(data), "New one") {
		t.Errorf("2.md = %q, %v; want the imported issue", data, err)
	}
}
