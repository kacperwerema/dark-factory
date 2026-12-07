package outputs

import (
	"strings"

	"github.com/kacperwerema/dark-factory/internal/goals"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// Output approval: who approves a department's outputs (projects.yaml
// output_approval:, on the project and on a department).
const (
	ApprovalOwner = "owner"
	ApprovalLead  = "lead"
)

// Approval is who approves the outputs of the department with key:
// the department's output_approval (Product's from its departments: entry),
// else the project's, else the owner. An unknown value counts as the owner
// (lint names it).
func Approval(p *tracker.Project, key string) string {
	if p == nil {
		return ApprovalOwner
	}
	v := ""
	if key == goals.ProductKey || key == "" {
		if p.Product != nil {
			v = p.Product.OutputApproval
		}
	} else {
		for _, d := range p.Departments {
			if DeptKey(d.Name) == key {
				v = d.OutputApproval
				break
			}
		}
	}
	if strings.TrimSpace(v) == "" {
		v = p.OutputApproval
	}
	if strings.EqualFold(strings.TrimSpace(v), ApprovalLead) {
		return ApprovalLead
	}
	return ApprovalOwner
}

// LeadApproves reports whether the department with key has output_approval:
// lead: its outputs in review wait on the lead, not the owner, and the
// lead's review needs no owner quote.
func LeadApproves(p *tracker.Project, key string) bool {
	return Approval(p, key) == ApprovalLead
}

// ValidApproval reports whether v is a value output_approval takes ("" is
// unset).
func ValidApproval(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", ApprovalOwner, ApprovalLead:
		return true
	}
	return false
}
