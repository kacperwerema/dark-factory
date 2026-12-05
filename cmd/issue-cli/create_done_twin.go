package main

import (
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/memory"
	"github.com/kacperwerema/dark-factory/internal/outputs"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// A new issue that repeats a done one: a sweep follow-up filed twice
// (retro sweep o-20261120-3387 item N4, cause C5: queue items 444 and 445
// re-filed two follow-ups of report f9bc that had shipped three days
// before). create warns and names the done issue; it never refuses, since
// a follow-up to a done issue is often what was meant.

// twinMinShared: a done issue's title is a twin when it
// shares at least twinMinShared (5) of the new title's words and at least
// half of the shorter title's words (memory.Words: stop words, short words
// and plurals folded). 444 shares 7 of 11, 445 5 of 10. twinMaxShown
// caps the warning's list.
const (
	twinMinShared = 5
	twinMaxShown  = 3
	// twinMinPrefix: a title of at least this many words that is the start
	// of a done issue's title (or the done title the start of the new one)
	// is a twin, however few words that is: "Bench run restarts a worker at
	// a session: fresh status" (11-29) began the title of the issue that
	// shipped it on 11-26.
	twinMinPrefix = 3
)

// twinHead is how much of a body's start names its source: the brief's
// first lines ("From the sweep report f9bc (…), item 1: …").
const twinHead = 600

var (
	twinOutputID  = regexp.MustCompile(`\bo-\d{8}-([0-9a-f]{4})\b`)
	twinShortID   = regexp.MustCompile(`(?i)\breport ([0-9a-f]{4})\b`)
	twinReportRef = regexp.MustCompile(`(?i)\breport ([a-z0-9][a-z0-9-]*/[a-z0-9-]+)`)
	// twinIssueRef: a finding of another issue, "From <slug>, ## Chore,
	// finding 3" or "Found by <slug> (## Chore, finding 3)".
	twinIssueRef = regexp.MustCompile(`(?i)\b(?:from|by) ([a-z0-9][a-z0-9-]*/[a-z0-9][a-z0-9-]*)`)
	twinItem     = regexp.MustCompile(`(?i)\b(?:item|follow-up|finding) #?([a-z]?\d+)\b`)
)

// twinSource is the sweep source a body's first lines name, as
// "<id's last 4 hex>#<item>": an output id (o-20261117-f9bc), its short
// form (report f9bc) or the report issue's slug, which reportHex maps to
// its output; or "<slug>#<item>" for another issue's finding ("Found by
// <slug> (## Chore, finding 3)"). "" when the start names no source or no
// item.
func twinSource(body string, reportHex map[string]string) string {
	head := body
	if len(head) > twinHead {
		head = head[:twinHead]
	}
	item := twinItem.FindStringSubmatch(head)
	if item == nil {
		return ""
	}
	hex := ""
	if m := twinOutputID.FindStringSubmatch(head); m != nil {
		hex = m[1]
	} else if m := twinShortID.FindStringSubmatch(head); m != nil {
		hex = strings.ToLower(m[1])
	} else if m := twinReportRef.FindStringSubmatch(head); m != nil {
		hex = reportHex[strings.ToLower(m[1])]
	} else if m := twinIssueRef.FindStringSubmatch(head); m != nil {
		ref := strings.ToLower(m[1])
		if hex = reportHex[ref]; hex == "" {
			hex = ref
		}
	}
	if hex == "" {
		return ""
	}
	return hex + "#" + strings.ToUpper(item[1])
}

// reportHexes maps each output's issue slug to its id's last 4 hex, so a
// body naming the report issue finds the same source as one naming the
// output.
func reportHexes(proj *tracker.Project) map[string]string {
	list, _ := outputs.Load(proj)
	out := map[string]string{}
	for _, o := range list {
		if o.Issue == "" {
			continue
		}
		if m := twinOutputID.FindStringSubmatch(o.ID); m != nil {
			out[strings.ToLower(o.Issue)] = m[1]
		}
	}
	return out
}

// doneTwin is a done issue the new one may repeat, and why; or, Open, an
// open issue filed from the same source.
type doneTwin struct {
	Slug   string
	Source string // the shared sweep source, "" when only the title matched
	Shared int    // title words shared with the new title
	Of     int    // words in the new title
	Prefix bool   // one title is the start of the other (twinMinPrefix)
	Open   string // the open issue's status, "" for a done one
}

// titlePrefix reports whether the shorter of two titles' words, at least
// twinMinPrefix of them, is the start of the longer.
func titlePrefix(a, b []string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(a) < twinMinPrefix {
		return false
	}
	for i, w := range a {
		if b[i] != w {
			return false
		}
	}
	return true
}

// titleShared is how many words two titles share, when that is enough to
// call them the same work (see twinMinShared), else 0.
func titleShared(a, b []string) int {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	in := map[string]bool{}
	for _, w := range b {
		in[w] = true
	}
	n := 0
	for _, w := range a {
		if in[w] {
			n++
		}
	}
	short := min(len(a), len(b))
	if n < twinMinShared || 2*n < short {
		return 0
	}
	return n
}

// findDoneTwins are the done issues a new issue (title, body) may repeat:
// the same sweep source and item first, then a title prefix, then the
// most shared title words. An open issue from the same source and item
// (a child already filed for that finding) comes after them, marked Open;
// a closed one that is not done (parked, a closed duplicate) never counts.
func findDoneTwins(proj *tracker.Project, issues []*tracker.Issue, slug, title, body string) []doneTwin {
	hexes := reportHexes(proj)
	src := twinSource(body, hexes)
	words := memory.Words(title)
	closed := tracker.ClosedIssueFunc(proj)
	var out []doneTwin
	for _, is := range issues {
		if is.Slug == slug {
			continue
		}
		done := proj.IssueDone(is)
		if !done && (src == "" || closed(is)) {
			continue
		}
		t := doneTwin{Slug: is.Slug, Of: len(words)}
		if src != "" && twinSource(is.BodyRaw, hexes) == src {
			t.Source = src
		}
		if !done {
			if t.Source != "" {
				t.Open = is.Status
				out = append(out, t)
			}
			continue
		}
		other := memory.Words(is.Title)
		t.Shared = titleShared(words, other)
		if titlePrefix(words, other) {
			t.Prefix = true
			t.Shared = min(len(words), len(other))
		}
		if t.Source != "" || t.Shared > 0 {
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Open == "") != (out[j].Open == "") {
			return out[i].Open == ""
		}
		if (out[i].Source != "") != (out[j].Source != "") {
			return out[i].Source != ""
		}
		if out[i].Prefix != out[j].Prefix {
			return out[i].Prefix
		}
		if out[i].Shared != out[j].Shared {
			return out[i].Shared > out[j].Shared
		}
		return out[i].Slug < out[j].Slug
	})
	return out
}

