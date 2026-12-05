package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/specflow"
	"gopkg.in/yaml.v3"
)

func TestExpandDateTokens(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2027, 3, 10, 8, 30, 0, 0, time.UTC)
	in := `{"at": "{{at -3d 10:01}}", "b": "{{at -0d}}", "tpl": "{{slug}}", "c": "{{at -40d 23:59}}"}` + "\n"
	p := filepath.Join(dir, "x", "log.jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(in), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := expandDateTokens(dir, now); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	want := `{"at": "2027-03-07T10:01:00Z", "b": "2027-03-10T00:00:00Z", "tpl": "{{slug}}", "c": "2027-01-29T23:59:00Z"}` + "\n"
	if string(got) != want {
		t.Errorf("expanded:\n got %s\nwant %s", got, want)
	}
}

func TestExpandDateTokensRefusesABadToken(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.jsonl"), []byte(`{{at -3x}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := expandDateTokens(dir, time.Now()); err == nil || !strings.Contains(err.Error(), "a.jsonl") {
		t.Errorf("a malformed {{at}} token: err %v, want one naming the file", err)
	}
}

// The critique scenario's runs feed the Stats page's Spec flow card over
// ?range=all, which with no fixture snapshot is the last 30 days: staged a
// year from now they all still count (spec-flow-stats/TP4).
func TestCritiqueScenarioRunsStayInTheStatsWindow(t *testing.T) {
	for _, now := range []time.Time{time.Now(), time.Now().AddDate(1, 0, 0)} {
		dir := filepath.Join(t.TempDir(), "issues")
		if err := copyTree(filepath.Join(scenarioRoot(t), "critique", "tracker"), dir); err != nil {
			t.Fatal(err)
		}
		if err := expandDateTokens(dir, now); err != nil {
			t.Fatal(err)
		}
		rep, err := specflow.Load(dir, "", nil, now.AddDate(0, 0, -30), now)
		if err != nil {
			t.Fatal(err)
		}
		tot := rep.Critique.Totals
		if tot.Runs != 4 || tot.Gated != 3 {
			t.Errorf("staged at %s: %d runs (%d gated), want 4 (3 gated) as spec-flow-stats/TP4 reads", now.Format(time.DateOnly), tot.Runs, tot.Gated)
		}
	}
}

// windowedPage is a page whose numbers cover a time window ending now. The
// Stats page's ?range=all is the last 30 days when no fixture snapshot is
// older; /telemetry's ?range=all has no start.
var windowedPage = regexp.MustCompile(`^(/p/\{project\})?/(stats|telemetry)\b`)

// unboundedWindow is a query that keeps any past record in the window.
var unboundedWindow = regexp.MustCompile(`days=3650|^/telemetry\?.*range=all`)

// absDate is a pinned timestamp in a record file.
var absDate = regexp.MustCompile(`\b20\d\d-\d\d-\d\dT\d\d:\d\d`)

// Every step that opens a time-windowed page and checks its text reads its
// scenario's dated records through a window that keeps them in range on any
// date: the records are dated with {{at -Nd}}, the window has no start
// (?days=3650, /telemetry?range=all), or the scenario's fixture health
// snapshots start the Stats page's ?range=all window no later than its
// oldest record. A step checking layout only reads no record.
func TestWindowedPageScenariosDoNotRot(t *testing.T) {
	root := scenarioRoot(t)
	sessions, err := filepath.Glob(filepath.Join(root, "..", "sessions", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, sp := range sessions {
		data, err := os.ReadFile(sp)
		if err != nil {
			t.Fatal(err)
		}
		var sess struct {
			Scenario string `yaml:"scenario"`
			Steps    []struct {
				ID     string           `yaml:"id"`
				Setup  []map[string]any `yaml:"setup"`
				Act    []map[string]any `yaml:"act"`
				Checks []map[string]any `yaml:"checks"`
			} `yaml:"steps"`
		}
		if err := yaml.Unmarshal(data, &sess); err != nil || sess.Scenario == "" {
			continue
		}
		dir := filepath.Join(root, sess.Scenario)
		oldest := oldestRecord(t, dir)
		if oldest == "" {
			continue
		}
		if snap := oldestSnapshot(dir); snap != "" && snap <= oldest {
			continue
		}
		page := ""
		for _, st := range sess.Steps {
			for _, a := range append(append([]map[string]any{}, st.Setup...), st.Act...) {
				if o, ok := a["open"].(string); ok {
					page = o
				}
			}
			reads := false
			for _, c := range st.Checks {
				if _, ok := c["text_contains"]; ok {
					reads = true
				}
			}
			if !reads || !windowedPage.MatchString(page) || unboundedWindow.MatchString(page) {
				continue
			}
			t.Errorf("%s/%s reads %s over scenario %s, whose records are pinned from %s: date them {{at -Nd}} (scenario.go expandDateTokens), or the page drops them once they age out of its window", filepath.Base(sp), st.ID, page, sess.Scenario, oldest)
		}
	}
}

// oldestRecord is the oldest pinned timestamp in dir's .jsonl record files
// ("" for none).
func oldestRecord(t *testing.T, dir string) string {
	t.Helper()
	oldest := ""
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".jsonl") {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, s := range absDate.FindAllString(string(data), -1) {
			if oldest == "" || s < oldest {
				oldest = s
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return oldest
}

// oldestSnapshot is the oldest fixture health snapshot's time in dir, as
// 2006-01-02T15:04 ("" for none).
func oldestSnapshot(dir string) string {
	snaps, _ := filepath.Glob(filepath.Join(dir, "*", ".health", "snapshots", "*.json"))
	oldest := ""
	for _, s := range snaps {
		b := strings.TrimSuffix(filepath.Base(s), ".json")
		if len(b) != len("2006-01-02T1504") {
			continue
		}
		b = b[:13] + ":" + b[13:]
		if oldest == "" || b < oldest {
			oldest = b
		}
	}
	return oldest
}

func scenarioRoot(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "..", "playtest", "scenarios"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}
