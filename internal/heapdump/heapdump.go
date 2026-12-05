// Package heapdump reads a Go heap dump (runtime/debug.WriteHeapDump, the
// "go1.7 heap dump" format of runtime/heapdump.go) and walks it: which heap
// objects the roots (data, bss, goroutine stacks, finalizers) still reach,
// where each was allocated, and the path from a root to one of them.
//
// viewcore does not run on every machine and pprof heap profiles name
// allocation sites but not who holds an object; a retainer hunt needs both
// (docs/testing.md#measuring-viewer-memory).
//
// The format is the runtime's, not a stable API: Read checks the header and
// fails on a record it does not know, and the package's test dumps a real
// process built with the repo's Go, so a format change turns that test red
// instead of producing a wrong report.
package heapdump

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
)

// Header is the first line of every dump this package reads.
const Header = "go1.7 heap dump\n"

// Record tags (runtime/heapdump.go).
const (
	tagEOF             = 0
	tagObject          = 1
	tagOtherRoot       = 2
	tagType            = 3
	tagGoroutine       = 4
	tagStackFrame      = 5
	tagParams          = 6
	tagFinalizer       = 7
	tagItab            = 8
	tagOSThread        = 9
	tagMemStats        = 10
	tagQueuedFinalizer = 11
	tagData            = 12
	tagBSS             = 13
	tagDefer           = 14
	tagPanic           = 15
	tagMemProf         = 16
	tagAllocSample     = 17
)

// Field kinds in a field list.
const (
	fieldKindEol = 0
	fieldKindPtr = 1
)

// Object is one heap object: its slot (address and size class) and the
// heap addresses its pointer fields hold.
type Object struct {
	Addr uint64
	Size uint64
	// Ptrs are the non-nil values of its pointer fields that fall in the
	// heap arena.
	Ptrs []uint64
}

// Root holds pointers the collector starts from.
type Root struct {
	// Kind is data, bss, stack, finalizer, queued-finalizer or other.
	Kind string
	// Name says which: the function of a stack frame, an other root's
	// description; for data and bss, Offset into the segment says where
	// (Dump.RootName turns it into a symbol when a binary is given).
	Name   string
	Offset uint64
	// Ptrs are the heap addresses it holds.
	Ptrs []uint64
}

// Frame is one frame of an allocation site's stack.
type Frame struct {
	Func string
	File string
	Line uint64
}

// MemStats is the runtime.MemStats the dump was taken with (the fields a
// report uses).
type MemStats struct {
	HeapAlloc, HeapInuse, HeapObjects, Sys, NumGC uint64
}

// Dump is a parsed heap dump.
type Dump struct {
	PtrSize    uint64
	BigEndian  bool
	ArenaStart uint64
	ArenaEnd   uint64
	GoArch     string
	GoVersion  string
	// Objects sorted by address.
	Objects []Object
	Roots   []Root
	// DataAddr and BSSAddr are where the data and bss segments start.
	DataAddr, BSSAddr uint64
	MemStats          MemStats
	// Buckets are allocation stacks by memprof bucket id; Samples maps a
	// sampled object's address to its bucket.
	Buckets map[uint64][]Frame
	Samples map[uint64]uint64

	reach *reachability
}

type reader struct {
	r   *bufio.Reader
	err error
	buf []byte
}

func (r *reader) uint() uint64 {
	if r.err != nil {
		return 0
	}
	v, err := binary.ReadUvarint(r.r)
	if err != nil {
		r.err = unexpected(err)
	}
	return v
}

// bytes reads a length-prefixed range into a buffer reused by the next call.
func (r *reader) bytes() []byte {
	n := r.uint()
	if r.err != nil {
		return nil
	}
	if n > 1<<34 {
		r.err = fmt.Errorf("heapdump: a %d-byte range: not a heap dump this package reads", n)
		return nil
	}
	if uint64(cap(r.buf)) < n {
		r.buf = make([]byte, n)
	}
	b := r.buf[:n]
	if _, err := io.ReadFull(r.r, b); err != nil {
		r.err = unexpected(err)
		return nil
	}
	return b
}

