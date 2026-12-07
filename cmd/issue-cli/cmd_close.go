package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/gitmain"
	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

var closeCommand = &Command{
	Name:      "close",
	ShortHelp: "Park a duplicate, or an issue another one or a commit on main fixes, with a link both ways",
	LongHelp: `Park an issue from any status because something else covers it: a
duplicate of it (--duplicate-of), one whose change fixes it (--fixed-by), or
a commit already on the main branch (--fixed-on-main <commit>). Exactly one
of the three is required.

It runs the workflow's park transition (the side status every status can move
to, e.g. parked) with its required fields answered from the link, sets
duplicate_of:, fixed_by: or fixed_on_main: (the short hash) on the closed
issue, and comments on both issues (on the closed one only for a commit).
No checkbox on either issue changes.

` + tracker.CloseRule + `

Undo: issue-cli transition <slug> --to "<previous status>".

Examples:
  issue-cli close ui/old-idea --duplicate-of ui/new-idea
  issue-cli close cli/flaky-flag --fixed-by cli/flag-parser-rewrite
  issue-cli close cli/flaky-flag --fixed-on-main 3273e0e7`,
	Run: runClose,
}

func init() {
	registerCommand(closeCommand)
}

func runClose(ctx *Context, args []string) error {
	slug, rest, err := issueSlug(ctx, args, "close")
	if err != nil {
		return err
	}
	fs := newFlagSet("close", ctx)
	dupFlag := fs.String("duplicate-of", "", "the issue this one duplicates")
	fixedFlag := fs.String("fixed-by", "", "the issue whose change fixes this one")
	commitFlag := fs.String("fixed-on-main", "", "the commit on the main branch that already fixes this one")
	if err := parseFlags(ctx, fs, rest); err != nil {
		return err
	}
	usage := fmt.Sprintf("\n\nExamples:\n  issue-cli close %s --duplicate-of <slug>\n  issue-cli close %s --fixed-by <slug>\n  issue-cli close %s --fixed-on-main <commit>", slug, slug, slug)
	key, other, verb := "duplicate_of", *dupFlag, "duplicate of"
	given := 0
	for _, f := range []string{*dupFlag, *fixedFlag, *commitFlag} {
		if f != "" {
			given++
		}
	}
	switch {
	case given > 1:
		return errors.New("close takes one of --duplicate-of, --fixed-by or --fixed-on-main" + usage)
	case *fixedFlag != "":
		key, other, verb = "fixed_by", *fixedFlag, "fixed by"
	case *commitFlag != "":
		key, other, verb = "fixed_on_main", *commitFlag, "fixed on main by"
	case *dupFlag == "":
		return errors.New("close needs --duplicate-of <slug>, --fixed-by <slug> or --fixed-on-main <commit>" + usage)
	}

	issue, issues, err := findIssueOrErr(ctx, slug)
	if err != nil {
		return err
	}
	// link is what the closed issue points at: the other issue's slug, or
	// the commit's short hash and subject.
	var target *tracker.Issue
	link, linkText := other, other
	if *commitFlag != "" {
		short, subject, err := commitOnMain(ctx, other)
		if err != nil {
			return fmt.Errorf("close %s changed nothing: %w", issue.Slug, err)
		}
		link, linkText = short, short+" ("+subject+")"
	} else {
		if target, _, err = findIssueOrErr(ctx, other); err != nil {
			return err
		}
		if target.Slug == issue.Slug {
			return fmt.Errorf("close %s changed nothing: an issue can't be a %s itself", issue.Slug, verb)
		}
		link, linkText = target.Slug, target.Slug
	}
	if err := closeAllowed(ctx, issues, issue, target); err != nil {
		return err
	}
	wf, err := issueWorkflow(ctx, issue)
	if err != nil {
		return err
	}
	park := parkStatus(wf, issue.Status)
	if park == "" {
		return fmt.Errorf("close %s changed nothing: the workflow has no status every status can move to (a global optional status with a from: \"*\" transition, e.g. parked)", issue.Slug)
	}
	if next, _, _ := defaultNextStep(wf, issue.Status); issue.Status == park || (next == "" && !wf.IsSideStatus(issue.Status)) {
		return fmt.Errorf("close %s changed nothing: it is already %s", issue.Slug, issue.Status)
	}

	reason := fmt.Sprintf("%s %s.", capitalize(verb), linkText)
	fields := map[string]string{}
	if t := wf.ResolveTransition(issue.Status, park); t != nil {
		for _, f := range t.Fields {
			if f.Required {
				fields[f.Name] = reason
			}
		}
	}
	gate, err := passYOLOGate(ctx, wf, issue, issues, park, fields)
	if err != nil {
		return err
	}
	from, _, err := wf.ApplyTransitionToFileWithFields(issue.FilePath, park, fields)
	if err != nil {
		return yoloRefusal(ctx.Stderr, gate, issue.Status, park, ctx.now(), fmt.Errorf("close %s: %w", issue.Slug, err))
	}
	if err := tracker.SetFrontmatterField(issue.FilePath, key, link, false); err != nil {
		return fmt.Errorf("close %s: parked, but setting %s failed: %w", issue.Slug, key, err)
	}
	author := commentAuthor(ctx.Project, issue)
	if err := tracker.AddCommentBy(issue.FilePath, 0, fmt.Sprintf("closed: %s %s (was %s)", verb, linkText, from), "cli", author); err != nil {
		return fmt.Errorf("close %s: parked, but the comment failed: %w", issue.Slug, err)
	}
	if target != nil {
		if err := tracker.AddCommentBy(target.FilePath, 0, fmt.Sprintf("closed: %s as %s this issue", issue.Slug, verb), "cli", author); err != nil {
			return fmt.Errorf("close %s: parked, but the comment on %s failed: %w", issue.Slug, target.Slug, err)
		}
	}

	fmt.Fprintf(ctx.Stdout, "✓ %s: %s → %s (%s %s)\n", issue.Slug, from, park, verb, linkText)
	fmt.Fprintf(ctx.Stdout, "✓ Set %s = %q on %s\n", key, link, issue.Slug)
	if target != nil {
		fmt.Fprintf(ctx.Stdout, "✓ Comment on %s and on %s\n", issue.Slug, target.Slug)
	} else {
		fmt.Fprintf(ctx.Stdout, "✓ Comment on %s\n", issue.Slug)
	}
	printYOLOGate(ctx.Stdout, gate, from, park, ctx.now())
	handoffEnded(ctx, ctx.Stdout, wf, issue.Slug, park)
	if parked, _, err := findIssueOrErr(ctx, issue.Slug); err == nil {
		closeFinishedWorker(ctx, ctx.Stdout, parked)
	}
	fmt.Fprintf(ctx.Stdout, "Undo: %s\n", tracker.InjectProject(ctx.Project, fmt.Sprintf("issue-cli transition %s --to %s", issue.Slug, shell.Quote(from))))
	return nil
}

