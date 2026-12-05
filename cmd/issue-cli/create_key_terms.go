package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/memory"
	"github.com/kacperwerema/dark-factory/internal/queue"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// A new issue that repeats open work in other words: the done-twin
// warning (create_done_twin.go) reads done issues, and open ones only from
// the same sweep source. A replay of it over the board on 2026-11-29 found
// 26 of the 32 recorded duplicates (duplicate_of:, fixed_by:) missed, most
// of them re-filings of an issue still open then. create also warns when
// the new title's distinctive words are in an open or done issue's title,
// an active queue idea or a line of the changelog's ## Unreleased.

// Tuned on that replay: 3 of the 6 rarest title words, each in at most 3%
// of the board's titles, caught 13 of the 32 duplicates and warned on 9 of
// the last 100 issues that were not; 2 of the 4 rarest warned on 32.
const (
	keyTermsKept = 6 // the new title's rarest words kept as key terms
	keyTermsNeed = 3 // key terms a candidate must hold
	// keyTermMaxShare: a key term is in at most this % of the board's
	// titles, and never fewer than keyTermMinDF (a small board has every
	// word rare).
	keyTermMaxShare = 3
	keyTermMinDF    = 2
	// keyTermLineHead is how much of an Unreleased line without a bold
	// title is read.
	keyTermLineHead = 300
)

var (
	keyTermBold = regexp.MustCompile(`\*\*(.+?)\*\*`)
	keyTermSlug = regexp.MustCompile(`\(([a-z0-9][a-z0-9-]*/[a-z0-9][a-z0-9-]*)\)`)
)

// keyTermMatch is work a new title's key terms point at: an issue (Slug,
// Status, Done), an active queue idea (Item) or an Unreleased line (Line,
// with the Slug it names, if any).
type keyTermMatch struct {
	Slug, Status string
	Done         bool
	Item         int
	Idea         string
	Line         string
	Shared       []string // the key terms it holds, rarest first
	rarity       int      // the shared terms' title counts, summed
}

// keyTerms are title's words held by few board titles (df counts them),
// the keyTermsKept rarest.
func keyTerms(title string, df map[string]int, titles int) []string {
	maxDF := max(keyTermMinDF, titles*keyTermMaxShare/100)
	var out []string
	for _, w := range memory.Words(title) {
		if df[w] <= maxDF {
			out = append(out, w)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return df[out[i]] < df[out[j]] })
	if len(out) > keyTermsKept {
		out = out[:keyTermsKept]
	}
	return out
}

// sharedTerms are the terms text holds, nil when fewer than keyTermsNeed.
func sharedTerms(terms []string, text string) []string {
	in := map[string]bool{}
	for _, w := range memory.Words(text) {
		in[w] = true
	}
	var out []string
	for _, w := range terms {
		if in[w] {
			out = append(out, w)
		}
	}
	if len(out) < keyTermsNeed {
		return nil
	}
	return out
}

// unreleasedLines are the entries under the changelog's ## Unreleased:
// the project's cmd/issue-cli/CHANGELOG.md, else its CHANGELOG.md. None
// when neither is there.
func unreleasedLines(proj *tracker.Project) []string {
	var data []byte
	for _, p := range []string{filepath.Join("cmd", "issue-cli", "CHANGELOG.md"), "CHANGELOG.md"} {
		if b, err := os.ReadFile(filepath.Join(proj.Root(), p)); err == nil {
			data = b
			break
		}
	}
	var out []string
	in := false
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "## ") {
			// The heading as a line: the preamble's prose mentions it too.
			in = strings.TrimSpace(line) == "## Unreleased"
			continue
		}
		if in && strings.HasPrefix(line, "- ") {
			out = append(out, strings.TrimPrefix(line, "- "))
		}
	}
	return out
}

// unreleasedText is what of an Unreleased line is matched: its bold title,
// else its start.
func unreleasedText(line string) string {
	if m := keyTermBold.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	if len(line) > keyTermLineHead {
		return line[:keyTermLineHead]
	}
	return line
}

