package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// workspaceProject is ownTreeProject made an npm workspace on main: a root
// package.json and lock file, packages/core/package.json, and in the main
// checkout root node_modules/.bin/tsx and packages/core/node_modules. The
// workflow is wf (no worktree_setup).
func workspaceProject(t *testing.T, wf string) (proj *tracker.Project, dir string) {
	t.Helper()
	proj, _ = ownTreeProject(t)
	dir = proj.WorkDir
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("checkout", "-q", "main")
	files := map[string]string{
		".gitignore":                         "issues/\nworkflow.yaml\nnode_modules/\n",
		"package.json":                       `{"name":"app","workspaces":["packages/*"]}`,
		"package-lock.json":                  `{"lockfileVersion":3}`,
		"packages/core/package.json":         `{"name":"@app/core"}`,
		"workflow.yaml":                      wf,
		"node_modules/.bin/tsx":              "#!/bin/sh\necho tsx\n",
		"packages/core/node_modules/x/a.js":  "1\n",
		"node_modules/left-pad/package.json": `{"name":"left-pad"}`,
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".gitignore", "package.json", "package-lock.json", "packages/core/package.json")
	git("commit", "-q", "-m", "workspace")
	return proj, dir
}

const wsWorkflow = "statuses:\n  - name: \"in progress\"\n  - name: \"done\"\ntransitions:\n  - from: \"in progress\"\n    to: \"done\"\n"

// TestWorktreeAddWorkspaceDeps: worktree add gives the new tree every
// node_modules the main checkout has, so node_modules/.bin/tsx is found from
// the tree's root: a link under worktree_deps: shared, the tree's own copy
// under own (never a link into the main checkout). A folder it can't give
// (the lock file differs) makes it exit non-zero, naming the folder and the
// install command, instead of printing success.
func TestWorktreeAddWorkspaceDeps(t *testing.T) {
	for _, tc := range []struct {
		name, deps string
		link       bool
	}{
		{"shared", "", true},
		{"own", "worktree_deps: own\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proj, dir := workspaceProject(t, tc.deps+wsWorkflow)
			ctx, stdout, _ := newTestContext(proj, false)
			if err := runWorktrees(ctx, []string{"add", "cli/sample"}); err != nil {
				t.Fatalf("worktree add: %v\n%s", err, stdout)
			}
			tree := filepath.Join(dir, ".worktrees", "cli", "sample")
			if _, err := os.Stat(filepath.Join(tree, "node_modules", ".bin", "tsx")); err != nil {
				t.Fatalf("node_modules/.bin/tsx not found from the worktree root: %v\n%s", err, stdout)
			}
			if _, err := os.Stat(filepath.Join(tree, "packages", "core", "node_modules", "x", "a.js")); err != nil {
				t.Fatalf("packages/core/node_modules not in the worktree: %v\n%s", err, stdout)
			}
			for _, d := range []string{"node_modules", filepath.Join("packages", "core", "node_modules")} {
				fi, err := os.Lstat(filepath.Join(tree, d))
				if err != nil {
					t.Fatal(err)
				}
				if got := fi.Mode()&os.ModeSymlink != 0; got != tc.link {
					t.Errorf("%s: symlink=%v, want %v\n%s", d, got, tc.link, stdout)
				}
			}
			if !tc.link {
				assertContains(t, stdout.String(), "own copy")
				// The tree's own: writing into it leaves the main checkout's.
				if err := os.RemoveAll(filepath.Join(tree, "node_modules", "left-pad")); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(filepath.Join(dir, "node_modules", "left-pad", "package.json")); err != nil {
					t.Fatalf("the main checkout's packages went with the copy's: %v", err)
				}
			}
			if out, err := exec.Command("git", "-C", tree, "status", "--porcelain").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "" {
				t.Errorf("the tree is not clean after worktree add: %v %q", err, out)
			}
		})
	}

	t.Run("lock-diff", func(t *testing.T) {
		proj, dir := workspaceProject(t, wsWorkflow)
		// The main checkout's packages were installed from another lock file.
		if err := os.WriteFile(filepath.Join(dir, "package-lock.json"), []byte(`{"lockfileVersion":3,"x":1}`), 0o644); err != nil {
			t.Fatal(err)
		}
		ctx, stdout, _ := newTestContext(proj, false)
		err := runWorktrees(ctx, []string{"add", "cli/sample"})
		if err == nil {
			t.Fatalf("worktree add printed success with no node_modules:\n%s", stdout)
		}
		msg := err.Error() + stdout.String()
		assertContains(t, msg, "node_modules")
		assertContains(t, msg, "npm ci")
	})
}

