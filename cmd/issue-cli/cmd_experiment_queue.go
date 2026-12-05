package main

import (
	"fmt"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/experiment"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// runExperimentQueue puts an experiment on the nightly queue (on) or takes
// it off: the owner's word, like a job's standing start. Workers never
// queue; a lead needs the owner's words.
func runExperimentQueue(ctx *Context, args []string, on bool) error {
	verb := "queue"
	if !on {
		verb = "unqueue"
	}
	slug, rest, err := requireSlug(args, "experiment "+verb)
	if err != nil {
		return err
	}
	fs := newFlagSet("experiment "+verb, ctx)
	ref := fs.String("ref", "", "the branch a night measures (default work/<slug>)")
	quoteFlag := fs.String("quote", "", "the owner's words queueing it (required in an agent session)")
	if err := parseFlags(ctx, fs, rest); err != nil {
		return err
	}
	issue, err := experimentIssue(ctx, slug)
	if err != nil {
		return err
	}
	me := whoAmI(ctx.Project, nil)
	if me.Role == tracker.RoleWorker {
		guardNever(ctx, "experiment queue")
		return fmt.Errorf("workers never queue experiments: a night spends tokens on the owner's word. Ask with a question: comment on your issue")
	}
	quote := strings.TrimSpace(normalizeEscapedText(*quoteFlag))
	who := agentSession(ctx)
	if on && who != "" && quote == "" {
		return &usageError{msg: fmt.Sprintf("experiment queue spends a night's tokens: in an agent session (%s) it needs --quote with the owner's words", who)}
	}
	b, err := experiment.Load(issue.FilePath)
	if err != nil {
		return err
	}
	if b == nil {
		return fmt.Errorf("%s has no experiment block: issue-cli experiment init %s --hypothesis ... --target ...", issue.Slug, issue.Slug)
	}
	if !on {
		if !b.Queue.Waiting() {
			fmt.Fprintf(ctx.Stdout, "%s is not queued; nothing changed.\n", issue.Slug)
			return nil
		}
		b.Queue = nil
		if err := experiment.Save(issue.FilePath, b); err != nil {
			return err
		}
		fmt.Fprintf(ctx.Stdout, "✓ %s is off the nightly queue\n", issue.Slug)
		return nil
	}
	if b.Adopted != nil {
		return fmt.Errorf("%s is already adopted (%s): nothing to measure", issue.Slug, b.Adopted.Commit)
	}
	b.Queue = &experiment.Queue{At: ctx.now(), By: valueOr(who, "owner"), Quote: valueOr(quote, "owner's shell"), Ref: valueOr(strings.TrimSpace(*ref), "work/"+issue.Slug)}
	if err := experiment.Save(issue.FilePath, b); err != nil {
		return err
	}
	_ = tracker.AddCommentBy(issue.FilePath, 0, fmt.Sprintf("experiment: queued for a night (%s) on %q — recorded by %s", b.Queue.Ref, b.Queue.Quote, b.Queue.By), "cli", commentAuthor(ctx.Project, issue))
	fmt.Fprintf(ctx.Stdout, "✓ %s is queued: the next night runs it once against main's baseline and records the verdict; adopting stays the owner's\n", issue.Slug)
	fmt.Fprintln(ctx.Stdout, "  "+tracker.InjectProject(ctx.Project, "issue-cli bench nightly --dry-run"))
	return nil
}