// findKeyTermMatches is the work a new issue (slug, title) may repeat by
// its title's key terms, best first: open and done issues (closed ones
// that are not done never count), active queue ideas and Unreleased
// lines. skip are slugs already warned about.
func findKeyTermMatches(proj *tracker.Project, issues []*tracker.Issue, slug, title string, skip map[string]bool) ([]string, []keyTermMatch) {
	df := map[string]int{}
	for _, is := range issues {
		for _, w := range memory.Words(is.Title) {
			df[w]++
		}
	}
	terms := keyTerms(title, df, len(issues))
	if len(terms) < keyTermsNeed {
		return terms, nil
	}
	rarity := func(ws []string) int {
		n := 0
		for _, w := range ws {
			n += df[w]
		}
		return n
	}
	closed := tracker.ClosedIssueFunc(proj)
	var out []keyTermMatch
	for _, is := range issues {
		if is.Slug == slug || skip[is.Slug] {
			continue
		}
		done := proj.IssueDone(is)
		if !done && closed(is) {
			continue
		}
		if sh := sharedTerms(terms, is.Title); sh != nil {
			out = append(out, keyTermMatch{Slug: is.Slug, Status: is.Status, Done: done, Shared: sh, rarity: rarity(sh)})
		}
	}
	if q, err := queue.Load(proj.IssueDir); err == nil {
		for _, it := range q.Items {
			if it.Slug != "" || it.Idea == "" || !it.Active() {
				continue
			}
			if sh := sharedTerms(terms, it.Idea); sh != nil {
				out = append(out, keyTermMatch{Item: it.ID, Status: it.State, Idea: it.Idea, Shared: sh, rarity: rarity(sh)})
			}
		}
	}
	for _, line := range unreleasedLines(proj) {
		text := unreleasedText(line)
		sh := sharedTerms(terms, text)
		if sh == nil {
			continue
		}
		m := keyTermMatch{Line: text, Shared: sh, rarity: rarity(sh)}
		if s := keyTermSlug.FindStringSubmatch(line); s != nil {
			m.Slug = s[1]
		}
		if skip[m.Slug] {
			continue
		}
		out = append(out, m)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if len(out[i].Shared) != len(out[j].Shared) {
			return len(out[i].Shared) > len(out[j].Shared)
		}
		return out[i].rarity < out[j].rarity
	})
	return terms, out
}

// warnKeyTerms prints create's key-term warning: the best twinMaxShown
// matches and the line for the best; nothing when there are none.
func warnKeyTerms(w io.Writer, display string, terms []string, matches []keyTermMatch) {
	if len(matches) == 0 {
		return
	}
	fmt.Fprintf(w, "  ⚠ Work on the board shares this title's key terms (%s):\n", strings.Join(terms, ", "))
	for i, m := range matches {
		if i == twinMaxShown {
			fmt.Fprintf(w, "    … and %d more\n", len(matches)-twinMaxShown)
			break
		}
		why := fmt.Sprintf("%d of %d key terms (%s)", len(m.Shared), len(terms), strings.Join(m.Shared, ", "))
		switch {
		case m.Line != "":
			ref := ""
			if m.Slug != "" {
				ref = " (" + m.Slug + ")"
			}
			fmt.Fprintf(w, "    - Unreleased: %q%s: %s\n", truncateRunes(m.Line, 80), ref, why)
		case m.Item != 0:
			fmt.Fprintf(w, "    - queue item %d (%s): %q: %s\n", m.Item, m.Status, truncateRunes(m.Idea, 80), why)
		default:
			fmt.Fprintf(w, "    - %s (%s): %s\n", m.Slug, m.Status, why)
		}
	}
	best := matches[0]
	switch {
	case best.Item != 0:
		fmt.Fprintf(w, "  If this files that idea: issue-cli queue link %d %s (the lead's)\n", best.Item, display)
	case best.Slug == "":
		fmt.Fprintf(w, "  If it already shipped: close %s with the issue that shipped it (--fixed-by <slug>)\n", display)
	case best.Done || best.Line != "":
		fmt.Fprintf(w, "  If it already shipped: issue-cli close %s --fixed-by %s\n", display, best.Slug)
	default:
		fmt.Fprintf(w, "  If it is the same work: issue-cli close %s --duplicate-of %s\n", display, best.Slug)
	}
}
