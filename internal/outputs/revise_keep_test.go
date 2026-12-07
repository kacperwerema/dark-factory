package outputs

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A revise the approver asked for keeps the approval with their words on
// record (reported 2026-12-05 from another project: a revise after push needed a
// second approval); a plain revise still reopens review.
func TestReviseKeepApproval(t *testing.T) {
	p := project(t)
	src := filepath.Join(t.TempDir(), "post.md")
	writeFile(t, src, "# Post\n\nv1\n")
	o, err := Add(p, AddInput{Department: "marketing", Title: "Post", Kind: "report", File: src}, now)
	if err != nil {
		t.Fatal(err)
	}
	keep := ReviseOptions{KeepApproval: true, Quote: "fix the date, then publish"}
	writeFile(t, src, "# Post\n\nv2\n")
	if _, err := ReviseWith(p, o.ID, src, "", "agent", now, keep); err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Errorf("keep on an output in review = %v", err)
	}
	if _, err := Review(p, o.ID, StateApproved, "ok", "on the shelf", "owner", now); err != nil {
		t.Fatal(err)
	}
	if _, err := ReviseWith(p, o.ID, src, "", "agent", now, ReviseOptions{KeepApproval: true}); err == nil || !strings.Contains(err.Error(), "--quote") {
		t.Errorf("keep without a quote = %v", err)
	}
	o2, err := ReviseWith(p, o.ID, src, "date fixed", "agent", now.Add(time.Hour), keep)
	if err != nil {
		t.Fatal(err)
	}
	if o2.Version() != 2 || o2.State != StateApproved || o2.Versions[1].Quote != keep.Quote {
		t.Fatalf("kept revise = state %s v%d %+v", o2.State, o2.Version(), o2.Versions)
	}
	at := now.Add(48 * time.Hour)
	if _, err := Queue(p, o.ID, at, "", "agent", now); err != nil {
		t.Fatal(err)
	}
	writeFile(t, src, "# Post\n\nv3\n")
	o3, err := ReviseWith(p, o.ID, src, "", "agent", now.Add(2*time.Hour), keep)
	if err != nil {
		t.Fatal(err)
	}
	if o3.State != StateQueued || !o3.Planned.Equal(at) {
		t.Errorf("kept revise of a queued output = %s planned %v", o3.State, o3.Planned)
	}
	writeFile(t, src, "# Post\n\nv4\n")
	o4, err := Revise(p, o.ID, src, "", "agent", now.Add(3*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if o4.State != StateReview || !o4.Planned.IsZero() {
		t.Errorf("plain revise = %s planned %v, want review", o4.State, o4.Planned)
	}
	if _, err := Publish(p, o.ID, "", "agent", now); err == nil {
		t.Error("publish after a plain revise passed")
	}
}
