package main

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

var searchCommand = &Command{
	Name:      "search",
	ShortHelp: "Search issues by regex/text (--comments: their comments too)",
	LongHelp: `Search issue title, body, and status with case-insensitive regex.

--comments also lists, after those, the issues where only a comment matches,
each with its newest matching comments (#id, day, author, the text around the
match). Use it for a test that was red once and green on the re-run: an
earlier sighting is often only in a tests: comment. Without the flag a last
line counts those issues. With --json, --comments adds them to the array,
each with comment_hits.

Examples:
  issue-cli search "heat"
  issue-cli search "foo|bar"
  issue-cli search --comments TestSomethingFlaky`,
	Run: runSearch,
}

func init() {
	registerCommand(searchCommand)
}

// commentHit is one matching comment of an issue found by its comments alone.
type commentHit struct {
	ID     int    `json:"id"`
	Date   string `json:"date"`
	Author string `json:"author,omitempty"`
	Text   string `json:"text"`
}

// commentMatch is an issue whose title, body and status don't match but a
// comment does; Hits are newest first.
type commentMatch struct {
	*tracker.Issue
	Hits []commentHit `json:"comment_hits"`
}

// searchHitsShown is how many comments one issue's row lists.
const searchHitsShown = 3

func runSearch(ctx *Context, args []string) error {
	fs := newFlagSet("search", ctx)
	inComments := fs.Bool("comments", false, "also list issues where only a comment matches")
	if err := parseFlagsArgs(ctx, fs, args, minArgs(1, fmt.Errorf("search requires <query>\n\nExample:\n  issue-cli search \"heat\""))); err != nil {
		return err
	}
	rest := fs.Args()
	query := strings.Join(rest, " ")

	issues, err := tracker.LoadIssues(ctx.Project.IssueDir)
	if err != nil {
		return fmt.Errorf("cannot load issues: %w", err)
	}

	normalized := strings.ReplaceAll(query, `\|`, "|")
	re, err := regexp.Compile("(?i)" + normalized)
	if err != nil {
		re = regexp.MustCompile("(?i)" + regexp.QuoteMeta(query))
	}
	var matches []*tracker.Issue
	var only []commentMatch
	for _, issue := range issues {
		if re.MatchString(issue.Title) ||
			re.MatchString(issue.BodyRaw) ||
			re.MatchString(issue.Status) {
			matches = append(matches, issue)
		} else if hits := commentHits(issue, re); len(hits) > 0 {
			only = append(only, commentMatch{issue, hits})
		}
	}

	if ctx.JSONOutput {
		if !*inComments {
			return writeJSON(ctx.Stdout, matches)
		}
		rows := make([]any, 0, len(matches)+len(only))
		for _, issue := range matches {
			rows = append(rows, issue)
		}
		for _, m := range only {
			rows = append(rows, m)
		}
		return writeJSON(ctx.Stdout, rows)
	}
	if len(matches) == 0 {
		fmt.Fprintf(ctx.Stdout, "No issues matching \"%s\"\n", query)
	} else {
		fmt.Fprintf(ctx.Stdout, "== Search: \"%s\" (%d results) ==\n", query, len(matches))
	}
	for _, issue := range matches {
		fmt.Fprintf(ctx.Stdout, "  [%-13s] %-45s %s\n", issue.Status, issue.Slug, issue.System)
	}
	if len(only) == 0 {
		return nil
	}
	if !*inComments {
		fmt.Fprintf(ctx.Stdout, "%d %s only in a comment: issue-cli search --comments %s\n",
			len(only), pluralWord(len(only), "more issue matches", "more issues match"), shell.Quote(query))
		return nil
	}
	fmt.Fprintf(ctx.Stdout, "== In comments only: %d %s ==\n", len(only), pluralWord(len(only), "issue", "issues"))
	for _, m := range only {
		fmt.Fprintf(ctx.Stdout, "  [%-13s] %-45s %s\n", m.Status, m.Slug, m.System)
		for i, h := range m.Hits {
			if i == searchHitsShown {
				fmt.Fprintf(ctx.Stdout, "      +%d more\n", len(m.Hits)-i)
				break
			}
			by := ""
			if h.Author != "" {
				by = " " + h.Author
			}
			fmt.Fprintf(ctx.Stdout, "      #%d %s%s: %s\n", h.ID, tracker.CommentDay(h.Date), by, excerpt(h.Text, re))
		}
	}
	return nil
}

// commentHits are the issue's comments whose current text matches, newest
// first.
func commentHits(issue *tracker.Issue, re *regexp.Regexp) []commentHit {
	var hits []commentHit
	comments := issue.Comments()
	for i := len(comments) - 1; i >= 0; i-- {
		if c := comments[i]; re.MatchString(c.Text) {
			hits = append(hits, commentHit{ID: c.ID, Date: c.Date, Author: tracker.CommentAuthor(c), Text: c.Text})
		}
	}
	return hits
}

// excerpt is the text around re's first match on one line, cut at 60 runes
// before it and 120 from its start.
func excerpt(text string, re *regexp.Regexp) string {
	loc := re.FindStringIndex(text)
	if loc == nil {
		return oneLineText(text, 120)
	}
	before, after := []rune(text[:loc[0]]), []rune(text[loc[0]:])
	pre := ""
	if len(before) > 60 {
		before, pre = before[len(before)-60:], "…"
	}
	post := ""
	if len(after) > 120 {
		after, post = after[:120], "…"
	}
	return pre + strings.Join(strings.Fields(string(before)+string(after)), " ") + post
}
