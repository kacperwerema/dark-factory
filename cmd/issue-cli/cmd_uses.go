package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/testids"
	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/uses"
)

var usesCommand = &Command{
	Name:      "uses",
	ShortHelp: "Where a route or a test id is named: sessions, tests, templates, code",
	LongHelp: `List every line that names a route or a data-testid, so a removal shows what
breaks before it starts: the playtest sessions and scenarios, the tests, the
templates, scripts and styles, the shell scripts, the code (the route's case,
the id's list entry) and the docs, each as file:line with the session step or
the Go function it is in. Read only.

A route starts with / or ?: /status is the project's page (/p/<project>/status,
{{.Prefix}}/status, prefix+"/status", rest == "status") and a global one.
/decisions?classic=1 wants that query, ?classic=1 alone any page with it.
Anything else is a test id (page.area.element; * and # as in
internal/testids). A name matches exactly: /hall is not /hall/ci. A trailing
/ or . lists everything below it too (/hall/ and issues.nomatch.); without it the
last line counts what is below. "(starts it)" marks a literal the code adds
to ("issues.shelf." + id).

It reads text, so it can't see a session that reaches the page by clicking a
link: run every session once after a removal. A shell script's "$base/status"
is /status, and so are the words of a for loop whose variable is the page
("$base/p/x/$r"); a page a variable holds any other way isn't seen. The
Makefile and .github aren't read.

--root <dir> reads another checkout (a worktree: --root .) instead of the
project's.

Examples:
  issue-cli uses /decisions
  issue-cli uses '?classic=1' --root .
  issue-cli uses issues.count 'issues.shelf.*' --json`,
	Run: runUses,
}

func init() { registerCommand(usesCommand) }

func errNoUsesName() error {
	return errors.New("uses needs a route or a test id\n\nExamples:\n  issue-cli uses /decisions\n  issue-cli uses issues.count")
}

func runUses(ctx *Context, args []string) error {
	fs := newFlagSet("uses", ctx)
	root := fs.String("root", "", "read this checkout instead of the project's (a worktree: --root .)")
	if err := parseFlagsArgs(ctx, fs, args, minArgs(1, errNoUsesName())); err != nil {
		return err
	}
	var names []uses.Name
	for _, a := range fs.Args() {
		n, err := uses.Parse(a)
		if err != nil {
			return err
		}
		names = append(names, n)
	}
	dir := *root
	if dir == "" {
		dir = ctx.Project.Root()
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	files := tracker.RepoFiles(dir)
	if len(files) == 0 {
		return fmt.Errorf("no files under %s", dir)
	}
	results, err := uses.Scan(dir, files, names)
	if err != nil {
		return err
	}
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, results)
	}
	for i, r := range results {
		if i > 0 {
			fmt.Fprintln(ctx.Stdout)
		}
		printUses(ctx.Stdout, r)
	}
	return nil
}

// usesTextMax is how much of a line a hit shows.
const usesTextMax = 120

func printUses(w io.Writer, r uses.Result) {
	if r.Total() == 0 {
		fmt.Fprintf(w, "Nothing names %s %s in %d files.\n", r.Kind, r.Name, r.Files)
		if r.Kind == uses.TestID {
			id := strings.TrimSuffix(r.Name, ".")
			page, _, _ := strings.Cut(id, ".")
			if s := testids.Suggest(id); strings.HasPrefix(s, page+".") && s != id {
				fmt.Fprintf(w, "Closest listed id: %s\n", s)
			}
		}
	} else {
		fmt.Fprintf(w, "== %s %s: %s (%d files read) ==\n", r.Kind, r.Name, usesCount(r.Total(), "line"), r.Files)
		for _, g := range r.Groups {
			if len(g.Hits) == 0 {
				fmt.Fprintf(w, "%s: none\n", g.Group)
				continue
			}
			inFiles := map[string]bool{}
			for _, h := range g.Hits {
				inFiles[h.File] = true
			}
			fmt.Fprintf(w, "%s: %s in %s\n", g.Group, usesCount(len(g.Hits), "line"), usesCount(len(inFiles), "file"))
			for _, h := range g.Hits {
				in, starts := "", ""
				if h.In != "" {
					in = h.In + "  "
				}
				if h.Start {
					starts = "(starts it) "
				}
				fmt.Fprintf(w, "  %s:%d  %s%s%s\n", h.File, h.Line, in, starts, cutLine(h.Text, usesTextMax))
			}
		}
	}
	if r.BelowLines > 0 {
		sep := "/"
		if r.Kind == uses.TestID {
			sep = "."
		}
		p, q, hasQuery := strings.Cut(r.Name, "?")
		if hasQuery {
			q = "?" + q
		}
		fmt.Fprintf(w, "Below it: %s more, issue-cli uses '%s%s%s'\n", usesCount(r.BelowLines, "line"), p, sep, q)
	}
}

func usesCount(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// cutLine is s within max characters.
func cutLine(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return s
}
