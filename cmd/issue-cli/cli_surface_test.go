package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

var updateCLISurface = flag.Bool("update-cli-surface", false, "rewrite testdata/cli-surface.txt from the command registry")

const cliSurfaceFile = "testdata/cli-surface.txt"

const cliSurfaceUpdate = "go test ./cmd/issue-cli -run TestCLISurfaceIsPinned -update-cli-surface"

// removedBefore1 lists the commands and flags that go before 1.0, with the
// reason: the pin skips them, so dropping one is not red. Keep it short;
// an entry is a line of cli-surface.txt ("<command>" or "<command> --<flag>"),
// and every entry on it still exists (a dropped one comes off the list).
var removedBefore1 = map[string]string{
	"lead spawn --attach": "deprecated with no effect since lead_terminal decides how the lead opens",
}

// TestCLISurfaceIsPinned holds every command, subcommand, alias and flag
// name the registry has against testdata/cli-surface.txt: within 1.x a
// name may be added, never removed or renamed, since agents' prompts,
// scripts and workflow.yaml commands already call it. A new name passes and
// says how to add it to the list. Help topics (help, process) are pages,
// not commands, and are not on it.
func TestCLISurfaceIsPinned(t *testing.T) {
	file, err := filepath.Abs(cliSurfaceFile)
	if err != nil {
		t.Fatal(err)
	}
	now, unknown := cliSurface(t)
	for _, u := range unknown {
		t.Errorf("%s: flags could not be read (introspection failed): the command must call parseFlags before doing work", u)
	}
	if *updateCLISurface {
		if err := os.WriteFile(file, []byte(strings.Join(now, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %d lines to %s", len(now), cliSurfaceFile)
		return
	}
	pinned := readCLISurface(t, file)
	if len(pinned) < 100 || !containsString(pinned, "transition --to") || !containsString(pinned, "global --project") {
		t.Fatalf("%s holds only %d lines or lacks transition --to / global --project; the list or its reader is broken", cliSurfaceFile, len(pinned))
	}
	errs, note := checkCLISurface(pinned, now)
	for _, e := range errs {
		t.Error(e)
	}
	if note != "" {
		t.Log(note)
	}
	for entry := range removedBefore1 {
		if !containsString(now, entry) {
			t.Errorf("removedBefore1 names %q, which the registry no longer has: take it off the list", entry)
		}
	}

	t.Run("a removed command is red", func(t *testing.T) {
		errs, _ := checkCLISurface(pinned, without(now, func(l string) bool { return l == "comment" || strings.HasPrefix(l, "comment ") }))
		if len(errs) == 0 || !anyContains(errs, `command "comment" was removed or renamed`) {
			t.Errorf("registry without comment: want a removed-or-renamed error naming it, got %q", errs)
		}
	})
	t.Run("a renamed flag is red", func(t *testing.T) {
		renamed := append(without(now, func(l string) bool { return l == "transition --to" }), "transition --target")
		sort.Strings(renamed)
		errs, note := checkCLISurface(pinned, renamed)
		if len(errs) != 1 || !strings.Contains(errs[0], `flag "transition --to" was removed or renamed`) {
			t.Errorf("transition --to renamed --target: want one removed-or-renamed error, got %q", errs)
		}
		if !strings.Contains(note, "transition --target") {
			t.Errorf("the new name should be noted as added, got %q", note)
		}
	})
	t.Run("a removed subcommand is red", func(t *testing.T) {
		errs, _ := checkCLISurface(pinned, without(now, func(l string) bool {
			return l == "workflow catalog-check" || strings.HasPrefix(l, "workflow catalog-check ")
		}))
		if !anyContains(errs, `command "workflow catalog-check" was removed or renamed`) {
			t.Errorf("registry without workflow catalog-check: want an error naming it, got %q", errs)
		}
	})
	t.Run("an added name passes with the update note", func(t *testing.T) {
		added := append(append([]string(nil), now...), "zz-probe", "zz-probe --zz-flag")
		sort.Strings(added)
		errs, note := checkCLISurface(pinned, added)
		if len(errs) != 0 {
			t.Errorf("an added command: want no error, got %q", errs)
		}
		if !strings.Contains(note, "zz-probe --zz-flag") || !strings.Contains(note, cliSurfaceUpdate) {
			t.Errorf("an added command: want a note naming it and the update command, got %q", note)
		}
	})
	t.Run("a name removed before 1.0 is exempt", func(t *testing.T) {
		for entry := range removedBefore1 {
			if !containsString(pinned, entry) {
				continue
			}
			errs, _ := checkCLISurface(pinned, without(now, func(l string) bool { return l == entry }))
			if len(errs) != 0 {
				t.Errorf("dropping %q (on removedBefore1): want no error, got %q", entry, errs)
			}
		}
	})
}

// cliSurface lists the registry as sorted lines: "global --<flag>" per
// global flag, "<command>" and "<command> <sub>" per command, "<command>
// --<flag>" per flag it parses (its FlagSet, read by introspection, and its
// ExtraFlags), and "alias <alias> = <command>". unknown names the commands
// whose flags introspection could not read.
func cliSurface(t *testing.T) (lines, unknown []string) {
	t.Helper()
	withCwd(t, t.TempDir())
	m := buildManifest()
	for _, g := range m.GlobalFlags {
		lines = append(lines, "global --"+g)
	}
	for _, c := range m.Commands {
		lines = append(lines, c.Name)
		for _, a := range c.Aliases {
			lines = append(lines, "alias "+a+" = "+c.Name)
		}
		for _, s := range c.Subcommands {
			lines = append(lines, c.Name+" "+s)
		}
		for key, flags := range c.Flags {
			for _, f := range flags {
				lines = append(lines, key+" --"+strings.TrimPrefix(f, "--"))
			}
		}
		unknown = append(unknown, c.FlagsUnknown...)
	}
	sort.Strings(lines)
	return dedupe(lines), unknown
}

// checkCLISurface compares the pinned lines with the registry's now: one
// error per pinned name it lacks (unless removedBefore1 names it), and a
// note listing the added ones with the command that adds them to the list.
func checkCLISurface(pinned, now []string) (errs []string, note string) {
	have := map[string]bool{}
	for _, l := range now {
		have[l] = true
	}
	was := map[string]bool{}
	for _, l := range pinned {
		was[l] = true
		if have[l] {
			continue
		}
		if _, ok := removedBefore1[l]; ok {
			continue
		}
		kind := "command"
		if strings.Contains(l, " --") || strings.HasPrefix(l, "alias ") {
			kind = "flag"
			if strings.HasPrefix(l, "alias ") {
				kind = "alias"
			}
		}
		errs = append(errs, fmt.Sprintf("%s %q was removed or renamed: an agent's prompt, a script or a workflow.yaml command that calls it breaks. Keep the name (a new one can sit beside it); if dropping it is meant, say so in the changelog and run %s", kind, l, cliSurfaceUpdate))
	}
	var added []string
	for _, l := range now {
		if !was[l] {
			added = append(added, "  "+l)
		}
	}
	if len(added) > 0 {
		note = fmt.Sprintf("%d name(s) not yet in %s:\n%s\nadd them with: %s", len(added), cliSurfaceFile, strings.Join(added, "\n"), cliSurfaceUpdate)
	}
	return errs, note
}

func readCLISurface(t *testing.T, file string) []string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read %s: %v (write it with: %s)", cliSurfaceFile, err, cliSurfaceUpdate)
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}

func without(lines []string, drop func(string) bool) []string {
	var out []string
	for _, l := range lines {
		if !drop(l) {
			out = append(out, l)
		}
	}
	return out
}

func dedupe(sorted []string) []string {
	var out []string
	for i, l := range sorted {
		if i == 0 || l != sorted[i-1] {
			out = append(out, l)
		}
	}
	return out
}

func containsString(lines []string, want string) bool {
	for _, l := range lines {
		if l == want {
			return true
		}
	}
	return false
}

func anyContains(lines []string, sub string) bool {
	for _, l := range lines {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}
