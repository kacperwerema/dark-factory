// Package testskip is the one short list of reasons a test may skip for, and
// the classifier that reads a skip message into one of them. The guard
// TestEverySkipNamesAReason holds every t.Skip in the repo to the list, and
// the health tests family counts a run's skipped tests by reason
// (tests.skipped{reason}), so a machine's skips say why. See
// docs/testing.md#skipping-a-test.
package testskip

import (
	"regexp"
	"strings"
)

// Kinds of reason.
const (
	// Short is go test -short: the message names -short.
	Short = "short"
	// Env is an environment variable set or unset: the message names it
	// (an upper-case name with an underscore, PLAYTEST_CHROME).
	Env = "env"
	// OS is the operating system or what it lets a test do (root, a pty).
	OS = "os"
	// Checkout is what the checkout the test runs in holds (no git
	// checkout, no merge base, a file not there yet).
	Checkout = "checkout"
	// Tool is a missing program on PATH.
	Tool = "tool"
)

// Other is the reason of a message that names nothing on the list (a run's
// count only: the guard keeps the repo's own skips off it).
const Other = "other"

// reason is one entry: its label and the words that name it in a message,
// matched as whole words, case-insensitive.
type reason struct {
	kind, name string
	words      []string
}

// List is the short list. A new reason goes here, with its words.
var list = []reason{
	{OS, "windows", []string{"windows"}},
	{OS, "linux", []string{"linux"}},
	{OS, "macos", []string{"macos", "darwin", "keychain", "xcrun"}},
	{OS, "root", []string{"root", "non-root"}},
	{OS, "pty", []string{"pty", "pseudo-terminal"}},
	{OS, "symlinks", []string{"symlinks", "symlink"}},
	{OS, "statfs", []string{"statfs"}},
	{OS, "tzdata", []string{"tz data", "tzdata"}},
	{OS, "home", []string{"home folder"}},
	{OS, "load", []string{"saturated run", "under load"}},
	{OS, "race", []string{"race detector"}},
	{Checkout, "git-checkout", []string{"git checkout", "work branch", "inside a repository", "git ls-files"}},
	{Checkout, "merge-base", []string{"merge base"}},
	{Checkout, "content", []string{"in this checkout", "bundled", "built in", "scoped yet", "workbench.contexts", "planted bugs"}},
	{Tool, "git", []string{"git", "/usr/bin/git", "developer tools"}},
	{Tool, "tmux", []string{"tmux"}},
	{Tool, "bash", []string{"bash", "bash 4", "posix shell"}},
	{Tool, "make", []string{"make"}},
	{Tool, "go", []string{"go on PATH"}},
	{Tool, "python3", []string{"python3"}},
	{Tool, "perl", []string{"perl"}},
	{Tool, "shellcheck", []string{"shellcheck"}},
	{Tool, "ffmpeg", []string{"ffmpeg", "ffprobe"}},
	{Tool, "chrome", []string{"chrome", "chromium"}},
	{Tool, "curl", []string{"curl", "openssl", "jq"}},
	{Tool, "ssh-keygen", []string{"ssh-keygen"}},
	{Tool, "shasum", []string{"shasum"}},
	{Tool, "script", []string{"script(1)"}},
	{Tool, "ps", []string{"ps"}},
	{Tool, "nice", []string{"nice"}},
	{Tool, "mem-guard", []string{"mem-guard"}},
	{Tool, "i3-msg", []string{"i3-msg"}},
	{Tool, "codex", []string{"codex"}},
	{Tool, "install.sh", []string{"install.sh"}},
}

var (
	// envName is an environment variable as a message names it.
	envName = regexp.MustCompile(`\b[A-Z][A-Z0-9]*_[A-Z0-9_]+\b`)
	// toolPhrase is a missing program named from a variable ("no %s",
	// "%s not on PATH"): the word it captures is the tool.
	toolPhrase = regexp.MustCompile(`(?i)^no (\S+)(?: on (?:PATH|this machine))?$|^(\S+) not (?:installed|on PATH|available)\b`)
	wordRes    = map[string]*regexp.Regexp{}
)

func init() {
	for _, r := range list {
		for _, w := range r.words {
			wordRes[w] = regexp.MustCompile(`(?i)(?:^|[^\w/-])` + regexp.QuoteMeta(w) + `(?:$|[^\w-])`)
		}
	}
}

// Classify is the reason a skip message names, as "<kind>:<name>" (tool:git,
// env:PLAYTEST_CHROME, os:windows) or "short", and false when it names
// nothing on the list. A message naming -short is short; otherwise the
// reason named first in the message wins (an env var or one of the list's
// words, the longer word on a tie), and with none a missing-tool phrase
// ("no mktemp", "rg not on PATH") makes its word the tool.
func Classify(msg string) (string, bool) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return "", false
	}
	if strings.Contains(msg, "-short") {
		return Short, true
	}
	best, at, size := "", len(msg)+1, 0
	consider := func(label string, pos, n int) {
		if pos < at || (pos == at && n > size) {
			best, at, size = label, pos, n
		}
	}
	if loc := envName.FindStringIndex(msg); loc != nil {
		consider(Env+":"+msg[loc[0]:loc[1]], loc[0], loc[1]-loc[0])
	}
	for _, r := range list {
		for _, w := range r.words {
			if loc := wordRes[w].FindStringIndex(msg); loc != nil {
				consider(r.kind+":"+r.name, loc[0], len(w))
			}
		}
	}
	if best != "" {
		return best, true
	}
	head, _, _ := strings.Cut(msg, ":")
	if m := toolPhrase.FindStringSubmatch(strings.TrimSpace(head)); m != nil {
		return Tool + ":" + strings.ToLower(m[1]+m[2]), true
	}
	return "", false
}

// Reason is Classify's reason, or Other.
func Reason(msg string) string {
	if r, ok := Classify(msg); ok {
		return r
	}
	return Other
}

// Names is the list as "<kind>:<name>", for a guard's failure message.
func Names() []string {
	out := []string{Short, Env + ":<VAR_NAME>"}
	for _, r := range list {
		out = append(out, r.kind+":"+r.name)
	}
	return out
}
