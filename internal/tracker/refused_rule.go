package tracker

import (
	"errors"
	"strings"
)

// ApprovalRule is the rule id a refusal for a missing human approval logs.
const ApprovalRule = "require_human_approval"

// RefusedRuleError is a refusal by one workflow rule: the error the rule
// gave, with the rule's id beside it for the clilog record (Record.Rule).
// Its message is the wrapped error's, byte for byte, and errors.Is/As see
// through it.
type RefusedRuleError struct {
	Rule string
	Err  error
}

func (e *RefusedRuleError) Error() string { return e.Err.Error() }

func (e *RefusedRuleError) Unwrap() error { return e.Err }

// refusedBy wraps err as a refusal by rule; nil stays nil, and an error that
// already names its rule keeps it.
func refusedBy(rule string, err error) error {
	if err == nil {
		return nil
	}
	var have *RefusedRuleError
	if errors.As(err, &have) {
		return err
	}
	return &RefusedRuleError{Rule: strings.TrimSpace(rule), Err: err}
}

// RefusingRule is the id of the rule that refused err: the rule a
// RefusedRuleError names, else require_human_approval for a missing
// approval, else "".
func RefusingRule(err error) string {
	if err == nil {
		return ""
	}
	var r *RefusedRuleError
	if errors.As(err, &r) {
		return r.Rule
	}
	var approval *ApprovalMissingError
	if errors.As(err, &approval) || errors.Is(err, ErrApprovalMissing) {
		return ApprovalRule
	}
	return ""
}
