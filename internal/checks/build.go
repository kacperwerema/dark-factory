package checks

import (
	"debug/buildinfo"
	"fmt"
	"go/build"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// buildWalks counts buildFiles' walks of a checkout, for the test that holds
// a current clean build to none.
var buildWalks atomic.Int64

// buildDirs are the folders a build of issue-cli is made from.
var buildDirs = []string{"cmd", "internal"}

// StaleBuild says that a build does not hold the code in its checkout.
type StaleBuild struct {
	Built   time.Time // the build's mtime
	Changed time.Time // when the change happened
	What    string    // what changed: a path relative to the checkout, or "commit <short>"
}

// BuildStale returns a change in root's cmd/ and internal/ that the build does
// not hold, or nil when there is none. A build made from a clean commit says
// which one (vcs.revision), so its Go sources and embedded files are compared
// with that commit's: no date is read. Any other build (made from uncommitted
// code, or with no revision the checkout has) is compared by mtime with the
// newest of those files, and with a later commit only when it deletes one: a
// commit of code the build holds leaves the files as they were. A checkout
// without those folders or outside git has fewer things to compare. except
// names files that don't count, as slash paths relative to root.
func BuildStale(root, build string, except ...string) (*StaleBuild, error) {
	fi, err := os.Stat(build)
	if err != nil {
		return nil, err
	}
	stale, known, err := changedSinceRevision(root, build, except)
	if err != nil {
		return nil, err
	}
	if !known {
		files, err := buildFiles(root, except)
		if err != nil {
			return nil, err
		}
		stale = newestFile(root, files)
		if d := newestDeletion(root, except); d != nil && (stale == nil || d.Changed.After(stale.Changed)) {
			stale = d
		}
		if stale == nil || !stale.Changed.After(fi.ModTime()) {
			return nil, nil
		}
	}
	if stale == nil {
		return nil, nil
	}
	stale.Built = fi.ModTime()
	return stale, nil
}

// changedSinceRevision compares root's files with the commit a clean build was
// made from. known is false when the build names no such commit. The tree is
// walked for the build's files only when git names a changed file that may be
// one: a current build, the usual case on every call, reads no mtime (the walk
// takes 80-250 ms; the two git calls ~25 ms).
func changedSinceRevision(root, build string, except []string) (stale *StaleBuild, known bool, err error) {
	rev := cleanRevision(build)
	if rev == "" {
		return nil, false, nil
	}
	changed, err := gitNames(root, append([]string{"diff", "--name-only", "--no-renames", "--relative", "-z", rev, "--"}, buildDirs...)...)
	if err != nil {
		return nil, false, nil // a commit this checkout doesn't have
	}
	added, err := gitNames(root, append([]string{"ls-files", "--others", "--exclude-standard", "-z", "--"}, buildDirs...)...)
	if err != nil {
		return nil, false, nil
	}
	var files []string
	walked := false
	isBuildFile := func(rel string) (bool, error) {
		// A test file is in no build: it never needs the walk.
		if strings.HasSuffix(rel, "_test.go") {
			return false, nil
		}
		if !walked {
			if files, err = buildFiles(root, except); err != nil {
				return false, err
			}
			walked = true
		}
		return slices.Contains(files, rel), nil
	}
	for _, rel := range append(changed, added...) {
		info, lerr := os.Lstat(filepath.Join(root, filepath.FromSlash(rel)))
		inBuild := false
		if lerr == nil {
			if inBuild, err = isBuildFile(rel); err != nil {
				return nil, true, err
			}
		}
		var when time.Time
		switch {
		case lerr == nil && inBuild:
			when = info.ModTime()
		case os.IsNotExist(lerr) && countsWhenDeleted(rel, except):
			when = deletedAt(root, rel)
		default:
			continue
		}
		if stale == nil || when.After(stale.Changed) {
			stale = &StaleBuild{Changed: when, What: filepath.FromSlash(rel)}
		}
	}
	return stale, true, nil
}

// cleanRevision is the commit the build was made from, "" when it was made
// from uncommitted code or records none.
func cleanRevision(build string) string {
	info, err := buildinfo.ReadFile(build)
	if err != nil {
		return ""
	}
	var rev, modified string
	for _, kv := range info.Settings {
		switch kv.Key {
		case "vcs.revision":
			rev = kv.Value
		case "vcs.modified":
			modified = kv.Value
		}
	}
	if modified != "false" {
		return ""
	}
	return rev
}

// gitNames runs a git command in root that prints NUL-separated paths.
func gitNames(root string, args ...string) ([]string, error) {
	out, err := boundedOutput("git", append([]string{"--no-optional-locks", "-C", root}, args...)...)
	if err != nil {
		return nil, err
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 }), nil
}

// countsWhenDeleted says whether a file no longer there may have been in a
// build: what it embedded can't be read any more, so any file but a test's.
func countsWhenDeleted(rel string, except []string) bool {
	if slices.Contains(except, rel) || strings.HasSuffix(rel, "_test.go") {
		return false
	}
	return !slices.Contains(strings.Split(rel, "/"), "testdata")
}

