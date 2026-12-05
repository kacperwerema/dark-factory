package proof

import (
	"fmt"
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
)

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
	out := map[string]installVerdict{}
	for _, c := range comments {
		m := afterInstallReport.FindStringSubmatch(strings.TrimSpace(firstLine(c.Text)))
		if m == nil {
			continue
		}
		at, ok := tracker.CommentTime(c.Date)
		if !ok {
			continue
		}
		version := strings.TrimSuffix(m[1], ":")
		named := map[string]string{}
		var pending []string
		for _, w := range reportWord.FindAllString(m[2], -1) {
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
// value links from the lead's comments.
func (r *Report) markHolds(comments []tracker.Comment) {
	ids := map[string]bool{}
	for _, c := range r.Criteria {
		ids[strings.ToUpper(c.ID)] = true
	}
	verdicts := installVerdicts(comments, ids)
	for i := range r.Criteria {
		c := &r.Criteria[i]
		id := strings.ToUpper(c.ID)
		v, reported := verdicts[id]
		afterInstall := afterInstallMark.MatchString(c.Text)
		for j := range c.Links {
			l := &c.Links[j]
			if l.Kind != tracker.ProofValue || !IsAfterInstallValue(l.Ref) {
				continue
			}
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
		}
		if !afterInstall || reported && v.verdict == "pass" {
			c.Hold = stepHold(*c)
			continue
		}
		hold := fmt.Sprintf("after install: the box ticks on the lead's comment \"tests: after install of <version>: %s pass\"", c.ID)
		if reported && v.verdict == "" {
			hold += fmt.Sprintf(" (window open since %s, T0)", v.t0.Format("2006-01-02"))
		}
		c.Hold = hold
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
