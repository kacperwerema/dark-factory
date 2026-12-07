package viewer

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// A department with output_approval: lead: its outputs in review wait on
// the lead, so Needs you, HQ's count and the room's count leave them out.
func TestLeadApprovedOutputsDontWaitOnTheOwner(t *testing.T) {
	now := time.Now()
	proj := setupStatusProject(t, now)
	log := filepath.Join(proj.IssueDir, ".outputs", "outputs.jsonl")
	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, []byte(`{"op":"add","id":"o-post","date":"2026-10-28T10:00:00+01:00","department":"marketing","title":"Launch post","kind":"post","url":"https://example.test/p"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	proj.Departments = []tracker.Department{{Name: "Marketing", Systems: []string{"Marketing"}}}
	outputRows := func() int {
		n := 0
		for _, r := range needsYouRows(&proj, "", "/p/x", nil, now) {
			if r.Kind == "outputs" {
				n++
			}
		}
		return n
	}
	if n := outputRows(); n != 1 {
		t.Fatalf("owner approves: %d outputs rows, want 1", n)
	}
	proj.Departments[0].OutputApproval = "lead"
	if n := outputRows(); n != 0 {
		t.Errorf("lead approves: %d outputs rows, want 0", n)
	}
	links, hq, waits := companyShelf(&proj, "/p/x", now)
	if hq.ToReview != 0 || len(waits) != 0 || links["marketing"].ToReview != 0 {
		t.Errorf("lead approves: hq %d, waits %d, room %d; want 0", hq.ToReview, len(waits), links["marketing"].ToReview)
	}
}