// deletedAt is when a file went: the commit that deleted it, else the mtime of
// the nearest folder still there.
func deletedAt(root, rel string) time.Time {
	out, err := boundedOutput("git", "-C", root, "log", "-1", "--diff-filter=D", "--format=%ct", "--", rel)
	if secs, perr := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64); err == nil && perr == nil {
		return time.Unix(secs, 0)
	}
	for dir := filepath.Dir(filepath.Join(root, filepath.FromSlash(rel))); len(dir) >= len(root); dir = filepath.Dir(dir) {
		if info, err := os.Stat(dir); err == nil {
			return info.ModTime()
		}
	}
	return time.Time{}
}

// newestDeletion is the newest commit that deletes a file a build may hold: a
// deletion leaves no mtime to find.
func newestDeletion(root string, except []string) *StaleBuild {
	// -m --first-parent: what a merge of main deletes shows on the merge itself.
	args := append([]string{"-C", root, "log", "-1", "-m", "--first-parent", "--no-renames", "--diff-filter=D", "--format=%ct %h", "--"}, buildDirs...)
	for _, file := range append([]string{"*_test.go", "**/testdata/**"}, except...) {
		magic := "glob"
		if slices.Contains(except, file) {
			magic = "literal"
		} else if !strings.HasPrefix(file, "**/") {
			file = "**/" + file
		}
		args = append(args, ":(exclude,top,"+magic+")"+file)
	}
	out, err := boundedOutput("git", args...)
	if err != nil {
		return nil
	}
	secs, short, ok := strings.Cut(strings.TrimSpace(string(out)), " ")
	if !ok {
		return nil
	}
	ct, err := strconv.ParseInt(secs, 10, 64)
	if err != nil {
		return nil
	}
	return &StaleBuild{Changed: time.Unix(ct, 0), What: "commit " + short}
}

// newestFile is the newest of files.
func newestFile(root string, files []string) *StaleBuild {
	var newest *StaleBuild
	for _, rel := range files {
		info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil || newest != nil && !info.ModTime().After(newest.Changed) {
			continue // gone since it was listed, or older
		}
		newest = &StaleBuild{Changed: info.ModTime(), What: filepath.FromSlash(rel)}
	}
	return newest
}

// buildFiles lists the files a build is made from, as slash paths relative to
// root: Go sources (not _test.go files) and the files their go:embed lines
// name. Anything else a run leaves there (a clilog, a test's output) changes
// no build.
func buildFiles(root string, except []string) ([]string, error) {
	buildWalks.Add(1)
	var files []string
	see := func(path string) error {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return nil // gone since it was listed
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel = filepath.ToSlash(rel); !slices.Contains(except, rel) {
			files = append(files, rel)
		}
		return nil
	}
	for _, dir := range buildDirs {
		top := filepath.Join(root, dir)
		err := filepath.WalkDir(top, func(path string, d fs.DirEntry, err error) error {
			if os.IsNotExist(err) {
				return nil // gone mid-walk, or the checkout has no such folder
			}
			if err != nil {
				return err
			}
			if path != top && ignoredByGo(d.Name()) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.IsDir() {
				// A test file is in no build: editing one leaves the binary current.
				if strings.HasSuffix(d.Name(), ".go") && !strings.HasSuffix(d.Name(), "_test.go") {
					return see(path)
				}
				return nil
			}
			for _, file := range embeddedFiles(path) {
				if err := see(file); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", dir, err)
		}
	}
	return files, nil
}

// ignoredByGo is a name the go command leaves out of ./... and a package.
func ignoredByGo(name string) bool {
	return name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

// embeddedFiles lists the files the package in dir embeds. A package go/build
// can't fully read still gives the patterns of the files it could: the broken
// file is itself a Go source that counts.
func embeddedFiles(dir string) []string {
	pkg, _ := build.ImportDir(dir, 0)
	var files []string
	source := os.DirFS(dir)
	for _, pattern := range pkg.EmbedPatterns {
		pattern, all := strings.CutPrefix(pattern, "all:")
		matches, err := fs.Glob(source, pattern)
		if err != nil {
			continue
		}
		for _, match := range matches {
			// A folder embeds what is under it, without hidden names unless all:.
			_ = fs.WalkDir(source, match, func(name string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil // gone mid-walk
				}
				if d.IsDir() {
					if name != match && !all && hiddenFromEmbed(d.Name()) {
						return fs.SkipDir
					}
					return nil
				}
				if name == match || all || !hiddenFromEmbed(d.Name()) {
					files = append(files, filepath.Join(dir, filepath.FromSlash(name)))
				}
				return nil
			})
		}
	}
	return files
}

// hiddenFromEmbed is a name a go:embed folder pattern skips.
func hiddenFromEmbed(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}
