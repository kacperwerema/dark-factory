package tracker

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// A comment cites decisions from memory ("per D-3 …"), and a wrong number
// there misleads whoever reads the trail: nothing else checks comments, as
// the design gate reads only ## Design. MissingCommentRefs finds the refs a
// comment makes that name no D-n line; issue-cli comment warns on them and
// the lint check comment-refs lists them on open issues. A warning, never a
// refusal: the comment is written as given.

// MissingRef is one decision a comment cites that has no D-n line.
type MissingRef struct {
	Ref  string // "cli/x#D-5"
	Slug string // the issue it names
	ID   string // "D-5"
	// Own is true for a bare D-n or #D-n: the comment's own issue.
	Own bool
	// Have is the issue's D-ids in number order, replaced ones included.
	Have []string
}

// commentRefRe is a D-n not glued to a word on its right; what stands on
// its left (a slug, a word, a #) is read by MissingCommentRefs.
var commentRefRe = regexp.MustCompile(`D-(\d+)\b`)

// MissingCommentRefs is each ref in text, a comment on issue slug, that x
// has no decision for, in order of appearance and once each. A bare D-n or
// #D-n is slug's own; <other>#D-n counts only when other resolves to a known
// issue (another project's ref, a path, is not ours to judge), and a slug
// shortened with an ellipsis (brand-found…#D-3) only when it starts exactly
// one known slug. A bare D-n whose number the comment also cites as
// <other>#D-n is shorthand for that ref, not a claim about slug's own. A D-n
// inside a word (AD-5, x-D-3) is none, and lines in fenced code blocks are
// skipped: a pasted log quotes other issues. A replaced decision still has
// its line, so citing it is no miss.
func MissingCommentRefs(text, slug string, x *DecisionIndex) []MissingRef {
	if x == nil || !strings.Contains(text, "D-") {
		return nil
	}
	type cite struct {
		target string
		own    bool
		n      int
	}
	lines := strings.Split(text, "\n")
	fence := computeFenceFlags(lines)
	var cites []cite
	otherNums := map[int]bool{} // numbers the comment cites on another issue
	for i, line := range lines {
		if fence[i] || !strings.Contains(line, "D-") {
			continue
		}
		for _, m := range commentRefRe.FindAllStringSubmatchIndex(line, -1) {
			target, own, ok := commentRefTarget(line, m[0], slug, x.known)
			if !ok {
				continue
			}
			n, err := strconv.Atoi(line[m[2]:m[3]])
			if err != nil {
				continue
			}
			if !own {
				otherNums[n] = true
			}
			cites = append(cites, cite{target, own, n})
		}
	}
	seen := map[string]bool{}
	var out []MissingRef
	for _, c := range cites {
		id := fmt.Sprintf("D-%d", c.n)
		ref := c.target + "#" + id
		if seen[ref] {
			continue
		}
		seen[ref] = true
		if x.Lookup(ref) != nil || c.own && otherNums[c.n] {
			continue
		}
		out = append(out, MissingRef{Ref: ref, Slug: c.target, ID: id, Own: c.own, Have: x.decisionIDs(c.target)})
	}
	return out
}

// commentRefTarget reads what stands left of the D-n at start: nothing, a
// space or punctuation is the comment's own issue; "#" after a slug is that
// slug's (when known); "#" after a slug shortened with "…" or "..." is the
// one known slug it starts; "#" alone is own; a word or path part is no ref.
func commentRefTarget(line string, start int, slug string, known map[string]bool) (target string, own, ok bool) {
	if start == 0 {
		return slug, true, true
	}
	prev := line[start-1]
	if prev != '#' {
		if isWordByte(prev) || prev == '/' {
			return "", false, false
		}
		return slug, true, true
	}
	end := start - 1
	shortened := false
	for _, dots := range []string{"…", "..."} {
		if strings.HasSuffix(line[:end], dots) {
			end -= len(dots)
			shortened = true
			break
		}
	}
	begin := end
	for begin > 0 && (isWordByte(line[begin-1]) || line[begin-1] == '/') {
		begin--
	}
	if begin == end {
		if shortened {
			return "", false, false
		}
		return slug, true, true
	}
	cand := strings.Trim(strings.ToLower(line[begin:end]), "/")
	var s string
	if shortened {
		s = resolveRefPrefix(strings.TrimLeft(strings.ToLower(line[begin:end]), "/"), known)
	} else {
		s = resolveRefSlug(cand, known)
	}
	if s == "" {
		return "", false, false
	}
	return s, s == slug, true
}

// resolveRefPrefix is the one known slug that starts with prefix, trying
// prefix without its leading path parts (a URL's) in turn, as resolveRefSlug
// does; "" when none or more than one match at the first level any match.
func resolveRefPrefix(prefix string, known map[string]bool) string {
	for prefix != "" {
		var hit string
		n := 0
		for s := range known {
			if strings.HasPrefix(s, prefix) {
				hit = s
				n++
			}
		}
		if n == 1 {
			return hit
		}
		if n > 1 {
			return ""
		}
		_, rest, ok := strings.Cut(prefix, "/")
		if !ok {
			return ""
		}
		prefix = rest
	}
	return ""
}

// decisionIDs is the issue's D-ids in number order, "" slugs none.
func (x *DecisionIndex) decisionIDs(slug string) []string {
	issue := x.issues[slug]
	if issue == nil {
		return nil
	}
	ds := issue.Decisions()
	nums := make([]int, 0, len(ds))
	for _, d := range ds {
		nums = append(nums, d.Num)
	}
	sort.Ints(nums)
	ids := make([]string, len(nums))
	for i, n := range nums {
		ids[i] = fmt.Sprintf("D-%d", n)
	}
	return ids
}

// Describe is the miss in words, for a warning or a lint finding:
// "cites D-5, but ## Decisions of cli/x has no D-5 (it has D-1…D-4)".
func (m MissingRef) Describe() string {
	cited := m.ID
	if !m.Own {
		cited = m.Ref
	}
	return fmt.Sprintf("cites %s, but ## Decisions of %s has no %s (%s)", cited, m.Slug, m.ID, haveList(m.Have))
}

// haveList is "it has none", "it has D-1…D-4" for an unbroken run from D-1,
// else "it has D-1, D-3".
func haveList(ids []string) string {
	if len(ids) == 0 {
		return "it has none"
	}
	run := len(ids) > 2
	for i, id := range ids {
		if id != fmt.Sprintf("D-%d", i+1) {
			run = false
			break
		}
	}
	if run {
		return "it has " + ids[0] + "…" + ids[len(ids)-1]
	}
	return "it has " + strings.Join(ids, ", ")
}
