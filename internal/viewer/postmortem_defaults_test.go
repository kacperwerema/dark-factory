package viewer

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/memory"
	"github.com/kacperwerema/dark-factory/internal/postmortem"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

var pmDefaultItemsRe = regexp.MustCompile(`data-pmd data-url="[^"]*" data-items="([^"]*)"`)

// pmDefaultItems is the list the owner's page carries.
func pmDefaultItems(t *testing.T, url string) string {
	t.Helper()
	_, page := getResp(t, url+"/p/acme/postmortems")
	m := pmDefaultItemsRe.FindStringSubmatch(page)
	if m == nil {
		t.Fatal("the owner's page carries no defaults list")
	}
	return html.UnescapeString(m[1])
}

func postPM(t *testing.T, url, route, body string, headers map[string]string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url+"/p/acme/postmortems/"+route, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func pmSecondPost(t *testing.T, proj tracker.Project, slug string, at time.Time) string {
	t.Helper()
	p, err := postmortem.Save(filepath.Join(proj.Root(), "retros"), postmortem.Meta{Issue: slug, Title: slug, Status: "done"}, pmRetroBody, at)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// AC1: without the owner's credential both routes refuse, and nothing
// changes; a signed-out page has no button, list or setting.
func TestPostmortemDefaultsAreTheOwners(t *testing.T) {
	proj, url, path := postmortemSandbox(t)
	items := pmDefaultItems(t, url)
	before, _ := os.ReadFile(path)
	for name, headers := range map[string]map[string]string{
		"curl or an agent": {strangerHeader: "1"},
		"forged origin":    {strangerHeader: "1", "Sec-Fetch-Site": "same-origin"},
		"other site":       {"Origin": "http://evil.example"},
	} {
		for route, body := range map[string]string{"defaults": `{"items":` + items + `}`, "default-after": `{"days":7}`} {
			if code, out := postPM(t, url, route, body, headers); code != http.StatusForbidden {
				t.Errorf("%s %s: %d %v, want 403", name, route, code, out)
			}
		}
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatal("a refused default changed the retro")
	}
	if st, _ := postmortem.LoadAfter(ciRootFor(&proj), proj.Slug); st.On() {
		t.Fatal("a refused request turned the timed default on")
	}
	req, _ := http.NewRequest(http.MethodGet, url+"/p/acme/postmortems", nil)
	req.Header.Set(strangerHeader, "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	page := string(raw)
	if strings.Contains(page, "data-pmd") || strings.Contains(page, "postmortems.after") {
		t.Fatal("a signed-out page offers the default")
	}
}

// AC1: the owner's click answers every action shown and no other; a file
// the queue doesn't have is never read as a path.
func TestPostmortemDefaultsAnswerWhatThePageShowed(t *testing.T) {
	proj, url, path := postmortemSandbox(t)
	other := pmSecondPost(t, proj, "till", time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC))
	var list []map[string]any
	if err := json.Unmarshal([]byte(pmDefaultItems(t, url)), &list); err != nil || len(list) != 8 {
		t.Fatalf("list: %v %v", list, err)
	}
	var posted []map[string]any
	for _, it := range list { // the age cut: only cart's
		if it["file"] == filepath.Base(path) {
			posted = append(posted, it)
		}
	}
	posted = append(posted, map[string]any{"file": "../CLAUDE.md", "id": "A1", "hash": "x"})
	raw, _ := json.Marshal(map[string]any{"items": posted, "words": "please do defaults"})
	code, out := postPM(t, url, "defaults", string(raw), nil)
	if code != 200 || out["refused"] != float64(4) || out["posts"] != float64(1) || len(out["skipped"].([]any)) != 1 {
		t.Fatalf("defaults: %d %v", code, out)
	}
	done, _ := os.ReadFile(path)
	for _, a := range postmortem.Actions(string(done)) {
		if a.Done || a.Applied != "" || a.DefaultTag() != out["tag"] || !strings.Contains(a.Refused, "the retro sweep carries the cause · please do defaults") {
			t.Errorf("%s: %+v", a.ID, a)
		}
	}
	left, _ := os.ReadFile(other)
	if n := len(postmortem.Pending(postmortem.Actions(string(left)))); n != 4 {
		t.Errorf("till has %d open, want 4", n)
	}
	comments, _ := tracker.LoadComments(filepath.Join(proj.IssueDir, "cart.md"))
	if len(comments) != 1 || comments[0].Author != tracker.OwnerAuthor || !strings.Contains(comments[0].Text, "A1, A2, A3, A4 refused by default on") {
		t.Errorf("trail: %+v", comments)
	}
	rows := needsYouRows(&proj, "", "/p/acme", nil, time.Now())
	n := 0
	for _, r := range rows {
		if r.Kind == "postmortem" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d post-mortem rows wait, want till's only", n)
	}
	for _, b := range []string{`{`, `{"items":[]}`} {
		if code, _ := postPM(t, url, "defaults", b, nil); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", b, code)
		}
	}
}

// AC2: the default writes no memory, file, skill, workflow, commit or
// issue, and the run's one Undo puts every action back in the queue.
func TestPostmortemDefaultsWriteNothingAndUndo(t *testing.T) {
	proj, url, path := postmortemSandbox(t)
	root := proj.Root()
	skill := filepath.Join(root, ".claude", "skills", "x", "SKILL.md")
	os.MkdirAll(filepath.Dir(skill), 0o755)
	os.WriteFile(skill, []byte("skill\n"), 0o644)
	flow := filepath.Join(root, "workflow.yaml")
	if _, err := os.Stat(flow); err != nil {
		os.WriteFile(flow, []byte("statuses: []\n"), 0o644)
	}
	state := func() string {
		head, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
		if err != nil {
			t.Fatal(err)
		}
		out := string(head)
		for _, f := range []string{"CLAUDE.md", "workflow.yaml", filepath.Join(".claude", "skills", "x", "SKILL.md")} {
			raw, _ := os.ReadFile(filepath.Join(root, f))
			out += f + string(raw)
		}
		_, err = os.Stat(filepath.Join(root, "docs", "x.md"))
		set, _ := memory.ProjectStore(proj.IssueDir).Load()
		issues, _ := proj.LoadIssues()
		return out + fmt.Sprint(os.IsNotExist(err), len(set.Active(time.Now())), len(issues))
	}
	before := state()
	var ids []string
	for _, it := range postmortem.Queue(filepath.Join(root, "retros")) {
		ids = append(ids, it.Key()+it.Hash())
	}
	code, out := postPM(t, url, "defaults", `{"items":`+pmDefaultItems(t, url)+`}`, nil)
	if code != 200 || out["refused"] != float64(4) {
		t.Fatalf("defaults: %d %v", code, out)
	}
	if after := state(); after != before {
		t.Fatalf("the default wrote something:\n%s\nwas\n%s", after, before)
	}
	tag := out["tag"].(string)
	_, page := getResp(t, url+"/p/acme/postmortems?defaulted=4&posts=1&skipped=0")
	for _, want := range []string{`data-testid="postmortems.empty"`, "Refused 4 actions by default on 1 post-mortem ✓ · 0 skipped", `data-pmd-batch="` + tag + `"`, "Undo all 4", `data-testid="postmortems.marked.count">4 in`} {
		if !strings.Contains(page, want) {
			t.Errorf("page missing %q", want)
		}
	}
	if code, out := postPM(t, url, "undo", `{"batch":"`+tag+`"}`, map[string]string{strangerHeader: "1"}); code != http.StatusForbidden {
		t.Fatalf("a stranger's undo: %d %v", code, out)
	}
	if code, out := postPM(t, url, "undo", `{"batch":"d-20200101-000000"}`, nil); code != http.StatusConflict {
		t.Fatalf("unknown batch: %d %v", code, out)
	}
	if code, out := postPM(t, url, "undo", `{"batch":"`+tag+`"}`, nil); code != 200 || out["ok"] != true || len(out["outcomes"].([]any)) != 4 {
		t.Fatalf("undo: %d %v", code, out)
	}
	var back []string
	for _, it := range postmortem.Queue(filepath.Join(root, "retros")) {
		back = append(back, it.Key()+it.Hash())
	}
	if strings.Join(back, "\n") != strings.Join(ids, "\n") {
		t.Fatalf("after undo: %v, want %v", back, ids)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "Reopened: ") {
		t.Error("the retro doesn't keep what happened")
	}
}

// AC3: what is written after the page loaded stays open: another
// post-mortem, an action added to one, and one whose text changed.
func TestPostmortemDefaultsLeaveLaterActions(t *testing.T) {
	proj, url, path := postmortemSandbox(t)
	items := pmDefaultItems(t, url)
	late := pmSecondPost(t, proj, "late", time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC))
	raw, _ := os.ReadFile(path)
	text := strings.Replace(string(raw), "Text: One clarify round in design.", "Text: Two clarify rounds in design.", 1)
	text = strings.TrimRight(text, "\n") + "\n- [ ] A5: Added later\n  Differently: a fresh agent would do this one thing more\n  Place: workflow\n  Text: y\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := postPM(t, url, "defaults", `{"items":`+items+`}`, nil)
	if code != 200 || out["refused"] != float64(3) {
		t.Fatalf("defaults: %d %v", code, out)
	}
	skipped, _ := out["skipped"].([]any)
	if len(skipped) != 1 || skipped[0].(map[string]any)["id"] != "A3" || skipped[0].(map[string]any)["why"] != postmortem.ErrChanged.Error() {
		t.Fatalf("skipped: %v", skipped)
	}
	var open []string
	for _, it := range postmortem.Queue(filepath.Join(proj.Root(), "retros")) {
		open = append(open, it.Issue+" "+it.ID)
	}
	if got := strings.Join(open, ","); got != "late A1,late A2,late A3,late A4,cart A3,cart A5" {
		t.Fatalf("open: %s (late: %s)", got, late)
	}
}

