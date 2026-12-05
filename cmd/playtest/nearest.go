package main

import "strings"

// nearestSlug is the slug of slugs that shares the most words with slug
// (its system counts as one more when it matches), the shorter on a tie:
// the hint check gives for an issue: that is not on the board. "" when
// none shares a word.
func nearestSlug(slug string, slugs []string) string {
	sys, name := splitSlug(slug)
	want := map[string]bool{}
	for _, w := range strings.Split(name, "-") {
		if len(w) > 2 {
			want[w] = true
		}
	}
	best, bestScore := "", 0
	for _, cand := range slugs {
		csys, cname := splitSlug(cand)
		score, seen := 0, map[string]bool{}
		for _, w := range strings.Split(cname, "-") {
			if want[w] && !seen[w] {
				seen[w] = true
				score++
			}
		}
		if score == 0 {
			continue
		}
		if csys == sys {
			score++
		}
		if score > bestScore || score == bestScore && (len(cand) < len(best) || len(cand) == len(best) && cand < best) {
			best, bestScore = cand, score
		}
	}
	return best
}

func splitSlug(slug string) (system, name string) {
	slug = strings.ToLower(slug)
	if i := strings.LastIndex(slug, "/"); i >= 0 {
		return slug[:i], slug[i+1:]
	}
	return "", slug
}
