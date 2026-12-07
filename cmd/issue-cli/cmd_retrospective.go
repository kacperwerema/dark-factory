package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/retro"
)

var retrospectiveCommand = &Command{
	Name:      "retrospective",
	ShortHelp: "Save workflow feedback under retros/ in the project",
	LongHelp: `Save a workflow retrospective to retros/ for the current issue.

Examples:
  issue-cli retrospective <slug> --body "Base workflow: ...\nSubsystem workflow: ..."`,
	Run: runRetrospective,
}

func init() {
	registerCommand(retrospectiveCommand)
}

func runRetrospective(ctx *Context, args []string) error {
	slug, rest, err := issueSlug(ctx, args, "retrospective")
	if err != nil {
		return err
	}
	fs := newFlagSet("retrospective", ctx)
	bodyFlag := fs.String("body", "", "retrospective text")
	textFlag := fs.String("text", "", "alias for --body")
	if err := parseFlagsArgs(ctx, fs, rest); err != nil {
		return err
	}
	text := normalizeEscapedText(*bodyFlag)
	if text == "" {
		text = normalizeEscapedText(*textFlag)
	}
	if text == "" {
		text = strings.Join(fs.Args(), " ")
	}
	if text == "" {
		return fmt.Errorf("retrospective requires --body\n\nExample:\n  issue-cli retrospective %s --body \"Base workflow: ...\\nSubsystem workflow: ...\\nTooling friction: ...\"", slug)
	}

	issue, _, err := findIssueOrErr(ctx, slug)
	if err != nil {
		return err
	}

	retroDir := filepath.Join(projectRoot(ctx.Project), "retros")
	if err := os.MkdirAll(retroDir, 0755); err != nil {
		return fmt.Errorf("failed to create retrospective directory: %w", err)
	}

	body := strings.TrimSpace(text)
	now := ctx.Now()
	// A second write for the same issue, as when a worker rewords its retro
	// seconds later, either is the same retro (nothing to write) or replaces
	// it in place, so a sweep reads one file per issue and stop.
	var rewrite string
	var age time.Duration
	if prev := newestRetroOf(retroDir, issue.Slug); prev != "" {
		if data, err := os.ReadFile(prev); err == nil {
			meta, prevBody := retro.Parse(string(data))
			if meta["Kind"] == "" && meta["Issue"] == issue.Slug {
				if prevBody == body {
					fmt.Fprintf(ctx.Stdout, "already recorded: %s\n", prev)
					return nil
				}
				if a, ok := retroRewritable(retroDir, prev, meta, issue.Status, now); ok {
					rewrite, age = prev, a
				}
			}
		}
	}

	report := fmt.Sprintf(`# Workflow Retrospective

Issue: %s
Title: %s
Status: %s
System: %s
Date: %s

%s
`, issue.Slug, issue.Title, issue.Status, issue.System, now.Format(time.RFC3339), body)

	path := rewrite
	if path == "" {
		name := fmt.Sprintf("%s-%s.md", now.UTC().Format("20060102-150405"), sanitizePathPart(issue.Slug))
		path = filepath.Join(retroDir, name)
	}
	if err := os.WriteFile(path, []byte(report), 0644); err != nil {
		return fmt.Errorf("failed to save retrospective: %w", err)
	}
	if rewrite != "" {
		fmt.Fprintf(ctx.Stdout, "✓ Retrospective updated for %s (its retro of %s ago at the same status, replaced in place: not a second file)\n", issue.Slug, age.Round(time.Second))
		fmt.Fprintf(ctx.Stdout, "updated: %s\n", path)
		return nil
	}
	fmt.Fprintf(ctx.Stdout, "✓ Retrospective saved for %s\n", issue.Slug)
	fmt.Fprintf(ctx.Stdout, "file: %s\n", path)
	printMemoryReflection(ctx.Stdout, ctx, issue)
	return nil
}

// retroStampLen is the length of a retro file name's "20060102-150405-" stamp.
const retroStampLen = len("20060102-150405-")

// newestRetroOf is the path of slug's newest retro in retroDir or its
// archive/, newest by file name (the stamp leads it), or "" when it has none.
func newestRetroOf(retroDir, slug string) string {
	want := sanitizePathPart(slug) + ".md"
	var found []string
	for _, dir := range []string{retroDir, filepath.Join(retroDir, retro.ArchiveDir)} {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if !e.IsDir() && len(e.Name()) > retroStampLen && e.Name()[retroStampLen:] == want {
				found = append(found, filepath.Join(dir, e.Name()))
			}
		}
	}
	if len(found) == 0 {
		return ""
	}
	sort.Slice(found, func(i, j int) bool { return filepath.Base(found[i]) > filepath.Base(found[j]) })
	return found[0]
}

// retroRewriteWindow is how long after a retro a changed body for the same
// issue, at the same status, still replaces it instead of adding a file.
const retroRewriteWindow = 30 * time.Minute

// retroRewritable reports, with its age, whether prev, the issue's newest retro, is one a
// new body replaces in place: still in retroDir (a sweep has not archived and
// read it), written at the issue's current status, under retroRewriteWindow
// before now. A retro at another status is another stop's, and a new file.
func retroRewritable(retroDir, prev string, meta map[string]string, status string, now time.Time) (time.Duration, bool) {
	if filepath.Dir(prev) != filepath.Clean(retroDir) || meta["Status"] != status {
		return 0, false
	}
	at, err := time.Parse(time.RFC3339, meta["Date"])
	if err != nil {
		return 0, false
	}
	age := now.Sub(at)
	return age, age >= 0 && age < retroRewriteWindow
}
