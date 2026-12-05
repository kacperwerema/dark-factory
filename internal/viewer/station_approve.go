package viewer

import (
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The stamp's choices (G64): the required approvals of the status, the
// approve-then choice under a handoff status, and the optional approvals,
// each in its own fold. They come from issueApprovals and approveThenFor, as
// approvals.json does, and all post to the same POST …/approve.

// WbStampOption is one choice on the stamp. Then is the follow-up approval
// the choice queues ("" for a plain approval). CTA names an optional one's
// fold.
type WbStampOption struct {
	Status, Then string
	Label, CTA   string
	Checked      bool
}

// One reports whether the stamp has a single choice (a checkbox, not radios).
func (s *WbStamp) One() bool { return len(s.Options)+len(s.Optional) == 1 }

// stampOptions lists the stamp's choices: required first, in gateTargets'
// order, each with its approve-then under it; then the optional ones.
func stampOptions(wf *tracker.WorkflowConfig, issue *tracker.Issue, targets []string, optional []OptionalApproval) (required, opt []WbStampOption) {
	var then map[string]string
	if wf != nil {
		then = approveThenFor(wf, targets)
	}
	for _, t := range targets {
		on := strings.EqualFold(issue.HumanApproval, t)
		next := then[t]
		queued := next != "" && strings.EqualFold(issue.QueuedApproval, next)
		required = append(required, WbStampOption{Status: t, Label: "I approve the move to " + t, Checked: on && !queued})
		if next != "" {
			required = append(required, WbStampOption{Status: t, Then: next, Label: "I approve " + t + ", and then " + next, Checked: on && queued})
		}
	}
	for _, o := range optional {
		cta := o.CTALabel
		if cta == "" {
			cta = "Divert to " + o.Status
			if o.Description != "" {
				cta += ": " + o.Description
			}
		}
		opt = append(opt, WbStampOption{Status: o.Status, Label: "I approve the move to " + o.Status, CTA: cta,
			Checked: strings.EqualFold(issue.HumanApproval, o.Status)})
	}
	return required, opt
}
