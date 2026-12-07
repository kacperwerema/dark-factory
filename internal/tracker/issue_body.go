package tracker

import (
	"fmt"

	"os"

	"sort"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/shell"
)

// sectionsOwning returns the sections of body that a block opening with h
// belongs to: same title at h's own level, or, with none there, at a
// shallower one. A deeper heading of that title is a different section (a
// "### Clarify" inside "## Design" is not the "## Clarify" section).
func sectionsOwning(body string, h headingMatch) []headingMatch {
	var own, shallower []headingMatch
	for _, m := range findHeadingMatches(body, h.Key) {
		switch {
		case m.Level == h.Level:
			own = append(own, m)
		case m.Level < h.Level:
			shallower = append(shallower, m)
		}
	}
	if len(own) > 0 {
		return own
	}
	return shallower
}

func AppendIssueBodyToSection(body, section, text string, force bool) (string, bool, error) {
	text = stripLeadingHeading(collapseLeadingHeading(text), section)
	matches := findHeadingMatches(body, section)
	if len(matches) > 1 && !force {
		var labels []string
		for _, match := range matches {
			labels = append(labels, fmt.Sprintf("%s (line %d)", match.Line, match.StartLine+1))
		}
		return body, false, fmt.Errorf("multiple matching sections for %q: %s\n\nRerun with --force to merge into the first matching section%s", section, strings.Join(labels, ", "), dropCopiesHint(body, section))
	}
	if len(matches) > 1 {
		nextBody, changed := appendContentToMatch(body, matches[0], text)
		return nextBody, changed, nil
	}
	if len(matches) == 1 {
		nextBody, changed := appendContentToMatch(body, matches[0], text)
		return nextBody, changed, nil
	}

	nextBody, changed := appendToSection(body, section, text)
	return nextBody, changed, nil
}

// stripLeadingHeading drops text's first non-blank line when it is a heading
// titled section, so `append --section X` with a body that opens with "## X"
// does not write the heading a second time.
func stripLeadingHeading(text, section string) string {
	trimmed := strings.TrimLeft(text, " \t\r\n")
	first, rest, _ := strings.Cut(trimmed, "\n")
	if _, title, ok := parseHeadingLine(first); ok && normalizeHeadingKey(title) == normalizeHeadingKey(section) {
		return rest
	}
	return text
}

// collapseLeadingHeading drops the first line of text while it is a heading
// followed, blank lines aside, by the same heading at the same level: a body
// that opens with its own heading twice writes it once.
func collapseLeadingHeading(text string) string {
	for {
		trimmed := strings.TrimLeft(text, " \t\r\n")
		first, rest, _ := strings.Cut(trimmed, "\n")
		level, title, ok := parseHeadingLine(first)
		if !ok {
			return text
		}
		rest = strings.TrimLeft(rest, " \t\r\n")
		second, _, _ := strings.Cut(rest, "\n")
		level2, title2, ok := parseHeadingLine(second)
		if !ok || level2 != level || normalizeHeadingKey(title2) != normalizeHeadingKey(title) {
			return text
		}
		text = rest
	}
}

// sectionCopies returns the section DropSectionCopies keeps and its copies:
// the headings titled section at the level section names ("## X"; a bare
// title means the shallowest level it has) under the same parent heading, the
// first such group when several parents have one. The same title deeper, or
// under another heading, is a different section.
func sectionCopies(body, section string) (keep headingMatch, copies []headingMatch, ok bool) {
	level, _, leveled := parseHeadingLine(section)
	matches := findHeadingMatches(body, section)
	if !leveled {
		for _, m := range matches {
			if level == 0 || m.Level < level {
				level = m.Level
			}
		}
	}
	headings := findAllHeadings(body)
	parent := func(m headingMatch) int {
		at := -1
		for _, h := range headings {
			if h.StartLine >= m.StartLine {
				break
			}
			if h.Level < m.Level {
				at = h.StartLine
			}
		}
		return at
	}
	for i, m := range matches {
		if m.Level != level {
			continue
		}
		ok = true
		for _, other := range matches[i+1:] {
			if other.Level == level && parent(other) == parent(m) {
				copies = append(copies, other)
			}
		}
		if len(copies) > 0 {
			return m, copies, true
		}
	}
	return keep, nil, ok
}

// dropCopiesHint is the line a refusal on several matching sections ends
// with when some are copies of one another; "" when none is.
func dropCopiesHint(body, section string) string {
	if _, copies, _ := sectionCopies(body, section); len(copies) == 0 {
		return ""
	}
	return fmt.Sprintf("\nTo keep the first and drop its copies: issue-cli replace <slug> --section %s --drop-copies", shell.Quote(section))
}

