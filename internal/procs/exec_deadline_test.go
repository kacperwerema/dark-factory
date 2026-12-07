package procs

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// execNoDeadline are the production functions that run exec.Command with no
// deadline, keyed "<file> <func>" (a method as Type.Method, a package-level
// func value by its var name), each with why it may wait as long as the
// child runs. A call on the lead tick or a viewer request that only reads
// (tmux list/capture/display, ps, git rev-parse/rev-list/show) gets a
// deadline instead: agentrun.ReadOutput, the viewer's gitRead,
// tickGitOutput or its own context.WithTimeout. A new bare exec.Command
// turns TestEveryExecCommandHasADeadlineOrIsListed red until it has one or
// a line here.
var execNoDeadline = map[string]string{
	// issue-cli commands a person or an agent runs in a shell: Ctrl-C (or
	// the agent's own tool timeout) ends them, and none sits on the tick.
	"cmd/issue-cli/check_fastforward.go fastForwardTickGuard":   "checking the fast-forward box: one merge-base in a command",
	"cmd/issue-cli/cmd_bench_run.go cliVersion":                 "bench run: the build's --version, in a command",
	"cmd/issue-cli/cmd_catalog_check.go catalogGit":             "catalog-check: git show of a catalog file, in a command or make validate",
	"cmd/issue-cli/cmd_catalog_check.go catalogOwnChanges":      "catalog-check: git show of the base's copy, in a command or make validate",
	"cmd/issue-cli/cmd_catalog_check.go catalogBaseReader":      "catalog-check: git show of a changed file on the base, in a command or make validate",
	"cmd/issue-cli/cmd_catalog_check.go catalogBlobIDs":         "catalog-check: one git ls-tree of the changed files on main, in a command or make validate",
	"cmd/issue-cli/cmd_catalog_na.go pathCLIKnowsCatalogNA":     "catalog-na: the PATH issue-cli's help, in a command",
	"cmd/issue-cli/cmd_check_script.go scriptRunner.command":    "check-script: a guided check (machine, owner or repro run) runs as long as its steps; the person watches it",
	"cmd/issue-cli/cmd_ci.go startBackgroundCI":                 "Start, never waited: the CI run is detached on purpose",
	"cmd/issue-cli/cmd_ci.go startDetachedCI":                   "tmux new-session -d for a detached CI run, in a command",
	"cmd/issue-cli/cmd_cms.go cmsUpRun.upGhost":                 "cms up: docker run pulls an image, as long as that takes; the owner watches it",
	"cmd/issue-cli/cmd_cms.go gitUserEmail":                     "cms up: git config user.email, in a command",
	"cmd/issue-cli/cmd_critique.go critiqueDir":                 "critique: git rev-parse, in a command",
	"cmd/issue-cli/cmd_critique.go critiqueGit":                 "critique: its git calls, in a command",
	"cmd/issue-cli/cmd_lead_rotate.go handoffBuilds":            "lead rotate: git describe for the handoff note, in a command",
	"cmd/issue-cli/cmd_lead_rotate.go startRotateFinisher":      "Start, never waited: the finisher outlives the rotating lead on purpose",
	"cmd/issue-cli/cmd_lead_watch.go leadWatchRun":              "lead watch: the lead's own watch command runs until it reports",
	"cmd/issue-cli/cmd_postmortem.go closeOwnPostmortemSession": "Start, never waited: closes the post-mortem's own pane after it exits",
	"cmd/issue-cli/cmd_release_check.go runReleaseCheck":        "release check: git and the release's own checks, as long as they take",
	"cmd/issue-cli/cmd_viewer.go parentPID":                     "issue-cli viewer: one ps, in a command",
	"cmd/issue-cli/cmd_viewer.go tmuxRun":                       "issue-cli viewer start/stop: tmux new-session and kill, in a command",
	"cmd/issue-cli/cmd_worktree_deps.go runWorktreeDeps":        "worktree-deps: the project's install command, as long as it takes",
	"cmd/issue-cli/prove_lead.go leadCommandRunner":             "prove: an issue-cli run of the proof, in a command",
	"cmd/issue-cli/prove_lead.go runProveLead":                  "prove: git rev-parse, in a command",
	"cmd/issue-cli/prove_run.go goTestRunner":                   "prove: go test under its own -timeout flag",
	"cmd/issue-cli/ship_boarddata.go branchFiles":               "ship: git diff --name-only, in a command",
	"cmd/issue-cli/ship_changelog.go shipChangelogRefusal":      "ship: git diff --name-only, in a command",
	"cmd/issue-cli/telemetry_share.go maybeAutoSend":            "Start, never waited: the send is detached so no command waits on the network",
	"cmd/issue-cli/workflow_upgrade.go gitCheckout":             "workflow upgrade: git checkout of one file, in a command",

	// Starting, typing into and stopping agents: a dispatch, a send or a
	// close, never a read on the tick. tmux answers these at once, and a
	// timeout in the middle of one would leave a half-made session.
	"internal/agentrun/agentrun.go launch.createSession":            "tmux new-session for a dispatch",
	"internal/agentrun/agentrun.go pasteSubmit":                     "load-buffer, paste-buffer, send-keys of a prompt; the delivery poll after it is bounded",
	"internal/agentrun/deps.go excludeLinks":                        "git rev-parse and the info/exclude path while a worktree is made",
	"internal/agentrun/finished.go defaultCloseWhenIdle":            "Start, never waited: the close waits for the pane to go idle on purpose",
	"internal/agentrun/leadview.go LeadTerminalStep":                "the owner's terminal command for the lead: it may stay open",
	"internal/agentrun/leadview.go leadViewStep":                    "tmux new-window and set-option for the lead's tab",
	"internal/agentrun/takeover.go defaultRenameSession":            "tmux rename in a takeover",
	"internal/agentrun/tmux.go AttachStep":                          "tmux attach: the person's terminal, open as long as they keep it",
	"internal/agentrun/tmux.go CreateTmux":                          "tmux new-session for a dispatch, returned to RunStep",
	"internal/agentrun/tmux.go KillTmux":                            "tmux kill-window or kill-session at a close",
	"internal/agentrun/tmux.go defaultFocusTerminal":                "i3-msg focus on a click, Linux with i3 only",
	"internal/agentrun/tmux.go defaultSendKey":                      "one key into a pane",
	"internal/agentrun/tmux.go defaultSendKeys":                     "load-buffer, paste-buffer, send-keys of shell lines",
	"internal/agentrun/tmux.go defaultSendText":                     "literal text into a pane's TUI field",
	"internal/agentrun/tmux.go openTerminal":                        "the owner's terminal command or i3-msg: it may stay open",
	"internal/agentrun/worktree.go RunGitCheckoutHead":              "git checkout of a new worktree: as long as the checkout takes",
	"internal/agentrun/worktree.go RunGitOutput":                    "git for a dispatch's worktree base",
	"internal/agentrun/worktree.go RunGitSparseCheckout":            "git sparse-checkout of a new worktree",
	"internal/agentrun/worktree.go RunGitWorktreeAdd":               "git worktree add for a dispatch",
	"internal/agentrun/worktree.go RunWorktreeSetup":                "the project's worktree setup command, as long as it takes",
	"internal/viewer/handlers_issue_mutate.go openEditorTerminal":   "the owner's terminal command, i3-msg or select-window on the body-edit click",
	"internal/viewer/handlers_issue_mutate.go startIssueBodyEditor": "tmux rename-window and send-keys of nvim on the body-edit click",
	"internal/viewer/owner.go deliverOwnerCode":                     "Start, never waited on the request: the dialog gives up after ownerCodeTTL",
	"internal/viewer/ci_watch.go ciSpawn":                           "issue-cli ci run --detach: returns once the run is detached",
	"internal/viewer/ci_watch.go ciSpawnTier":                       "issue-cli ci run --detach --tier: returns once the run is detached",
	"internal/viewer/clean_watch.go cleanSpawn":                     "Start, never waited: the nightly clean runs on its own",

	// Writes in the worktree sweep (its reads go through gitRead under
	// GitReadLimit), clean and ship: a command, the nightly clean or the
	// tick's sweep, never a viewer request.
	"internal/agentrun/prune.go PruneRecords":    "git worktree prune, a write in the sweep the tick runs: a kill mid-write leaves a half-pruned record",
	"internal/agentrun/prune.go RemoveTree":      "git worktree remove, a write in the sweep the tick runs: as long as the delete takes, and a kill mid-remove leaves half a tree",
	"internal/leaks/worktrees.go removeTree":     "git worktree remove in issue-cli clean",
	"internal/leaks/leaks.go tmuxServers":        "kill-server of a leftover test socket in issue-cli clean; the ask before it is bounded",
	"internal/tmuxguard/tmuxguard.go SweepStale": "kill-server of a stale test socket in a test binary's TestMain or clean",
	"internal/tmuxguard/realgit.go realGitFirst": "xcrun --find git once, in a test binary's setup",
	"internal/gitfile/gitfile.go Git":            "board writes (add, commit) and the post-mortem queue's rev-parse: a kill mid-commit leaves index.lock behind",
	"internal/liveboard/liveboard.go Find":       "the playtest runner's lookup of the live board",
	"internal/ship/ship.go gitOut":               "ship: git, in a command",
	"internal/ship/ship.go runner.runOne":        "ship: the project's check commands, as long as they take",
	"internal/ci/sharedlinks.go cloneCommand":    "cp of a CI checkout's shared folders: as long as the copy takes, in a CI run",

	// The macOS keychain, from a command or the socials page: security may
	// show the owner a prompt, which waits for the owner, as long as they
	// take.
	"internal/payments/secrets.go SecretValue":     "security find-generic-password: may wait on the owner's keychain prompt",
	"internal/tracker/connector.go SecretPresent":  "security find-generic-password: may wait on the owner's keychain prompt",
	"internal/tracker/connector.go SecretValue":    "security find-generic-password: may wait on the owner's keychain prompt",
	"internal/tracker/secret_write.go SecretWrite": "security add-generic-password: may wait on the owner's keychain prompt",

	// Test and bench helpers outside _test.go files.
	"internal/bench/fixture.go fixtureGit":  "bench fixture git in a bench run, which the run's wall bounds",
	"internal/bench/git.go gitIn":           "bench git in a bench run, which the run's wall bounds",
	"internal/bench/history.go openObjects": "git cat-file --batch kept open while a bench reads history",
	"internal/standin/standin.go warm":      "a test's stand-in run once to warm macOS's first-exec check",
	"internal/testbin/testbin.go run":       "go build of a test binary: as long as the build takes",
}

