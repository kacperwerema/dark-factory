package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// Context carries the shared state every Command.Run receives. Each subcommand
// reads JSON-mode and per-stream IO from here instead of the package globals
// the old switch-based dispatcher relied on, so two commands can run
// concurrently with different settings without racing.
type Context struct {
	JSONOutput bool
	Stdout     io.Writer
	Stderr     io.Writer
	Stdin      io.Reader
	Project    *tracker.Project

	// AllProjects is every project parsed from projects.yaml (or a
	// single-element slice in bootstrap/local-issues mode). Used by error
	// helpers to enumerate configured slugs when an issue can't be found in a
	// multi-project setup so dispatched bots get a clear "retry with --project"
	// pointer instead of a flat "not found".
	AllProjects []tracker.Project

	// ConfigPath / ProjectSlug capture the global flags for the few commands
	// that reload the project (e.g. process subcommands that re-resolve a
	// system-scoped workflow).
	ConfigPath  string
	ProjectSlug string
	// Config is where ConfigPath came from (findConfig), for `projects` and
	// report-bug's "why".
	Config configSource

	Now func() time.Time

	// Telemetry bookkeeping (see telemetry.go). flagSets collects every
	// FlagSet the command parsed so the event can list flag names without
	// values; issue is the issue findIssueOrErr resolved, if any.
	flagSets []*flag.FlagSet
	issue    *tracker.Issue
	// introspect makes parseFlags abort the command with the populated
	// FlagSet instead of parsing — used to enumerate a command's flags
	// without running it.
	introspect bool
	// parseOnly makes parseFlags, parseFlagsArgs and parsePositionals abort
	// the command once its real args parsed, before any work: the args the
	// parser refuses come back as Run's error. Set only by tests, which check
	// written-down commands with it (workflow_commands_test.go).
	parseOnly bool

	// sandbox is the sandbox verdict, computed once (sandbox_pass.go);
	// sandboxPassed / sandboxRefused say the worker guard passed a verb on
	// a marked sandbox, or refused a never-in-sandbox one there (clilog).
	sandbox        *sandboxVerdict
	sandboxPassed  bool
	sandboxRefused bool

	// red names what a check found red, for the clilog record (Record.Red):
	// catalog-check sets the ids of the entries and templates it asks about.
	red []string

	// refusedRule is the id of the rule a command's own refusal stands for
	// (ship/changelog, check/owner_box, …), for the clilog record
	// (Record.Rule); a workflow rule's refusal carries its id in the error
	// instead (tracker.RefusingRule).
	refusedRule string
}

// refuse records rule as the call's refusing rule and returns err.
func (c *Context) refuse(rule string, err error) error {
	if err != nil && c.refusedRule == "" {
		c.refusedRule = rule
	}
	return err
}

func (c *Context) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Command is one entry in the registry. Run owns its own flag.FlagSet and
// returns errors instead of calling os.Exit.
type Command struct {
	Name      string
	ShortHelp string
	LongHelp  string
	Run       func(ctx *Context, args []string) error

	// Subcommands lists the first-positional subcommands (or topics) the
	// command dispatches on. Telemetry records the subcommand only when it is
	// one of these, and the usage report flags the ones never called.
	Subcommands []string
	// SubAliases maps an accepted alternative subcommand spelling to its
	// canonical entry in Subcommands (e.g. data "rm" → "remove").
	SubAliases map[string]string
	// ExtraFlags names flags the command parses by hand instead of through a
	// FlagSet (e.g. transition's repeatable --field), so telemetry and the
	// never-used report still see them.
	ExtraFlags []string
	// LateProject lets the global --project come after the command too
	// (splitGlobalAndCommand moves it in front).
	LateProject bool
}

// stdinIsTTY reports whether stdin is connected to a terminal, defined here
// (in addition to workflow_init.go) for use by any FlagSet that needs to
// disambiguate piped vs. interactive input.
func contextStdinIsTTY(ctx *Context) bool {
	if f, ok := ctx.Stdin.(*os.File); ok {
		info, err := f.Stat()
		if err == nil {
			return info.Mode()&os.ModeCharDevice != 0
		}
	}
	return false
}