// DropSectionCopies deletes every copy of a section but the first, which
// keeps its text or, with text non-nil, gets that text. dropped names each
// deleted copy by heading, line and size. It errors, changing nothing, when
// the section is missing or has no copy.
func DropSectionCopies(body, section string, text *string) (next string, dropped []string, err error) {
	keep, copies, ok := sectionCopies(body, section)
	if !ok {
		return body, nil, fmt.Errorf("no section matching %q in issue body", section)
	}
	if len(copies) == 0 {
		return body, nil, fmt.Errorf("section %q has no second copy: nothing to drop", section)
	}
	lines := strings.Split(body, "\n")
	for _, c := range copies {
		n := 0
		for _, l := range lines[c.StartLine+1 : c.EndLine] {
			if strings.TrimSpace(l) != "" {
				n++
			}
		}
		noun := "lines"
		if n == 1 {
			noun = "line"
		}
		dropped = append(dropped, fmt.Sprintf("%s (line %d, %d %s of text)", c.Line, c.StartLine+1, n, noun))
	}
	// From the bottom up, so the earlier line numbers stay put.
	for i := len(copies) - 1; i >= 0; i-- {
		lines = append(lines[:copies[i].StartLine], lines[copies[i].EndLine:]...)
	}
	next = strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
	if text != nil {
		// The kept section starts above its copies and ends at the first of
		// them at the latest, so it still spans the same lines.
		next, _ = replaceContentInMatch(next, keep, *text)
	}
	return next, dropped, nil
}

// ReplaceIssueBodySection replaces the content of an existing section with text.
// The heading line is preserved; everything between it and the next heading of
// equal or shallower depth is replaced. Errors if no matching section exists,
// or if multiple sections match and force is false.
func ReplaceIssueBodySection(body, section, text string, force bool) (string, bool, error) {
	matches := findHeadingMatches(body, section)
	if len(matches) == 0 {
		return body, false, fmt.Errorf("no section matching %q in issue body\n\nUse issue-cli append <slug> --section %s to create a new section", section, shell.Quote(section))
	}
	if len(matches) > 1 && !force {
		var labels []string
		for _, match := range matches {
			labels = append(labels, fmt.Sprintf("%s (line %d)", match.Line, match.StartLine+1))
		}
		return body, false, fmt.Errorf("multiple matching sections for %q: %s\n\nRerun with --force to replace the first matching section%s", section, strings.Join(labels, ", "), dropCopiesHint(body, section))
	}
	nextBody, changed := replaceContentInMatch(body, matches[0], text)
	return nextBody, changed, nil
}

// UpdateIssueBody applies a body transformation while holding the issue lock.
// It reloads the current body under the lock so callers do not overwrite newer edits
// based on a stale pre-lock snapshot.
func UpdateIssueBody(filePath string, update func(body string) (string, bool, error)) (string, bool, error) {
	return UpdateIssueBodyWith(filePath, func(body string, comments []Comment) (string, []Comment, bool, error) {
		next, ok, err := update(body)
		return next, comments, ok, err
	})
}

// UpdateIssueBodyWith is UpdateIssueBody whose update also sees and returns
// the issue's comments, so a body change and the comment that records it
// land in one atomic write, or neither does.
func UpdateIssueBodyWith(filePath string, update func(body string, comments []Comment) (string, []Comment, bool, error)) (string, bool, error) {
	return updateIssueBody(filePath, func(body string, _ int, comments []Comment) (string, []Comment, bool, error) {
		return update(body, comments)
	})
}

// UpdateIssueBodyAt is UpdateIssueBody whose update also gets the file line
// the body's first line is on (BodyFirstLine), read under the same lock.
func UpdateIssueBodyAt(filePath string, update func(body string, first int) (string, bool, error)) (string, bool, error) {
	return updateIssueBody(filePath, func(body string, first int, comments []Comment) (string, []Comment, bool, error) {
		next, ok, err := update(body, first)
		return next, comments, ok, err
	})
}

// BodyFirstLine is the 1-based line of the issue file content that the
// body's first line is on: the body every body update sees, which starts at
// its first non-blank character after the frontmatter. 0 when content has
// no frontmatter.
func BodyFirstLine(content string) int {
	if !strings.HasPrefix(content, "---") {
		return 0
	}
	parts := strings.SplitN(content[3:], "\n---", 2)
	if len(parts) < 2 {
		return 0
	}
	rest := parts[1]
	lead := rest[:len(rest)-len(strings.TrimLeft(rest, " \t\r\n"))]
	return strings.Count(content[:3+len(parts[0])+len("\n---")]+lead, "\n") + 1
}

// blankAfterFrontmatter reports whether rest, the file after the
// frontmatter's closing "---", starts with a blank line, as create writes it.
func blankAfterFrontmatter(rest string) bool {
	lead := rest[:len(rest)-len(strings.TrimLeft(rest, " \t\r\n"))]
	return strings.Count(lead, "\n") >= 2
}

// bodyAfterFrontmatter is what a body write puts after the frontmatter's
// closing "---": the separator the file had (a blank line when blank, as
// create writes it), the body and the comments block, so a body write never
// moves the body's lines.
func bodyAfterFrontmatter(blank bool, body, comments string) string {
	body = strings.TrimLeft(body, "\r\n")
	if strings.TrimSpace(body) == "" {
		return "\n\n" + comments
	}
	sep := "\n"
	if blank {
		sep = "\n\n"
	}
	return sep + body + "\n" + comments
}