func (r *reader) string() string { return string(r.bytes()) }

func (r *reader) skip(n int) {
	for i := 0; i < n; i++ {
		r.uint()
	}
}

// fields reads a field list and returns the offsets of its pointer fields.
func (r *reader) fields() []uint64 {
	var offs []uint64
	for r.err == nil {
		switch k := r.uint(); k {
		case fieldKindEol:
			return offs
		case fieldKindPtr:
			offs = append(offs, r.uint())
		default:
			// Older runtimes wrote iface/eface fields; this one writes only
			// pointers.
			if r.err == nil {
				r.err = fmt.Errorf("heapdump: field kind %d: written by a runtime this package does not read", k)
			}
		}
	}
	return nil
}

func unexpected(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// Read parses a whole dump. It keeps no object contents, only pointer values
// into the heap, so a dump of a 300 MB heap needs a fraction of that.
func Read(in io.Reader) (*Dump, error) {
	r := &reader{r: bufio.NewReaderSize(in, 1<<20)}
	hdr := make([]byte, len(Header))
	if _, err := io.ReadFull(r.r, hdr); err != nil || string(hdr) != Header {
		return nil, fmt.Errorf("heapdump: not a %q file", Header[:len(Header)-1])
	}
	d := &Dump{Buckets: map[uint64][]Frame{}, Samples: map[uint64]uint64{}}
	sorted := true
	for {
		tag := r.uint()
		if r.err != nil {
			return nil, r.err
		}
		switch tag {
		case tagEOF:
			if !sorted {
				sort.Slice(d.Objects, func(i, j int) bool { return d.Objects[i].Addr < d.Objects[j].Addr })
			}
			return d, nil
		case tagParams:
			d.BigEndian = r.uint() != 0
			d.PtrSize = r.uint()
			d.ArenaStart = r.uint()
			d.ArenaEnd = r.uint()
			d.GoArch = r.string()
			d.GoVersion = r.string()
			r.uint() // ncpu
			if r.err == nil && d.PtrSize != 8 && d.PtrSize != 4 {
				return nil, fmt.Errorf("heapdump: pointer size %d", d.PtrSize)
			}
		case tagType:
			r.uint() // address
			r.uint() // size
			r.bytes()
			r.uint() // indirect
		case tagItab:
			r.skip(2)
		case tagObject:
			addr := r.uint()
			contents := r.bytes()
			offs := r.fields()
			if r.err != nil {
				return nil, r.err
			}
			o := Object{Addr: addr, Size: uint64(len(contents)), Ptrs: d.ptrs(contents, offs)}
			if n := len(d.Objects); n > 0 && d.Objects[n-1].Addr > addr {
				sorted = false
			}
			d.Objects = append(d.Objects, o)
		case tagOtherRoot:
			name := r.string()
			to := r.uint()
			d.Roots = append(d.Roots, Root{Kind: "other", Name: name, Ptrs: d.heapOnly([]uint64{to})})
		case tagGoroutine:
			r.skip(8)
			r.bytes() // wait reason
			r.skip(4)
		case tagStackFrame:
			r.uint() // sp
			r.uint() // depth
			r.uint() // child sp
			contents := append([]byte(nil), r.bytes()...)
			r.skip(3) // entry, pc, continpc
			name := r.string()
			offs := r.fields()
			if p := d.ptrs(contents, offs); len(p) > 0 {
				d.Roots = append(d.Roots, Root{Kind: "stack", Name: name, Ptrs: p})
			}
		case tagFinalizer, tagQueuedFinalizer:
			obj := r.uint()
			fn := r.uint()
			r.skip(3) // fn.fn, fint, ot
			kind := "finalizer"
			ptrs := []uint64{fn}
			if tag == tagQueuedFinalizer {
				// A queued finalizer's object is alive until it runs.
				kind, ptrs = "queued-finalizer", []uint64{obj, fn}
			}
			d.Roots = append(d.Roots, Root{Kind: kind, Ptrs: d.heapOnly(ptrs)})
		case tagOSThread:
			r.skip(3)
		case tagData, tagBSS:
			base := r.uint()
			contents := r.bytes()
			offs := r.fields()
			kind := "data"
			if tag == tagData {
				d.DataAddr = base
			} else {
				kind, d.BSSAddr = "bss", base
			}
			// One root per pointer field, so a path names the variable.
			for _, off := range offs {
				if p := d.ptrs(contents, []uint64{off}); len(p) > 0 {
					d.Roots = append(d.Roots, Root{Kind: kind, Offset: off, Ptrs: p})
				}
			}
		case tagDefer:
			r.skip(7)
		case tagPanic:
			r.skip(6)
		case tagMemStats:
			v := make([]uint64, 24)
			for i := range v {
				v[i] = r.uint()
			}
			r.skip(256) // PauseNs
			numGC := r.uint()
			d.MemStats = MemStats{HeapAlloc: v[6], HeapInuse: v[9], HeapObjects: v[11], Sys: v[2], NumGC: numGC}
		case tagMemProf:
			id := r.uint()
			r.uint() // size
			n := r.uint()
			if n > 1<<16 {
				return nil, fmt.Errorf("heapdump: a %d-frame stack", n)
			}
			frames := make([]Frame, 0, n)
			for i := uint64(0); i < n && r.err == nil; i++ {
				f := Frame{Func: r.string(), File: r.string()}
				f.Line = r.uint()
				frames = append(frames, f)
			}
			r.skip(2) // allocs, frees
			d.Buckets[id] = frames
		case tagAllocSample:
			addr := r.uint()
			d.Samples[addr] = r.uint()
		default:
			return nil, fmt.Errorf("heapdump: record tag %d: written by a runtime this package does not read", tag)
		}
		if r.err != nil {
			return nil, r.err
		}
	}
}

// ptrs reads the pointer fields at offs out of contents and keeps those
// pointing into the heap arena.
func (d *Dump) ptrs(contents []byte, offs []uint64) []uint64 {
	var out []uint64
	for _, off := range offs {
		if off+d.PtrSize > uint64(len(contents)) {
			continue
		}
		b := contents[off : off+d.PtrSize]
		var v uint64
		switch {
		case d.PtrSize == 8 && d.BigEndian:
			v = binary.BigEndian.Uint64(b)
		case d.PtrSize == 8:
			v = binary.LittleEndian.Uint64(b)
		case d.BigEndian:
			v = uint64(binary.BigEndian.Uint32(b))
		default:
			v = uint64(binary.LittleEndian.Uint32(b))
		}
		if d.inArena(v) {
			out = append(out, v)
		}
	}
	return out
}

func (d *Dump) heapOnly(vs []uint64) []uint64 {
	var out []uint64
	for _, v := range vs {
		if d.inArena(v) {
			out = append(out, v)
		}
	}
	return out
}

func (d *Dump) inArena(v uint64) bool {
	return v != 0 && v >= d.ArenaStart && v < d.ArenaEnd
}

// Find returns the index of the object holding addr (interior pointers
// included), or -1.
func (d *Dump) Find(addr uint64) int {
	i := sort.Search(len(d.Objects), func(i int) bool { return d.Objects[i].Addr > addr }) - 1
	if i >= 0 && addr < d.Objects[i].Addr+d.Objects[i].Size {
		return i
	}
	return -1
}

// Site is the allocation stack of object i, or nil when it was not sampled
// (runtime.MemProfileRate decides how many are).
func (d *Dump) Site(i int) []Frame {
	b, ok := d.Samples[d.Objects[i].Addr]
	if !ok {
		return nil
	}
	return d.Buckets[b]
}
