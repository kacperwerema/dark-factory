package tracker

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// namedPath is a repo path as a brief writes it: folders and a file with
// an extension, maybe followed by :line or #anchor (cut off below).
var namedPath = regexp.MustCompile(`(?:^|[\s(\x60"'\[])((?:[A-Za-z0-9_.\-]+/)+[A-Za-z0-9_\-][A-Za-z0-9_.\-]*\.[A-Za-z0-9]+)`)

// maxNamedFiles caps the briefing's list: a brief naming more is a map,
// not one step's reads.
const maxNamedFiles = 12

// NamedFiles are the files of the checkout at dir that text (an issue's
// brief) names, in order, each once, at most maxNamedFiles; paths under
// issues/ and ones that are no file in dir are left out.
func NamedFiles(dir, text string) []string {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, m := range namedPath.FindAllStringSubmatchIndex(text, -1) {
		start, end := m[2], m[3]
		if start >= 3 && text[start-3:start] == "://" {
			continue
		}
		p := strings.TrimSuffix(text[start:end], ".")
		if seen[p] || strings.HasPrefix(p, "issues/") || strings.HasPrefix(p, "../") || strings.HasPrefix(p, "./") {
			continue
		}
		seen[p] = true
		if fi, err := os.Stat(filepath.Join(dir, p)); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		out = append(out, p)
		if len(out) == maxNamedFiles {
			break
		}
	}
	return out
}

// NamedFilesLine is the briefing's line after ReadRule: the files the
// brief names (NamedFiles), to read in one call when a step needs several
// of them; "" when it names none.
func NamedFilesLine(dir, text string) string {
	files := NamedFiles(dir, text)
	if len(files) == 0 {
		return ""
	}
	return "\nFiles the brief names: " + strings.Join(files, ", ") + ". A step that needs several of them reads them in one turn (several Read calls in one message, or one command over them)."
}

// briefingDir is where NamedFiles looks: the worktree when it is there
// already, else the project's checkout.
func briefingDir(proj *Project, worktreePath string) string {
	if worktreePath != "" {
		if fi, err := os.Stat(worktreePath); err == nil && fi.IsDir() {
			return worktreePath
		}
	}
	if proj == nil {
		return ""
	}
	return proj.Root()
}