// The timed default is off until the owner sets it, takes only what is
// fresh and due, signs as the default, and its run undoes the same way.
func TestPostmortemTimedDefault(t *testing.T) {
	proj, url, path := postmortemSandbox(t)
	srv, err := NewServer([]tracker.Project{proj})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if n := srv.runPostmortemDefault(&proj, now.AddDate(1, 0, 0)); n != 0 {
		t.Fatalf("off: refused %d", n)
	}
	for _, b := range []string{`{}`, `{"days":-1}`, `{"days":91}`, `{`} {
		if code, _ := postPM(t, url, "default-after", b, nil); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", b, code)
		}
	}
	if code, out := postPM(t, url, "default-after", `{"days":7}`, nil); code != 200 || out["days"] != float64(7) {
		t.Fatalf("set: %d %v", code, out)
	}
	if _, page := getResp(t, url+"/p/acme/postmortems"); !strings.Contains(page, `data-testid="postmortems.after.state">on: 7 days, since `) {
		t.Error("the page doesn't show the setting")
	}
	fresh := pmSecondPost(t, proj, "till", now.Add(time.Minute))
	if n := srv.runPostmortemDefault(&proj, now.AddDate(0, 0, 6)); n != 0 {
		t.Fatalf("day 6: refused %d", n)
	}
	later := now.AddDate(0, 0, 8)
	if n := srv.runPostmortemDefault(&proj, later); n != 4 {
		t.Fatalf("day 8: refused %d, want till's 4", n)
	}
	old, _ := os.ReadFile(path)
	if n := len(postmortem.Pending(postmortem.Actions(string(old)))); n != 4 {
		t.Errorf("the older post-mortem has %d open, want 4", n)
	}
	raw, _ := os.ReadFile(fresh)
	acts := postmortem.Actions(string(raw))
	if !strings.Contains(acts[0].Refused, " (default): default, not applied: ") || !strings.HasSuffix(acts[0].DefaultTag(), "-auto") {
		t.Fatalf("A1: %q", acts[0].Refused)
	}
	if _, err := postmortem.Reopen(fresh, "A1", tracker.OwnerAuthor, later); err != nil {
		t.Fatal(err)
	}
	if n := srv.runPostmortemDefault(&proj, later.AddDate(0, 0, 30)); n != 0 {
		t.Fatalf("a reopened action took the default again: %d", n)
	}
	if code, _ := postPM(t, url, "default-after", `{"days":0}`, nil); code != 200 {
		t.Fatalf("off: %d", code)
	}
	if st, _ := postmortem.LoadAfter(ciRootFor(&proj), proj.Slug); st.On() {
		t.Fatal("still on")
	}
}