func updateIssueBody(filePath string, update func(body string, first int, comments []Comment) (string, []Comment, bool, error)) (string, bool, error) {
	var updatedBody string
	var changed bool

	err := withIssueLock(filePath, func() error {
		data, err := os.ReadFile(filePath)
		if err != nil {
			return fmt.Errorf("reading %s: %w", filePath, err)
		}

		content := string(data)
		if !strings.HasPrefix(content, "---") {
			return fmt.Errorf("no frontmatter in %s", filePath)
		}

		parts := strings.SplitN(content[3:], "\n---", 2)
		if len(parts) < 2 {
			return fmt.Errorf("invalid frontmatter in %s", filePath)
		}

		fmRaw := parts[0]
		bodyWithComments := parts[1]
		body, existingComments := ParseComments(bodyWithComments)
		body = strings.TrimSpace(body)

		nextBody, nextComments, ok, err := update(body, BodyFirstLine(content), existingComments)
		if err != nil {
			return err
		}
		if !ok {
			updatedBody = body
			return nil
		}

		updatedBody = nextBody
		changed = true

		var out strings.Builder
		out.WriteString("---")
		out.WriteString(fmRaw)
		out.WriteString("\n---")
		out.WriteString(bodyAfterFrontmatter(blankAfterFrontmatter(bodyWithComments), nextBody, SerializeComments(nextComments)))

		info, err := os.Stat(filePath)
		if err != nil {
			return fmt.Errorf("stat %s: %w", filePath, err)
		}
		return writeFileAtomically(filePath, []byte(out.String()), info.Mode().Perm())
	})

	return updatedBody, changed, err
}

func updateIssueFrontmatterLocked(filePath string, update IssueUpdate) error {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", filePath, err)
	}

	content := string(data)
	if !strings.HasPrefix(content, "---") {
		return fmt.Errorf("no frontmatter in %s", filePath)
	}

	parts := strings.SplitN(content[3:], "\n---", 2)
	if len(parts) < 2 {
		return fmt.Errorf("invalid frontmatter in %s", filePath)
	}

	fmRaw := parts[0]
	body := parts[1]

	// set writes key, or removes it when value is "" and clearable; touched
	// names the keys for the error if the result doesn't parse.
	var touched []string
	set := func(key, value string, clearable bool) {
		touched = append(touched, key)
		if value == "" && clearable {
			fmRaw = removeFrontmatterKey(fmRaw, key)
		} else {
			fmRaw = setFrontmatterScalar(fmRaw, key, value)
		}
	}

	if update.Title != nil {
		set("title", *update.Title, false)
	}
	if update.Status != nil {
		set("status", *update.Status, false)
	}
	if update.Priority != nil {
		set("priority", *update.Priority, true)
	}
	if update.Version != nil {
		set("version", *update.Version, true)
	}
	if update.Assignee != nil {
		set("assignee", *update.Assignee, true)
	}
	if update.HumanApproval != nil {
		fmRaw = removeFrontmatterKey(fmRaw, "approved_for")
		set("human_approval", *update.HumanApproval, true)
	}
	if update.QueuedApproval != nil {
		set("queued_approval", *update.QueuedApproval, true)
	}
	if update.StartedAt != nil {
		set("started_at", *update.StartedAt, true)
	}
	if update.DoneAt != nil {
		set("done_at", *update.DoneAt, true)
	}
	if update.Labels != nil {
		touched = append(touched, "labels")
		if len(update.Labels) == 0 {
			fmRaw = removeFrontmatterKey(fmRaw, "labels")
		} else {
			fmRaw = setFrontmatterList(fmRaw, "labels", update.Labels)
		}
	}
	if update.Slug != nil {
		set("slug", *update.Slug, true)
	}

	if len(update.ExtraFields) > 0 {
		keys := make([]string, 0, len(update.ExtraFields))
		for k := range update.ExtraFields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if ProtectedFrontmatterFields[k] || !frontmatterKeyRe.MatchString(k) {
				continue
			}
			set(k, update.ExtraFields[k], true)
		}
	}

	if err := checkFrontmatter(fmRaw, touched); err != nil {
		return fmt.Errorf("%s: %w", filePath, err)
	}

	if update.Body != nil {
		_, existingComments := ParseComments(body)
		body = bodyAfterFrontmatter(blankAfterFrontmatter(body), *update.Body, SerializeComments(existingComments))
	}

	var out strings.Builder
	out.WriteString("---")
	out.WriteString(fmRaw)
	out.WriteString("\n---")
	out.WriteString(body)

	info, err := os.Stat(filePath)
	if err != nil {
		return fmt.Errorf("stat %s: %w", filePath, err)
	}
	return writeFileAtomically(filePath, []byte(out.String()), info.Mode().Perm())
}
