package proof

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// A proven criterion's box can still stay open: its proof is enough for the
// criteria_proven gate, but not for a tick that reads as measured. Two cases
// (queue sweep 2026-11-26, C2):
//
//   - An after-install value (prove <AC> --value "after install: <command>")
//     is a check, or a measure-after window, that the lead runs once main
//     with the change is installed. The box ticks on the lead's comment
//     "tests: after install of <version>: <AC> pass"; a comment that names
//     the AC with no verdict marks T0 (the install) and leaves it open.
//   - An after-ship value (prove <AC> --value "after ship: <check>") is a
//     check only the lead can make once the change has shipped: a release
//     pick, a check after a real clean. It is not tied to an install, so
//     the lead's comment names no version: "tests: after ship: <AC> pass"
//     (retro sweep o-20261205-0029 P1).
//   - A criterion a playtest step claims (proves: or --step) ticks only when
//     every step that claims it passed: a step that failed or hasn't run yet
//     means part of it is not shown, whatever else proves it.

var (
	// afterInstallValue is a value link's ref that records an after-install
	// check rather than a measured value.
	afterInstallValue = regexp.MustCompile(`(?i)^\s*after install:`)
	// afterInstallReport is the lead's comment after installing a build:
	// "tests: after install of <version>: AC4 pass, AC5 fail".
	afterInstallReport = regexp.MustCompile(`(?i)^\s*tests:\s*after install of\s+(\S+?):?(?:\s+(.*))?$`)
	reportWord         = regexp.MustCompile(`[A-Za-z0-9_.-]+`)
	// afterShipValue is a value link's ref that records a check the lead
	// makes after ship.
	afterShipValue = regexp.MustCompile(`(?i)^\s*after ship:`)
	// afterShipReport is the lead's comment after the check:
	// "tests: after ship: AC3 pass, AC4 fail".
	afterShipReport = regexp.MustCompile(`(?i)^\s*tests:\s*after ship:?(?:\s+(.*))?$`)
	// afterShipMark is a criterion's own named check: "(after ship: …)".
	// Read it with hasAfterShipMark, which skips inline code.
	afterShipMark = regexp.MustCompile(`(?i)\(after ship:`)
	// inlineCode is a backtick code span: quoted text, not the criterion's
	// own words.
	inlineCode = regexp.MustCompile("``.*?``|`[^`]*`")
)

// hasAfterShipMark reports whether a criterion's text names its own
// after-ship check "(after ship: …)" outside inline code: a criterion that
// quotes the mark in backticks (`(after ship: …)`) is about the mark, not
// held by it (post-mortem of the post-ship proof, A1).
func hasAfterShipMark(text string) bool {
	return afterShipMark.MatchString(inlineCode.ReplaceAllString(text, ""))
}

// IsAfterShipValue reports whether a value link's ref records a check the
// lead makes after ship ("after ship: <check>").
func IsAfterShipValue(ref string) bool { return afterShipValue.MatchString(ref) }

// IsAfterShipCriterion reports whether a criterion waits on the lead's
// after-ship check: its text names "(after ship: …)" or one of its value
// links is an after-ship value.
func IsAfterShipCriterion(text string, links []tracker.ProofLink) bool {
	if hasAfterShipMark(text) {
		return true
	}
	for _, l := range links {
		if l.Kind == tracker.ProofValue && IsAfterShipValue(l.Ref) {
			return true
		}
	}
	return false
}

// IsAfterInstallValue reports whether a value link's ref records an
// after-install check ("after install: <command>").
func IsAfterInstallValue(ref string) bool { return afterInstallValue.MatchString(ref) }

// installVerdict is what the lead's newest after-install comment says of one
// criterion.
type installVerdict struct {
	version string
	at      time.Time
	// verdict is "pass", "fail", or "" (named with no verdict: T0).
	verdict string
	// t0 is the first comment that named the criterion, the window's start.
	t0 time.Time
}

