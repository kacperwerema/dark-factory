package main

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// ForeignSteps reports each step this branch adds to another issue's
// session, as file:line errors: the step's id is not a box of that issue
// (or is a box that means something else), and running it records its result
// on that issue's Evidence tab. A step is added when no session of its issue
// had its id at the merge-base with main, so a session renamed or split is
// not one, nor one repointed with its old issue in issue_was:. It reports nothing off a work/<slug> branch, for sessions outside
// repo's playtest/sessions, and when git can't answer.
func ForeignSteps(repo, sessions string, all []*Session) []error {
	own := OwnIssue(repo, "")
	if own == "" || filepath.Clean(sessions) != filepath.Join(repo, sessionsRel) {
		return nil
	}
	base, err := gitOut(repo, "merge-base", "HEAD", "main")
	if err != nil {
		return nil
	}
	var had map[string]bool // "<issue> <step id>", read at the first foreign step
	var errs []error
	for _, s := range all {
		if s.Issue == "" || strings.EqualFold(s.Issue, own) {
			continue
		}
		if had == nil {
			if had, err = stepsAt(repo, strings.TrimSpace(base)); err != nil {
				return nil
			}
		}
		for _, st := range s.Steps {
			if st.ID == "" || had[stepKey(s.Issue, st.ID)] || s.IssueWas != "" && had[stepKey(s.IssueWas, st.ID)] {
				continue
			}
			errs = append(errs, fmt.Errorf("%s:%d: step %s is added to the session of %s, but this branch works on %s: put it in a session with issue: %s (a run here records on the other issue)", s.File, st.Line, st.ID, s.Issue, own, own))
		}
	}
	return errs
}

// sessionsRel is where a repository keeps its sessions.
const sessionsRel = "playtest/sessions"

func stepKey(issue, id string) string { return strings.ToLower(issue + " " + id) }

// stepsAt is every step of every session at commit, by stepKey. One git call
// for all of them: check runs this on every make validate.
func stepsAt(repo, commit string) (map[string]bool, error) {
	names, err := gitOut(repo, "ls-tree", "-r", "--name-only", "-z", commit, "--", sessionsRel)
	if err != nil {
		return nil, err
	}
	had := map[string]bool{}
	var in strings.Builder
	for _, n := range strings.Split(names, "\x00") {
		if strings.HasSuffix(n, ".yaml") {
			in.WriteString(commit + ":" + n + "\n")
		}
	}
	cmd := exec.Command("git", "-C", repo, "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(in.String())
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	for rest := string(out); rest != ""; {
		head, body, ok := strings.Cut(rest, "\n")
		var sha, kind string
		var size int
		if !ok {
			break
		}
		if _, err := fmt.Sscan(head, &sha, &kind, &size); err != nil || len(body) < size {
			return nil, fmt.Errorf("git cat-file: %q", head)
		}
		var s struct {
			Issue string `yaml:"issue"`
			Steps []struct {
				ID string `yaml:"id"`
			} `yaml:"steps"`
		}
		// A session that didn't parse at the base had no steps to keep.
		if yaml.Unmarshal([]byte(body[:size]), &s) == nil {
			for _, st := range s.Steps {
				had[stepKey(s.Issue, st.ID)] = true
			}
		}
		rest = strings.TrimPrefix(body[size:], "\n")
	}
	return had, nil
}

func gitOut(repo string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).Output()
	return string(out), err
}
