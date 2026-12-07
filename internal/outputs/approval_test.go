package outputs

import (
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/goals"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// Who approves: the department's output_approval wins, else the project's,
// else the owner; Product reads its own departments: entry.
func TestApprovalDepartmentWinsOverProject(t *testing.T) {
	p := project(t)
	if Approval(p, "marketing") != ApprovalOwner || LeadApproves(p, goals.ProductKey) {
		t.Fatal("unset should be the owner")
	}
	p.OutputApproval = "lead"
	if !LeadApproves(p, "marketing") || !LeadApproves(p, goals.ProductKey) {
		t.Error("project lead should reach every department")
	}
	p.Departments[0].OutputApproval = "owner"
	p.Product = &tracker.Department{Name: "Product", OutputApproval: "owner"}
	if LeadApproves(p, "marketing") || LeadApproves(p, goals.ProductKey) {
		t.Error("a department's owner should win over the project's lead")
	}
	p.OutputApproval = ""
	p.Departments[0].OutputApproval = " Lead "
	if !LeadApproves(p, "marketing") || LeadApproves(p, goals.ProductKey) {
		t.Error("only Marketing's lead approves")
	}
	p.Departments[0].OutputApproval = "ceo"
	if LeadApproves(p, "marketing") || ValidApproval("ceo") || !ValidApproval("") || !ValidApproval("LEAD") {
		t.Error("an unknown value counts as the owner and is invalid")
	}
}

// The lead's review needs no owner quote only where output_approval: lead.
func TestReviewWithoutQuoteOnlyWhereTheLeadApproves(t *testing.T) {
	p := project(t)
	o, err := Add(p, AddInput{Department: "marketing", Title: "Post", Kind: "post", URL: "https://acme.example/p"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Review(p, o.ID, StateApproved, "", "lead review", "lead-acme", now); err == nil || !strings.Contains(err.Error(), "--quote") {
		t.Fatalf("owner-approved department without a quote: %v", err)
	}
	p.Departments[0].OutputApproval = "lead"
	got, err := Review(p, o.ID, StateApproved, "", "lead review", "lead-acme", now)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateApproved || got.ReviewedBy != "lead-acme" || got.Quote != "" {
		t.Errorf("reviewed = %+v", got)
	}
	if err := ApprovedError([]*Output{got}, "", ""); err != nil {
		t.Errorf("outputs_approved after the lead's approval: %v", err)
	}
}
