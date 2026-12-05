package main

import (
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/health"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// healthTree is every file under root's .health dir and its content, so a
// test can tell a refused command wrote nothing.
func healthTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	dir := filepath.Join(root, ".health")
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		tree[strings.TrimPrefix(p, dir)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// A dismiss without the owner's words, without an id or with an id the
// review lacks is refused and leaves .health as it was; one with a quote
// marks the recommendation dismissed; a filed one is never dismissed.
func TestHealthReviewDismiss(t *testing.T) {
	proj, root := makeCIFixture(t, "")
	ctx, _, _ := newTestContext(proj, false)
	if err := runHealth(ctx, []string{"snapshot"}); err != nil {
		t.Fatal(err)
	}
	rec := func(id, title string) health.Recommendation {
		return health.Recommendation{ID: id, Kind: "config", Title: title, Effort: "S", ExpectedEffect: "nothing breaks",
			Evidence: []health.Evidence{{Path: "workflow.yaml", Shows: "the config"}}}
	}
	data, _ := json.Marshal(health.Opinion{Score: 70, Assessment: strings.Repeat("fine ", 70),
		Recommendations: []health.Recommendation{rec("R1", "Keep the workflow small"), rec("R2", "Split the store")}})
	review := filepath.Join(t.TempDir(), "review.json")
	os.WriteFile(review, data, 0o644)
	ctx, _, _ = newTestContext(proj, false)
	if err := runHealth(ctx, []string{"review", "record", review}); err != nil {
		t.Fatal(err)
	}
	before := healthTree(t, root)
	issuesBefore, _ := tracker.LoadIssues(proj.IssueDir)

	for _, c := range []struct {
		args  []string
		want  string
		usage bool
	}{
		{nil, "health review dismiss needs a recommendation id (R1)", true},
		{[]string{"R2"}, "needs the owner's approval", false},
		{[]string{"R9", "--quote", "drop it"}, "has no R9 (it has R1, R2)", false},
	} {
		ctx, _, _ = newTestContext(proj, false)
		err := runHealth(ctx, append([]string{"review", "dismiss"}, c.args...))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("dismiss %v: err = %v, want %q", c.args, err, c.want)
		}
		if _, ok := err.(*usageError); ok != c.usage {
			t.Errorf("dismiss %v: usage error %v, want %v", c.args, ok, c.usage)
		}
		if after := healthTree(t, root); !maps.Equal(before, after) {
			t.Errorf("dismiss %v was refused but changed .health", c.args)
		}
	}
	if after, _ := tracker.LoadIssues(proj.IssueDir); len(after) != len(issuesBefore) {
		t.Errorf("a refused dismiss created issues: %d before, %d after", len(issuesBefore), len(after))
	}

	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.Local)
	ctx, stdout, _ := newTestContext(proj, false)
	ctx.Now = func() time.Time { return now }
	if err := runHealth(ctx, []string{"review", "dismiss", "r2", "--quote", "drop it", "--reason", "the store is fine"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, stdout.String(), "✓ Dismissed R2: Split the store")
	o, _ := health.LatestOpinion(root, time.Time{})
	if r := o.Recommendation("R2"); r == nil || r.State != health.StateDismissed || r.Reason != "the store is fine" || r.Decided != "2026-12-01T09:00" {
		t.Fatalf("R2 after dismiss: %+v", r)
	}

	// Without --reason the owner's words are the reason; dismissing R2 again
	// rewrites it (existing behaviour: only a filed one is refused).
	ctx, _, _ = newTestContext(proj, false)
	ctx.Now = func() time.Time { return now }
	if err := runHealth(ctx, []string{"review", "dismiss", "R2", "--quote", "not now"}); err != nil {
		t.Fatalf("dismissing R2 again: %v", err)
	}
	o, _ = health.LatestOpinion(root, time.Time{})
	if r := o.Recommendation("R2"); r.State != health.StateDismissed || r.Reason != "not now" {
		t.Fatalf("R2 after a second dismiss: %+v", r)
	}

	ctx, _, _ = newTestContext(proj, false)
	if err := runHealth(ctx, []string{"review", "file", "R1", "--quote", "go ahead"}); err != nil {
		t.Fatal(err)
	}
	before = healthTree(t, root)
	ctx, _, _ = newTestContext(proj, false)
	if err := runHealth(ctx, []string{"review", "dismiss", "R1", "--quote", "drop it"}); err == nil || !strings.Contains(err.Error(), "R1 is already filed as keep-the-workflow-small") {
		t.Fatalf("dismissing a filed recommendation: %v", err)
	}
	if after := healthTree(t, root); !maps.Equal(before, after) {
		t.Error("the refused dismiss of a filed recommendation changed .health")
	}
}