// requireSlug pulls the slug positional argument from the front of args,
// returning an error formatted to match the historical "<cmd> requires <slug>"
// message that tests and bots rely on.
func requireSlug(args []string, cmd string) (string, []string, error) {
	if len(args) == 0 {
		return "", nil, fmt.Errorf("%s requires <slug>\n\nExample:\n  issue-cli %s <slug>", cmd, cmd)
	}
	// A flag where the slug belongs would otherwise be looked up as an issue
	// ("issue not found: --text").
	if isFlagToken(args[0]) {
		top, _, _ := strings.Cut(cmd, " ")
		return "", nil, &usageError{msg: fmt.Sprintf("%s takes <slug> first, then flags: issue-cli %s <slug> %s ...\n\nRun: issue-cli %s --help", cmd, cmd, args[0], top)}
	}
	return args[0], args[1:], nil
}

// newFlagSet builds a FlagSet that writes its own usage/error output to
// ctx.Stderr and refuses to call os.Exit on parse error. This is the standard
// constructor every cmd_*.go file uses.
func newFlagSet(name string, ctx *Context) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(ctx.Stderr)
	return fs
}

// parseFlags is the one place every command parses its FlagSet. Flags may
// come anywhere in args (before or after positionals; "--" ends them), and
// any positional left over is an error: use parseFlagsArgs for commands that
// take positionals. It records the FlagSet for telemetry (flag names only)
// and, in introspection mode, aborts the command before any work by
// panicking with the fully defined FlagSet — see introspectFlags.
func parseFlags(ctx *Context, fs *flag.FlagSet, args []string) error {
	if err := parseArgs(ctx, fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		err := unexpectedArgError(fs, fs.Arg(0))
		if hint := quoteItHint(fs, args); hint != "" {
			err.msg = fmt.Sprintf("unexpected argument %q for '%s'\n\n%s%s", fs.Arg(0), fs.Name(), hint, helpHint(fs))
		}
		return err
	}
	ctx.parsed(fs)
	return nil
}

// quoteItHint names the quoted form when the first stray word follows a
// string flag's value: `append <slug> --section Test Plan` meant
// `--section "Test Plan"`. The words up to the next flag join the value.
// Any other stray word gets no hint ("").
func quoteItHint(fs *flag.FlagSet, args []string) string {
	for i := 0; i+2 < len(args); i++ {
		a := args[i]
		if a == "--" {
			return ""
		}
		if !isFlagToken(a) {
			return "" // an earlier word is the stray one
		}
		name, _, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
		f := fs.Lookup(name)
		if f == nil || hasValue || isBoolFlag(f) {
			continue
		}
		value := args[i+1]
		if g, ok := f.Value.(flag.Getter); !ok || !isString(g.Get()) {
			i++
			continue
		}
		parts := []string{value}
		j := i + 2
		for ; j < len(args) && args[j] != "--" && !isFlagToken(args[j]); j++ {
			parts = append(parts, args[j])
		}
		if len(parts) > 1 {
			return fmt.Sprintf("A value with a space needs quotes: %s %s", a, hintValue(strings.Join(parts, " ")))
		}
		i = j - 1
	}
	return ""
}

func isString(v any) bool {
	_, ok := v.(string)
	return ok
}

// hintValue writes the joined value for the hint: in double quotes, as the
// owner would type it, when nothing in it means anything there to a shell;
// else through shell.Quote.
func hintValue(v string) string {
	if strings.ContainsAny(v, "\"$`\\!") {
		return shell.Quote(v)
	}
	return `"` + v + `"`
}

func unexpectedArgError(fs *flag.FlagSet, arg string) *usageError {
	return &usageError{msg: fmt.Sprintf("unexpected argument %q for '%s'%s", arg, fs.Name(), helpHint(fs))}
}

// parseFlagsArgs is parseFlags for commands that read positionals from
// fs.Args(): flags still parse anywhere. counts check how many positionals
// there are (maxArgs, minArgs, exactArgs, rangeArgs, or a func that reads a
// flag): they run inside the parse, so a parseOnly call sees them, and a check
// by hand after it would not be (TestPositionalCountsAreCheckedInTheParse).
func parseFlagsArgs(ctx *Context, fs *flag.FlagSet, args []string, counts ...argCount) error {
	if err := parseArgs(ctx, fs, args); err != nil {
		return err
	}
	for _, check := range counts {
		if err := check(fs); err != nil {
			return err
		}
	}
	ctx.parsed(fs)
	return nil
}

// argCount refuses a parsed command's positionals, by how many there are.
type argCount func(fs *flag.FlagSet) error

// rangeArgs refuses fewer positionals than min or more than max (max < 0: no
// limit) with the command's own error.
func rangeArgs(min, max int, refusal error) argCount {
	return func(fs *flag.FlagSet) error {
		if n := fs.NArg(); n < min || max >= 0 && n > max {
			return refusal
		}
		return nil
	}
}

