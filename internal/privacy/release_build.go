package privacy

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/milestone"
)

// The build and validated records: the release branch tips that last
// passed go build/vet (CheckBuild) and make validate, kept in git config.

// builtKey is the git config key holding the release branch tip that last
// passed go build and go vet (CheckBuild): the Status card's build check.
func builtKey(branch string) string { return "issue-cli-release." + branch + ".built" }

// CheckBuild runs go build and go vet in cut's release worktree when it has
// a go.mod (ran false without one) and records the tip that passed, or
// clears the record when they fail (failed is their output).
func CheckBuild(root, cut string) (ran bool, failed string) {
	branch := milestone.ReleaseBranch(cut)
	wt := filepath.Join(root, ".worktrees", milestone.ReleaseWorktreeName(cut))
	if !fileExistsAt(filepath.Join(wt, "go.mod")) {
		return false, ""
	}
	failed = buildCheck(wt)
	if failed != "" {
		git(root, "config", "--unset", builtKey(branch))
		return true, failed
	}
	if tip, err := git(wt, "rev-parse", "HEAD"); err == nil {
		git(root, "config", builtKey(branch), tip)
	}
	return true, ""
}

// BuiltTip is the release branch tip CheckBuild last passed; "" for none.
func BuiltTip(root, branch string) string {
	tip, _ := git(root, "config", "--get", builtKey(branch))
	return tip
}

// validatedKey is the git config key holding the release branch commit
// that last passed local CI's commands in the release worktree (issue-cli
// release check): the card's validated check, which a publish reads.
func validatedKey(branch string) string { return "issue-cli-release." + branch + ".validated" }

// RecordValidated records sha as branch's validated commit.
func RecordValidated(root, branch, sha string) error {
	_, err := git(root, "config", validatedKey(branch), sha)
	return err
}

// ClearValidated forgets branch's validated commit (a check failed).
func ClearValidated(root, branch string) {
	git(root, "config", "--unset", validatedKey(branch))
}

// ValidatedTip is the commit release check last validated on branch; ""
// for none.
func ValidatedTip(root, branch string) string {
	tip, _ := git(root, "config", "--get", validatedKey(branch))
	return tip
}

// buildCheck runs go build and go vet in dir; it returns their output when
// either fails, "" when both pass.
var buildCheck = func(dir string) string {
	for _, args := range [][]string{{"build", "./..."}, {"vet", "./..."}} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		cmd := exec.CommandContext(ctx, "go", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			msg := strings.TrimSpace(string(out))
			if msg == "" {
				msg = err.Error()
			}
			return "go " + strings.Join(args, " ") + ": " + firstLines(msg, 12)
		}
	}
	return ""
}

func firstLines(s string, n int) string {
	ls := strings.Split(s, "\n")
	if len(ls) > n {
		ls = append(ls[:n], "…")
	}
	return strings.Join(ls, "\n")
}

func fileExistsAt(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
