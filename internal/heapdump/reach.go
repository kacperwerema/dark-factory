package heapdump

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// reachability is one breadth-first walk from every root: for each object
// reached, the object it was first reached from (or -1 and the root), so a
// path from a root is the shortest one.
type reachability struct {
	parent []int32
	root   []int32 // index into Dump.Roots, for every reached object
}

const unreached = -2

func (d *Dump) walk() *reachability {
	if d.reach != nil {
		return d.reach
	}
	n := len(d.Objects)
	w := &reachability{parent: make([]int32, n), root: make([]int32, n)}
	for i := range w.parent {
		w.parent[i] = unreached
	}
	queue := make([]int32, 0, 1024)
	for ri, r := range d.Roots {
		for _, p := range r.Ptrs {
			if i := d.Find(p); i >= 0 && w.parent[i] == unreached {
				w.parent[i], w.root[i] = -1, int32(ri)
				queue = append(queue, int32(i))
			}
		}
	}
	for len(queue) > 0 {
		o := queue[0]
		queue = queue[1:]
		for _, p := range d.Objects[o].Ptrs {
			if i := d.Find(p); i >= 0 && w.parent[i] == unreached {
				w.parent[i], w.root[i] = o, w.root[o]
				queue = append(queue, int32(i))
			}
		}
	}
	d.reach = w
	return w
}

// Reachable says whether object i is reached from a root.
func (d *Dump) Reachable(i int) bool { return d.walk().parent[i] != unreached }

// PathTo returns the root that reaches object i first and the objects from
// that root down to i (i last), or ok false when i is garbage.
func (d *Dump) PathTo(i int) (root Root, objs []int, ok bool) {
	w := d.walk()
	if w.parent[i] == unreached {
		return Root{}, nil, false
	}
	for o := int32(i); o >= 0; o = w.parent[o] {
		objs = append(objs, int(o))
	}
	for l, r := 0, len(objs)-1; l < r; l, r = l+1, r-1 {
		objs[l], objs[r] = objs[r], objs[l]
	}
	return d.Roots[w.root[i]], objs, true
}

// RootName names a root for a report: a stack frame by its function, a data
// or bss pointer by its symbol when syms (from Symbols) is given, else by
// its offset.
func (d *Dump) RootName(r Root, syms *Symbols) string {
	switch r.Kind {
	case "data", "bss":
		base := d.DataAddr
		if r.Kind == "bss" {
			base = d.BSSAddr
		}
		if name := syms.Name(base + r.Offset); name != "" {
			return r.Kind + ":" + name
		}
		return fmt.Sprintf("%s+%#x", r.Kind, r.Offset)
	case "stack":
		return "stack:" + r.Name
	case "other":
		return "other:" + r.Name
	}
	return r.Kind
}

// SiteString is a short allocation site: up to depth frames outside the
// runtime, each "pkg.Func file.go:line", joined by " < " (callee first);
// "" when the object was not sampled.
func SiteString(frames []Frame, depth int) string {
	var parts []string
	for _, f := range frames {
		if len(parts) == depth {
			break
		}
		if strings.HasPrefix(f.Func, "runtime.") || strings.HasPrefix(f.Func, "internal/") {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s %s:%d", path.Base(f.Func), path.Base(f.File), f.Line))
	}
	if len(parts) == 0 && len(frames) > 0 {
		f := frames[0]
		parts = append(parts, fmt.Sprintf("%s %s:%d", path.Base(f.Func), path.Base(f.File), f.Line))
	}
	return strings.Join(parts, " < ")
}

// SiteTotal is the live bytes and objects allocated at one site.
type SiteTotal struct {
	Site    string
	Bytes   uint64
	Objects int
}

// Summary is what a report starts with.
type Summary struct {
	LiveBytes, GarbageBytes, UnsampledLiveBytes uint64
	LiveObjects, Objects, Roots                 int
}

// Sites sums the reachable objects by allocation site (depth frames);
// unsampled ones are grouped by size class as "(unsampled, size N)". The
// biggest come first.
func (d *Dump) Sites(depth int) ([]SiteTotal, Summary) {
	by := map[string]*SiteTotal{}
	s := Summary{Objects: len(d.Objects), Roots: len(d.Roots)}
	for i, o := range d.Objects {
		if !d.Reachable(i) {
			s.GarbageBytes += o.Size
			continue
		}
		s.LiveBytes += o.Size
		s.LiveObjects++
		key := SiteString(d.Site(i), depth)
		if key == "" {
			s.UnsampledLiveBytes += o.Size
			key = fmt.Sprintf("(unsampled, size %d)", o.Size)
		}
		t := by[key]
		if t == nil {
			t = &SiteTotal{Site: key}
			by[key] = t
		}
		t.Bytes += o.Size
		t.Objects++
	}
	out := make([]SiteTotal, 0, len(by))
	for _, t := range by {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		return out[i].Site < out[j].Site
	})
	return out, s
}

// Holder is the reachable objects matching a site filter, grouped by the
// root that reaches them, with one example path.
type Holder struct {
	Root    string
	Objects int
	Bytes   uint64
	// Example is the shortest path's objects, root side first.
	Example []int
}

// Holders finds the reachable objects whose allocation site (any frame's
// function or file:line) contains match, and groups them by root, biggest
// first.
func (d *Dump) Holders(match string, syms *Symbols) []Holder {
	by := map[string]*Holder{}
	for i := range d.Objects {
		if !d.Reachable(i) || !siteMatches(d.Site(i), match) {
			continue
		}
		root, objs, _ := d.PathTo(i)
		name := d.RootName(root, syms)
		h := by[name]
		if h == nil {
			h = &Holder{Root: name, Example: objs}
			by[name] = h
		}
		h.Objects++
		h.Bytes += d.Objects[i].Size
		if len(objs) < len(h.Example) {
			h.Example = objs
		}
	}
	out := make([]Holder, 0, len(by))
	for _, h := range by {
		out = append(out, *h)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		return out[i].Root < out[j].Root
	})
	return out
}

func siteMatches(frames []Frame, match string) bool {
	for _, f := range frames {
		if strings.Contains(f.Func, match) || strings.Contains(fmt.Sprintf("%s:%d", f.File, f.Line), match) {
			return true
		}
	}
	return false
}
