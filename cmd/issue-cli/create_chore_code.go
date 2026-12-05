package main

import (
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// A chore's path has no branch, commit or tests, yet sweep and queue items
// that name code were filed as chores, and the worker retyped each at idea
// (retro sweep o-20261124-76c8, cause C3). create warns; it never refuses,
// since a brief may name a file it only reads.

// choreCodeShown caps the files the warning names.
const choreCodeShown = 3

// choreCodePath is a code file named relative to the repo root. What may
// stand before it leaves out a longer path's tail (docs/internal/x.go, a
// URL, an absolute path); the extension list leaves out folders, docs and
// Go names such as internal/tracker.Issue.
var choreCodePath = regexp.MustCompile("(?:^|[\\s\"'`(\\[{<>,;:|*=])(?:\\./)?((?:cmd|internal|scripts|playtest)/[A-Za-z0-9_./*-]*\\.(?:go|sh|py|js|ts|tsx|cs|swift|css|html|yaml|yml|json|jsonl))\\b")

// choreCodeFiles are the code files a chore's body names, each once, in
// order; none for another type.
func choreCodeFiles(typ, body string) []string {
	if typ != tracker.ChoreType {
		return nil
	}
	var out []string
	for _, m := range choreCodePath.FindAllStringSubmatch(body, -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

// warnChoreCode prints create's warning for the code files the new chore
// display names; nothing when there are none.
func warnChoreCode(w io.Writer, display string, files []string) {
	if len(files) == 0 {
		return
	}
	named := strings.Join(files[:min(len(files), choreCodeShown)], ", ")
	if more := len(files) - choreCodeShown; more > 0 {
		named += fmt.Sprintf(" and %d more", more)
	}
	fmt.Fprintf(w, "  ⚠ A chore commits no code, but this one's body names %s.\n", named)
	fmt.Fprintf(w, "  If the work changes code: issue-cli set-type %s <type>\n", display)
}
