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
	if prev := newestRetroOf(retroDir, issue.Slug); prev != "" {
		if data, err := os.ReadFile(prev); err == nil {
			meta, prevBody := retro.Parse(string(data))
			if meta["Kind"] == "" && meta["Issue"] == issue.Slug && prevBody == body {
				fmt.Fprintf(ctx.Stdout, "already recorded: %s\n", prev)
				return nil
			}
		}
	}

	now := ctx.Now()
	report := fmt.Sprintf(`# Workflow Retrospective

Issue: %s
Title: %s
Status: %s
System: %s
Date: %s

%s
`, issue.Slug, issue.Title, issue.Status, issue.System, now.Format(time.RFC3339), body)

	name := fmt.Sprintf("%s-%s.md", now.UTC().Format("20060102-150405"), sanitizePathPart(issue.Slug))
	path := filepath.Join(retroDir, name)
	if err := os.WriteFile(path, []byte(report), 0644); err != nil {
		return fmt.Errorf("failed to save retrospective: %w", err)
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