func exactArgs(n int, refusal error) argCount { return rangeArgs(n, n, refusal) }

func minArgs(n int, refusal error) argCount { return rangeArgs(n, -1, refusal) }

// maxArgs refuses more than n positionals, with refusal when the command has
// its own words for it, else as an unexpected argument.
func maxArgs(n int, refusal ...error) argCount {
	return func(fs *flag.FlagSet) error {
		switch {
		case fs.NArg() <= n:
			return nil
		case len(refusal) > 0:
			return refusal[0]
		}
		return unexpectedArgError(fs, fs.Arg(n))
	}
}

// parsed ends a parseOnly call: the args parsed, so the command stops here.
func (c *Context) parsed(fs *flag.FlagSet) {
	if c.parseOnly {
		panic(introspectedFlags{fs})
	}
}

// parseArgs is the parse itself, shared by parseFlags, parseFlagsArgs and
// parsePositionals, which check the positionals each its own way.
func parseArgs(ctx *Context, fs *flag.FlagSet, args []string) error {
	if ctx.introspect {
		panic(introspectedFlags{fs})
	}
	ctx.flagSets = append(ctx.flagSets, fs)
	// Before --json joins fs: it is on every command, so text about it is text.
	if err := refuseFlagWord(fs, args); err != nil {
		return err
	}
	// The global --json also works after the command (`list --all --json`),
	// unless the command defines its own.
	if fs.Lookup("json") == nil {
		fs.BoolVar(&ctx.JSONOutput, "json", ctx.JSONOutput, "output as JSON")
	}
	// The stdlib's message and full usage dump are replaced by usageError.
	fs.SetOutput(io.Discard)
	if err := fs.Parse(flagsFirst(fs, args)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return newFlagUsageError(fs, err)
	}
	return nil
}

// parsePositionals parses args for a command that defines no flags, so any
// flag is unknown, and returns the positionals; more than max of them is an
// error (max < 0: no limit).
func parsePositionals(ctx *Context, name string, args []string, max int) ([]string, error) {
	fs := newFlagSet(name, ctx)
	if err := parseArgs(ctx, fs, args); err != nil {
		return nil, err
	}
	if max >= 0 {
		if err := maxArgs(max)(fs); err != nil {
			return nil, err
		}
	}
	ctx.parsed(fs)
	return fs.Args(), nil
}

// flagsFirst reorders args so every flag (with its value) comes before the
// positionals, which follow a "--" in their original order. The stdlib
// FlagSet stops at the first positional, so without this a flag after one
// (`list done --all`) was silently dropped. A token is a flag when it starts
// with "-" and is not a bare "-" or a negative number; a flag the FlagSet
// knows as non-boolean takes the next token as its value unless written as
// --name=value. Unknown flags stay in the flag part so Parse rejects them.
// A non-boolean flag with no value (last, before "--", or before another
// flag of fs) goes last with nothing after it, so Parse says "flag needs an
// argument" instead of taking the "--" added here, or the next flag, as its
// value (`check-script --new` named a script "--").
func flagsFirst(fs *flag.FlagSet, args []string) []string {
	flags, words, literal, dangling := splitFlags(fs, args)
	if dangling != "" {
		return append(flags, dangling)
	}
	return append(append(append(flags, "--"), words...), literal...)
}

// splitFlags is flagsFirst's walk: the flags with their values, the words
// among them, and whatever came after a "--". A non-boolean flag of fs that
// is last or followed by "--" or another flag of fs takes no value: the
// first such is dangling, left out of flags.
func splitFlags(fs *flag.FlagSet, args []string) (flags, words, literal []string, dangling string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			literal = args[i+1:]
			break
		}
		if !isFlagToken(a) {
			words = append(words, a)
			continue
		}
		name, _, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
		f := fs.Lookup(name)
		if f == nil || hasValue || isBoolFlag(f) {
			flags = append(flags, a)
			continue
		}
		if i+1 == len(args) || namesFlag(fs, args[i+1]) {
			if dangling == "" {
				dangling = a
			} else {
				flags = append(flags, a)
			}
			continue
		}
		flags = append(flags, a, args[i+1])
		i++
	}
	return flags, words, literal, dangling
}

