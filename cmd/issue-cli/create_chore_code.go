package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// A chore's path has no branch, commit or tests, yet sweep and queue items
// that name code were filed as chores, and the worker retyped each at idea
// (retro sweep o-20261124-76c8, cause C3). Not only code: a website's chore
// that edits its workflow.yaml or a department's role.md needs a commit and a
// ship too (fundacja-oko, sweep o-20261206-3c45 cause 1), so any file the
// project's folder has counts. create warns; it never refuses, since a brief
// may name a file it only reads.

// choreCodeShown caps the files the warning names.
const choreCodeShown = 3

// choreCodePath is a code file named relative to the repo root. What may
// stand before it leaves out a longer path's tail (docs/internal/x.go, a
// URL, an absolute path); the extension list leaves out folders, docs and
// Go names such as internal/tracker.Issue.
var choreCodePath = regexp.MustCompile("(?:^|[\\s\"'`(\\[{<>,;:|*=])(?:\\./)?((?:cmd|internal|scripts|playtest)/[A-Za-z0-9_./*-]*\\.(?:go|sh|py|js|ts|tsx|cs|swift|css|html|yaml|yml|json|jsonl))\\b")

// choreFilePath is any relative path with an extension; choreCodeFiles
// keeps those the project's folder has. Same left edge as choreCodePath.
var choreFilePath = regexp.MustCompile("(?:^|[\\s\"'`(\\[{<>,;:|*=])(?:\\./)?([A-Za-z0-9_][A-Za-z0-9_./-]*\\.[A-Za-z0-9]+)\\b")

// choreCodeFiles are the files a chore's body names, each once: code paths
// under cmd/, internal/, scripts/ and playtest/ (a file the work may create),
// then any other file root has, outside the issues folder and dot folders.
// None for another type; root "" checks only the code paths.
func choreCodeFiles(root, typ, body string) []string {
	if typ != tracker.ChoreType {
		return nil
	}
	var out []string
	for _, m := range choreCodePath.FindAllStringSubmatch(body, -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	if root == "" {
		return out
	}
	for _, m := range choreFilePath.FindAllStringSubmatch(body, -1) {
		if !slices.Contains(out, m[1]) && repoFile(root, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

// repoFile reports whether rel is a regular file under root, outside the
// issues folder and any dot folder (.git, .worktrees).
func repoFile(root, rel string) bool {
	clean := filepath.ToSlash(filepath.Clean(rel))
	if strings.HasPrefix(clean, "issues/") || strings.HasPrefix(clean, ".") || strings.Contains(clean, "/.") {
		return false
	}
	fi, err := os.Stat(filepath.Join(root, clean))
	return err == nil && fi.Mode().IsRegular()
}

// warnChoreCode prints create's warning for the files the new chore display
// names; nothing when there are none.
func warnChoreCode(w io.Writer, display string, files []string) {
	if len(files) == 0 {
		return
	}
	named := strings.Join(files[:min(len(files), choreCodeShown)], ", ")
	if more := len(files) - choreCodeShown; more > 0 {
		named += fmt.Sprintf(" and %d more", more)
	}
	fmt.Fprintf(w, "  ⚠ A chore commits nothing, but this one's body names %s.\n", named)
	fmt.Fprintf(w, "  If the work changes a file: issue-cli set-type %s <type> (docs, tweak: a path with a commit and a ship)\n", display)
}
