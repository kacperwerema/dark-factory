package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// Every issue-cli call workflow.yaml's prompts, hints, section bodies, jobs
// and overlays name parses: the command exists and its own parser accepts
// the flags, values and words as written. A call in a code span is checked to
// the end of the span, one outside to the end of its clause. Nothing runs:
// see parseCall.
func TestEveryCommandInWorkflowPromptsParses(t *testing.T) {
	path := filepath.Join("..", "..", "workflow.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	board := parseOnlyBoard(t)
	calls, bad := refusedCalls(t, data, board)
	for _, b := range bad {
		t.Errorf("workflow.yaml:%s", b)
	}
	if calls < 60 {
		t.Fatalf("read only %d issue-cli calls from workflow.yaml (70 when this was written): the scan is broken", calls)
	}
}

// A wrong form planted in the real workflow.yaml is the one thing the check
// reports, with the line it stands on and the parser's own reason.
func TestAWrongCommandFormInAPromptIsRefused(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "workflow.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	board := parseOnlyBoard(t)
	const span = "`issue-cli decisions --in-force <slug>`"
	const bare = `issue-cli comment {{slug}} --text "deferred: <summary>"`
	for _, c := range []struct{ name, old, new, want string }{
		{"unknown command", span, "`issue-cli decisons --in-force <slug>`", "no such command"},
		{"unknown flag", span, "`issue-cli decisions --inforce <slug>`", "unknown flag --inforce"},
		{"flag without its value", span, "`issue-cli append <slug> --body`", "flag needs an argument: --body"},
		{"value without quotes", span, "`issue-cli append <slug> --section Test Plan --body x`", `--section "Test Plan"`},
		{"stray word", span, "`issue-cli list done --all`", `unexpected argument "done"`},
		{"flag and value quoted as one word", span, "`issue-cli comment <slug> \"--text risk: none\"`", "came as one word"},
		{"unknown subcommand", span, "`issue-cli viewer reboot`", "unknown viewer subcommand"},
		{"global flag after the command", span, "`issue-cli list --project <name>`", "--project is a global flag"},
		{"wrong second alternative", span, "`issue-cli prove <slug> <id> --test <Name> | --step-id <id>`", "unknown flag --step-id"},
		{"wrong optional flag", span, "`issue-cli check-script <slug> [--yess]`", "unknown flag --yess"},
		{"after another command", span, "`make install && issue-cli viewer restart --now`", "unknown flag --now"},
		{"span left open on the line", span, "`issue-cli decisions --in-force <slug>", "one line"},
		{"outside a code span", bare, `issue-cli comment {{slug}} --txt "deferred: <summary>"`, "unknown flag --txt"},
		{"too many words after a flag command's parse", span, "`issue-cli prove <slug> AC1 AC2`", `unexpected argument "AC2"`},
		{"too many words, the command's own refusal", span, "`issue-cli set-type <slug> tweak bugfix`", "exactly one type"},
		{"too many words for a subcommand", span, "`issue-cli output show <id> <id>`", "usage: issue-cli output show"},
		{"a count that reads a flag", span, "`issue-cli check-script --lib <slug>`", "unexpected argument"},
		{"a topic's count", span, "`issue-cli process docs extra`", `unexpected argument "extra"`},
		{"a queue item's count", span, "`issue-cli queue drop 12 13 --reason x`", `unexpected argument "13"`},
		{"unknown command outside a code span", bare, `issue-cli coment {{slug}} --text "x"`, "no such command"},
	} {
		t.Run(c.name, func(t *testing.T) {
			i := strings.Index(string(data), c.old)
			if i < 0 {
				t.Fatalf("workflow.yaml no longer has %q: plant the wrong form on another call", c.old)
			}
			line := 1 + strings.Count(string(data[:i]), "\n")
			planted := strings.Replace(string(data), c.old, c.new, 1)
			_, bad := refusedCalls(t, []byte(planted), board)
			if len(bad) != 1 || !strings.HasPrefix(bad[0], fmt.Sprintf("%d: ", line)) || !strings.Contains(bad[0], c.want) {
				t.Fatalf("refused = %q, want one, on line %d, saying %q", bad, line, c.want)
			}
		})
	}
}

// Forms prompts are written in that the CLI accepts are not refused, and
// text that only says issue-cli is no call.
func TestRightCommandFormsInAPromptAreAccepted(t *testing.T) {
	board := parseOnlyBoard(t)
	for prompt, want := range map[string]int{
		"`issue-cli set-meta <slug> --key parent --value <umbrella slug>`":                 1,
		"`issue-cli decide <slug> --provisional --text \"<AC> is checked: <command>\"`":    1,
		"`issue-cli create --title \"...\" --system <CLI|UI|API> --priority <p>`":          1,
		"`issue-cli prove {{slug}} <id> --test <Name> | --step <id> | --commit <sha>`":     1,
		"`issue-cli transition --to \"in progress\"`":                                      1, // the slug left out
		"`./issue-cli --project <name> check-script <slug> [--yes]`":                       1,
		"`issue-cli transition --help`":                                                    1,
		"the lead rewords a box with `issue-cli check-edit`":                               1,
		"`issue-cli <slug> --help`":                                                        0,
		"`issue-cli <command> --help`":                                                     0,
		"edit cmd/issue-cli/context.go, the installed issue-cli or viewer, run `go test`":  0,
		"(how: issue-cli process playtest web, docs/page.md): write it":                    1,
		"never issue-cli check: issue-cli prove <slug> --list. Then stop":                  2,
		"after make install && issue-cli viewer restart, run the checks":                   1,
		"`issue-cli append {{slug}} --body \"## Repro\\n<steps>, what happens, (more)\"`.": 1,
	} {
		data, err := yaml.Marshal(map[string]string{"prompt": prompt})
		if err != nil {
			t.Fatal(err)
		}
		calls, bad := refusedCalls(t, data, board)
		if len(bad) > 0 || calls != want {
			t.Errorf("%s\n%d calls, refused %q; want %d and none refused", prompt, calls, bad, want)
		}
	}
	// A comment in the file is no prompt.
	if calls, bad := refusedCalls(t, []byte("# `issue-cli nope --x`\nprompt: hello\n"), board); calls != 0 || len(bad) > 0 {
		t.Errorf("comment: %d calls, refused %q; want none", calls, bad)
	}
}

// Parsing a call that would write leaves the board as it was, with a slug
// that is an issue there: the command stops at its parse.
func TestParsingAPromptCallRunsNothing(t *testing.T) {
	board := parseOnlyBoard(t)
	path := filepath.Join(board, "cli", "sample.md")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range [][]string{
		{"comment", "cli/sample", "--text", "hello"},
		{"append", "cli/sample", "--body", "hello"},
		{"transition", "cli/sample", "--to", "done"},
		{"create", "--title", "Planted"},
	} {
		if err := parseCall(board, call); err != nil {
			t.Errorf("%v: %v", call, err)
		}
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Errorf("the issue changed:\n%s", after)
	}
	if files, _ := filepath.Glob(filepath.Join(board, "*", "*")); len(files) != 1 {
		t.Errorf("board files = %v, want the one issue", files)
	}
	// Without parse-only the same comment does write: the check above can fail.
	ctx := parseOnlyContext(board)
	ctx.parseOnly = false
	if err := lookupCommand("comment").Run(ctx, []string{"cli/sample", "--text", "hello"}); err != nil {
		t.Fatalf("comment: %v", err)
	}
	if files, _ := filepath.Glob(filepath.Join(board, "*", "*")); len(files) == 1 {
		if after, _ := os.ReadFile(path); string(after) == string(before) {
			t.Error("comment without parse-only wrote nothing: this test proves nothing")
		}
	}
}

// sampleSlug is the one issue on parseOnlyBoard.
const sampleSlug = "cli/sample"

// parseOnlyBoard is a throwaway board with one issue, in an environment where
// a command that went past its parse would find no project, no config and no
// program to run. The session's slug is set, as in a worker's session, so a
// call that leaves the slug out parses.
func parseOnlyBoard(t *testing.T) string {
	t.Helper()
	isolateTelemetryEnv(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv(tracker.OwnSlugEnv, sampleSlug)
	board := t.TempDir()
	if err := os.Mkdir(filepath.Join(board, "cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(board, "cli", "sample.md"), "---\ntitle: Sample\nstatus: in progress\n---\n\nBody.\n")
	withCwd(t, t.TempDir())
	return board
}

func parseOnlyContext(board string) *Context {
	return &Context{
		Stdout:    io.Discard,
		Stderr:    io.Discard,
		Stdin:     strings.NewReader(""),
		Project:   &tracker.Project{Name: "sample", Slug: "sample", IssueDir: board},
		Now:       time.Now,
		parseOnly: true,
	}
}

// parseCall parses one call (the words after issue-cli) with the CLI's own
// parser: the globals as runTraced splits them, then the command's Run in a
// parse-only context, which ends at its parse. Run's error is the refusal.
func parseCall(board string, words []string) (err error) {
	split, err := splitGlobalAndCommand(expandGlobalFlagEquals(words))
	if err != nil {
		return err
	}
	if split.command == "" {
		return errors.New("no command")
	}
	cmd := lookupCommand(split.command)
	if cmd == nil {
		return fmt.Errorf("no such command: %s", split.command)
	}
	if split.command == "help" || wantsHelp(split.args) || len(split.args) == 0 {
		return nil // a command named with no words is a mention, not a call
	}
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		if _, ok := r.(introspectedFlags); !ok {
			panic(r)
		}
		err = nil
	}()
	if err := cmd.Run(parseOnlyContext(board), split.args); err != nil {
		return err
	}
	return fmt.Errorf("%s ended without parsing its arguments: parse them with parseFlags, parseFlagsArgs or parsePositionals", split.command)
}

// refusedCalls reads the issue-cli calls in a workflow file's string values
// (comments are none) and returns how many it parsed and a "<line>: …" for
// each the parser refuses.
func refusedCalls(t *testing.T, data []byte, board string) (calls int, bad []string) {
	t.Helper()
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	check := func(line int, text string, span bool) {
		for _, m := range callStartRe.FindAllStringIndex(text, -1) {
			tail := text[m[1]:]
			words, marked, err := callWords(tail, span)
			if err == nil && !isCall(words, marked, span) {
				continue
			}
			calls++
			if err == nil {
				for _, alt := range alternatives(words) {
					if err = parseCall(board, alt); err != nil {
						break
					}
				}
			}
			if err != nil {
				reason, _, _ := strings.Cut(err.Error(), "\n\nRun:")
				bad = append(bad, fmt.Sprintf("%d: `issue-cli %s` is refused: %s", line, strings.Join(words, " "), reason))
			}
		}
	}
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		if n.Kind == yaml.ScalarNode && n.Tag == "!!str" {
			for i, l := range strings.Split(n.Value, "\n") {
				line := n.Line
				if n.Style&yaml.LiteralStyle != 0 {
					line += i + 1 // the text starts below the |
				}
				parts := strings.Split(l, "`")
				if len(parts)%2 == 0 && callStartRe.MatchString(strings.Join(parts, " ")) {
					bad = append(bad, fmt.Sprintf("%d: a code span is not closed on its line: write an issue-cli call on one line", line))
					continue
				}
				for j, p := range parts {
					check(line, p, j%2 == 1)
				}
			}
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(&root)
	return calls, bad
}

// callStartRe finds issue-cli as a word of its own, not cmd/issue-cli.
var callStartRe = regexp.MustCompile(`(?:^|[\s("])(?:\./)?issue-cli(?:\s+|$)`)

// placeholderRe is a <placeholder> or {{template value}}: one word, whatever
// is inside.
var placeholderRe = regexp.MustCompile(`^(?:<[A-Za-z][^<>]*>|\{\{[^{}]*\}\})`)

// slugPlaceholderRe is the placeholder of an issue's slug, which parses as the
// board's issue: a word that names no issue counts as the command's own word.
var slugPlaceholderRe = regexp.MustCompile(`^(?:<slug>|\{\{ *slug *\}\})$`)

// spanEndRe ends a call anywhere; clauseEndRe ends one outside a code span,
// where prose follows it.
var (
	spanEndRe   = regexp.MustCompile(`^(?:;|&&|\|\|)`)
	clauseEndRe = regexp.MustCompile(`^(?:[;()]|&&|\|\||—|[,.:](?:\s|$))`)
)

// callWords splits the text after issue-cli as a shell does, up to the end of
// the call. A placeholder is the word "1" (a value any flag takes), a slug's the board's
// issue; marked
// says a placeholder or flag was among the words.
func callWords(s string, span bool) (words []string, marked bool, err error) {
	end := clauseEndRe
	if span {
		end = spanEndRe
	}
	var w strings.Builder
	in := false
	flush := func() {
		if in {
			words = append(words, w.String())
		}
		w.Reset()
		in = false
	}
	for s != "" {
		if p := placeholderRe.FindString(s); p != "" {
			if slugPlaceholderRe.MatchString(p) {
				w.WriteString(sampleSlug)
			} else {
				w.WriteByte('1')
			}
			in, marked = true, true
			s = s[len(p):]
			continue
		}
		if end.MatchString(s) {
			break
		}
		switch c := s[0]; {
		case c == ' ' || c == '\t':
			flush()
			s = s[1:]
		case c == '"' || c == '\'' && (!in || strings.HasSuffix(w.String(), "=")):
			in = true
			i := 1
			for ; i < len(s) && s[i] != c; i++ {
				if s[i] == '\\' && c == '"' && i+1 < len(s) && strings.IndexByte("\"\\$`", s[i+1]) >= 0 {
					i++
				}
				w.WriteByte(s[i])
			}
			if i == len(s) {
				flush()
				return words, marked, errors.New("a quote is not closed")
			}
			s = s[i+1:]
		default:
			in = true
			w.WriteByte(c)
			s = s[1:]
		}
	}
	flush()
	for i, word := range words {
		if strings.HasPrefix(word, "[-") { // [--yes], [--version <v>]
			word = word[1:]
			for j := i; j < len(words); j++ {
				if j == i {
					words[j] = word
				}
				if strings.HasSuffix(words[j], "]") {
					words[j] = strings.TrimSuffix(words[j], "]")
					break
				}
			}
		}
		marked = marked || strings.HasPrefix(words[i], "--")
	}
	return words, marked, nil
}

// isCall reports whether words are a call and not prose or a stand-in: in a
// code span any command name is one (a placeholder there, `issue-cli
// <command>`, is not); outside, a word that is no command is prose unless
// flags or placeholders come with it.
func isCall(words []string, marked, span bool) bool {
	if len(words) == 0 || words[0] == "1" || words[0] == sampleSlug {
		return false
	}
	split, err := splitGlobalAndCommand(words)
	if err != nil || lookupCommand(split.command) != nil {
		return true
	}
	return span || marked
}

// alternatives are the calls a written one stands for: `prove <id> --test
// <Name> | --step <id>` is prove <id> with either flag. A | before anything
// but a flag is a shell pipe, which ends the call.
func alternatives(words []string) [][]string {
	var parts [][]string
	start := 0
	for i := 0; i <= len(words); i++ {
		if i == len(words) || words[i] == "|" {
			parts = append(parts, words[start:i])
			start = i + 1
		}
	}
	out := [][]string{parts[0]}
	base := len(parts[0])
	for i, w := range parts[0] {
		if i > 0 && strings.HasPrefix(w, "--") {
			base = i
			break
		}
	}
	for _, p := range parts[1:] {
		if len(p) == 0 || !strings.HasPrefix(p[0], "-") {
			break
		}
		out = append(out, append(append([]string{}, parts[0][:base]...), p...))
	}
	return out
}