// cacheOnly turns d's node_modules in the tree into a real folder that holds
// only vitest's cache, as a test run in a tree without packages leaves it.
func cacheOnly(t *testing.T, tree, d string) string {
	t.Helper()
	nm := filepath.Join(tree, d, "node_modules")
	if err := os.RemoveAll(nm); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(nm, ".vite", "vitest", "results.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return nm
}

// TestWorktreeDepsSharedReplacesCacheOnly: a node_modules that holds only a
// cache (.vite) is no install: deps names it, deps --shared replaces it and
// says so (a link under shared, the tree's own copy under worktree_deps: own,
// never a link into the main checkout). A folder with packages stays, and
// --shared says it kept it. A lock file that differs replaces nothing.
func TestWorktreeDepsSharedReplacesCacheOnly(t *testing.T) {
	for _, tc := range []struct {
		name, deps string
		link       bool
	}{
		{"shared", "", true},
		{"own", "worktree_deps: own\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proj, dir := workspaceProject(t, tc.deps+wsWorkflow)
			ctx, stdout, _ := newTestContext(proj, false)
			if err := runWorktrees(ctx, []string{"add", "cli/sample"}); err != nil {
				t.Fatalf("worktree add: %v\n%s", err, stdout)
			}
			tree := filepath.Join(dir, ".worktrees", "cli", "sample")
			nm := cacheOnly(t, tree, ".")
			core := cacheOnly(t, tree, "packages/core")

			stdout.Reset()
			if err := runWorktrees(ctx, []string{"deps", "--dir", tree}); err != nil {
				t.Fatal(err)
			}
			assertContains(t, stdout.String(), "only a cache (.vite)")

			stdout.Reset()
			if err := runWorktrees(ctx, []string{"deps", "--shared", "--dir", tree}); err != nil {
				t.Fatalf("deps --shared: %v\n%s", err, stdout)
			}
			assertContains(t, stdout.String(), "replaced node_modules (held only .vite)")
			assertContains(t, stdout.String(), "replaced packages/core/node_modules (held only .vite)")
			if _, err := os.Stat(filepath.Join(nm, ".bin", "tsx")); err != nil {
				t.Fatalf("node_modules/.bin/tsx still missing: %v\n%s", err, stdout)
			}
			for _, p := range []string{nm, core} {
				fi, err := os.Lstat(p)
				if err != nil {
					t.Fatal(err)
				}
				if got := fi.Mode()&os.ModeSymlink != 0; got != tc.link {
					t.Errorf("%s: symlink=%v, want %v\n%s", p, got, tc.link, stdout)
				}
			}
			if left, _ := filepath.Glob(nm + ".*"); len(left) > 0 {
				t.Errorf("the replaced folder was left behind: %v", left)
			}
		})
	}

	t.Run("packages are kept", func(t *testing.T) {
		proj, dir := workspaceProject(t, wsWorkflow)
		ctx, stdout, _ := newTestContext(proj, false)
		if err := runWorktrees(ctx, []string{"add", "cli/sample"}); err != nil {
			t.Fatalf("worktree add: %v\n%s", err, stdout)
		}
		tree := filepath.Join(dir, ".worktrees", "cli", "sample")
		nm := cacheOnly(t, tree, ".")
		mine := filepath.Join(nm, "mine", "index.js")
		if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(mine, []byte("1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		stdout.Reset()
		if err := runWorktrees(ctx, []string{"deps", "--shared", "--dir", tree}); err != nil {
			t.Fatal(err)
		}
		assertContains(t, stdout.String(), "kept node_modules: this worktree's own folder")
		if _, err := os.Stat(mine); err != nil {
			t.Fatalf("--shared removed the worktree's own packages: %v", err)
		}
	})

	t.Run("lock file differs", func(t *testing.T) {
		proj, dir := workspaceProject(t, wsWorkflow)
		ctx, stdout, _ := newTestContext(proj, false)
		if err := runWorktrees(ctx, []string{"add", "cli/sample"}); err != nil {
			t.Fatalf("worktree add: %v\n%s", err, stdout)
		}
		tree := filepath.Join(dir, ".worktrees", "cli", "sample")
		nm := cacheOnly(t, tree, ".")
		if err := os.WriteFile(filepath.Join(tree, "package-lock.json"), []byte(`{"lockfileVersion":3,"x":1}`), 0o644); err != nil {
			t.Fatal(err)
		}
		stdout.Reset()
		if err := runWorktrees(ctx, []string{"deps", "--shared", "--dir", tree}); err != nil {
			t.Fatal(err)
		}
		assertContains(t, stdout.String(), "package-lock.json differs")
		if _, err := os.Stat(filepath.Join(nm, ".vite", "vitest", "results.json")); err != nil {
			t.Errorf("the folder was replaced though the lock file differs: %v", err)
		}
	})
}

// TestWorktreeAddChecksBin: a worktree_setup that leaves only a cache in
// node_modules, or packages with no .bin, is not a finished tree: worktree
// add exits non-zero naming it. A package folder that is only a cache in the
// main checkout is no dependency folder: nothing asks the tree for one.
func TestWorktreeAddChecksBin(t *testing.T) {
	for _, tc := range []struct{ name, setup string }{
		{"cache only", "mkdir -p node_modules/.vite/vitest packages/core/node_modules/x"},
		{"no .bin", "mkdir -p node_modules/left-pad packages/core/node_modules/x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proj, _ := workspaceProject(t, "worktree_deps: own\nworktree_setup: \""+tc.setup+"\"\n"+wsWorkflow)
			ctx, stdout, _ := newTestContext(proj, false)
			err := runWorktrees(ctx, []string{"add", "cli/sample"})
			if err == nil {
				t.Fatalf("worktree add printed success with no node_modules/.bin:\n%s", stdout)
			}
			assertContains(t, err.Error(), "node_modules/.bin")
			assertContains(t, err.Error(), "npm ci")
		})
	}
	t.Run("main's package cache", func(t *testing.T) {
		proj, dir := workspaceProject(t, "worktree_deps: own\nworktree_setup: \"mkdir -p node_modules/.bin\"\n"+wsWorkflow)
		cacheOnly(t, dir, "packages/core")
		ctx, stdout, _ := newTestContext(proj, false)
		if err := runWorktrees(ctx, []string{"add", "cli/sample"}); err != nil {
			t.Fatalf("worktree add asked for a package folder that is only a cache in the main checkout: %v\n%s", err, stdout)
		}
	})
}
