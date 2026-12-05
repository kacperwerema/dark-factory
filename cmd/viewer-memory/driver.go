package main

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// load is the board's usual day, as report o-20261127-3c71 measured it:
// two open tabs each polling /hash and reloading a page now and then, an
// issue page opened every so often, a global page more rarely, and the
// board's files changing (touched, and a line appended) in between.
type load struct {
	c      *client
	slug   string
	issues string // the sandbox copy: churn writes here
	slugs  []string

	// Poll is a tab's /hash interval; a tab reloads its page every
	// PageEvery polls and moves to the next page every RotateEvery polls.
	Poll                   time.Duration
	PageEvery, RotateEvery int
	IssueEvery             time.Duration
	GlobalEvery            time.Duration
	// ChurnEvery: Touches files get a new mtime and one gets a line.
	ChurnEvery time.Duration
	Touches    int

	reqs, fails, churned atomic.Int64
}

// usualLoad is the 2026-11 board's load.
func usualLoad(c *client, slug, issues string) (*load, error) {
	l := &load{c: c, slug: slug, issues: issues,
		Poll: 4 * time.Second, PageEvery: 15, RotateEvery: 75,
		IssueEvery: 20 * time.Second, GlobalEvery: 2 * time.Minute,
		ChurnEvery: 30 * time.Second, Touches: 3}
	err := filepath.WalkDir(issues, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != issues && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(p, ".md") {
			rel, _ := filepath.Rel(issues, p)
			l.slugs = append(l.slugs, strings.TrimSuffix(filepath.ToSlash(rel), ".md"))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(l.slugs) == 0 {
		return nil, fmt.Errorf("%s holds no issue files", issues)
	}
	return l, nil
}

// projectPages are the pages a tab rotates through.
var projectPages = []string{"/hall", "", "/needs-you", "/company", "/memory", "/shelf", "/status", "/decisions", "/health", "/agents", "/docs", "/postmortems", "/codemap", "/hall/station/in-progress", "/hall/station/done", "/hall/ci", "/stats", "/graph"}

// globalPages are the pages outside a project.
var globalPages = []string{"/", "/leads", "/needs-you", "/crew", "/stats", "/updates"}

func (l *load) hit(path string) {
	l.reqs.Add(1)
	res, err := l.c.get(path)
	if err != nil {
		l.fails.Add(1)
		return
	}
	_, _ = io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode >= 500 {
		l.fails.Add(1)
	}
}

// run drives the load until ctx ends.
func (l *load) run(ctx context.Context) {
	var wg sync.WaitGroup
	every := func(d time.Duration, f func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t := time.NewTicker(d)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					f()
				}
			}
		}()
	}
	p := "/p/" + l.slug
	for tab := 0; tab < 2; tab++ {
		cur, n := tab*3, 0
		every(l.Poll, func() {
			l.hit(p + "/hash")
			n++
			if n%l.PageEvery == 0 {
				l.hit(p + projectPages[cur%len(projectPages)])
			}
			if n%l.RotateEvery == 0 {
				cur++
			}
		})
	}
	every(l.IssueEvery, func() { l.hit(p + "/issue/" + l.slugs[rand.IntN(len(l.slugs))]) })
	g := 0
	every(l.GlobalEvery, func() {
		l.hit(globalPages[g%len(globalPages)])
		g++
	})
	every(l.ChurnEvery, l.churn)
	wg.Wait()
}

// churn changes the sandbox copy's files the way agents do.
func (l *load) churn() {
	now := time.Now()
	for k := 0; k < l.Touches; k++ {
		_ = os.Chtimes(l.file(), now, now)
	}
	f, err := os.OpenFile(l.file(), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return
	}
	fmt.Fprintf(f, "\n<!-- viewer-memory churn %d -->\n", now.UnixNano())
	f.Close()
	l.churned.Add(1)
}

func (l *load) file() string {
	return filepath.Join(l.issues, filepath.FromSlash(l.slugs[rand.IntN(len(l.slugs))])+".md")
}
