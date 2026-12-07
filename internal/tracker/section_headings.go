package tracker

import (
	"fmt"
	"strings"
)

// StrayHeading is a heading line in a section's new text that would end the
// section where it stands: its level is the section's or shallower.
type StrayHeading struct {
	Line    int    // 1-based line in the text
	Heading string // the line, trimmed
	Demoted string // the same title one level below the section
}

// SectionLevel is the level of the first heading of body named section, or,
// with none, the level a new one would get (a bare name is a "## " heading).
func SectionLevel(body, section string) int {
	if m := findHeadingMatches(body, section); len(m) > 0 {
		return m[0].Level
	}
	if level, _, ok := parseHeadingLine(normalizeHeading(section)); ok {
		return level
	}
	return 2
}

// StrayHeadings lists the headings of text, outside fenced code, at level or
// shallower: written under a heading of that level they would close it and
// start sections of their own after it.
func StrayHeadings(text string, level int) []StrayHeading {
	lines := strings.Split(text, "\n")
	fence := computeFenceFlags(lines)
	var out []StrayHeading
	for i, line := range lines {
		if fence[i] {
			continue
		}
		l, title, ok := parseHeadingLine(line)
		if !ok || l > level {
			continue
		}
		out = append(out, StrayHeading{Line: i + 1, Heading: strings.TrimSpace(line), Demoted: strings.Repeat("#", level+1) + " " + title})
	}
	return out
}

// AppendSectionText is the text append --section writes under section: the
// body without a leading heading of that name, which append drops.
func AppendSectionText(text, section string) string {
	return stripLeadingHeading(collapseLeadingHeading(text), section)
}

// DeleteSection removes the section named section, heading and text, up to
// the next heading of its level or shallower. removed is its heading line and
// n its count of non-blank text lines. A missing section, or one in the body
// twice without force (which takes the first), is refused, nothing changed.
func DeleteSection(body, section string, force bool) (next, removed string, n int, err error) {
	matches := findHeadingMatches(body, section)
	if len(matches) == 0 {
		return body, "", 0, fmt.Errorf("no section matching %q in issue body", section)
	}
	if len(matches) > 1 && !force {
		var labels []string
		for _, m := range matches {
			labels = append(labels, fmt.Sprintf("%s (line %d)", m.Line, m.StartLine+1))
		}
		return body, "", 0, fmt.Errorf("multiple matching sections for %q: %s\n\nRerun with --force to delete the first%s", section, strings.Join(labels, ", "), dropCopiesHint(body, section))
	}
	m := matches[0]
	lines := strings.Split(body, "\n")
	for _, l := range lines[m.StartLine+1 : m.EndLine] {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	// Only the seam changes: one blank line between what stood before the
	// section and what followed it, the rest of the body byte for byte.
	head := strings.TrimRight(strings.Join(lines[:m.StartLine], "\n"), " \t\n")
	tail := strings.TrimLeft(strings.Join(lines[m.EndLine:], "\n"), " \t\n")
	switch {
	case head == "":
		next = tail
	case tail == "":
		next = head
	default:
		next = head + "\n\n" + tail
	}
	return next, m.Line, n, nil
}
