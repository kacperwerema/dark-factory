package viewer

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kacperwerema/dark-factory/internal/deploy"
	"github.com/kacperwerema/dark-factory/internal/queue"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The stand-up (status.md, status.json) is what issue-cli status and the
// lead's every tick read, and building its model costs most of a second on
// a busy board (buildStatus alone ~300 ms warm). The model is kept per
// project and link prefix for statusCacheTTL: a repeat call inside that
// window is served from it, unless a file the board stamps changed (an
// issue, a comment, which is written into its issue's file, a sidecar, the
// queue or a deploy record) or the build did. What lives elsewhere (tmux
// sessions, CI, nightly runs) can lag by up to statusCacheTTL; the API docs
// say so.

const statusCacheTTL = 15 * time.Second

type statusCacheEntry struct {
	fp string
	at time.Time
	m  *StatusModel
}

type statusCache struct {
	mu      sync.Mutex
	entries map[string]*statusCacheEntry
	// buildMu serializes builds per key, so calls on a cold cache build
	// it once.
	buildMu map[string]*sync.Mutex
	// now is time.Now; tests move it.
	now func() time.Time
	// builds counts the models built, for the tests.
	builds atomic.Int64
}

func newStatusCache() *statusCache {
	return &statusCache{entries: map[string]*statusCacheEntry{}, buildMu: map[string]*sync.Mutex{}, now: time.Now}
}

// get returns the kept model for key when it is younger than
// statusCacheTTL and the board's stamp is still fp, else builds and keeps a
// new one. The model is shared: its readers only render it.
func (c *statusCache) get(key, fp string, build func() (*StatusModel, error)) (*StatusModel, error) {
	if m := c.fresh(key, fp); m != nil {
		return m, nil
	}
	c.mu.Lock()
	bm := c.buildMu[key]
	if bm == nil {
		bm = &sync.Mutex{}
		c.buildMu[key] = bm
	}
	c.mu.Unlock()
	bm.Lock()
	defer bm.Unlock()
	if m := c.fresh(key, fp); m != nil {
		return m, nil
	}
	c.builds.Add(1)
	m, err := build()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.entries[key] = &statusCacheEntry{fp: fp, at: c.now(), m: m}
	c.mu.Unlock()
	return m, nil
}

func (c *statusCache) fresh(key, fp string) *StatusModel {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[key]
	if e == nil || e.fp != fp || c.now().Sub(e.at) >= statusCacheTTL || c.now().Before(e.at) {
		return nil
	}
	return e.m
}

// issueFilesStamp is the board's stamp: the path, size and mtime of every
// file in the issue folders (issues, comments in them, their sidecars),
// walked the way tracker.LoadIssues walks (stat only, no reads), and of the
// queue and deploy records the stand-up reads from the hidden folders.
func issueFilesStamp(dir string) string {
	h := sha256.New()
	stamp := func(path string, info fs.FileInfo) {
		fmt.Fprintf(h, "%s:%d:%d\n", path, info.Size(), info.ModTime().UnixNano())
	}
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != dir && tracker.NotIssueFolder(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if info, err := d.Info(); err == nil {
			stamp(path, info)
		}
		return nil
	})
	if info, err := os.Stat(queue.Path(dir)); err == nil {
		stamp(queue.Path(dir), info)
	}
	if entries, err := os.ReadDir(deploy.Dir(dir)); err == nil {
		for _, e := range entries {
			if info, err := e.Info(); err == nil {
				stamp(e.Name(), info)
			}
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// loadStatusCached is loadStatus through the stand-up cache, for status.md
// and status.json. A server without one (a test's bare Server) builds each
// time.
func (s *Server) loadStatusCached(proj *tracker.Project, prefix string) (*StatusModel, error) {
	if s.statusCache == nil {
		return s.loadStatus(proj, prefix)
	}
	return s.statusCache.get(proj.Slug+"\x00"+prefix+"\x00"+Version, issueFilesStamp(proj.IssueDir), func() (*StatusModel, error) {
		return s.loadStatus(proj, prefix)
	})
}