// closeAllowed applies tracker.CloseRule: a worker closes only issues it names its
// own issue for, and its own issue when target is nil (a commit on main fixes
// it); a worker whose issue is unknown can't show that and is refused. Leads
// and the human pass.
func closeAllowed(ctx *Context, issues []*tracker.Issue, issue, target *tracker.Issue) error {
	me := guardWho(ctx, issues, "close")
	if me.Role != tracker.RoleWorker {
		return nil
	}
	own := me.Slug
	if found := tracker.FindIssue(issues, own); found != nil {
		own = found.Slug
	}
	if own != "" && target != nil && target.Slug == own {
		return nil
	}
	if own != "" && target == nil && issue.Slug == own {
		return nil
	}
	msg := fmt.Sprintf("close %s changed nothing: %s", issue.Slug, tracker.CloseRule)
	if own == "" {
		return fmt.Errorf("%s\n\nThis session's issue is unknown, so it can't close anything.", msg)
	}
	return fmt.Errorf("%s\n\nYou work on %s. Ask on your issue trail:\n  %s", msg, own,
		tracker.InjectProject(ctx.Project, fmt.Sprintf("issue-cli comment %s \"question: ...\"", own)))
}

// commitOnMain resolves rev in the project's repo and returns its short hash
// and subject, or an error saying why it can't close an issue: unknown, or
// not on the main branch yet.
func commitOnMain(ctx *Context, rev string) (short, subject string, err error) {
	root := projectRoot(ctx.Project)
	full, err := gitmain.Git(root, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	full = strings.TrimSpace(full)
	if err != nil || full == "" {
		return "", "", fmt.Errorf("%s is not a commit in %s", rev, root)
	}
	main, err := tracker.MainBranch(root)
	if err != nil || main == "" {
		return "", "", fmt.Errorf("can't tell the main branch of %s", root)
	}
	if _, err := gitmain.Git(root, "merge-base", "--is-ancestor", full, "refs/heads/"+main); err != nil {
		return "", "", fmt.Errorf("%s is not on %s yet: close with it once it lands", rev, main)
	}
	out, err := gitmain.Git(root, "log", "-1", "--format=%h%x00%s", full)
	if err != nil {
		return "", "", fmt.Errorf("reading %s: %w", rev, err)
	}
	short, subject, _ = strings.Cut(strings.TrimSpace(out), "\x00")
	return short, subject, nil
}

// parkStatus returns the side status the issue can move to from status:
// "parked" when the workflow has it, else the first other one.
func parkStatus(wf *tracker.WorkflowConfig, status string) string {
	found := ""
	for _, s := range wf.Statuses {
		if !wf.IsSideStatus(s.Name) {
			continue
		}
		t := wf.ResolveTransition(status, s.Name)
		if t == nil && s.Name != status {
			continue
		}
		if tracker.IsParkedStatus(s.Name) {
			return s.Name
		}
		if found == "" {
			found = s.Name
		}
	}
	return found
}