// refuseFlagWord refuses a word that starts with one of fs's flags and a
// space: `memory add "fact" "--supersedes m-1"` is a flag and its value quoted
// together, and taken as text it was stored with the flag not acted on. Text
// that names no flag of the command stays text, and so does anything after a
// "--", which is how to say the text really starts that way.
func refuseFlagWord(fs *flag.FlagSet, args []string) error {
	_, words, _, _ := splitFlags(fs, args)
	for _, w := range words {
		m := flagWordRe.FindStringSubmatch(w)
		if m == nil || fs.Lookup(m[2]) == nil {
			continue
		}
		flagName := m[1] + m[2]
		return &usageError{msg: fmt.Sprintf("%s and the words after it came as one word for '%s': quote only its value, or put -- before text that really starts with %s%s", flagName, fs.Name(), flagName, helpHint(fs)), parse: true}
	}
	return nil
}

// flagTokenRe matches "-name", "--name" and "--name=value": a word that is
// meant as a flag. Text that merely starts with a dash ("- [ ] item",
// "--force is bad", "-5") is a positional, unless refuseFlagWord finds it
// names a flag of the command.
var flagTokenRe = regexp.MustCompile(`^--?[A-Za-z][A-Za-z0-9_-]*(=|$)`)

// flagWordRe matches a flag's name followed by a space, in one word.
var flagWordRe = regexp.MustCompile(`^(--?)([A-Za-z][A-Za-z0-9_-]*)\s`)

// namesFlag reports whether a is "--" or a flag of fs (or -h, --help): a
// word that can't be the value of the flag before it.
func namesFlag(fs *flag.FlagSet, a string) bool {
	if a == "--" {
		return true
	}
	if !isFlagToken(a) {
		return false
	}
	name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
	return fs.Lookup(name) != nil || name == "h" || name == "help"
}

// isFlagToken reports whether a looks like a flag rather than a value.
func isFlagToken(a string) bool {
	return flagTokenRe.MatchString(a)
}

func isBoolFlag(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// usageError is a malformed invocation: an unknown flag, a bad flag value,
// a stray positional, or a flag where the slug belongs. main exits 2 on it
// and telemetry classifies it; flag is set for an unknown flag ("--all").
type usageError struct {
	msg  string
	flag string
	err  error
	// parse marks a flag that did not parse (no value, a bad value, a flag
	// and its value given as one word): telemetry counts it as flag_parse.
	// Any other usageError is a command's own usage refusal (usage).
	parse bool
}

func (e *usageError) Error() string { return e.msg }
func (e *usageError) Unwrap() error { return e.err }

// newFlagUsageError turns a FlagSet parse error into a short usageError that
// names the flag the way agents type it and lists the valid ones.
func newFlagUsageError(fs *flag.FlagSet, err error) *usageError {
	const undefined = "flag provided but not defined: -"
	msg := err.Error()
	if name, ok := strings.CutPrefix(msg, undefined); ok {
		flagName := "--" + name
		hint := helpHint(fs)
		switch name {
		case "project", "config":
			hint = fmt.Sprintf("\n\n%s is a global flag: put it before the command (issue-cli %s <value> %s ...)", flagName, flagName, fs.Name())
		case "debug":
			hint = fmt.Sprintf("\n\n--debug is a global flag: put it before the command (issue-cli --debug %s ...)", fs.Name())
		}
		return &usageError{
			msg:  fmt.Sprintf("unknown flag %s for '%s'\nValid flags: %s%s", flagName, fs.Name(), validFlags(fs), hint),
			flag: flagName,
			err:  err,
		}
	}
	// "invalid value ... for flag -x", "flag needs an argument: -x": keep the
	// stdlib wording but name the flag with two dashes.
	msg = strings.Replace(msg, "flag -", "flag --", 1)
	msg = strings.Replace(msg, "argument: -", "argument: --", 1)
	return &usageError{msg: msg + helpHint(fs), err: err, parse: true}
}

// validFlags lists fs's flags as "--a --b", or "(none)".
func validFlags(fs *flag.FlagSet) string {
	var names []string
	fs.VisitAll(func(f *flag.Flag) {
		if f.Name != "json" || f.Usage != "output as JSON" {
			names = append(names, "--"+f.Name)
		}
	})
	if len(names) == 0 {
		return "(none)"
	}
	return strings.Join(names, " ")
}

// helpHint points at the per-command help for fs's top-level command.
func helpHint(fs *flag.FlagSet) string {
	cmd, _, _ := strings.Cut(fs.Name(), " ")
	return fmt.Sprintf("\n\nRun: issue-cli %s --help", cmd)
}

// flagWasSet reports whether a flag was explicitly set on the command line.
// Replaces the old "empty value means absent" pattern in flagValue.
func flagWasSet(fs *flag.FlagSet, name string) bool {
	seen := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			seen = true
		}
	})
	return seen
}

