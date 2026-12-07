package main

import (
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/cmd/issue-cli/templates"
)

// templateProseWords are the words that follow "issue-cli" in a bundled
// template's prose ("issue-cli is …", "the issue-cli with the …") rather than
// a command. Any other word in that place must be a command.
// The same list covers the word after a command used as a noun ("the
// issue-cli release that last changed it").
var templateProseWords = []string{"with", "that", "is", "itself", "command", "and", "or", "the", "to", "for", "in", "on", "as"}

// templateValueFirst names the commands whose first word may be a value
// instead of one of their Subcommands, with what that value is.
var templateValueFirst = map[string]string{
	"handoff": "the department asked (handoff legal --for <slug>)",
}

var templateWordRe = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// templateCommandWords returns the words of a templateCommandRe match after
// the global --project and before a bare --.
func templateCommandWords(args string) []string {
	words := strings.Fields(args)
	for len(words) >= 2 && words[0] == "--project" {
		words = words[2:]
	}
	if i := slices.Index(words, "--"); i >= 0 {
		words = words[:i]
	}
	return words
}

// staleTemplateCommands lists each issue-cli call in text that names a
// command, or a sub-command of one, the CLI doesn't have.
func staleTemplateCommands(path, text string) []string {
	var bad []string
	for _, m := range templateCommandRe.FindAllStringSubmatch(text, -1) {
		words := templateCommandWords(m[1])
		if len(words) == 0 || !templateWordRe.MatchString(words[0]) {
			continue // a placeholder, flag or punctuation, not a name
		}
		cmd := lookupCommand(words[0])
		if cmd == nil {
			if !slices.Contains(templateProseWords, words[0]) {
				bad = append(bad, fmt.Sprintf("%s: `issue-cli%s` names no command %q (a prose word goes in templateProseWords)", path, m[1], words[0]))
			}
			continue
		}
		if len(cmd.Subcommands) == 0 || len(words) < 2 || !templateWordRe.MatchString(words[1]) {
			continue
		}
		sub := words[1]
		if _, ok := templateValueFirst[cmd.Name]; ok || slices.Contains(templateProseWords, sub) {
			continue
		}
		if _, ok := cmd.SubAliases[sub]; ok || slices.Contains(cmd.Subcommands, sub) {
			continue
		}
		bad = append(bad, fmt.Sprintf("%s: `issue-cli%s`: %s has no sub-command %q; it has %v", path, m[1], cmd.Name, sub, cmd.Subcommands))
	}
	return bad
}

// Every issue-cli command and sub-command a bundled template names is one the
// CLI has: a renamed command in a department prompt would send an agent to a
// call that fails.
func TestBundledTemplatesNameRealCommands(t *testing.T) {
	calls := 0
	err := fs.WalkDir(templates.FS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := templates.FS.ReadFile(path)
		if err != nil {
			return err
		}
		calls += len(templateCommandRe.FindAllString(string(data), -1))
		for _, b := range staleTemplateCommands(path, string(data)) {
			t.Error(b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls == 0 {
		t.Fatal("found no issue-cli calls in the bundled templates")
	}
}

// The check catches a renamed command and a renamed sub-command, and lets
// prose and real calls through.
func TestStaleTemplateCommandsCatchesUnknownNames(t *testing.T) {
	for _, c := range []struct {
		line  string
		stale bool
	}{
		{"Run `issue-cli frobnicate <slug>`.", true},
		{"Run `issue-cli --project dark-factory frobnicate`.", true},
		{"Run `issue-cli memory frobnicate <id>`.", true},
		{"Run `issue-cli goal frobnicate`.", true},
		{"Run `issue-cli memory forget <id>`.", false},
		{"Run `issue-cli goal write`.", false},
		{"Run `issue-cli --project dark-factory show <slug>`.", false},
		{"the issue-cli release that last changed it", false},
		{"talk to issue-cli with the key", false},
		{"Run `issue-cli handoff legal --for <slug>`.", false},
	} {
		got := staleTemplateCommands("fixture.md", c.line)
		if (len(got) > 0) != c.stale {
			t.Errorf("%q: stale=%v, want %v (%v)", c.line, len(got) > 0, c.stale, got)
		}
	}
}