// execNoDeadlineDirs are trees whose binaries are developer tools run by
// hand or by make (the playtest runner, the memory replay, test-shards):
// Ctrl-C ends them, and none is the board, the CLI agents use or the tick.
var execNoDeadlineDirs = map[string]string{
	"cmd/playtest/":      "the playtest runner: make ux-test and make shot",
	"cmd/viewer-memory/": "the viewer memory replay: make viewer-memory",
	"tools/":             "make's own helpers (test-shards, main-fix-hint)",
}

// Every production exec.Command either has a deadline (CommandContext) or
// sits in execNoDeadline with why it may wait: a hung git, tmux or ps on a
// viewer request or the lead tick held it for good.
func TestEveryExecCommandHasADeadlineOrIsListed(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]int{}
	dirs := map[string]bool{}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); n == ".git" || n == ".worktrees" || n == "issues" || n == "node_modules" || n == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, src, 0)
		if err != nil {
			return err
		}
		for _, decl := range f.Decls {
			if n := bareExecCommands(decl); n > 0 {
				if dir := listedDir(rel); dir != "" {
					dirs[dir] = true
					continue
				}
				found[rel+" "+declName(decl)] += n
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range found {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, ok := execNoDeadline[key]; !ok {
			t.Errorf("%s runs exec.Command with no deadline (%d call(s)): use exec.CommandContext with a stated limit (agentrun.ReadOutput for a tmux or ps read), or list it in execNoDeadline (exec_deadline_test.go) with why it may wait", key, found[key])
		}
	}
	for key := range execNoDeadline {
		if found[key] == 0 {
			t.Errorf("execNoDeadline lists %s, which runs no bare exec.Command any more: remove it from the list", key)
		}
	}
	for dir := range execNoDeadlineDirs {
		if !dirs[dir] {
			t.Errorf("execNoDeadlineDirs lists %s, which runs no bare exec.Command any more: remove it from the list", dir)
		}
	}
}

// bareExecCommands counts the exec.Command calls in decl (exec.CommandContext
// is the one with a deadline).
func bareExecCommands(decl ast.Decl) int {
	n := 0
	ast.Inspect(decl, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == "exec" && sel.Sel.Name == "Command" {
			n++
		}
		return true
	})
	return n
}

// declName is a func's name, a method's Type.Method, or a var's first name
// (a package-level func value, the seam tests stub).
func declName(decl ast.Decl) string {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		if d.Recv != nil && len(d.Recv.List) > 0 {
			typ := d.Recv.List[0].Type
			if star, ok := typ.(*ast.StarExpr); ok {
				typ = star.X
			}
			if idx, ok := typ.(*ast.IndexExpr); ok {
				typ = idx.X
			}
			if id, ok := typ.(*ast.Ident); ok {
				return id.Name + "." + d.Name.Name
			}
		}
		return d.Name.Name
	case *ast.GenDecl:
		for _, spec := range d.Specs {
			if vs, ok := spec.(*ast.ValueSpec); ok && len(vs.Names) > 0 {
				return vs.Names[0].Name
			}
		}
	}
	return "?"
}

// listedDir is the execNoDeadlineDirs tree rel is under, "" for none.
func listedDir(rel string) string {
	for dir := range execNoDeadlineDirs {
		if strings.HasPrefix(rel, dir) {
			return dir
		}
	}
	return ""
}
