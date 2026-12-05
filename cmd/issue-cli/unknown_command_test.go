package main

import (
	"strings"
	"testing"
)

// TestUnknownCommandNamesTheCommandThatDoesTheJob pins the error's wording:
// the name, the command that does the job with its short help, and help.
func TestUnknownCommandNamesTheCommandThatDoesTheJob(t *testing.T) {
	isolateTelemetryEnv(t)
	cfg, _ := telemetryFixture(t, "")
	cases := []struct{ typed, want string }{
		// The hint table: words that name a command called otherwise.
		{"body", "unknown command: body\n\nDid you mean: issue-cli show — Full context dump for an issue (alias: show)\n\nRun: issue-cli help"},
		{"add-check", "unknown command: add-check\n\nDid you mean: issue-cli check-add — " + checkAddCommand.ShortHelp + "\n\nRun: issue-cli help"},
		{"checklist-add", "unknown command: checklist-add\n\nDid you mean: issue-cli check-add — " + checkAddCommand.ShortHelp + "\n\nRun: issue-cli help"},
		{"list-comments", "unknown command: list-comments\n\nDid you mean: issue-cli comments — " + commentsCommand.ShortHelp + "\n\nRun: issue-cli help"},
		// A typo, within two edits.
		{"transiton", "unknown command: transiton\n\nDid you mean: issue-cli transition — " + commandRegistry["transition"].ShortHelp + "\n\nRun: issue-cli help"},
		// The one command a name starts.
		{"trans", "unknown command: trans\n\nDid you mean: issue-cli transition — " + commandRegistry["transition"].ShortHelp + "\n\nRun: issue-cli help"},
		// A known command in another case.
		{"Comments", "unknown command: Comments\n\nDid you mean: issue-cli comments — " + commentsCommand.ShortHelp + "\n\nRun: issue-cli help"},
		// Nothing near: no guess.
		{"foo", "unknown command: foo\n\nRun: issue-cli help"},
		{"frob", "unknown command: frob\n\nRun: issue-cli help"},
	}
	for _, c := range cases {
		_, err := invoke(t, "--config", cfg, "--project", "alpha", c.typed)
		if err == nil {
			t.Fatalf("%s: expected an unknown command error", c.typed)
		}
		if err.Error() != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.typed, err.Error(), c.want)
		}
	}
}

// TestCommandHintsNameRealCommands keeps the hint table honest: a hint is
// never a command or alias itself (it would never be reached), and always
// names one that exists.
func TestCommandHintsNameRealCommands(t *testing.T) {
	for word, to := range commandHints {
		if lookupCommand(word) != nil {
			t.Errorf("hint %q is a command or alias now: drop it from commandHints", word)
		}
		if f := strings.Fields(to); len(f) == 0 || lookupCommand(f[0]) == nil {
			t.Errorf("hint %q names %q, which is no command", word, to)
		}
	}
	// The words agents guessed most (clilog.jsonl, 2026-11-26) and the
	// command each names: a dropped or retargeted entry fails here.
	for word, to := range map[string]string{
		"shelf":     "outputs (one output: output show <id>)",
		"children":  "list --parent <epic>",
		"lint":      "health lint",
		"criteria":  "prove",
		"recurring": "jobs",
	} {
		if got := suggestCommand(word); got != to {
			t.Errorf("suggestCommand(%q) = %q, want %q", word, got, to)
		}
		if msg := unknownCommandError(word).Error(); !strings.Contains(msg, "Did you mean: issue-cli "+to) {
			t.Errorf("unknown command %q: error doesn't name %q:\n%s", word, to, msg)
		}
	}
}

func TestSuggestCommand(t *testing.T) {
	cases := map[string]string{
		"chec":      "check", // several start it: the nearest
		"checklst":  "checklist",
		"comment":   "comment",
		"ls":        "list",
		"xy":        "",
		"aaaaaaaaa": "",
	}
	for typed, want := range cases {
		if got := suggestCommand(typed); got != want {
			t.Errorf("suggestCommand(%q) = %q, want %q", typed, got, want)
		}
	}
}

// TestUnknownCommandNamesAFlagAndItsValueAsOneWord: zsh doesn't split an
// unquoted P="--project alpha", so issue-cli $P show sees one word. The error
// names that cause and the two-word form instead of a bare unknown command.
func TestUnknownCommandNamesAFlagAndItsValueAsOneWord(t *testing.T) {
	isolateTelemetryEnv(t)
	cfg, _ := telemetryFixture(t, "")
	for _, word := range []string{"--project alpha", "--config " + cfg} {
		_, err := invoke(t, "--config", cfg, word, "show")
		if err == nil {
			t.Fatalf("%q: expected an error", word)
		}
		flag, val, _ := strings.Cut(word, " ")
		want := "unknown command: " + word + ": that is a flag and its value as one word (zsh doesn't split $VAR): pass `" + flag + " " + val + "` as two words, or use an array\n\nRun: issue-cli help"
		if err.Error() != want {
			t.Errorf("%q:\n got %q\nwant %q", word, err.Error(), want)
		}
	}
}

// TestNearMissSubcommandsNameTheRightCommand: words agents typed beside a
// real command (clilog, 2026-11-26) exit non-zero naming the command that
// does the job.
func TestNearMissSubcommandsNameTheRightCommand(t *testing.T) {
	isolateTelemetryEnv(t)
	cfg, _ := telemetryFixture(t, "")
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"outputs", "show", "out-7"}, "Did you mean: issue-cli output show out-7"},
		{[]string{"outputs", "show"}, "Did you mean: issue-cli output show <id>"},
		{[]string{"queue", "--all"}, "Did you mean: issue-cli queue list --all"},
		{[]string{"lead", "queue"}, "Did you mean: issue-cli queue\n"},
	}
	for _, c := range cases {
		_, err := invoke(t, append([]string{"--config", cfg, "--project", "alpha"}, c.args...)...)
		if err == nil {
			t.Fatalf("%q: expected an error", c.args)
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q:\n got %q\nwant it to contain %q", c.args, err.Error(), c.want)
		}
	}
}