// warnDoneTwins prints create's warning for the done issues the new issue
// display may repeat, then for the open ones filed from the same source;
// nothing when there are none.
func warnDoneTwins(w io.Writer, display string, twins []doneTwin) {
	var done, open []doneTwin
	for _, t := range twins {
		if t.Open != "" {
			open = append(open, t)
		} else {
			done = append(done, t)
		}
	}
	if len(done) > 0 {
		fmt.Fprintf(w, "  ⚠ A done issue may already hold this; check what it shipped before building:\n")
		printTwins(w, done)
		fmt.Fprintf(w, "  If it does: issue-cli close %s --fixed-by %s\n", display, done[0].Slug)
	}
	if len(open) > 0 {
		fmt.Fprintf(w, "  ⚠ An open issue was already filed from the same source:\n")
		printTwins(w, open)
		fmt.Fprintf(w, "  If it is the same work: issue-cli close %s --duplicate-of %s\n", display, open[0].Slug)
	}
}

// printTwins lists twins with why each matched, at most twinMaxShown.
func printTwins(w io.Writer, twins []doneTwin) {
	for i, t := range twins {
		if i == twinMaxShown {
			fmt.Fprintf(w, "    … and %d more\n", len(twins)-twinMaxShown)
			break
		}
		var why []string
		if t.Open != "" {
			why = append(why, t.Open)
		}
		if t.Source != "" {
			ref, item, _ := strings.Cut(t.Source, "#")
			if strings.Contains(ref, "/") {
				why = append(why, fmt.Sprintf("same source (%s, finding %s)", ref, item))
			} else {
				why = append(why, fmt.Sprintf("same sweep source (report %s, item %s)", ref, item))
			}
		}
		switch {
		case t.Prefix:
			why = append(why, fmt.Sprintf("one title starts the other (%d words)", t.Shared))
		case t.Shared > 0:
			why = append(why, fmt.Sprintf("%d of %d title words", t.Shared, t.Of))
		}
		fmt.Fprintf(w, "    - %s: %s\n", t.Slug, strings.Join(why, ", "))
	}
}