// installVerdicts reads the lead's "tests: after install of <version>: …"
// comments: each criterion id named, with the pass or fail word that follows
// it (ids before one word share it: "AC4, AC5 pass"). The newest comment
// naming an id wins.
func installVerdicts(comments []tracker.Comment, ids map[string]bool) map[string]installVerdict {
	return leadVerdicts(comments, ids, func(line string) (string, string, bool) {
		m := afterInstallReport.FindStringSubmatch(line)
		if m == nil {
			return "", "", false
		}
		return strings.TrimSuffix(m[1], ":"), m[2], true
	})
}

// shipVerdicts reads the lead's "tests: after ship: …" comments, as
// installVerdicts does, with no version.
func shipVerdicts(comments []tracker.Comment, ids map[string]bool) map[string]installVerdict {
	return leadVerdicts(comments, ids, func(line string) (string, string, bool) {
		m := afterShipReport.FindStringSubmatch(line)
		if m == nil {
			return "", "", false
		}
		return "", m[1], true
	})
}

// leadVerdicts reads each comment whose first line parse accepts: the
// version it names and the words naming ids and verdicts.
func leadVerdicts(comments []tracker.Comment, ids map[string]bool, parse func(line string) (version, words string, ok bool)) map[string]installVerdict {
	out := map[string]installVerdict{}
	for _, c := range comments {
		version, words, ok := parse(strings.TrimSpace(firstLine(c.Text)))
		if !ok {
			continue
		}
		at, ok := tracker.CommentTime(c.Date)
		if !ok {
			continue
		}
		named := map[string]string{}
		var pending []string
		for _, w := range reportWord.FindAllString(words, -1) {
			up := strings.ToUpper(strings.Trim(w, ".-"))
			switch {
			case ids[up]:
				pending = append(pending, up)
			case up == "PASS" || up == "PASSED" || up == "PASSES":
				for _, id := range pending {
					named[id] = "pass"
				}
				pending = nil
			case up == "FAIL" || up == "FAILED" || up == "FAILS":
				for _, id := range pending {
					named[id] = "fail"
				}
				pending = nil
			}
		}
		for _, id := range pending {
			if _, ok := named[id]; !ok {
				named[id] = ""
			}
		}
		for id, v := range named {
			prev, seen := out[id]
			if seen && prev.at.After(at) {
				if at.Before(prev.t0) {
					prev.t0 = at
					out[id] = prev
				}
				continue
			}
			t0 := at
			if seen && prev.t0.Before(at) {
				t0 = prev.t0
			}
			out[id] = installVerdict{version: version, at: at, verdict: v, t0: t0}
		}
	}
	return out
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// markHolds sets each criterion's Hold, and the state of its after-install
// and after-ship value links from the lead's comments.
func (r *Report) markHolds(comments []tracker.Comment) {
	ids := map[string]bool{}
	for _, c := range r.Criteria {
		ids[strings.ToUpper(c.ID)] = true
	}
	verdicts := installVerdicts(comments, ids)
	ships := shipVerdicts(comments, ids)
	for i := range r.Criteria {
		c := &r.Criteria[i]
		id := strings.ToUpper(c.ID)
		v, reported := verdicts[id]
		sv, shipReported := ships[id]
		afterInstall := afterInstallMark.MatchString(c.Text)
		afterShip := hasAfterShipMark(c.Text)
		for j := range c.Links {
			l := &c.Links[j]
			if l.Kind != tracker.ProofValue {
				continue
			}
			switch {
			case IsAfterInstallValue(l.Ref):
				afterInstall = true
				switch {
				case reported && v.verdict == "pass":
					l.Check = Check{OK: true, State: fmt.Sprintf("passed after install of %s (tests: comment of %s)", v.version, v.at.Format("2006-01-02"))}
				case reported && v.verdict == "fail":
					l.Check = Check{State: fmt.Sprintf("failed after install of %s (tests: comment of %s)", v.version, v.at.Format("2006-01-02")),
						Fix: "a failure after the install is a bugfix issue: issue-cli create"}
				case reported:
					l.Check = Check{OK: true, State: fmt.Sprintf("reported; window open since the install of %s (T0 %s)", v.version, v.t0.Format("2006-01-02"))}
				default:
					l.Check = Check{OK: true, State: "reported; checked after the install"}
				}
			case IsAfterShipValue(l.Ref):
				afterShip = true
				switch {
				case shipReported && sv.verdict == "pass":
					l.Check = Check{OK: true, State: fmt.Sprintf("passed after ship (tests: comment of %s)", sv.at.Format("2006-01-02"))}
				case shipReported && sv.verdict == "fail":
					l.Check = Check{State: fmt.Sprintf("failed after ship (tests: comment of %s)", sv.at.Format("2006-01-02")),
						Fix: "a failure after ship is a bugfix issue: issue-cli create"}
				default:
					l.Check = Check{OK: true, State: "reported; the lead checks it after ship"}
				}
			}
		}
		switch {
		case afterInstall && !(reported && v.verdict == "pass"):
			hold := fmt.Sprintf("after install: the box ticks on the lead's comment \"tests: after install of <version>: %s pass\"", c.ID)
			if reported && v.verdict == "" {
				hold += fmt.Sprintf(" (window open since %s, T0)", v.t0.Format("2006-01-02"))
			}
			c.Hold = hold
		case afterShip && !(shipReported && sv.verdict == "pass"):
			c.Hold = fmt.Sprintf("after ship: the box ticks on the lead's comment \"tests: after ship: %s pass\"", c.ID)
		default:
			c.Hold = stepHold(*c)
		}
	}
}

// afterInstallMark is a criterion's own named check: "(after install: …)".
var afterInstallMark = regexp.MustCompile(`(?i)\(after install:`)

// stepHold is why a criterion its playtest steps claim stays open: one of
// those steps hasn't passed. A stale step (no longer in its session) proves
// nothing and holds nothing.
func stepHold(c Criterion) string {
	steps := 0
	var open []string
	for _, l := range c.Links {
		if l.Kind != tracker.ProofStep || l.Stale {
			continue
		}
		steps++
		if l.Check.OK {
			continue
		}
		open = append(open, l.Ref+" ("+l.Check.State+")")
	}
	if len(open) == 0 {
		return ""
	}
	return fmt.Sprintf("%d of %d steps that claim %s passed; it ticks when %s passes too", steps-len(open), steps, c.ID, strings.Join(open, ", "))
}

// IssueAfterShipWaits is each after-ship check of a landed issue the lead
// hasn't given a verdict on yet: a criterion still open whose value link is
// an after-ship value, or whose text names "(after ship: …)". An issue not
// at a closed status gives none (the check needs the change shipped). It
// reads the issue, its sidecar and its comments, no git.
func IssueAfterShipWaits(issue *tracker.Issue, closed func(*tracker.Issue) bool) []LeadWait {
	if !closed(issue) {
		return nil
	}
	criteria := tracker.Criteria(issue.BodyRaw)
	var open []tracker.CheckboxItem
	for _, it := range criteria {
		if !it.Checked {
			open = append(open, it)
		}
	}
	if len(open) == 0 {
		return nil
	}
	var store tracker.DataStore
	if _, err := os.Stat(tracker.SidecarPath(issue.FilePath)); err == nil {
		if s, err := tracker.LoadData(issue.FilePath); err == nil {
			store = s
		}
	}
	type wait struct{ id, check string }
	var waits []wait
	ids := map[string]bool{}
	for _, it := range open {
		id := strings.ToUpper(it.ID)
		check := ""
		for _, l := range store.Proofs[id] {
			if l.Kind == tracker.ProofValue && IsAfterShipValue(l.Ref) {
				check = strings.TrimSpace(afterShipValue.ReplaceAllString(l.Ref, ""))
				break
			}
		}
		if check == "" && hasAfterShipMark(it.Text) {
			check = it.Text
		}
		if check == "" {
			continue
		}
		waits = append(waits, wait{it.ID, check})
		ids[id] = true
	}
	if len(waits) == 0 {
		return nil
	}
	comments, _ := tracker.LoadComments(issue.FilePath)
	verdicts := shipVerdicts(comments, ids)
	var out []LeadWait
	for _, w := range waits {
		if v, ok := verdicts[strings.ToUpper(w.id)]; ok && v.verdict != "" {
			continue
		}
		out = append(out, LeadWait{ID: w.id, Command: w.check, State: "after ship"})
	}
	return out
}