// findIssueOrErr is the error-returning replacement for findIssue. It searches
// the active project's issue directory by exact slug (case-insensitive), then
// by a unique "/<slug>" suffix, then by a unique substring. A substring match
// is noted on stderr so a write never lands on a guessed issue silently. When
// a tier matches several issues it fails with the candidates listed instead of
// picking one, and when nothing matches it returns a not-found error.
//
// In multi-project setups the not-found error additionally enumerates the
// configured project slugs and points at --project, so a bot that ran the
// command against the wrong project can self-correct without a human editing
// the prompt.
func findIssueOrErr(ctx *Context, slug string) (*tracker.Issue, []*tracker.Issue, error) {
	proj := ctx.Project
	issues, err := tracker.LoadIssues(proj.IssueDir)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot load issues: %w", err)
	}

	normalized := strings.TrimSuffix(slug, ".md")
	if rel, relErr := filepath.Rel(proj.IssueDir, normalized); relErr == nil && !strings.HasPrefix(rel, "..") {
		normalized = rel
	}
	normalizedLower := strings.ToLower(normalized)

	for _, issue := range issues {
		if strings.ToLower(issue.Slug) == normalizedLower {
			ctx.issue = issue
			return issue, issues, nil
		}
	}
	var suffix, contains []*tracker.Issue
	for _, issue := range issues {
		slugLower := strings.ToLower(issue.Slug)
		if strings.HasSuffix(slugLower, "/"+normalizedLower) {
			suffix = append(suffix, issue)
		}
		if strings.Contains(slugLower, normalizedLower) {
			contains = append(contains, issue)
		}
	}
	matches := suffix
	if len(matches) == 0 {
		matches = contains
	}
	switch {
	case len(matches) == 0:
		return nil, issues, notFoundError(ctx, slug)
	case len(matches) > 1:
		return nil, issues, ambiguousSlugError(slug, matches)
	}
	issue := matches[0]
	if len(suffix) == 0 {
		fmt.Fprintf(ctx.Stderr, "note: resolved %q to %s (partial match)\n", slug, issue.Slug)
	}
	ctx.issue = issue
	return issue, issues, nil
}

// ambiguousSlugListMax caps the candidates an ambiguity error lists; a system
// name can match dozens of issues.
const ambiguousSlugListMax = 10

// ambiguousSlugError lists the issues a partial slug matched, so the caller
// can retry with the full slug instead of acting on whichever loaded first.
func ambiguousSlugError(slug string, matches []*tracker.Issue) error {
	slugs := make([]string, len(matches))
	for i, m := range matches {
		slugs[i] = m.Slug
	}
	sort.Strings(slugs)
	shown := slugs
	more := ""
	if len(shown) > ambiguousSlugListMax {
		shown = shown[:ambiguousSlugListMax]
		more = fmt.Sprintf("\n  … and %d more (issue-cli list)", len(slugs)-ambiguousSlugListMax)
	}
	return fmt.Errorf("ambiguous slug %q: %d issues match:\n  %s%s\n\nRetry with the full slug.", slug, len(slugs), strings.Join(shown, "\n  "), more)
}

// issueNotFoundError is the "issue not found" error; typed so telemetry can
// classify it without matching on the message.
type issueNotFoundError struct{ msg string }

func (e *issueNotFoundError) Error() string { return e.msg }

// notFoundError builds the agent-facing "issue not found" message. In
// single-project setups the format is unchanged from before (regression
// guard for the byte-identical AC). In multi-project setups it appends the
// configured project list and a --project hint so a bot that ran against the
// wrong project can immediately retry with the right slug.
func notFoundError(ctx *Context, slug string) error {
	base := fmt.Sprintf("issue not found: %s\n\nRun: issue-cli list", slug)
	if ctx == nil || len(ctx.AllProjects) <= 1 {
		return &issueNotFoundError{msg: base}
	}
	defaultSlug := ""
	if ctx.ProjectSlug == "" && len(ctx.AllProjects) > 0 {
		defaultSlug = ctx.AllProjects[0].Slug
	}
	activeSlug := defaultSlug
	if ctx.Project != nil {
		activeSlug = ctx.Project.Slug
	}
	return &issueNotFoundError{msg: fmt.Sprintf("%s\n\nSearched project: %s\n%s", base, activeSlug, formatProjectList(ctx.AllProjects, defaultSlug))}
}
