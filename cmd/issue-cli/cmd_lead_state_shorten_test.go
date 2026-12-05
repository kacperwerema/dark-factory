package main

import (
	"testing"

	"github.com/kacperwerema/dark-factory/internal/memory"
)

// AC2: shorten keeps a line at the cut length, cuts one over to n-1 runes
// and an ellipsis, counts runes (not bytes) and folds whitespace.
func TestShortenCutsAtTheLengthInRunes(t *testing.T) {
	cases := []struct {
		name, in string
		n        int
		want     string
	}{
		{"one under", "abcd", 5, "abcd"},
		{"at the cut length", "abcde", 5, "abcde"},
		{"one over", "abcdef", 5, "abcd…"},
		{"multibyte at the length", "zażół", 5, "zażół"},
		{"multibyte one over", "zażółć", 5, "zażó…"},
		{"whitespace folds first", "  a \n b\tc  ", 5, "a b c"},
	}
	for _, c := range cases {
		if got := shorten(c.in, c.n); got != c.want {
			t.Errorf("%s: shorten(%q, %d) = %q, want %q", c.name, c.in, c.n, got, c.want)
		}
	}
}

// A memory is the lead's when its scope is lead or a tag is lead-rule.
func TestLeadMemory(t *testing.T) {
	cases := []struct {
		m    memory.Memory
		want bool
	}{
		{memory.Memory{Scope: "lead"}, true},
		{memory.Memory{Tags: []string{"x", "lead-rule"}}, true},
		{memory.Memory{Scope: "worker", Tags: []string{"lead"}}, false},
		{memory.Memory{}, false},
	}
	for i, c := range cases {
		if got := leadMemory(c.m); got != c.want {
			t.Errorf("case %d %+v: %v, want %v", i, c.m, got, c.want)
		}
	}
}
